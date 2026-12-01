#!/bin/bash
#
# deploy/aws/status.sh
#
# Says how the demo on AWS is: the stack, the machine, whether the site
# answers, and the last lines the machine wrote while preparing itself. That
# is where to look when the site takes long to answer. And, stack or no
# stack, whether a fixed address is reserved for the site, since that one
# costs a little for as long as it is kept. And whether the weekly reminder
# by e-mail is on, and has been confirmed by who it is sent to.
#
# Environment, as for up.sh:
#   AWS_REGION   where the stack is     (default: sa-east-1)
#   STACK        name of the stack      (default: portfolio-geo)
#   LOG_LINES    lines of the machine's output to show (default: 40)

set -euo pipefail

region="${AWS_REGION:-sa-east-1}"
stack="${STACK:-portfolio-geo}"
lines="${LOG_LINES:-40}"

fail() {
	echo "error: $*" >&2
	exit 1
}

command -v aws >/dev/null 2>&1 || fail "aws is not installed"
aws sts get-caller-identity --query Account --output text >/dev/null 2>&1 ||
	fail "the AWS CLI has no working credentials: run \"aws configure\" (or \"aws sso login\") first"

# reserved says whether a fixed address is kept for the site of this stack,
# and leaves it in fixed_address.
fixed_address=""
reserved() {
	local allocation address
	read -r allocation address <<<"$(aws --region "$region" ec2 describe-addresses \
		--filters "Name=tag:Name,Values=$stack-address" \
		--query 'Addresses[0].[AllocationId, PublicIp]' --output text 2>/dev/null || true)"
	case "$allocation" in
	eipalloc-*)
		fixed_address="$address"
		echo "address:  $address is reserved for the site: US\$0.005 an hour while it is kept, machine or no machine (RELEASE_ADDRESS=1 with down.sh gives it back)"
		;;
	esac
}

# reminded says whether the weekly reminder is on, which is a stack of its
# own, and whether its address has confirmed it: until then its subscription
# has no name of its own, and nothing is sent. The site not being up is
# told to it, since then the reminder says what is not so.
reminded() {
	local status topic confirmed
	status="$(aws --region "$region" cloudformation describe-stacks --stack-name "$stack-reminder" \
		--query 'Stacks[0].StackStatus' --output text 2>/dev/null || true)"
	[ -n "$status" ] || return 0
	case "$status" in
	CREATE_COMPLETE | UPDATE_COMPLETE) ;;
	*)
		echo "reminder: its stack, $stack-reminder, is $status: reminder-off.sh removes it"
		return 0
		;;
	esac
	if [ "$1" = "no site" ]; then
		echo "reminder: on, every Monday at 9:00 in Recife, though the site is not up: reminder-off.sh turns it off"
		return 0
	fi
	topic="$(aws --region "$region" cloudformation describe-stacks --stack-name "$stack-reminder" \
		--query "Stacks[0].Outputs[?OutputKey=='TopicArn'].OutputValue" --output text 2>/dev/null || true)"
	confirmed=""
	case "$topic" in
	arn:*)
		confirmed="$(aws --region "$region" sns list-subscriptions-by-topic --topic-arn "$topic" \
			--query 'Subscriptions[0].SubscriptionArn' --output text 2>/dev/null || true)"
		;;
	esac
	case "$confirmed" in
	arn:*) echo "reminder: on, by e-mail, every Monday at 9:00 in Recife" ;;
	*) echo "reminder: on, but its address has still to confirm it, by the link in the message AWS sent: nothing is sent before that" ;;
	esac
}

stack_status="$(aws --region "$region" cloudformation describe-stacks --stack-name "$stack" \
	--query 'Stacks[0].StackStatus' --output text 2>/dev/null || true)"
if [ -z "$stack_status" ]; then
	echo "there is no stack called $stack in $region: this demo is not up there"
	reserved
	reminded "no site"
	exit 0
fi
echo "stack:    $stack in $region: $stack_status"
reserved
reminded "site"

output() {
	aws --region "$region" cloudformation describe-stacks --stack-name "$stack" \
		--query "Stacks[0].Outputs[?OutputKey=='$1'].OutputValue" --output text 2>/dev/null || true
}
instance="$(output InstanceId)"
url="$(output Url)"
if [ -z "$instance" ] || [ "$instance" = "None" ]; then
	echo "machine:  none yet"
	exit 0
fi

read -r state launched <<<"$(aws --region "$region" ec2 describe-instances --instance-ids "$instance" \
	--query 'Reservations[0].Instances[0].[State.Name, LaunchTime]' --output text 2>/dev/null || echo "gone -")"
# A machine that ended a while ago is not known to AWS any more, and the
# question about it comes back with nothing.
case "$state" in
'' | None) state="gone" ;;
esac
# When it ends was set as it started, by the hours the stack was asked for.
hours="$(aws --region "$region" cloudformation describe-stacks --stack-name "$stack" \
	--query "Stacks[0].Parameters[?ParameterKey=='HoursToLive'].ParameterValue" --output text 2>/dev/null || true)"
case "$hours" in
0) ends="; it does not end itself: it stays, and costs, until down.sh" ;;
'' | *[!0-9]*) ends="" ;;
*) ends="; it ends itself $hours hours after that" ;;
esac
# The keys the server was given as it started, by their mark.
mark="$(aws --region "$region" cloudformation describe-stacks --stack-name "$stack" \
	--query "Stacks[0].Parameters[?ParameterKey=='KeysMark'].ParameterValue" --output text 2>/dev/null || true)"
case "$mark" in
vt-*) keys="the key the visits are told to (visits.sh fetches them), and tiles on the internet for the rest of the map" ;;
v-*) keys="the key the visits are told to (visits.sh fetches them)" ;;
t-*) keys="tiles on the internet for the rest of the map" ;;
*) keys="" ;;
esac
case "$launched" in
'' | None | -) echo "machine:  $instance: $state" ;;
*)
	case "$state" in
	pending | running) echo "machine:  $instance: $state, started $launched$ends" ;;
	*) echo "machine:  $instance: $state, started $launched" ;;
	esac
	;;
esac
[ -z "$keys" ] || echo "keys:     the server was given $keys"
# A site with a name is asked at its fixed address, whatever the resolvers
# of this machine answer for the name: they can be an hour or two behind.
pin=""
if [ "${url#https://}" != "$url" ] && [ -n "$fixed_address" ]; then
	name="${url#https://}"
	pin="--resolve ${name%%/*}:443:$fixed_address"
fi
case "$state" in
pending | running)
	# shellcheck disable=SC2086 # $pin is two words or none
	if curl --silent --fail --max-time 5 $pin --output /dev/null "$url"; then
		echo "site:     $url answers"
	elif [ "${url#https://}" != "$url" ] && curl --silent --fail --max-time 5 $pin --insecure --output /dev/null "$url"; then
		echo "site:     $url answers, with a certificate that is not trusted here: a test certificate, if that is what was asked for"
	else
		# The server shows the steps of its setup before it has a site to
		# show, and says so with the status 503.
		# shellcheck disable=SC2086 # $pin is two words or none
		code="$(curl --silent --max-time 5 $pin --insecure --output /dev/null --write-out '%{http_code}' "$url" 2>/dev/null || true)"
		if [ "$code" = "503" ]; then
			echo "site:     $url is setting itself up: the address shows the steps meanwhile"
		else
			echo "site:     $url does not answer yet"
		fi
	fi
	echo
	echo "the last $lines lines the machine wrote (they arrive with a delay of a minute or so):"
	;;
*)
	echo "          it is not running: it ended itself, or was ended. Only the stack is left, which costs nothing; down.sh removes it"
	echo
	echo "the last $lines lines it wrote (kept by AWS for about an hour after a machine ends):"
	;;
esac

written="$(aws --region "$region" ec2 get-console-output --instance-id "$instance" --latest --output text 2>/dev/null |
	tr -d '\r' | grep -v '^[[:space:]]*$' | tail -n "$lines" || true)"
echo "${written:-  (nothing)}"
