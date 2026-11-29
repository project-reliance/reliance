#!/bin/bash
# Sets up the saved demonstration of reliance on this machine. Run it as
# root from a checkout, after "make build":
#
#   demo/setup.sh [RECORD_DIR]
#
# It makes the maintainer account and its key when they are missing, the
# places of the layer with their owners and modes, installs the two
# programs, makes the store with its layer as the service account, writes
# the trust file, and runs "reliance layer check". The record of the check
# is saved in RECORD_DIR, or in a new folder under /tmp. Every step prints
# what it changes before it changes it. The places must not exist yet;
# demo/teardown.sh removes them.
set -euo pipefail
umask 022

readonly SERVICE=rltest-service
readonly ASSISTANT_A=rltest-asst-a
readonly ASSISTANT_B=rltest-asst-b
readonly BUILD=rltest-ci
readonly MAINTAINER=rltest-maint
readonly CLIENTS=rltest-clients
readonly BIN=/opt/reliance/bin
readonly STORE=/var/lib/reliance/store
readonly SOCK_DIR=/var/lib/reliance/sock
readonly SOCKET=/var/lib/reliance/sock/service.sock
readonly TRUST=/etc/reliance/trust.json

say() { printf 'setup: %s\n' "$*"; }
die() {
	printf 'setup: %s\n' "$*" >&2
	exit 1
}

# run_as ACCOUNT PROGRAM ARGS: runs PROGRAM as ACCOUNT. PROGRAM must be an
# absolute path, so no search path decides what runs.
run_as() {
	local account=$1 program=$2
	shift 2
	case $program in
	/*) ;;
	*) die "run_as: $program is not an absolute path" ;;
	esac
	/usr/bin/sudo -n -u "$account" "$program" "$@"
}

# public_key PATH: the type and the key of the first line of the public key
# file PATH. The maintainer reads the file, so root follows no link that the
# account put there. It fails unless the text is "ssh-ed25519 " and base64
# alone, so it can add nothing else to the trust file. The characters are
# written out, so no locale changes what a range means.
public_key() {
	local line pattern='^ssh-ed25519 [ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/]+={0,2}$'
	line=$(run_as "$MAINTAINER" /usr/bin/cat -- "$1" | awk 'NR == 1 { print $1 " " $2 }') || return 1
	[[ $line =~ $pattern ]] || return 1
	printf '%s\n' "$line"
}

# in_group ACCOUNT GROUP: whether the account is a member of the group.
in_group() {
	[[ " $(id -nG "$1") " == *" $2 "* ]]
}

repo=$(cd "$(dirname "$0")/.." && pwd -P)
record_dir=${1:-}
# The accounts may not be able to enter the folder this script starts in.
cd /

# Step 1: check everything before the first change.
say "checking that this runs as root, that the programs are built, and that the accounts exist"
[ "$(id -u)" -eq 0 ] || die "run this as root"
for program in reliance reliance-mcp; do
	[ -f "$repo/bin/$program" ] || die "$repo/bin/$program is missing; run make build in $repo first"
done
for account in "$SERVICE" "$ASSISTANT_A" "$ASSISTANT_B" "$BUILD"; do
	id -u "$account" >/dev/null 2>&1 || die "the account $account does not exist"
	in_group "$account" "$CLIENTS" || die "the account $account is not a member of $CLIENTS"
done
getent group "$CLIENTS" >/dev/null || die "the group $CLIENTS does not exist"
for place in /opt/reliance /etc/reliance /var/lib/reliance; do
	if [ -e "$place" ] || [ -L "$place" ]; then
		die "$place exists already. Run demo/teardown.sh first, then run this again."
	fi
done
if [ -z "$record_dir" ]; then
	record_dir=$(mktemp -d /tmp/reliance-setup.XXXXXX)
	chmod 0755 "$record_dir"
fi
[ -d "$record_dir" ] || die "$record_dir is not a folder"

# Step 2: the maintainer account, when it is missing.
if id -u "$MAINTAINER" >/dev/null 2>&1; then
	say "the account $MAINTAINER exists; it is kept as it is"
else
	say "creating the account $MAINTAINER: its own group, a member of $CLIENTS, no sudo rule, no login shell"
	useradd --create-home --user-group --groups "$CLIENTS" --shell /usr/sbin/nologin "$MAINTAINER"
	home=$(getent passwd "$MAINTAINER" | cut -d: -f6)
	say "setting the mode of $home to 0700"
	chmod 0700 "$home"
fi
home=$(getent passwd "$MAINTAINER" | cut -d: -f6)
key=$home/.ssh/id_ed25519

# Step 3: the maintainer's key, when there is none.
if [ -e "$key" ]; then
	say "the key $key exists; it is kept"
else
	say "making $home/.ssh (mode 0700) as $MAINTAINER"
	run_as "$MAINTAINER" /usr/bin/mkdir -p -m 0700 "$home/.ssh"
	say "making an ed25519 key without a passphrase as $MAINTAINER: $key"
	run_as "$MAINTAINER" /usr/bin/ssh-keygen -q -t ed25519 -N '' -C '' -f "$key"
fi
say "setting the mode of $key to 0600"
run_as "$MAINTAINER" /usr/bin/chmod 0600 "$key"
public=$(public_key "$key.pub") || die "$key.pub does not hold an ed25519 public key"
say "the maintainer's public key: $public"

# Step 4: the places of section 19.1, with their owners and modes.
say "making /opt/reliance and $BIN (root, 0755)"
install -d -m 0755 -o root -g root /opt/reliance "$BIN"
say "making /etc/reliance (root, 0755)"
install -d -m 0755 -o root -g root /etc/reliance
say "making /var/lib/reliance (root, 0755)"
install -d -m 0755 -o root -g root /var/lib/reliance
say "making $STORE ($SERVICE, 0700)"
install -d -m 0700 -o "$SERVICE" -g "$(id -gn "$SERVICE")" "$STORE"
say "making $SOCK_DIR ($SERVICE and the group $CLIENTS, 0750)"
install -d -m 0750 -o "$SERVICE" -g "$CLIENTS" "$SOCK_DIR"

# Step 5: the programs, owned by root and written only by root.
say "installing $repo/bin/reliance as $BIN/reliance (root, 0755)"
install -m 0755 -o root -g root "$repo/bin/reliance" "$BIN/reliance"
say "installing $repo/bin/reliance-mcp as $BIN/reliance-mcp (root, 0755)"
install -m 0755 -o root -g root "$repo/bin/reliance-mcp" "$BIN/reliance-mcp"

# Step 6: the store and its layer, made by the service account.
say "making the store $STORE as $SERVICE"
run_as "$SERVICE" "$BIN/reliance" store init --store "$STORE" --kind operator
say "writing the store identity and an empty registry into $STORE as $SERVICE"
layer=$(run_as "$SERVICE" "$BIN/reliance" layer init --store "$STORE")
printf '%s\n' "$layer"
store_id=$(printf '%s\n' "$layer" | sed -n 's/^{"store":"\([0-9a-f]\{64\}\)"}$/\1/p')
[ -n "$store_id" ] || die "reliance layer init gave no store identity"

# Step 7: the trust file, from the uids of the accounts, the store
# identity and the maintainer's public key.
service_uid=$(id -u "$SERVICE")
clients_gid=$(getent group "$CLIENTS" | cut -d: -f3)
maintainer_uid=$(id -u "$MAINTAINER")
a_uid=$(id -u "$ASSISTANT_A")
b_uid=$(id -u "$ASSISTANT_B")
build_uid=$(id -u "$BUILD")
say "writing $TRUST ($MAINTAINER, 0644): $ASSISTANT_A and $ASSISTANT_B as assistants of ops, $BUILD as the build of ops, $MAINTAINER as the maintainer"
printf '{"format":1,"type":"trust","store":"%s","service":%s,"group":%s,"socket":"%s","key":"%s","namespace":"reliance-adopt-1","accounts":[{"uid":%s,"role":"maintainer","projects":[]},{"uid":%s,"role":"assistant","projects":["ops"]},{"uid":%s,"role":"assistant","projects":["ops"]},{"uid":%s,"role":"build","projects":["ops"]}]}\n' \
	"$store_id" "$service_uid" "$clients_gid" "$SOCKET" "$public" "$maintainer_uid" "$a_uid" "$b_uid" "$build_uid" >"$TRUST"
chown "$MAINTAINER:$(id -gn "$MAINTAINER")" "$TRUST"
chmod 0644 "$TRUST"
cat "$TRUST"

# Step 8: the setup check, with its record saved.
say "running reliance layer check; its record goes to $record_dir/layer-check.json"
status=0
check=$("$BIN/reliance" layer check) || status=$?
printf '%s\n' "$check" | tee "$record_dir/layer-check.json"
[ "$status" -eq 0 ] || die "reliance layer check says the setup is not safe (status $status)"
say "done: the setup is in place and reliance layer check passed"
