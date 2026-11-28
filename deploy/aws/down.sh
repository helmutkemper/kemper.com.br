#!/bin/bash
#
# deploy/aws/down.sh
#
# Deletes the demo from AWS: the stack and, with it, the machine, its disk
# and its firewall rule. Then it looks for anything of the stack that is
# still there, and says so: after this, nothing is being paid for, but for
# one thing. A site with a name (DOMAIN, for up.sh) has a fixed address,
# which is kept, so that the names of the domain go on leading to the site
# the next time it is up. It costs US$0.005 an hour while it is kept, and
# RELEASE_ADDRESS=1 gives it back.
#
# Environment, as for up.sh:
#   AWS_REGION        where the stack is   (default: sa-east-1)
#   STACK             name of the stack    (default: portfolio-geo)
#   RELEASE_ADDRESS   1 to give the fixed address back too: the next one will be
#                     another, and the entries of the domain have to be made again (default: 0)

set -euo pipefail

region="${AWS_REGION:-sa-east-1}"
stack="${STACK:-portfolio-geo}"
release="${RELEASE_ADDRESS:-0}"

fail() {
	echo "error: $*" >&2
	exit 1
}

# How to call this script again for this very stack.
others=""
[ "$region" = "sa-east-1" ] || others="AWS_REGION=$region "
[ "$stack" = "portfolio-geo" ] || others="${others}STACK=$stack "

case "$release" in
0 | 1) ;;
*) fail "RELEASE_ADDRESS is 1 or 0, and \"$release\" is neither" ;;
esac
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

left=0
if [ -z "$machines$disks$rules" ]; then
	echo "nothing of $stack is left in $region: no machine, no disk, no firewall rule"
else
	left=1
	echo "still there in $region, and to be deleted by hand in the EC2 console:" >&2
	[ -z "$machines" ] || echo "  machines:        $machines" >&2
	[ -z "$disks" ] || echo "  disks:           $disks" >&2
	[ -z "$rules" ] || echo "  firewall rules:  $rules" >&2
fi

# The fixed address of a site with a name is not of the stack: it is kept
# from one machine to the next, and found by the tag up.sh gave it.
read -r allocation address <<<"$(aws --region "$region" ec2 describe-addresses \
	--filters "Name=tag:Name,Values=$stack-address" \
	--query 'Addresses[0].[AllocationId, PublicIp]' --output text 2>/dev/null || true)"
case "$allocation" in
eipalloc-*)
	if [ "$release" = "1" ]; then
		aws --region "$region" ec2 release-address --allocation-id "$allocation" ||
			fail "the address $address was not given back: see it in the EC2 console, region $region, under Elastic IPs"
		echo "the address $address was given back: it costs nothing more. The next one will be another, and the entries of the domain will have to be made again."
		echo "  Remove the two entries of the domain now: AWS may hand this address to somebody else, who would then answer at the names"
	else
		echo "the address $address stays reserved, so that the names of the domain go on leading to the site: it costs"
		echo "  US\$0.005 an hour (about US\$3.60 a month) while it is kept. To give it back:  ${others}RELEASE_ADDRESS=1 bash \"$0\""
	fi
	;;
*)
	[ "$release" != "1" ] || echo "there is no fixed address reserved for $stack in $region"
	;;
esac
exit "$left"
