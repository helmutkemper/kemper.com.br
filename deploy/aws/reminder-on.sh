#!/usr/bin/env bash
#
# Turns on a weekly reminder, by e-mail, that the site is up on AWS and being
# paid for: every Monday at nine in the morning, by the clock of Recife, for
# as long as the site is not taken down.
#
#   REMINDER_EMAIL=somebody@example.com bash deploy/aws/reminder-on.sh
#
# The address may also be in the file of keys, as a line REMINDER_EMAIL=...,
# where the menu puts it: it is of the same kind as the keys, not for the
# repository. AWS writes to the address once, asking for it to be confirmed,
# and sends no reminder until the link in that message is opened.
#
# The reminder is a stack of its own, beside the one of the site (its name
# and "-reminder"): it comes and goes without the machine being touched.
# down.sh takes it away with the site, and reminder-off.sh alone. It costs
# nothing that can be measured: a message a week. Run again, this changes
# what the reminder says to what the site is now, and asks for no new
# confirmation unless the address is another.
#
# Needs the AWS CLI with credentials, and the site up: the reminder says
# where the site is and what machine it is on.
#
# Environment, all optional:
#   AWS_REGION          where the site is        (default: sa-east-1, São Paulo)
#   STACK               name of its stack        (default: portfolio-geo)
#   REMINDER_EMAIL      the address              (default: the one in the file of keys)
#   PORTFOLIO_GEO_KEYS  the file of keys         (default: ~/.portfolio-geo-keys)

set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]:-$0}")" && pwd)"
region="${AWS_REGION:-sa-east-1}"
stack="${STACK:-portfolio-geo}"
reminder="$stack-reminder"
keys_file="${PORTFOLIO_GEO_KEYS:-${HOME:-}/.portfolio-geo-keys}"

fail() {
	echo "error: $*" >&2
	exit 1
}

# How to call the scripts beside this one for this very stack.
others=""
[ "$region" = "sa-east-1" ] || others="AWS_REGION=$region "
[ "$stack" = "portfolio-geo" ] || others="${others}STACK=$stack "
off="${others}bash ${here}/reminder-off.sh"

# key_of tells the value a name has in the file of keys, or nothing.
key_of() {
	[ -f "$keys_file" ] || return 0
	sed -n "s/^$1=//p" "$keys_file" | tail -n 1
}
email="${REMINDER_EMAIL-$(key_of REMINDER_EMAIL)}"
[ -n "$email" ] ||
	fail "there is no address to send the reminder to, in REMINDER_EMAIL or in $keys_file"
# One line, and of the shape of an address: what the template holds it to.
case "$email" in
*"
"*) fail "the address given for the reminder is not an e-mail address" ;;
esac
printf '%s' "$email" | LC_ALL=C grep -Eq '^[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,24}$' ||
	fail "the address given for the reminder is not an e-mail address"
[ "${#email}" -le 250 ] || fail "the address given for the reminder is too long to be one"
# The address is shown by its first letter and its domain: what this
# writes may be copied to other places.
shown="${email:0:1}...@${email#*@}"

command -v aws >/dev/null 2>&1 || fail "aws is not installed"
aws sts get-caller-identity --query Account --output text >/dev/null 2>&1 ||
	fail "the AWS CLI has no working credentials: run \"aws login\" first"

# --- what the reminder speaks of -------------------------------------------------------

url="$(aws --region "$region" cloudformation describe-stacks --stack-name "$stack" \
	--query "Stacks[0].Outputs[?OutputKey=='Url'].OutputValue" --output text 2>/dev/null || true)"
case "$url" in
http://*/ | https://*/) ;;
*) fail "the site is not up: there is nothing to be reminded of. Bring it up first, with up.sh or the menu" ;;
esac
machine="$(aws --region "$region" cloudformation describe-stacks --stack-name "$stack" \
	--query "Stacks[0].Parameters[?ParameterKey=='InstanceType'].ParameterValue" --output text 2>/dev/null || true)"
case "$machine" in
'' | None | *[!a-z0-9.-]*) fail "AWS did not say what machine the site is on. Try again" ;;
esac

# --- the stack of the reminder ------------------------------------------------------------

status="$(aws --region "$region" cloudformation describe-stacks --stack-name "$reminder" \
	--query 'Stacks[0].StackStatus' --output text 2>/dev/null || true)"
case "$status" in
ROLLBACK_COMPLETE | ROLLBACK_FAILED | CREATE_FAILED | DELETE_FAILED)
	fail "an earlier attempt left the stack $reminder as $status. Remove it, then run this again:  $off"
	;;
esac

echo "the reminder: every Monday at 9:00 in Recife, to $shown, about $url on a $machine"
echo "turning it on (a minute or two)..."
if ! aws --region "$region" cloudformation deploy \
	--stack-name "$reminder" \
	--template-file "$here/reminder.yaml" \
	--capabilities CAPABILITY_IAM \
	--no-fail-on-empty-changeset \
	--tags project=portfolio-geo \
	--parameter-overrides "Email=$email" "Site=$url" "Machine=$machine"; then
	echo "what failed, by the account of CloudFormation:" >&2
	aws --region "$region" cloudformation describe-stack-events --stack-name "$reminder" \
		--query "StackEvents[?contains(ResourceStatus, 'FAILED')].[LogicalResourceId, ResourceStatusReason]" \
		--output text 2>/dev/null | head -n 5 >&2 || true
	fail "the reminder was not turned on. To remove what is left of it:  $off"
fi

# Whether the address has confirmed: until it does, its subscription has no
# name of its own, and nothing is sent.
topic="$(aws --region "$region" cloudformation describe-stacks --stack-name "$reminder" \
	--query "Stacks[0].Outputs[?OutputKey=='TopicArn'].OutputValue" --output text 2>/dev/null || true)"
confirmed=""
case "$topic" in
arn:*)
	confirmed="$(aws --region "$region" sns list-subscriptions-by-topic --topic-arn "$topic" \
		--query 'Subscriptions[0].SubscriptionArn' --output text 2>/dev/null || true)"
	;;
esac
case "$confirmed" in
arn:*)
	echo "the reminder is on, and the address has confirmed it: the first one comes next Monday"
	;;
*)
	echo "the reminder is on, but the address has still to confirm it: AWS has sent a message"
	echo "  called \"AWS Notification - Subscription Confirmation\" to $shown. Open the link"
	echo "  in it (look in the spam folder too): nothing is sent before that"
	;;
esac
echo "to turn it off:  $off"
