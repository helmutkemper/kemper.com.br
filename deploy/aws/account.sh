#!/bin/bash
#
# deploy/aws/account.sh
#
# Says what there is in the whole account, and not only what the site has
# there: in every region the account has on, the kinds of thing AWS charges
# for by the hour or by the month, and two that explain a message from AWS
# nobody was waiting for, the stacks and the identities of e-mail. It is
# where to look when the bill, or a message, speaks of something the site
# does not use.
#
# It only reads. Nothing is made, changed or removed, and AWS charges
# nothing for being asked these things.
#
# One line a thing, of five parts with a tab between them:
#
#   whose    site, for what the site has; other, for all the rest
#   where    the region, or global for what belongs to no region
#   what     machine, disk, copy, address, gateway, balancer, database,
#            stack, mail, bucket or zone
#   name     as AWS names it; of an address of e-mail, the first letter
#            and the domain, since what this says may be copied elsewhere
#   detail   its kind, its size, how it is
#
# First what is the site's, then the rest. After them come two more kinds
# of line, with "-" in the parts they have nothing for:
#
#   unseen   a kind of thing that could not be looked for in a region; the
#            detail is what AWS answered. Nothing is known of it there.
#   looked   a region that was looked in
#
# The site's is what its stack made, in its region: the machine, the disk
# of the machine, the fixed address kept under the name of the stack, and
# the stack itself with the one of the weekly reminder.
#
# What this does not see is every other service of AWS. The bill is where
# all of it shows: in the console, Billing and Cost Management, Bills.
#
# Environment, as for status.sh:
#   AWS_REGION   where the site is      (default: sa-east-1)
#   STACK        name of its stack      (default: portfolio-geo)
#
# It runs with the bash of macOS, which is an old one.

set -uo pipefail

region="${AWS_REGION:-sa-east-1}"
stack="${STACK:-portfolio-geo}"
tab="$(printf '\t')"

fail() {
	echo "error: $*" >&2
	exit 1
}

command -v aws >/dev/null 2>&1 || fail "aws is not installed"
aws sts get-caller-identity --query Account --output text >/dev/null 2>&1 ||
	fail "the AWS CLI has no working credentials: run \"aws configure\" (or \"aws sso login\") first"

work="$(mktemp -d "${TMPDIR:-/tmp}/account.XXXXXX")" || fail "no folder to work in could be made"
trap 'rm -rf "$work"' EXIT

# reason says in a few words why AWS did not answer, from what it wrote:
# the name it gives the error when there is one, or else its last line.
reason() {
	local said name
	said="$(tr -d '\r' <"$1" | grep -v '^[[:space:]]*$' | tail -n 1)"
	name="$(printf '%s' "$said" | sed -n 's/.*An error occurred (\([A-Za-z0-9._-]*\)).*/\1/p')"
	if [ -n "$name" ]; then
		echo "$name"
	elif [ -n "$said" ]; then
		printf '%s\n' "$said" | tr '\t' ' ' | cut -c 1-120
	else
		echo "no answer"
	fi
}

row() { printf '%s\t%s\t%s\t%s\t%s\n' "$1" "$2" "$3" "$4" "$5"; }

# look puts one question to AWS, about one kind of thing in one place, and
# leaves the lines of the answer in the file of that place. With no answer
# the file is left empty and a line says the kind was not seen there. A
# service a region does not have is the exception: it has nothing there.
look() {
	local where="$1" what="$2"
	shift 2
	if aws --cli-connect-timeout 10 --cli-read-timeout 30 "$@" --output text >"$work/$where.out" 2>"$work/$where.err"; then
		return 0
	fi
	: >"$work/$where.out"
	grep -q "Could not connect to the endpoint URL" "$work/$where.err" && return 0
	row unseen "$where" "$what" - "$(reason "$work/$where.err")"
}

# named says whether a line of an answer names a thing: with nothing to
# list, AWS may write None.
named() {
	case "$1" in
	'' | None) return 1 ;;
	esac
	return 0
}

# in_region looks in one region for each kind of thing a region can have.
in_region() {
	local where="$1" mine="" whose name kind state owner size attached association status
	row looked "$where" - - -

	look "$where" machine --region "$where" ec2 describe-instances \
		--filters "Name=instance-state-name,Values=pending,running,stopping,stopped" \
		--query "Reservations[].Instances[].[InstanceId, InstanceType, State.Name, Tags[?Key=='aws:cloudformation:stack-name']|[0].Value]"
	while IFS="$tab" read -r name kind state owner; do
		named "$name" || continue
		whose="other"
		if [ "$where" = "$region" ] && [ "$owner" = "$stack" ]; then
			whose="site"
			mine="$mine $name "
		fi
		row "$whose" "$where" machine "$name" "$kind, $state"
	done <"$work/$where.out"

	# The disk of the machine of the site has no mark of its own: it is the
	# one that machine is using.
	look "$where" disk --region "$where" ec2 describe-volumes \
		--query 'Volumes[].[VolumeId, Size, State, Attachments[0].InstanceId]'
	while IFS="$tab" read -r name size state attached; do
		named "$name" || continue
		case "$mine" in
		*" $attached "*) whose="site" ;;
		*) whose="other" ;;
		esac
		row "$whose" "$where" disk "$name" "$size GB, $state"
	done <"$work/$where.out"

	look "$where" copy --region "$where" ec2 describe-snapshots --owner-ids self \
		--query 'Snapshots[].[SnapshotId, VolumeSize]'
	while IFS="$tab" read -r name size; do
		named "$name" || continue
		row other "$where" copy "$name" "$size GB"
	done <"$work/$where.out"

	look "$where" address --region "$where" ec2 describe-addresses \
		--query "Addresses[].[PublicIp, AssociationId, Tags[?Key=='Name']|[0].Value]"
	while IFS="$tab" read -r name association owner; do
		named "$name" || continue
		case "$association" in
		eipassoc-*) state="in use" ;;
		*) state="not in use" ;;
		esac
		whose="other"
		if [ "$where" = "$region" ] && [ "$owner" = "$stack-address" ]; then
			whose="site"
		fi
		row "$whose" "$where" address "$name" "$state"
	done <"$work/$where.out"

	look "$where" gateway --region "$where" ec2 describe-nat-gateways \
		--filter "Name=state,Values=pending,available" \
		--query 'NatGateways[].[NatGatewayId, State]'
	while IFS="$tab" read -r name state; do
		named "$name" || continue
		row other "$where" gateway "$name" "$state"
	done <"$work/$where.out"

	look "$where" balancer --region "$where" elbv2 describe-load-balancers \
		--query 'LoadBalancers[].[LoadBalancerName, Type, State.Code]'
	while IFS="$tab" read -r name kind state; do
		named "$name" || continue
		row other "$where" balancer "$name" "$kind, $state"
	done <"$work/$where.out"

	look "$where" database --region "$where" rds describe-db-instances \
		--query 'DBInstances[].[DBInstanceIdentifier, DBInstanceClass, DBInstanceStatus]'
	while IFS="$tab" read -r name kind state; do
		named "$name" || continue
		row other "$where" database "$name" "$kind, $state"
	done <"$work/$where.out"

	look "$where" stack --region "$where" cloudformation describe-stacks \
		--query 'Stacks[].[StackName, StackStatus]'
	while IFS="$tab" read -r name status; do
		named "$name" || continue
		whose="other"
		if [ "$where" = "$region" ]; then
			case "$name" in
			"$stack" | "$stack-reminder") whose="site" ;;
			esac
		fi
		row "$whose" "$where" stack "$name" "$status"
	done <"$work/$where.out"

	look "$where" mail --region "$where" sesv2 list-email-identities \
		--query 'EmailIdentities[].[IdentityName, IdentityType, VerificationStatus]'
	while IFS="$tab" read -r name kind status; do
		named "$name" || continue
		case "$name" in
		*@*) name="${name:0:1}...@${name#*@}" ;;
		esac
		row other "$where" mail "$name" "$kind, $status"
	done <"$work/$where.out"
}

# in_account looks for what belongs to no region. The question is put to
# the region where AWS keeps what is global.
in_account() {
	local name since count
	look global bucket --region us-east-1 s3api list-buckets \
		--query 'Buckets[].[Name, CreationDate]'
	while IFS="$tab" read -r name since; do
		named "$name" || continue
		row other global bucket "$name" "since ${since%%T*}"
	done <"$work/global.out"

	look global zone --region us-east-1 route53 list-hosted-zones \
		--query 'HostedZones[].[Name, ResourceRecordSetCount]'
	while IFS="$tab" read -r name count; do
		named "$name" || continue
		row other global zone "${name%.}" "$count records"
	done <"$work/global.out"
}

regions="$(aws --region "$region" ec2 describe-regions --query 'Regions[].RegionName' --output text 2>"$work/why")" ||
	fail "the regions of the account could not be listed: $(reason "$work/why")"
[ -n "$regions" ] || fail "the regions of the account could not be listed: AWS named none"

# All the regions at once: each one is asked its own questions one after the
# other, and writes what it finds in a file of its own.
for where in $regions; do
	case "$where" in
	*[!a-z0-9-]*) continue ;;
	esac
	in_region "$where" >"$work/rows.$where" &
done
in_account >"$work/rows.global" &
wait

cat "$work"/rows.* | LC_ALL=C sort -t "$tab" -k 2,2 -k 3,3 -k 4,4 >"$work/all"
for whose in site other unseen looked; do
	grep "^$whose$tab" "$work/all" || true
done
