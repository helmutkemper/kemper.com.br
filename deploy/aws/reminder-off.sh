#!/usr/bin/env bash
#
# Turns off the weekly reminder that reminder-on.sh turned on: deletes its
# stack, and with it the schedule, the address subscribed and the role the
# schedule published as. The site is not touched.
#
#   bash deploy/aws/reminder-off.sh
#
# Environment, as for reminder-on.sh:
#   AWS_REGION   where the site is     (default: sa-east-1, São Paulo)
#   STACK        name of its stack     (default: portfolio-geo)

set -euo pipefail

region="${AWS_REGION:-sa-east-1}"
stack="${STACK:-portfolio-geo}"
reminder="$stack-reminder"

fail() {
	echo "error: $*" >&2
	exit 1
}

command -v aws >/dev/null 2>&1 || fail "aws is not installed"
aws sts get-caller-identity --query Account --output text >/dev/null 2>&1 ||
	fail "the AWS CLI has no working credentials: run \"aws login\" first"

status="$(aws --region "$region" cloudformation describe-stacks --stack-name "$reminder" \
	--query 'Stacks[0].StackStatus' --output text 2>/dev/null || true)"
if [ -z "$status" ]; then
	echo "there is no reminder on in $region: nothing to turn off"
	exit 0
fi
echo "turning the weekly reminder off (a minute)..."
aws --region "$region" cloudformation delete-stack --stack-name "$reminder"
aws --region "$region" cloudformation wait stack-delete-complete --stack-name "$reminder" ||
	fail "the reminder was not turned off: see the stack $reminder in the CloudFormation console, region $region"
echo "the reminder is off: nothing more is sent"
