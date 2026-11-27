#!/bin/bash
#
# deploy/aws/up.sh
#
# Brings the demo up on AWS: one machine that clones the public repository,
# builds the image, downloads the extract of the South of Brazil, builds the stores and
# the index, fetches the map of the city and serves the site on port 80.
# Then it waits until the site answers, which takes about ten minutes.
#
# The machine costs money while it exists. down.sh deletes everything; and
# the machine ends itself HOURS_TO_LIVE hours after it starts, whether or not
# anybody remembers.
#
# Needs the AWS CLI, version 2, with credentials ("aws configure"), git and
# curl. The code the machine builds is the one in the repository, not the
# one in this folder: commit and push first.
#
# Environment, all optional:
#   AWS_REGION      where the machine runs       (default: sa-east-1, São Paulo)
#   STACK           name of the stack            (default: portfolio-geo)
#   REPO_URL        public repository to build   (default: the "origin" of this checkout, as https)
#   REPO_REF        branch or tag to build       (default: the branch checked out here)
#   INSTANCE_TYPE   the machine                  (default: t4g.large; on an account in the
#                   Free plan, which launches only a few types, m7i-flex.large has the same 8 GB)
#   HOURS_TO_LIVE   hours until it ends itself   (default: 6)
#   ALLOWED_CIDR    who may open the site        (default: 0.0.0.0/0, anyone)
#   MAP_BBOX        region of the map            (default: Porto Alegre)
#   WAIT_MINUTES    how long to wait for the site (default: 30)

set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]:-$0}")" && pwd)"
region="${AWS_REGION:-sa-east-1}"
stack="${STACK:-portfolio-geo}"
instance_type="${INSTANCE_TYPE:-t4g.large}"
hours="${HOURS_TO_LIVE:-6}"
cidr="${ALLOWED_CIDR:-0.0.0.0/0}"
bbox="${MAP_BBOX:--51.35,-30.27,-50.95,-29.85}"
wait_minutes="${WAIT_MINUTES:-30}"

fail() {
	echo "error: $*" >&2
	exit 1
}

# How to call the other scripts for this very stack: with the region and the
# name, when they are not the usual ones. A hint that deleted another stack,
# or none, would leave this one running.
others=""
[ "$region" = "sa-east-1" ] || others="AWS_REGION=$region "
[ "$stack" = "portfolio-geo" ] || others="${others}STACK=$stack "
down="${others}bash \"$here/down.sh\""
status="${others}bash \"$here/status.sh\""

for tool in aws git curl; do
	command -v "$tool" >/dev/null 2>&1 || fail "$tool is not installed"
done

account="$(aws sts get-caller-identity --query Account --output text 2>/dev/null)" ||
	fail "the AWS CLI has no working credentials: run \"aws configure\" (or \"aws sso login\") first"

# --- which code -------------------------------------------------------------------

# to_https turns the address of a repository into the https form, the only
# one a machine without keys can clone.
to_https() {
	echo "$1" | sed -E \
		-e 's|^git@([^:]+):(.+)$|https://\1/\2|' \
		-e 's|^ssh://git@([^/]+)/(.+)$|https://\1/\2|'
}

repo_url="${REPO_URL:-}"
if [ -z "$repo_url" ]; then
	origin="$(git -C "$here" remote get-url origin 2>/dev/null || true)"
	[ -n "$origin" ] || fail "no REPO_URL given, and this checkout has no remote called \"origin\" to take it from"
	repo_url="$(to_https "$origin")"
fi
case "$repo_url" in
https://*) ;;
*) fail "the repository must be an https address, and \"$repo_url\" is not" ;;
esac

ref="${REPO_REF:-}"
if [ -z "$ref" ]; then
	ref="$(git -C "$here" rev-parse --abbrev-ref HEAD 2>/dev/null || true)"
	if [ -z "$ref" ] || [ "$ref" = "HEAD" ]; then
		fail "no REPO_REF given, and this checkout is not on a branch to take it from"
	fi
fi

# The machine clones without a login. Asked the same way from here, the
# repository must answer: a private one, or a branch that was never pushed,
# is found out now and not ten minutes into a machine that is being paid for.
remote_commit="$(GIT_TERMINAL_PROMPT=0 git -c credential.helper= ls-remote "$repo_url" "$ref" 2>/dev/null | head -n 1 | cut -f 1 || true)"
[ -n "$remote_commit" ] ||
	fail "$repo_url has no branch or tag \"$ref\" that can be read without a login: is the repository public, and was the branch pushed?"

local_commit="$(git -C "$here" rev-parse HEAD 2>/dev/null || true)"
if [ -n "$local_commit" ] && [ "$local_commit" != "$remote_commit" ]; then
	echo "warning: the machine will build commit ${remote_commit:0:12} of $ref, and this folder is at ${local_commit:0:12}: was everything pushed?" >&2
fi
if [ -n "$(git -C "$here" status --porcelain 2>/dev/null || true)" ]; then
	echo "warning: this folder has changes that are not committed: the machine will not have them" >&2
fi

# --- which machine ------------------------------------------------------------------

# The system image has to be the one for the processor of the machine type.
processors="$(aws --region "$region" ec2 describe-instance-types --instance-types "$instance_type" \
	--query 'InstanceTypes[0].ProcessorInfo.SupportedArchitectures' --output text 2>/dev/null || true)"
case "$processors" in
*arm64*) processor="arm64" ;;
*x86_64*) processor="x86_64" ;;
*) fail "the instance type \"$instance_type\" is not offered in $region, or is of a kind this demo has no system image for" ;;
esac
system_image="/aws/service/ami-amazon-linux-latest/al2023-ami-kernel-default-$processor"

# --- is there a stack already -------------------------------------------------------

stack_status="$(aws --region "$region" cloudformation describe-stacks --stack-name "$stack" \
	--query 'Stacks[0].StackStatus' --output text 2>/dev/null || true)"
case "$stack_status" in
"") ;;
ROLLBACK_COMPLETE | *_FAILED)
	fail "the stack $stack is there from an attempt that failed ($stack_status). Delete it, then run this again:  $down"
	;;
*_IN_PROGRESS)
	fail "the stack $stack is busy ($stack_status). Wait for it, or see:  $status"
	;;
*)
	instance="$(aws --region "$region" cloudformation describe-stacks --stack-name "$stack" \
		--query "Stacks[0].Outputs[?OutputKey=='InstanceId'].OutputValue" --output text 2>/dev/null || true)"
	state="$(aws --region "$region" ec2 describe-instances --instance-ids "$instance" \
		--query 'Reservations[0].Instances[0].State.Name' --output text 2>/dev/null || true)"
	case "$state" in
	pending | running) ;;
	*)
		fail "the stack $stack is there, but its machine is gone (${state:-not found}): it ended itself. Delete the stack, then run this again:  $down"
		;;
	esac
	echo "the stack $stack is already up: nothing is created, unless something was changed"
	;;
esac

# --- create ---------------------------------------------------------------------------

echo "account:  $account, region $region"
echo "code:     $repo_url at $ref (${remote_commit:0:12})"
echo "machine:  $instance_type ($processor), ends itself after $hours hours; open to $cidr"
echo "creating the stack $stack (a minute or two)..."

if ! aws --region "$region" cloudformation deploy \
	--stack-name "$stack" \
	--template-file "$here/stack.yaml" \
	--no-fail-on-empty-changeset \
	--tags project=portfolio-geo \
	--parameter-overrides \
	"RepoUrl=$repo_url" "RepoRef=$ref" "InstanceType=$instance_type" \
	"HoursToLive=$hours" "AllowedCidr=$cidr" "MapBox=$bbox" "SystemImage=$system_image"; then
	echo "what failed, by the account of CloudFormation:" >&2
	aws --region "$region" cloudformation describe-stack-events --stack-name "$stack" \
		--query "StackEvents[?contains(ResourceStatus, 'FAILED')].[LogicalResourceId, ResourceStatusReason]" \
		--output text 2>/dev/null | head -n 5 >&2 || true
	echo "(an account in the Free plan launches only a few instance types: INSTANCE_TYPE=m7i-flex.large is the one of them with 8 GB)" >&2
	fail "the stack was not created. To remove what is left of it:  $down"
fi

url="$(aws --region "$region" cloudformation describe-stacks --stack-name "$stack" \
	--query "Stacks[0].Outputs[?OutputKey=='Url'].OutputValue" --output text)"
[ -n "$url" ] && [ "$url" != "None" ] || fail "the stack has no address. See:  $status"

cat <<END

the machine is up and preparing the site:  $url
  it costs money until it is deleted:      $down
  what it is doing right now:              $status

waiting for the site to answer (about ten minutes; Ctrl+C stops the waiting, not the machine)...
END

# --- wait for the site ------------------------------------------------------------------

started="$(date +%s)"
deadline=$((started + wait_minutes * 60))
last_note="$started"
until curl --silent --fail --max-time 5 --output /dev/null "$url"; do
	now="$(date +%s)"
	if [ "$now" -ge "$deadline" ]; then
		echo "the site did not answer in $wait_minutes minutes. The machine is still up, and still costs." >&2
		echo "  what it did:   $status" >&2
		echo "  to delete it:  $down" >&2
		exit 1
	fi
	if [ $((now - last_note)) -ge 60 ]; then
		echo "  $(((now - started) / 60)) min: not answering yet"
		last_note="$now"
	fi
	sleep 10
done

elapsed=$(($(date +%s) - started))
cat <<END

ready after $((elapsed / 60)) min $((elapsed % 60)) s:  $url

when the demonstration is over:  $down
END
