#!/usr/bin/env bash
#
# Fetches the visits the site has counted, as the file its server keeps:
# for each day, how many pages were opened and by how many visitors, under
# the mark each visitor arrived with ("?de=..." in the address they were
# given). Four things a line: day,from,pages,visitors.
#
#   bash deploy/aws/visits.sh
#
# The server tells them only to who sends the key it was started with, which
# up.sh gave it from the file of keys. This sends the same key, over HTTPS,
# and writes what comes to a file here, for a text editor or a spreadsheet.
# The key is never written by this, nor put where other programs of this
# machine could read it meanwhile.
#
# Needs the AWS CLI with credentials, and curl.
#
# Environment, all optional:
#   AWS_REGION          where the machine runs   (default: sa-east-1, São Paulo)
#   STACK               name of the stack        (default: portfolio-geo)
#   VISITS_KEY          the key                  (default: the one in the file of keys)
#   PORTFOLIO_GEO_KEYS  the file of keys         (default: ~/.portfolio-geo-keys)
#   VISITS_FILE         where to write           (default: visits-<site>-<date>-<time>.csv, in the
#                       Downloads folder of the home folder, or here when there is none)

set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]:-$0}")" && pwd)"
region="${AWS_REGION:-sa-east-1}"
stack="${STACK:-portfolio-geo}"
keys_file="${PORTFOLIO_GEO_KEYS:-${HOME:-}/.portfolio-geo-keys}"
status="bash ${here}/status.sh"

fail() {
	echo "error: $*" >&2
	exit 1
}

# key_of tells the value a name has in the file of keys, or nothing.
key_of() {
	[ -f "$keys_file" ] || return 0
	sed -n "s/^$1=//p" "$keys_file" | tail -n 1
}
key="${VISITS_KEY-$(key_of VISITS_KEY)}"
[ -n "$key" ] ||
	fail "there is no key of the visits here, in VISITS_KEY or in $keys_file. The menu makes one; the site has then to be brought up with it"
case "$key" in
*[!A-Za-z0-9._~-]*) fail "the key of the visits has a sign a key cannot have" ;;
esac

for tool in aws curl; do
	command -v "$tool" >/dev/null 2>&1 || fail "$tool is not installed"
done

# --- where the site is -------------------------------------------------------------------

stack_status="$(aws --region "$region" cloudformation describe-stacks --stack-name "$stack" \
	--query 'Stacks[0].StackStatus' --output text 2>/dev/null || true)"
[ -n "$stack_status" ] || fail "there is no stack $stack in $region: the site is not up, and what it counted went with its machine"
url="$(aws --region "$region" cloudformation describe-stacks --stack-name "$stack" \
	--query "Stacks[0].Outputs[?OutputKey=='Url'].OutputValue" --output text 2>/dev/null || true)"
case "$url" in
https://*) ;;
http://*) fail "the site is up without a name, at $url: the key would travel where anyone on the way could read it. Not fetched" ;;
*) fail "the stack $stack does not say where the site is. See:  $status" ;;
esac
site="${url#https://}"
site="${site%%/*}"

# The server was given its keys as it started; which, the stack tells by
# their mark. Without the one of the visits it tells them to nobody.
mark="$(aws --region "$region" cloudformation describe-stacks --stack-name "$stack" \
	--query "Stacks[0].Parameters[?ParameterKey=='KeysMark'].ParameterValue" --output text 2>/dev/null || true)"
case "$mark" in
v*) ;;
*) fail "the machine of $site was started without a key of the visits: it counts them and tells them to nobody. Bring the site up again for it to have the key" ;;
esac

# --- fetch ---------------------------------------------------------------------------

if [ -n "${VISITS_FILE:-}" ]; then
	file="$VISITS_FILE"
else
	folder="."
	[ ! -d "${HOME:-}/Downloads" ] || folder="$HOME/Downloads"
	file="$folder/visits-$site-$(date +%Y%m%d-%H%M%S).csv"
fi
fetched="$(mktemp "${TMPDIR:-/tmp}/visits.XXXXXX")"
trap 'rm -f "$fetched"' EXIT

# The key goes to curl by its input, not among its arguments, which every
# program of this machine can list.
code="$(printf 'header = "Authorization: Bearer %s"\n' "$key" |
	curl --config - --silent --show-error --max-time 30 --output "$fetched" --write-out '%{http_code}' "https://$site/visitas.csv")" ||
	fail "the site at https://$site/ could not be asked. See:  $status"
case "$code" in
200) ;;
404) fail "the server at $site does not take this key: it was started with another one. The key here and the one it has are not the same" ;;
503) fail "the site at $site is still setting itself up: the visits are told once it is ready" ;;
*) fail "the server at $site answered $code, and not the visits" ;;
esac
head -n 1 "$fetched" | grep -q '^day,from,pages,visitors' ||
	fail "what the server at $site sent is not the file of the visits"

mv "$fetched" "$file"
trap - EXIT
lines="$(($(wc -l <"$file") - 1))"
days="$(sed 1d "$file" | cut -d , -f 1 | sort -u | wc -l | tr -d ' ')"
echo "visits of $site, as counted until now: $lines lines, of $days days"
echo "  day,from,pages,visitors: a line for each day and each mark visitors arrived with"
echo "  written to:  $file"
if [ "$lines" -gt 0 ]; then
	echo "the last days:"
	sed 1d "$file" | tail -n 7 | sed 's/^/  /'
fi
