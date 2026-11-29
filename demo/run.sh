#!/bin/bash
# The one command of the saved demonstration. Run it as root from a
# checkout, after "make build", on a machine where the places of the layer
# do not exist yet (run demo/teardown.sh after an earlier run):
#
#   demo/run.sh
#
# The whole run is inside a network namespace with no interface up, which
# the script makes for itself and checks before anything else. It runs
# demo/setup.sh, starts "reliance service" as the service account, waits
# for its socket, plays the saved story with bin/reliance-demo, runs
# demo/attacks.sh against the deployment, stops the service, runs the
# checks that need the service stopped, and prints where the transcript
# and the summary are. The exit status is 0 only when the story ran as
# told and every attack check passed.
set -euo pipefail
umask 022

readonly SERVICE=rltest-service
readonly MAINTAINER=rltest-maint
readonly CLIENTS=rltest-clients
readonly BIN=/opt/reliance/bin
readonly SOCKET=/var/lib/reliance/sock/service.sock
# The seconds the service has to end after SIGTERM before it is killed.
readonly STOP_DEADLINE=30

say() { printf 'run: %s\n' "$*"; }
die() {
	printf 'run: %s\n' "$*" >&2
	exit 1
}

# start_as ACCOUNT PROGRAM ARGS: replaces the shell it runs in with
# PROGRAM run as ACCOUNT. It is only ever called with "&", so $! is the
# process id of sudo, which passes a stop signal on to the program.
# PROGRAM must be an absolute path.
start_as() {
	local account=$1 program=$2
	shift 2
	case $program in
	/*) ;;
	*) die "start_as: $program is not an absolute path" ;;
	esac
	exec /usr/bin/sudo -n -u "$account" "$program" "$@"
}

repo=$(cd "$(dirname "$0")/.." && pwd -P)
[ "$(id -u)" -eq 0 ] || die "run this as root"

# The option --network-on runs without a network namespace of its own, for
# a machine where none can be made (such as a rootless container). The run
# then records that the network was not switched off.
network=off
if [ "${1:-}" = --network-on ]; then
	network=on
	shift
fi
[ "$#" -eq 0 ] || die "usage: demo/run.sh [--network-on]"

# Step 1: a network namespace of its own. The script always starts itself
# again inside a new one; nothing else has run yet. Comparing with the
# namespace of process 1 is not enough, because a sandbox can give process
# 1 a namespace of its own while this shell still sees the machine's
# interfaces. The check below, that no interface is up, is the guard.
if [ "$network" = off ]; then
	if [ "${RELIANCE_DEMO_NETNS:-}" != "$$" ]; then
		say "starting again inside a new network namespace with no interface up"
		# shellcheck disable=SC2016 # the inner shell expands $$, $0 and $@
		exec /usr/bin/unshare --net -- /usr/bin/env RELIANCE_DEMO_NETNS=self /bin/bash -c \
			'export RELIANCE_DEMO_NETNS=$$; exec /bin/bash "$0" "$@"' "$repo/demo/run.sh" "$@"
	fi
	say "checking that this runs in its own network namespace with no interface up"
	up=$(/usr/sbin/ip -o link show up) || die "the network interfaces cannot be listed"
	[ -z "$up" ] || die "a network interface is up: $up"
else
	say "NOTE: --network-on: this run does not switch the network off"
fi
[ -x "$repo/bin/reliance-demo" ] || die "$repo/bin/reliance-demo is missing; run make build in $repo first"
cd /

# Step 2: a folder for the record of this run, readable by every account,
# because the build account reads the files of the build from it.
run_dir=$(mktemp -d /tmp/reliance-demo.XXXXXX)
chmod 0755 "$run_dir"
say "the record of this run goes to $run_dir"
if [ "$network" = on ]; then
	echo "network: on. This run did not switch the network off (demo/run.sh --network-on)." >"$run_dir/network.txt"
else
	echo "network: off. This run had its own network namespace with no interface up." >"$run_dir/network.txt"
fi

# Step 3: the setup.
say "running demo/setup.sh"
"$repo/demo/setup.sh" "$run_dir"

# Step 4: the service, started as the service account. It is stopped when
# this script ends, whatever the reason.
#
# stop_service sends SIGTERM to the service's process, which is sudo and
# passes it on, and waits up to STOP_DEADLINE seconds for it to end. A
# service that has not ended by then is killed, with every process of the
# service account, so the run never hangs on it. The account is dedicated
# to the service, and its workers take the name "exe", so no name is
# matched. The stop is clean,
# and the function gives status 0, only when the process ended in time with
# status 0 and service.json is exactly the one line {"stopped":true}.
service_pid=
stop_service() {
	local pid=$service_pid status=0 tries
	service_pid=
	[ -n "$pid" ] || return 0
	say "stopping the service (process $pid)"
	kill -TERM "$pid" 2>/dev/null || say "the service had ended already"
	tries=$((STOP_DEADLINE * 5))
	while [ "$tries" -gt 0 ] && kill -0 "$pid" 2>/dev/null; do
		sleep 0.2
		tries=$((tries - 1))
	done
	if kill -0 "$pid" 2>/dev/null; then
		say "the service did not end within $STOP_DEADLINE seconds; killing it"
		kill -KILL "$pid" 2>/dev/null || true
		pkill -KILL -u "$SERVICE" || true
		wait "$pid" || true
		return 1
	fi
	wait "$pid" || status=$?
	say "the service ended with status $status: $(cat "$run_dir/service.json")"
	[ "$status" -eq 0 ] && printf '{"stopped":true}\n' | cmp -s - "$run_dir/service.json"
}
# The trap only cleans up: it does not change the status of the run.
trap 'stop_service || true' EXIT
say "starting reliance service as $SERVICE; its record goes to $run_dir/service.json"
start_as "$SERVICE" "$BIN/reliance" service >"$run_dir/service.json" 2>"$run_dir/service.err" &
service_pid=$!

# Step 5: wait until the socket accepts clients: it is there with the
# client group and mode 0660, which the service sets before it accepts.
say "waiting up to 30 seconds for the socket $SOCKET"
ready=no
for _ in $(seq 1 150); do
	if [ -S "$SOCKET" ] && [ "$(stat -c '%a %G' "$SOCKET")" = "660 $CLIENTS" ]; then
		ready=yes
		break
	fi
	kill -0 "$service_pid" 2>/dev/null || die "the service ended before it made its socket: $(cat "$run_dir/service.json" "$run_dir/service.err")"
	sleep 0.2
done
[ "$ready" = yes ] || die "the service made no socket within 30 seconds"
say "the service is ready"

# Step 6: the saved story.
key=$(getent passwd "$MAINTAINER" | cut -d: -f6)/.ssh/id_ed25519
say "playing the saved story with $repo/bin/reliance-demo"
story=0
"$repo/bin/reliance-demo" run --data "$repo/demo/deploy-window" --examples "$repo/examples/deploy-window" \
	--out "$run_dir" --key "$key" || story=$?

# Step 7: the attack checks against the running service. They need the
# release of the story, so they run only after it.
attacks=0
if [ "$story" -eq 0 ]; then
	say "running the attack checks with the service running; their record goes to $run_dir/attacks.txt"
	"$repo/demo/attacks.sh" with-service "$run_dir" 2>&1 | tee "$run_dir/attacks.txt" || attacks=1
else
	say "the story stopped (status $story), so the attack checks do not run"
fi

# Step 8: stop the service, and check that it stopped as it should.
stopped=yes
if ! stop_service; then
	say "FAIL: the service did not stop as it should: $(cat "$run_dir/service.err")"
	stopped=no
fi

# Step 9: the checks that need the service stopped.
if [ "$story" -eq 0 ]; then
	say "running the attack checks with the service stopped"
	"$repo/demo/attacks.sh" without-service "$run_dir" 2>&1 | tee -a "$run_dir/attacks.txt" || attacks=1
fi

# Step 10: where everything is.
say "transcript: $run_dir/transcript.txt"
say "summary: $run_dir/summary.json"
say "setup check: $run_dir/layer-check.json"
say "attack checks: $run_dir/attacks.txt"
say "$(cat "$run_dir/network.txt")"
if [ "$story" -ne 0 ]; then
	die "the story did not run as told (status $story); see the transcript"
fi
if [ "$stopped" != yes ]; then
	die "the service did not stop as it should; see $run_dir/service.json and $run_dir/service.err"
fi
if [ "$attacks" -ne 0 ]; then
	die "an attack check failed; see $run_dir/attacks.txt"
fi
say "the story ran as told and every attack check passed"
