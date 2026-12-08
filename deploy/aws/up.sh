#!/bin/bash
#
# deploy/aws/up.sh
#
# Brings the demo up on AWS: one machine that clones the public repository,
# builds the image, downloads the extract of the South of Brazil, builds the stores and
# the index, fetches the map of the city and serves the site on port 80.
# Then it waits until the site answers, which takes about ten minutes.
#
# With DOMAIN the site has a name and is served over HTTPS:
#
#   DOMAIN=example.com bash deploy/aws/up.sh
#
# The first time, that reserves a fixed address, says which two entries the
# names of the domain need, and stops: nothing else is created until the
# names lead to the address. From then on it brings the site up at
# https://example.com, with a certificate the machine asks Let's Encrypt
# for, as it starts, for that name and for www.example.com. Running this
# with DOMAIN accepts, in your name, the terms of Let's Encrypt
# (https://letsencrypt.org/repository/); no e-mail address is sent to them.
#
# The machine costs money while it exists. down.sh deletes everything but
# the fixed address, which costs a little while it is kept; and the machine
# ends itself HOURS_TO_LIVE hours after it starts, whether or not anybody
# remembers. With HOURS_TO_LIVE=0 it does not: it stays until down.sh, for
# a site that is to be found there day and night.
#
# A machine that is up is not changed. Asked for another name, another kind
# of machine, another end or other keys, this says what is up and stops:
# delete it with down.sh, then run this again. Asked for the same, it
# creates nothing and only waits for the site again.
#
# The keys are two things that are not for the repository, and the server is
# given them as it starts: the key the visits to the pages are told to
# (visits.sh then fetches them), and the address of tiles on the internet
# for the parts of the map its file does not cover, which may carry a key of
# its own. They come from the environment or, when it has none, from the
# file of keys, which the menu writes: lines of NAME=value, in the home
# folder, outside the project. This never writes either of them.
#
# Needs the AWS CLI, version 2, with credentials ("aws configure"), git and
# curl, and with DOMAIN also dig. The code the machine builds is the one in
# the repository, not the one in this folder: commit and push first.
#
# Environment, all optional:
#   AWS_REGION      where the machine runs       (default: sa-east-1, São Paulo)
#   STACK           name of the stack            (default: portfolio-geo)
#   REPO_URL        public repository to build   (default: the "origin" of this checkout, as https)
#   REPO_REF        branch or tag to build       (default: the branch checked out here)
#   INSTANCE_TYPE   the machine                  (default: t4g.large; on an account in the
#                   Free plan, which launches only a few types, m7i-flex.large has the same 8 GB)
#   HOURS_TO_LIVE   hours until it ends itself, up to 72; 0 for a machine that stays until it
#                   is deleted                   (default: 6)
#   ALLOWED_CIDR    who may open the site        (default: 0.0.0.0/0, anyone)
#   MAP_BBOX        region of the map            (default: Porto Alegre)
#   WAIT_MINUTES    how long to wait for the site (default: 30)
#   DOMAIN          the name of the site, as example.com, without www: the site is then served
#                   over HTTPS at that name                (default: none, and no HTTPS)
#   TEST_CERTIFICATE  1 for a test certificate, which no browser trusts and which does not count
#                   towards the five real ones a name may have in a week: for trying the way
#                   there                                  (default: 0)
#   VISITS_KEY      the key the visits are told to: 16 or more letters, digits, dots, hyphens,
#                   underscores or tildes       (default: the one in the file of keys, or none)
#   TILES_ONLINE    address of tiles on the internet for the rest of the map, over https, with
#                   {z}, {x} and {y}            (default: the one in the file of keys, or none)
#   PORTFOLIO_GEO_KEYS  the file of keys        (default: ~/.portfolio-geo-keys)

set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]:-$0}")" && pwd)"
region="${AWS_REGION:-sa-east-1}"
stack="${STACK:-portfolio-geo}"
instance_type="${INSTANCE_TYPE:-t4g.large}"
hours="${HOURS_TO_LIVE:-6}"
cidr="${ALLOWED_CIDR:-0.0.0.0/0}"
bbox="${MAP_BBOX:--51.35,-30.27,-50.95,-29.85}"
wait_minutes="${WAIT_MINUTES:-30}"
domain="$(printf '%s' "${DOMAIN:-}" | tr '[:upper:]' '[:lower:]')"
test_certificate="${TEST_CERTIFICATE:-0}"
keys_file="${PORTFOLIO_GEO_KEYS:-${HOME:-}/.portfolio-geo-keys}"

fail() {
	echo "error: $*" >&2
	exit 1
}

# key_of tells the value a name has in the file of keys, or nothing.
key_of() {
	[ -f "$keys_file" ] || return 0
	sed -n "s/^$1=//p" "$keys_file" | tail -n 1
}
# What the environment says, even when it says none, comes before the file.
visits_key="${VISITS_KEY-$(key_of VISITS_KEY)}"
tiles_online="${TILES_ONLINE-$(key_of TILES_ONLINE)}"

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

# What is wrong with what was asked is said before anything is asked of AWS.
# The keys go into the script of the machine between quotes, and are held to
# the signs that are safe there: the template holds them to the same.
case "$visits_key$tiles_online" in
*"
"*) fail "a key cannot have more than one line" ;;
esac
if [ -n "$visits_key" ]; then
	printf '%s' "$visits_key" | LC_ALL=C grep -Eq '^[A-Za-z0-9._~-]+$' ||
		fail "the key of the visits may have letters, digits, dots, hyphens, underscores and tildes, and the one given has something else"
	[ "${#visits_key}" -ge 16 ] && [ "${#visits_key}" -le 200 ] ||
		fail "the key of the visits has ${#visits_key} characters: from 16 to 200, or none at all"
fi
if [ -n "$tiles_online" ]; then
	printf '%s' "$tiles_online" | LC_ALL=C grep -Eq '^https://[A-Za-z0-9._~:/?&=%{}+,@-]+$' ||
		fail "the address of the tiles on the internet starts with https:// and has no space, quote or other sign the shell reads; the one given is not such"
	[ "${#tiles_online}" -le 508 ] || fail "the address of the tiles on the internet has ${#tiles_online} characters: 508 at most"
	for part in z x y; do
		without="${tiles_online//\{$part\}/}"
		[ $((${#tiles_online} - ${#without})) -eq 3 ] ||
			fail "the address of the tiles on the internet has to have {$part} in it, once"
	done
fi
# The mark of the keys says which there are, v for the one of the visits and
# t for the tiles, and has a number that changes when either does. The stack
# keeps it, where the keys themselves are not told back: by it a machine
# that was given other keys is known.
keys_mark=""
if [ -n "$visits_key$tiles_online" ]; then
	[ -z "$visits_key" ] || keys_mark="v"
	[ -z "$tiles_online" ] || keys_mark="${keys_mark}t"
	keys_mark="$keys_mark-$(printf '%s\n%s\n' "$visits_key" "$tiles_online" | cksum | cut -d ' ' -f 1)"
fi
# with_keys says a mark in words.
with_keys() {
	case "$1" in
	'') echo "with no keys" ;;
	*) echo "with the keys of mark $1" ;;
	esac
}
case "$hours" in
'' | *[!0-9]* | ????*) fail "HOURS_TO_LIVE is a number of hours up to 72, or 0 for a machine that stays, and \"$hours\" is neither" ;;
esac
hours=$((10#$hours))
[ "$hours" -le 72 ] ||
	fail "HOURS_TO_LIVE is a number of hours up to 72, or 0 for a machine that stays, and \"$hours\" is neither"
# ends says when a machine with that many hours to live ends.
ends() {
	if [ "$1" = "0" ]; then
		echo "stays until it is deleted"
	else
		echo "ends itself after $1 hours"
	fi
}
case "$test_certificate" in
0 | 1) ;;
*) fail "TEST_CERTIFICATE is 1 or 0, and \"$test_certificate\" is neither" ;;
esac
if [ -n "$domain" ]; then
	printf '%s\n' "$domain" | grep -Eq '^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+$' ||
		fail "DOMAIN is a name such as example.com, and \"$domain\" is not"
	case "$domain" in
	www.*) fail "DOMAIN is the name without www: the certificate is for ${domain#www.} and for $domain, and who comes by the second is sent to the first" ;;
	esac
	[ "$cidr" = "0.0.0.0/0" ] ||
		fail "with DOMAIN the site is open to anyone: Let's Encrypt checks the name from addresses it does not tell, so ALLOWED_CIDR cannot be $cidr"
	command -v dig >/dev/null 2>&1 || fail "dig is not installed: it is how this script sees where the names lead"
elif [ "$test_certificate" = "1" ]; then
	fail "TEST_CERTIFICATE is for a site with a name: give DOMAIN too"
fi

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

already_up="no"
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
	# The machine asks for its certificate and starts its server once, as it
	# starts: a machine that is up cannot be given a name, or another one.
	parameter() {
		aws --region "$region" cloudformation describe-stacks --stack-name "$stack" \
			--query "Stacks[0].Parameters[?ParameterKey=='$1'].ParameterValue" --output text 2>/dev/null || true
	}
	up_as="$(parameter SiteName)"
	[ "$up_as" != "None" ] || up_as=""
	is_now="without a name"
	[ -z "$up_as" ] || is_now="as $up_as"
	asked="a site without a name"
	[ -z "$domain" ] || asked="$domain"
	[ "$up_as" = "$domain" ] ||
		fail "the stack $stack is up $is_now, and this asks for $asked. Delete it, then run this again:  $down"
	if [ -n "$domain" ]; then
		kind="$(parameter TestCertificate)"
		wanted="false"
		[ "$test_certificate" = "0" ] || wanted="true"
		[ "$kind" = "$wanted" ] ||
			fail "the stack $stack is up with another kind of certificate (test certificate: $kind). Delete it, then run this again:  $down"
	fi
	# Nor can it be made another kind of machine, which AWS does by stopping
	# it, or be given another end, which was set as it started.
	up_on="$(parameter InstanceType)"
	[ "$up_on" = "$instance_type" ] ||
		fail "the stack $stack is up on a $up_on, and this asks for a $instance_type. Delete it, then run this again:  $down"
	up_for="$(parameter HoursToLive)"
	case "$up_for" in
	'' | *[!0-9]*) fail "AWS did not say for how long the machine of the stack $stack is to live. Try again, or see:  $status" ;;
	esac
	[ "$up_for" = "$hours" ] ||
		fail "the stack $stack is up with a machine that $(ends "$up_for"), and this asks for one that $(ends "$hours"). Delete it, then run this again:  $down"
	# Nor can it be given keys, or other keys: the server has them from its start.
	up_with="$(parameter KeysMark)"
	[ "$up_with" != "None" ] || up_with=""
	[ "$up_with" = "$keys_mark" ] ||
		fail "the stack $stack is up $(with_keys "$up_with"), and this asks for it $(with_keys "$keys_mark"). Delete it, then run this again:  $down"
	# What is up is what was asked for, and is left as it is. To ask
	# CloudFormation for it again would not be to ask for the same: the
	# system image is looked up at each asking, and a newer one would
	# replace the machine, and the site and its certificate with it.
	already_up="yes"
	echo "the stack $stack is already up, as asked: nothing is created or changed"
	# The machine builds the code once, as it starts. When the branch has
	# moved on since, what is up is not what the branch has now.
	up_from="$(parameter RepoCommit)"
	case "$up_from" in
	'' | *[!0-9a-f]*) ;;
	"$remote_commit") ;;
	*) echo "it was built from ${up_from:0:12}, and $ref is now at ${remote_commit:0:12}: to publish that, delete the stack and run this again:  $down" ;;
	esac
	;;
esac

# --- which address, when the site has a name ----------------------------------------

# The names of the domain lead to an address, and are changed by hand: so the
# address is one that stays, reserved outside the stack, which comes and
# goes. It carries the name of the stack in a tag, and is looked for by it.
allocation=""
address=""
if [ -n "$domain" ]; then
	read -r allocation address <<<"$(aws --region "$region" ec2 describe-addresses \
		--filters "Name=tag:Name,Values=$stack-address" \
		--query 'Addresses[0].[AllocationId, PublicIp]' --output text 2>/dev/null || true)"
	if [ -z "$allocation" ] || [ "$allocation" = "None" ]; then
		read -r allocation address <<<"$(aws --region "$region" ec2 allocate-address --domain vpc \
			--tag-specifications "ResourceType=elastic-ip,Tags=[{Key=Name,Value=$stack-address},{Key=project,Value=portfolio-geo}]" \
			--query '[AllocationId, PublicIp]' --output text || true)"
		case "$allocation" in
		eipalloc-*) ;;
		*) fail "no fixed address could be reserved in $region (an account has five of them, unless it asked for more)" ;;
		esac
		echo "address:  $address, reserved now for $domain. It costs US\$0.005 an hour from now on, machine or no machine,"
		echo "          until it is given back:  RELEASE_ADDRESS=1 $down"
	fi

	# Where the names lead. Let's Encrypt asks the servers of the domain
	# themselves, so they are asked first: from the root down, past every
	# cache (dig +trace). The resolvers of this machine, the ones a browser
	# here uses, can go on giving an older answer for an hour or two after an
	# entry is made; they are what is asked when the first way gives nothing,
	# as on a network that does not let such questions through. A name with a
	# second address, or with one of the long kind (AAAA), would have Let's
	# Encrypt knock at a door that is not the machine's.
	at_the_source() { # name, type: the values, in one line
		dig +trace +nodnssec +time=3 +tries=1 "$1" "$2" 2>/dev/null |
			awk -v name="$1." -v type="$2" 'tolower($1) == name && $3 == "IN" && $4 == type { print $5 }' |
			sort -u | tr '\n' ' ' | sed 's/ $//' || true
	}
	seen_here() { # name, type: the values, in one line
		dig +short "$1" "$2" 2>/dev/null | grep -E '^[0-9]+(\.[0-9]+){3}$|:' | sort -u | tr '\n' ' ' | sed 's/ $//' || true
	}
	astray=""
	behind=""
	for name in "$domain" "www.$domain"; do
		locally="$(seen_here "$name" A)"
		now_at="$(at_the_source "$name" A)"
		[ -n "$now_at" ] || now_at="$locally"
		also="$(at_the_source "$name" AAAA)"
		[ -n "$also" ] || also="$(seen_here "$name" AAAA)"
		if [ "$now_at" != "$address" ]; then
			astray="$astray
  $name leads to ${now_at:-nothing}"
		elif [ -n "$also" ]; then
			astray="$astray
  $name also has an address of the long kind (AAAA: $also), which is not the machine's: remove that entry"
		elif [ "$locally" != "$address" ]; then
			behind="$behind $name"
		fi
	done
	if [ -n "$astray" ]; then
		cat >&2 <<END

the names do not lead to $address yet:$astray

Where the names of the domain are kept (for a domain ending in .br, at
registro.br), make these two entries, and leave no other of type A or AAAA
for the two names:

  $domain        type A    $address
  www.$domain    type A    $address

Then run this again. It goes on as soon as the servers of the domain answer
$address for both names, which takes from minutes to some hours after the
entries are saved.

No machine was created, and nothing is being paid for but the address.
END
		exit 1
	fi
	if [ -n "$behind" ]; then
		echo "names:    the servers of the domain answer $address, which is what Let's Encrypt asks. This machine still gets"
		echo "          an older answer for$behind: a browser here may find the site only an hour or two from now"
	fi
fi

# --- create ---------------------------------------------------------------------------

certificate="false"
insecure=""
pin=""
site=""
if [ -n "$domain" ]; then
	# What waits for the site below goes to the address itself, whatever
	# the resolvers of this machine still answer for the name.
	pin="--resolve $domain:443:$address"
	if [ "$test_certificate" = "1" ]; then
		certificate="true"
		# What waits for the site below has to take a certificate nobody trusts.
		insecure="--insecure"
		site="site:     https://$domain, at the address $address, with a TEST certificate: browsers will refuse it"
	else
		site="site:     https://$domain, at the address $address, with a certificate of Let's Encrypt for it and for www.$domain"
	fi
fi

if [ "$already_up" = "no" ]; then
	echo "account:  $account, region $region"
	echo "code:     $repo_url at $ref (${remote_commit:0:12})"
	echo "machine:  $instance_type ($processor), $(ends "$hours"); open to $cidr"
	[ -z "$site" ] || echo "$site"
	if [ -n "$keys_mark" ]; then
		given=""
		[ -z "$visits_key" ] || given="the visits are told to who has their key"
		if [ -n "$tiles_online" ]; then
			# Only where the tiles are is said: the address may carry a key.
			tiles_host="${tiles_online#https://}"
			tiles_host="${tiles_host%%[/?]*}"
			given="${given:+$given; }the rest of the map is drawn from ${tiles_host##*@}"
		fi
		echo "keys:     $given (mark $keys_mark)"
	fi
	echo "creating the stack $stack (a minute or two)..."

	if ! aws --region "$region" cloudformation deploy \
		--stack-name "$stack" \
		--template-file "$here/stack.yaml" \
		--no-fail-on-empty-changeset \
		--tags project=portfolio-geo \
		--parameter-overrides \
		"RepoUrl=$repo_url" "RepoRef=$ref" "InstanceType=$instance_type" \
		"HoursToLive=$hours" "AllowedCidr=$cidr" "MapBox=$bbox" "SystemImage=$system_image" \
		"SiteName=$domain" "SiteAddressAllocation=$allocation" "SiteAddress=$address" "TestCertificate=$certificate" \
		"VisitsKey=$visits_key" "TilesOnline=$tiles_online" "KeysMark=$keys_mark" "RepoCommit=$remote_commit"; then
		echo "what failed, by the account of CloudFormation:" >&2
		aws --region "$region" cloudformation describe-stack-events --stack-name "$stack" \
			--query "StackEvents[?contains(ResourceStatus, 'FAILED')].[LogicalResourceId, ResourceStatusReason]" \
			--output text 2>/dev/null | head -n 5 >&2 || true
		echo "(an account in the Free plan launches only a few instance types: INSTANCE_TYPE=m7i-flex.large is the one of them with 8 GB)" >&2
		fail "the stack was not created. To remove what is left of it:  $down"
	fi
fi

url="$(aws --region "$region" cloudformation describe-stacks --stack-name "$stack" \
	--query "Stacks[0].Outputs[?OutputKey=='Url'].OutputValue" --output text)"
[ -n "$url" ] && [ "$url" != "None" ] || fail "the stack has no address. See:  $status"

cat <<END

the machine is up and preparing the site:  $url
  it costs money until it is deleted:      $down
  what it is doing right now:              $status

waiting for the site to answer (about ten minutes; Ctrl+C stops the waiting, not the machine)...
after the first minutes the address shows the steps of the setup, in a browser too
END

# --- wait for the site ------------------------------------------------------------------

started="$(date +%s)"
deadline=$((started + wait_minutes * 60))
last_note="$started"
# shellcheck disable=SC2086 # $insecure is one option or none, and $pin is two words or none
until curl --silent --fail --max-time 5 $insecure $pin --output /dev/null "$url"; do
	now="$(date +%s)"
	if [ "$now" -ge "$deadline" ]; then
		echo "the site did not answer in $wait_minutes minutes. The machine is still up, and still costs." >&2
		echo "  what it did:   $status" >&2
		echo "  to delete it:  $down" >&2
		exit 1
	fi
	if [ $((now - last_note)) -ge 60 ]; then
		# The server shows the steps of its setup before it has a site to
		# show, and says so with the status 503.
		# shellcheck disable=SC2086 # as above
		code="$(curl --silent --max-time 5 --insecure $pin --output /dev/null --write-out '%{http_code}' "$url" 2>/dev/null || true)"
		if [ "$code" = "503" ]; then
			echo "  $(((now - started) / 60)) min: the server is setting itself up, and the address shows the steps"
		else
			echo "  $(((now - started) / 60)) min: not answering yet"
		fi
		last_note="$now"
	fi
	sleep 10
done

elapsed=$(($(date +%s) - started))
cat <<END

ready after $((elapsed / 60)) min $((elapsed % 60)) s:  $url

when the demonstration is over:  $down
END
if [ "$hours" = "0" ]; then
	echo "this machine does not end itself: it costs until then"
fi
