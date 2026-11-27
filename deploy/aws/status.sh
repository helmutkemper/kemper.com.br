#!/bin/bash
#
# deploy/aws/status.sh
#
# Says how the demo on AWS is: the stack, the machine, whether the site
# answers, and the last lines the machine wrote while preparing itself. That
# is where to look when the site takes long to answer.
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

stack_status="$(aws --region "$region" cloudformation describe-stacks --stack-name "$stack" \
	--query 'Stacks[0].StackStatus' --output text 2>/dev/null || true)"
if [ -z "$stack_status" ]; then
	echo "there is no stack called $stack in $region: this demo is not up there"
	exit 0
fi
echo "stack:    $stack in $region: $stack_status"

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
echo "machine:  $instance: $state, started $launched"
case "$state" in
pending | running)
	if curl --silent --fail --max-time 5 --output /dev/null "$url"; then
		echo "site:     $url answers"
	else
		echo "site:     $url does not answer yet"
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
