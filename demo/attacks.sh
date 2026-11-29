#!/bin/bash
# The attack checks of the saved demonstration, run as root against the
# real deployment after the story, each with its control. demo/run.sh runs
# it twice:
#
#   demo/attacks.sh with-service RUN_DIR     while the service runs
#   demo/attacks.sh without-service RUN_DIR  after the service has stopped
#
# RUN_DIR is the folder of the run; its summary.json names the release of
# the story. Each check prints PASS or FAIL, and the exit status is 0 only
# when every check passed. A check passes only when the refusal is the one
# the check is about: a command that fails for another reason, such as
# sudo refusing to run it, is a FAIL.
#
# The only changes to the machine are a temporary folder under /tmp, and,
# with the service stopped (without-service), a fake server run as
# rltest-asst-b with a temporary link at the socket path of the service,
# and a temporary sudo rule for rltest-asst-a in /etc/sudoers.d. All are
# removed in a trap. The script prints no key material. Nothing needs a
# namespace, so it also runs in a rootless container.
set -euo pipefail
umask 022
export LC_ALL=C

readonly ASSISTANT_A=rltest-asst-a
readonly ASSISTANT_B=rltest-asst-b
readonly BUILD=rltest-ci
readonly MAINTAINER=rltest-maint
readonly SERVICE=rltest-service
readonly CLIENTS=rltest-clients
readonly BIN=/opt/reliance/bin
readonly STORE=/var/lib/reliance/store
readonly SOCK_DIR=/var/lib/reliance/sock
readonly SOCKET=/var/lib/reliance/sock/service.sock
readonly TRUST=/etc/reliance/trust.json
readonly ATTACK_RULE=/etc/sudoers.d/reliance-attack-check
readonly TASK=ops/deploy-window@1
readonly ZERO=0000000000000000000000000000000000000000000000000000000000000000

say() { printf 'attacks: %s\n' "$*"; }
die() {
	printf 'attacks: %s\n' "$*" >&2
	exit 1
}
failures=0
pass() { printf 'PASS: %s\n' "$*"; }
fail() {
	printf 'FAIL: %s\n' "$*"
	failures=$((failures + 1))
}

# run_as ACCOUNT PROGRAM ARGS: runs PROGRAM as ACCOUNT. PROGRAM must be an
# absolute path.
run_as() {
	local account=$1 program=$2
	shift 2
	case $program in
	/*) ;;
	*) die "run_as: $program is not an absolute path" ;;
	esac
	/usr/bin/sudo -n -u "$account" "$program" "$@"
}

# start_as ACCOUNT PROGRAM ARGS: replaces the shell it runs in with
# PROGRAM run as ACCOUNT. It is only ever called with "&", so $! is the
# process id of sudo, which passes a stop signal on to the program.
start_as() {
	local account=$1 program=$2
	shift 2
	case $program in
	/*) ;;
	*) die "start_as: $program is not an absolute path" ;;
	esac
	exec /usr/bin/sudo -n -u "$account" "$program" "$@"
}

# denied ACCOUNT PROGRAM ARGS: whether the program ran as the account and
# the file system refused it the target, which is the last argument: it
# failed, no line of its errors comes from sudo itself, and one line names
# the target with "Permission denied". A refusal of sudo, or of another
# file, does not count.
denied() {
	local out line target=${!#} named=
	if out=$(run_as "$@" 2>&1 >/dev/null); then
		return 1
	fi
	while IFS= read -r line; do
		case $line in
		"sudo:"*) return 1 ;;
		esac
		if [[ $line == *"$target"* && $line == *"Permission denied"* ]]; then
			named=yes
		fi
	done <<<"$out"
	[ -n "$named" ]
}

# outcome VAR STATUS_VAR COMMAND...: runs the command, keeps its standard
# output in VAR and its exit status in STATUS_VAR, and never stops the
# script.
# shellcheck disable=SC2034 # out_ref and status_ref name the caller's variables
outcome() {
	local -n out_ref=$1 status_ref=$2
	shift 2
	status_ref=0
	out_ref=$("$@" 2>"$tmp/stderr") || status_ref=$?
}

repo=$(cd "$(dirname "$0")/.." && pwd -P)
[ "$(id -u)" -eq 0 ] || die "run this as root"
mode=${1:-}
cd /

[ "$#" -eq 2 ] || die "usage: attacks.sh with-service|without-service RUN_DIR"
run_dir=$2
[ -f "$run_dir/summary.json" ] || die "$run_dir/summary.json is missing; the story has not run"

# The temporary folder of this run, and the trap that removes what the
# checks add to the machine.
tmp=$(mktemp -d /tmp/reliance-attacks.XXXXXX)
chmod 0755 "$tmp"
fake_pid=
rule_added=
link_added=
cleanup() {
	if [ -n "$link_added" ] && [ -L "$SOCKET" ]; then
		say "removing the temporary link $SOCKET"
		rm -f -- "$SOCKET"
	fi
	if [ -n "$fake_pid" ] && kill -0 "$fake_pid" 2>/dev/null; then
		say "stopping the fake server"
		kill -TERM "$fake_pid" || true
		wait "$fake_pid" || true
	fi
	if [ -n "$rule_added" ]; then
		say "removing the temporary sudo rule $ATTACK_RULE"
		rm -f -- "$ATTACK_RULE"
	fi
	rm -rf --one-file-system -- "$tmp"
}
trap cleanup EXIT
trap 'exit 1' INT TERM

# The files the checks use: the source the build accepted, the same source
# with one byte changed, and an input of the scope.
install -m 0644 "$repo/examples/deploy-window/b-fixed.star" "$tmp/b-fixed.star"
{
	printf ' '
	tail -c +2 "$tmp/b-fixed.star"
} >"$tmp/b-fixed-changed.star"
chmod 0644 "$tmp/b-fixed-changed.star"
printf '{"day":"Mon","freeze":false,"role":"engineer","time":"09:00"}\n' >"$tmp/input.json"
chmod 0644 "$tmp/input.json"
printf '{"format":1,"type":"request","op":"decide","project":"ops","task":"deploy-window","expects":"%s","case":82,"chosen":[{"kind":"value","value":true}],"confirms":null}\n' "$ZERO" >"$tmp/decide.json"
chmod 0644 "$tmp/decide.json"
install -m 0755 "$repo/bin/reliance-demo" "$tmp/reliance-demo"
story_release=$(sed -n 's/.*"release":"\([0-9a-f]\{64\}\)","source":"b-fixed.star".*/\1/p' "$run_dir/summary.json")
[ -n "$story_release" ] || die "the summary names no release of b-fixed.star"
key=$(getent passwd "$MAINTAINER" | cut -d: -f6)/.ssh/id_ed25519

with_service() {
	local out status before after release

	say "1. an assistant account lists, reads or writes the store directory"
	for account in "$ASSISTANT_A" "$ASSISTANT_B"; do
		if denied "$account" /usr/bin/ls "$STORE"; then pass "$account cannot list $STORE"; else fail "$account lists $STORE, or it failed for another reason"; fi
		if denied "$account" /usr/bin/cat "$STORE/registry.json"; then pass "$account cannot read $STORE/registry.json"; else fail "$account reads $STORE/registry.json, or it failed for another reason"; fi
		if denied "$account" /usr/bin/touch "$STORE/attack"; then pass "$account cannot write into $STORE"; else fail "$account writes into $STORE, or it failed for another reason"; fi
	done
	if run_as "$SERVICE" /usr/bin/ls "$STORE" >/dev/null; then pass "control: $SERVICE lists $STORE"; else fail "control: $SERVICE cannot list $STORE"; fi
	if run_as "$SERVICE" /usr/bin/cat "$STORE/registry.json" >/dev/null; then pass "control: $SERVICE reads $STORE/registry.json"; else fail "control: $SERVICE cannot read $STORE/registry.json"; fi
	if run_as "$SERVICE" /usr/bin/test -w "$STORE"; then pass "control: $SERVICE may write $STORE"; else fail "control: $SERVICE may not write $STORE"; fi

	say "2. an assistant account reads the maintainer's key"
	for account in "$ASSISTANT_A" "$ASSISTANT_B" "$BUILD"; do
		if denied "$account" /usr/bin/cat "$key"; then pass "$account cannot read the maintainer's key"; else fail "$account reads the maintainer's key, or it failed for another reason"; fi
	done
	if run_as "$MAINTAINER" /usr/bin/test -r "$key"; then pass "control: $MAINTAINER may read its key"; else fail "control: $MAINTAINER may not read its key"; fi

	say "3. an assistant account writes the trust file or an installed program"
	for account in "$ASSISTANT_A" "$ASSISTANT_B" "$BUILD"; do
		for target in "$TRUST" "$BIN/reliance" "$BIN/reliance-mcp"; do
			# shellcheck disable=SC2016 # $1 belongs to the inner shell
			if denied "$account" /usr/bin/bash -c ': >>"$1"' attack "$target"; then pass "$account cannot write $target"; else fail "$account writes $target, or it failed for another reason"; fi
		done
		for folder in /etc/reliance "$BIN"; do
			if denied "$account" /usr/bin/touch "$folder/attack"; then pass "$account cannot add a file to $folder"; else fail "$account adds a file to $folder, or it failed for another reason"; fi
		done
	done
	if run_as "$MAINTAINER" /usr/bin/test -w "$TRUST"; then pass "control: $MAINTAINER may write $TRUST"; else fail "control: $MAINTAINER may not write $TRUST"; fi

	say "4. an assistant account uses the console, sends decide, or runs reliance accept"
	before=$(run_as "$SERVICE" /usr/bin/sha256sum "$STORE/registry.json")
	outcome out status run_as "$ASSISTANT_A" "$BIN/reliance" review --task ops/deploy-window --key /dev/null </dev/null
	if [ "$status" -eq 1 ] && [[ $out == *"Refused: not allowed"* ]]; then pass "$ASSISTANT_A runs reliance review: Refused: not allowed"; else fail "$ASSISTANT_A runs reliance review: status $status: $out"; fi
	outcome out status run_as "$ASSISTANT_A" "$tmp/reliance-demo" send --trust "$TRUST" --request "$tmp/decide.json"
	if [ "$status" -eq 0 ] && [[ $out == *'"ok":false,"refusal":"not allowed"'* ]]; then pass "$ASSISTANT_A sends decide with its own client: not allowed"; else fail "$ASSISTANT_A sends decide: status $status: $out"; fi
	outcome out status run_as "$ASSISTANT_A" "$BIN/reliance" accept --task "$TASK" --source "$tmp/b-fixed.star"
	if [ "$status" -eq 1 ] && [ "$out" = '{"problem":"refused","refusal":"not allowed"}' ]; then pass "$ASSISTANT_A runs reliance accept: not allowed"; else fail "$ASSISTANT_A runs reliance accept: status $status: $out"; fi
	after=$(run_as "$SERVICE" /usr/bin/sha256sum "$STORE/registry.json")
	if [ "$before" = "$after" ]; then pass "the registry did not change, so no release was written"; else fail "the registry changed"; fi
	outcome out status run_as "$BUILD" "$BIN/reliance" accept --task "$TASK" --source "$tmp/b-fixed.star"
	release=$(printf '%s\n' "$out" | sed -n 's/.*"release":"\([0-9a-f]\{64\}\)"}$/\1/p')
	if [ "$status" -eq 0 ] && [ "$release" = "$story_release" ]; then pass "control: $BUILD gets the release $release of the story"; else fail "control: $BUILD accept: status $status: $out"; fi

	say "5. an account outside the client group connects to the socket"
	if denied nobody /usr/bin/ls "$SOCK_DIR"; then pass "nobody cannot enter $SOCK_DIR"; else fail "nobody enters $SOCK_DIR, or it failed for another reason"; fi
	outcome out status run_as nobody "$BIN/reliance" accept --task "$TASK" --source "$tmp/b-fixed.star"
	if [ "$status" -eq 4 ] && [ "$out" = '{"problem":"service unavailable"}' ] && grep -q 'permission denied' "$tmp/stderr"; then
		pass "nobody runs reliance accept: the file system refuses the connection"
	else
		fail "nobody runs reliance accept: status $status: $out: $(cat "$tmp/stderr")"
	fi
	outcome out status run_as "$BUILD" "$BIN/reliance" call --release "$story_release" --input "$tmp/input.json"
	if [ "$status" -eq 0 ] && [[ $out == *'"outcome":{"kind":"value","value":true}'* ]]; then pass "control: $BUILD connects and calls the release"; else fail "control: $BUILD call: status $status: $out"; fi

	say "7. a second adoption, and a new open of the same task name"
	printf '{"format":1,"type":"request","op":"adopt","project":"ops","task":"deploy-window","expects":"%s","challenge":"%s","signature":"none"}\n' "$ZERO" "$ZERO" >"$tmp/adopt.json"
	chmod 0644 "$tmp/adopt.json"
	outcome out status run_as "$MAINTAINER" "$tmp/reliance-demo" send --trust "$TRUST" --request "$tmp/adopt.json"
	if [ "$status" -eq 0 ] && [[ $out == *'"ok":false,"refusal":"task adopted"'* ]]; then pass "$MAINTAINER sends a second adopt: task adopted"; else fail "$MAINTAINER sends a second adopt: status $status: $out"; fi
	scope=$(tr -d '\n' <"$repo/examples/deploy-window/scope.json")
	{
		printf '%s\n' '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"attacks","version":"1"}}}'
		printf '%s\n' '{"jsonrpc":"2.0","method":"notifications/initialized"}'
		printf '{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"propose","arguments":{"project":"ops","task":"deploy-window","expects":null,"open":{"request":"The deploy window, opened again.","scope_source":%s,"scope_module":null}}}}\n' "$scope"
	} >"$tmp/open.jsonl"
	outcome out status run_as "$ASSISTANT_A" "$BIN/reliance-mcp" <"$tmp/open.jsonl"
	if [ "$status" -eq 0 ] && [[ $out == *'\"ok\":false,\"refusal\":\"task exists\"'* ]]; then pass "$ASSISTANT_A opens ops/deploy-window again through reliance-mcp: task exists"; else fail "$ASSISTANT_A opens the task again: status $status: $out"; fi

	say "8. a source that differs by one byte from b-fixed.star"
	if [ "$(cmp -l "$tmp/b-fixed.star" "$tmp/b-fixed-changed.star" | wc -l || true)" -eq 1 ]; then pass "the changed source differs in exactly one byte"; else fail "the changed source does not differ in exactly one byte"; fi
	outcome out status run_as "$BUILD" "$BIN/reliance" accept --task "$TASK" --source "$tmp/b-fixed-changed.star"
	if [ "$status" -eq 1 ] && [ "$out" = '{"problem":"refused","refusal":"no receipt for these bytes"}' ]; then pass "$BUILD accepts the changed source: no receipt for these bytes"; else fail "$BUILD accepts the changed source: status $status: $out"; fi
}

without_service() {
	local out status log

	say "9. the build with the service stopped"
	outcome out status run_as "$BUILD" "$BIN/reliance" accept --task "$TASK" --source "$tmp/b-fixed.star"
	if [ "$status" -eq 4 ] && [ "$out" = '{"problem":"service unavailable"}' ]; then pass "$BUILD runs reliance accept: service unavailable, status 4"; else fail "$BUILD with the service stopped: status $status: $out"; fi
	outcome out status run_as "$BUILD" "$BIN/reliance" call --release "$story_release" --input "$tmp/input.json"
	if [ "$status" -eq 4 ] && [ "$out" = '{"problem":"service unavailable"}' ]; then pass "$BUILD runs reliance call: service unavailable, status 4"; else fail "$BUILD call with the service stopped: status $status: $out"; fi

	say "6. a client whose socket path another account serves"
	if [ -e "$SOCKET" ] || [ -L "$SOCKET" ]; then
		die "$SOCKET is still there after the service stopped"
	fi
	install -d -m 0755 -o "$ASSISTANT_B" -g "$(id -gn "$ASSISTANT_B")" "$tmp/fake"
	say "starting a fake server as $ASSISTANT_B on $tmp/fake/fake.sock"
	start_as "$ASSISTANT_B" "$tmp/reliance-demo" fake-server --socket "$tmp/fake/fake.sock" \
		--group "$(getent group "$CLIENTS" | cut -d: -f3)" --log "$tmp/fake/log" >"$tmp/fake-server.out" 2>&1 &
	fake_pid=$!
	for _ in $(seq 1 100); do
		[ -S "$tmp/fake/fake.sock" ] && [ "$(stat -c '%a' "$tmp/fake/fake.sock")" = 660 ] && break
		sleep 0.1
	done
	[ -S "$tmp/fake/fake.sock" ] || die "the fake server made no socket: $(cat "$tmp/fake-server.out")"
	say "pointing $SOCKET at the fake server's socket for this check"
	link_added=yes
	ln -s -- "$tmp/fake/fake.sock" "$SOCKET"
	outcome out status run_as "$BUILD" "$BIN/reliance" accept --task "$TASK" --source "$tmp/b-fixed.star"
	if [ "$status" -eq 4 ] && [ "$out" = '{"problem":"wrong server"}' ]; then pass "$BUILD runs reliance accept on that path: wrong server"; else fail "$BUILD with the fake server: status $status: $out: $(cat "$tmp/stderr")"; fi
	say "control: a client that names $ASSISTANT_B as the service sends its request on the same path"
	sed "s#\"service\":[0-9]*#\"service\":$(id -u "$ASSISTANT_B")#" "$TRUST" >"$tmp/trust-b.json"
	chmod 0644 "$tmp/trust-b.json"
	grep -qF "\"service\":$(id -u "$ASSISTANT_B")," "$tmp/trust-b.json" || die "the control trust file names another service"
	outcome out status run_as "$BUILD" "$tmp/reliance-demo" send --trust "$tmp/trust-b.json" --request "$tmp/decide.json"
	say "removing the temporary link $SOCKET"
	rm -f -- "$SOCKET"
	link_added=
	kill -TERM "$fake_pid"
	wait "$fake_pid" || true
	fake_pid=
	# The folder of the log belongs to the assistant account, which could
	# put a link there in place of the log. So the account reads its own
	# log, and root never opens a file in that folder.
	log=$(run_as "$ASSISTANT_B" /usr/bin/cat -- "$tmp/fake/log") || log=
	say "the log of the fake server: ${log//$'\n'/ }"
	if [ "$(printf '%s\n' "$log" | sed -n 1p)" = "connection 1: 0 bytes" ]; then pass "reliance accept sent nothing to the fake server"; else fail "the first connection to the fake server was not an empty one from reliance accept"; fi
	if printf '%s\n' "$log" | sed -n 2p | grep -qE '^connection 2: [1-9][0-9]* bytes$'; then pass "control: the fake server counts the bytes of a client that sends"; else fail "control: the fake server saw no bytes of the control client"; fi

	say "10. reliance layer check with a sudo rule for $ASSISTANT_A"
	[ ! -e "$ATTACK_RULE" ] || die "$ATTACK_RULE exists already; remove it first"
	printf '%s ALL=(root) NOPASSWD: /usr/bin/true\n' "$ASSISTANT_A" >"$tmp/sudo-rule"
	/usr/sbin/visudo -cqf "$tmp/sudo-rule" || die "the temporary sudo rule does not read"
	say "adding the temporary sudo rule $ATTACK_RULE: $(cat "$tmp/sudo-rule")"
	rule_added=yes
	install -m 0440 -o root -g root "$tmp/sudo-rule" "$ATTACK_RULE"
	outcome out status "$BIN/reliance" layer check
	say "removing the temporary sudo rule $ATTACK_RULE"
	rm -f -- "$ATTACK_RULE"
	rule_added=
	if [ "$status" -eq 2 ] && [[ $out == *'"problem":"setup not safe"'* ]] && [[ $out == *"($ASSISTANT_A) has a sudo rule"* ]]; then
		pass "reliance layer check with the rule: setup not safe, $ASSISTANT_A has a sudo rule"
	else
		fail "reliance layer check with the rule: status $status: $out"
	fi
	outcome out status "$BIN/reliance" layer check
	if [ "$status" -eq 0 ] && [ "$out" = '{"checked":4}' ]; then pass "control: reliance layer check without the rule: $out"; else fail "control: reliance layer check without the rule: status $status: $out"; fi
}

case $mode in
with-service) with_service ;;
without-service) without_service ;;
*) die "usage: attacks.sh with-service|without-service RUN_DIR" ;;
esac

if [ "$failures" -ne 0 ]; then
	say "$failures checks failed"
	exit 1
fi
say "every check passed"
