#!/bin/bash
#
# deploy/aws/down.sh
#
# Deletes the demo from AWS: the stack and, with it, the machine, its disk
# and its firewall rule. Then it looks for anything of the stack that is
# still there, and says so: after this, nothing is being paid for.
#
# Environment, as for up.sh:
#   AWS_REGION   where the stack is   (default: sa-east-1)
#   STACK        name of the stack    (default: portfolio-geo)

set -euo pipefail

region="${AWS_REGION:-sa-east-1}"
stack="${STACK:-portfolio-geo}"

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
	echo "there is no stack called $stack in $region"
else
	echo "deleting the stack $stack in $region (a minute or two)..."
	aws --region "$region" cloudformation delete-stack --stack-name "$stack"
	aws --region "$region" cloudformation wait stack-delete-complete --stack-name "$stack" ||
		fail "the stack was not deleted: see it in the CloudFormation console, region $region"
	echo "stack deleted"
fi

# Whatever the stack created carries its name in a tag. Nothing should be
# left; if something is, it is named here instead of found on the bill.
tagged="Name=tag:aws:cloudformation:stack-name,Values=$stack"
machines="$(aws --region "$region" ec2 describe-instances --filters "$tagged" \
	"Name=instance-state-name,Values=pending,running,stopping,stopped" \
	--query 'Reservations[].Instances[].InstanceId' --output text)"
disks="$(aws --region "$region" ec2 describe-volumes --filters "$tagged" \
	--query 'Volumes[].VolumeId' --output text)"
rules="$(aws --region "$region" ec2 describe-security-groups --filters "$tagged" \
	--query 'SecurityGroups[].GroupId' --output text)"

if [ -z "$machines$disks$rules" ]; then
	echo "nothing of $stack is left in $region: no machine, no disk, no firewall rule"
	exit 0
fi
echo "still there in $region, and to be deleted by hand in the EC2 console:" >&2
[ -z "$machines" ] || echo "  machines:        $machines" >&2
[ -z "$disks" ] || echo "  disks:           $disks" >&2
[ -z "$rules" ] || echo "  firewall rules:  $rules" >&2
exit 1
