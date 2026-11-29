#!/bin/bash
# Removes what demo/setup.sh made: the places of the layer (the store, the
# socket folder and the trust file) and the installed programs. It keeps
# the accounts and the maintainer's key, so the next demo/setup.sh uses
# them again. Run it as root, with the service stopped:
#
#   demo/teardown.sh
#
# It also removes the temporary sudo rule of demo/attacks.sh in case a run
# was stopped before it could remove the rule itself.
set -euo pipefail

readonly SERVICE=rltest-service
readonly ATTACK_RULE=/etc/sudoers.d/reliance-attack-check

say() { printf 'teardown: %s\n' "$*"; }
die() {
	printf 'teardown: %s\n' "$*" >&2
	exit 1
}

# Step 1: check before the first change. The account is dedicated to the
# service, and its workers take the name "exe", so any process of the
# account counts.
[ "$(id -u)" -eq 0 ] || die "run this as root"
if pgrep -u "$SERVICE" >/dev/null 2>&1; then
	die "a process runs as $SERVICE; stop the service first"
fi

# Step 2: the places and the programs, by their fixed paths.
for place in /var/lib/reliance /etc/reliance /opt/reliance; do
	if [ -e "$place" ] || [ -L "$place" ]; then
		say "removing $place and everything in it"
		rm -rf --one-file-system -- "$place"
	else
		say "$place is not there"
	fi
done

# Step 3: a sudo rule that an interrupted attack check left behind.
if [ -e "$ATTACK_RULE" ]; then
	say "removing the temporary sudo rule $ATTACK_RULE"
	rm -f -- "$ATTACK_RULE"
fi

say "done: the accounts and the maintainer's key are kept"
