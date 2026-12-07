#!/bin/bash
#
# deploy/aws/bill.sh
#
# Says what the account has spent this month so far, service by service, as
# AWS itself adds it up for the bill: the whole account, every region and
# every service, and so also what account.sh cannot see.
#
# Asking this of AWS is not free. Cost Explorer, which answers it, charges
# US$ 0.01 a question, on the bill of the account. So this script asks
# nothing unless it is told that the cent is agreed to:
#
#   PAID=yes bash deploy/aws/bill.sh
#
# and then it asks one question, once. The same figures are free to read in
# the console: Billing and Cost Management, Bills.
#
# One line a thing, of four parts with a tab between them:
#
#   period   the first day counted, the day after the last, and estimated
#            while the month is not closed, or final
#   cost     a service, what it cost in the period, and in what currency:
#            the dearest first. A service that was used and cost nothing
#            is there too, with 0.
#   more     AWS has more services to tell than came in one answer. The
#            rest is not asked for: it would be another question, and
#            another cent. Its parts are "-".
#
# The amounts are AWS's own, with all their decimals. They come up to a day
# late, and the days are those of the clock of AWS, which is UTC.
#
# Cost Explorer has to be on in the account: that is done once, in the
# console, and cannot be undone. For a day after it, AWS has nothing to tell.
#
# Environment:
#   PAID   yes, to agree to the US$ 0.01 the question costs
#
# It runs with the bash of macOS, which is an old one.

set -uo pipefail

tab="$(printf '\t')"

fail() {
	echo "error: $*" >&2
	exit 1
}

if [ "${PAID:-}" != "yes" ]; then
	echo "error: this question costs US\$ 0.01 on the bill of the account: say PAID=yes to agree to it" >&2
	exit 2
fi

command -v aws >/dev/null 2>&1 || fail "aws is not installed"
aws sts get-caller-identity --query Account --output text >/dev/null 2>&1 ||
	fail "the AWS CLI has no working credentials: run \"aws configure\" (or \"aws sso login\") first"

# From the first day of the month to today. The last day is told to AWS by
# the day after it, and the date of macOS and that of Linux are asked for
# tomorrow in different words.
first="$(date -u +%Y-%m-01)"
after="$(date -u -v+1d +%Y-%m-%d 2>/dev/null)" || after="$(date -u -d tomorrow +%Y-%m-%d 2>/dev/null)" ||
	fail "the date of tomorrow could not be worked out"
case "$first/$after" in
[0-9][0-9][0-9][0-9]-[0-9][0-9]-01/[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9]) ;;
*) fail "the dates could not be worked out: $first and $after" ;;
esac

work="$(mktemp -d "${TMPDIR:-/tmp}/bill.XXXXXX")" || fail "no folder to work in could be made"
trap 'rm -rf "$work"' EXIT

# reason says why AWS did not answer, from what it wrote: the name it gives
# the error and what it says of it, or else its last line.
reason() {
	local said told
	said="$(tr -d '\r' <"$1" | grep -v '^[[:space:]]*$' | tail -n 1)"
	told="$(printf '%s' "$said" | sed -n 's/.*An error occurred (\([A-Za-z0-9._-]*\)) when calling the [A-Za-z]* operation: \(.*\)/\1: \2/p')"
	if [ -n "$told" ]; then
		printf '%s\n' "$told" | tr '\t' ' ' | cut -c 1-200
	elif [ -n "$said" ]; then
		printf '%s\n' "$said" | tr '\t' ' ' | cut -c 1-200
	else
		echo "no answer"
	fi
}

# The one question. What comes back is already a line a thing: the period,
# each service, and whether there is more to tell.
aws --region us-east-1 --cli-connect-timeout 10 --cli-read-timeout 60 ce get-cost-and-usage \
	--time-period "Start=$first,End=$after" --granularity MONTHLY --metrics UnblendedCost \
	--group-by Type=DIMENSION,Key=SERVICE --output text \
	--query "[[['period', ResultsByTime[0].TimePeriod.Start, ResultsByTime[0].TimePeriod.End, to_string(ResultsByTime[0].Estimated)]], ResultsByTime[].Groups[].['cost', Keys[0], Metrics.UnblendedCost.Amount, Metrics.UnblendedCost.Unit], [['more', to_string(NextPageToken != null), '-', '-']]][]" \
	>"$work/told" 2>"$work/why" || fail "AWS did not tell what the account spent: $(reason "$work/why")"

while IFS="$tab" read -r what from until state; do
	[ "$what" = "period" ] || continue
	if [ "$state" = "false" ]; then
		state="final"
	else
		state="estimated"
	fi
	printf '%s\t%s\t%s\t%s\n' period "$from" "$until" "$state"
done <"$work/told"
grep "^cost$tab" "$work/told" | LC_ALL=C sort -t "$tab" -k 3,3gr -k 2,2 || true
if grep -q "^more${tab}true$tab" "$work/told"; then
	printf '%s\t%s\t%s\t%s\n' more - - -
fi
