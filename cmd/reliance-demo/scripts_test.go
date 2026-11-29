package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// scripts gives the shell scripts of the demonstration with their text.
func scripts(t *testing.T) map[string]string {
	t.Helper()
	paths, err := filepath.Glob("../../demo/*.sh")
	if err != nil {
		t.Fatal(err)
	}
	if len(paths) == 0 {
		t.Fatal("no script in demo")
	}
	out := map[string]string{}
	for _, p := range paths {
		data, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		out[filepath.Base(p)] = string(data)
	}
	return out
}

// Every script reads as bash.
func TestScriptsParse(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash is missing")
	}
	for name := range scripts(t) {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		out, err := exec.CommandContext(ctx, bash, "-n", filepath.Join("../../demo", name)).CombinedOutput()
		cancel()
		if err != nil {
			t.Errorf("bash -n %s: %v\n%s", name, err, out)
		}
	}
}

// code gives the lines of a script without comments and without the text
// of messages, so a word in a comment or a message is not taken for a
// command.
func code(text string) []string {
	var lines []string
	for _, line := range strings.Split(text, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "#") {
			continue
		}
		if strings.HasPrefix(trimmed, "say ") || strings.HasPrefix(trimmed, "die ") || strings.HasPrefix(trimmed, "pass ") || strings.HasPrefix(trimmed, "fail ") {
			continue
		}
		lines = append(lines, line)
	}
	return lines
}

var (
	// sudoWord is sudo used as a word, not inside "sudoers" or "visudo".
	sudoWord = regexp.MustCompile(`(^|[^A-Za-z0-9_./-])(/usr/bin/)?sudo($|[^A-Za-z0-9_.-])`)
	// helperSudo is the line of a helper that runs a program as another
	// account: run_as runs it, start_as replaces its background shell
	// with it.
	helperSudo = regexp.MustCompile(`^\s*(exec )?/usr/bin/sudo -n -u "\$account" "\$program" "\$@"\s*$`)
	// runAs is a call of a helper: run_as, start_as or denied (which
	// calls run_as), then ACCOUNT and PROGRAM.
	runAs = regexp.MustCompile(`(^|[\s;(|&!])(run_as|start_as|denied)\s+(\S+)\s+(\S+)`)
	// forwarding is the one call of run_as inside another helper, which
	// passes its own arguments on; run_as checks the program itself.
	forwarding = regexp.MustCompile(`(^|[\s;(|&!])run_as "\$@"(\s|\)|$)`)
	// absolute is a program given as an absolute path, written out or
	// from a variable that the script sets to one.
	absolute = regexp.MustCompile(`^("?/|"\$\{?(BIN|tmp|probe)\}?/)`)
	// otherWays are the other ways to run a program as another account.
	otherWays = regexp.MustCompile(`(^|[^A-Za-z0-9_./-])(su|runuser|setpriv|pkexec|doas|setuidgid|chroot --userspec)($|[^A-Za-z0-9_.-])`)
	// networkTools are programs that reach the network or install software.
	networkTools = regexp.MustCompile(`(^|[^A-Za-z0-9_./-])(curl|wget|dnf|yum|rpm|pip|pip3|npm|apt|apt-get|go get|go install|ssh|scp)($|[^A-Za-z0-9_.-])`)
)

// unquoted gives a line without the text inside its quotes, so a word in a
// message is not taken for a command.
func unquoted(line string) string {
	var b strings.Builder
	var quote byte
	for i := 0; i < len(line); i++ {
		c := line[i]
		switch {
		case quote != 0 && c == quote:
			quote = 0
			b.WriteByte(c)
		case quote != 0:
		case c == '"' || c == '\'':
			quote = c
			b.WriteByte(c)
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

// lineFaults gives what is wrong with one line of code of a script, and
// the number of calls of the helper in it.
func lineFaults(line string) (faults []string, calls int) {
	if sudoWord.MatchString(unquoted(line)) && !helperSudo.MatchString(line) {
		faults = append(faults, "sudo outside the helper")
	}
	if otherWays.MatchString(line) {
		faults = append(faults, "another way to change the account")
	}
	if networkTools.MatchString(line) {
		faults = append(faults, "a program that reaches the network or installs software")
	}
	if strings.Contains(line, "run_as()") || strings.Contains(line, "start_as()") || strings.Contains(line, "denied()") {
		return faults, 0
	}
	if forwarding.MatchString(line) {
		return faults, 1
	}
	for _, m := range runAs.FindAllStringSubmatch(line, -1) {
		calls++
		if !absolute.MatchString(m[4]) {
			faults = append(faults, "run_as with a program that is not an absolute path")
		}
	}
	return faults, calls
}

func TestLineRules(t *testing.T) {
	tests := []struct {
		line  string
		calls int
		fault bool
	}{
		{`	/usr/bin/sudo -n -u "$account" "$program" "$@"`, 0, false},
		{`run_as "$SERVICE" "$BIN/reliance" store init`, 1, false},
		{`out=$(run_as rltest-asst-a /usr/bin/ls /var/lib/reliance/store)`, 1, false},
		{`if run_as nobody "$tmp/probe" x; then`, 1, false},
		{`	exec /usr/bin/sudo -n -u "$account" "$program" "$@"`, 0, false},
		{`start_as "$SERVICE" "$BIN/reliance" service >"$run_dir/service.json" &`, 1, false},
		{`start_as rltest-asst-b probe fake-server &`, 1, true},
		{`exec sudo -n -u rltest-ci /opt/reliance/bin/reliance`, 0, true},
		{`	if out=$(run_as "$@" 2>&1 >/dev/null); then`, 1, false},
		{`if denied "$account" /usr/bin/ls "$STORE"; then pass "x"; fi`, 1, false},
		{`if denied "$account" ls "$STORE"; then`, 1, true},
		{`outcome out status run_as "$BUILD" "$BIN/reliance" accept`, 1, false},
		{`outcome out status run_as "$BUILD" reliance accept`, 1, true},
		{`visudo -cf "$tmp/rule"`, 0, false},
		{`install -m 0440 "$tmp/rule" /etc/sudoers.d/reliance-check`, 0, false},
		{`sudo -u rltest-ci reliance accept`, 0, true},
		{`/usr/bin/sudo -u rltest-ci /opt/reliance/bin/reliance`, 0, true},
		{`run_as rltest-ci reliance accept`, 1, true},
		{`run_as rltest-ci ./reliance accept`, 1, true},
		{`su -c id rltest-ci`, 0, true},
		{`runuser -u rltest-ci id`, 0, true},
		{`curl -s http://example.com`, 0, true},
		{`ssh rltest-maint@localhost`, 0, true},
		{`/usr/bin/ssh-keygen -q -t ed25519`, 0, false},
		{`/usr/sbin/visudo -cqf "$tmp/rule" || die "the temporary sudo rule does not read"`, 0, false},
		{`echo x; sudo -n -u rltest-ci "$BIN/reliance"`, 0, true},
	}
	for _, tc := range tests {
		faults, calls := lineFaults(tc.line)
		if calls != tc.calls || (len(faults) > 0) != tc.fault {
			t.Errorf("%s: %d calls and faults %q, want %d calls and a fault %v", tc.line, calls, faults, tc.calls, tc.fault)
		}
	}
}

// run.sh starts itself in a network namespace of its own and checks that
// no interface is up there before it runs anything else.
func TestRunChecksItsNetworkFirst(t *testing.T) {
	text, ok := scripts(t)["run.sh"]
	if !ok {
		t.Skip("run.sh is not there yet")
	}
	body := strings.Join(code(text), "\n")
	unshare := strings.Index(body, "exec /usr/bin/unshare --net -- ")
	linkCheck := strings.Index(body, "/usr/sbin/ip -o link show up")
	first := len(body)
	for _, later := range []string{"setup.sh", "start_as \"", "reliance-demo\" run", "attacks.sh"} {
		if i := strings.Index(body, later); i >= 0 && i < first {
			first = i
		}
	}
	if unshare < 0 || linkCheck < unshare || first < linkCheck {
		t.Fatalf("run.sh does not make and check its network namespace before it runs anything (at %d, %d, first step at %d)", unshare, linkCheck, first)
	}
}

// teardown.sh removes the places of the layer and the installed programs
// by their fixed paths, and nothing else that a whole removal could reach.
func TestTeardownRemovesOnlyThePlaces(t *testing.T) {
	text, ok := scripts(t)["teardown.sh"]
	if !ok {
		t.Skip("teardown.sh is not there yet")
	}
	removals := 0
	for _, line := range code(text) {
		if !strings.Contains(line, "rm ") {
			continue
		}
		removals++
		switch strings.TrimSpace(line) {
		case `rm -rf --one-file-system -- "$place"`, `rm -f -- "$ATTACK_RULE"`:
		default:
			t.Errorf("teardown.sh removes something else: %s", line)
		}
	}
	if removals != 2 || !strings.Contains(text, "\nfor place in /var/lib/reliance /etc/reliance /opt/reliance; do\n") {
		t.Errorf("teardown.sh does not remove exactly the three places")
	}
	if strings.Contains(text, "userdel") || strings.Contains(text, ".ssh") {
		t.Errorf("teardown.sh touches the accounts or their keys")
	}
}

// attacks.sh finds the release of the story in summary.json, and the
// release of an accept in its record, with sed. Both expressions are run
// here on the records of a story played in this process.
func TestAttacksReadTheRecordsOfTheStory(t *testing.T) {
	t.Parallel()
	text, ok := scripts(t)["attacks.sh"]
	if !ok {
		t.Skip("attacks.sh is not there yet")
	}
	if _, err := exec.LookPath("sed"); err != nil {
		t.Skip("sed is missing")
	}
	summaryExpr := regexp.MustCompile(`story_release=\$\(sed -n '([^']*)' "\$run_dir/summary.json"\)`).FindStringSubmatch(text)
	recordExpr := regexp.MustCompile(`release=\$\(printf '%s\\n' "\$out" \| sed -n '([^']*)'\)`).FindStringSubmatch(text)
	if summaryExpr == nil || recordExpr == nil {
		t.Fatal("attacks.sh does not read the release with the expressions this test knows")
	}
	w := newWorld(t, "attacks", newTestKey(t), storyAccounts())
	r := playStory(t, w)
	if r.status != 0 {
		t.Fatalf("status %d\n%s", r.status, r.stdout)
	}
	release := getString(t, r.summary, "build.release")
	sed := func(expr, path string) string {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		out, err := exec.CommandContext(ctx, "sed", "-n", expr, path).Output()
		if err != nil {
			t.Fatalf("sed %s: %v", expr, err)
		}
		return strings.TrimSuffix(string(out), "\n")
	}
	if got := sed(summaryExpr[1], filepath.Join(r.out, "summary.json")); got != release {
		t.Errorf("the release in the summary reads as %q, want %s", got, release)
	}
	var record string
	for _, line := range strings.Split(r.transcript, "\n") {
		if _, after, found := strings.Cut(line, " [rltest-ci] record: {\"document\":"); found {
			record = `{"document":` + after
		}
	}
	path := filepath.Join(t.TempDir(), "record.json")
	if err := os.WriteFile(path, []byte(record+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := sed(recordExpr[1], path); got != release {
		t.Errorf("the release in the record of accept reads as %q, want %s", got, release)
	}
}

// shellFunction gives the text of a function of a script: from the line
// "NAME() {" to the first line that is only "}".
func shellFunction(t *testing.T, script, name string) string {
	t.Helper()
	text, ok := scripts(t)[script]
	if !ok {
		t.Fatalf("%s is not there", script)
	}
	start := strings.Index(text, "\n"+name+"() {\n")
	if start < 0 {
		t.Fatalf("%s has no function %s", script, name)
	}
	body := text[start+1:]
	end := strings.Index(body, "\n}\n")
	if end < 0 {
		t.Fatalf("the function %s of %s does not end", name, script)
	}
	return body[:end+3]
}

// denied passes only when the command failed, sudo itself said nothing,
// and one line of the errors names the target, the last argument, with
// "Permission denied". run_as is a stub here that writes the errors and
// ends with the status of the row.
func TestDeniedNeedsTheTargetsOwnError(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash is missing")
	}
	denied := shellFunction(t, "attacks.sh", "denied")
	stub := "run_as() {\n\tprintf '%s\\n' \"$STUB_ERR\" >&2\n\treturn \"$STUB_STATUS\"\n}\n"
	tests := []struct {
		name   string
		args   []string
		errs   string
		status int
		pass   bool
	}{
		{"the file system refuses the target", []string{"acct", "/usr/bin/ls", "/x/store"},
			"ls: cannot open directory '/x/store': Permission denied", 2, true},
		{"sudo cannot run the program", []string{"acct", "/usr/bin/touch", "/x/file"},
			"sudo: unable to execute /usr/bin/touch: Permission denied", 1, false},
		{"another file is refused", []string{"acct", "/usr/bin/cat", "/x/file"},
			"cat: /x/other: Permission denied", 1, false},
		{"the command succeeds", []string{"acct", "/usr/bin/ls", "/x/store"},
			"", 0, false},
		{"the target is not there", []string{"acct", "/usr/bin/ls", "/x/store"},
			"ls: cannot access '/x/store': No such file or directory", 2, false},
		// A line of sudo fails the check even beside a line that would pass.
		{"a line of sudo and a refusal of the target", []string{"acct", "/usr/bin/touch", "/x/file"},
			"sudo: unable to change to root directory: Permission denied\ntouch: cannot touch '/x/file': Permission denied", 1, false},
		// The write check runs bash with the target as its last argument.
		{"the inner shell is refused the target", []string{"acct", "/usr/bin/bash", "-c", `: >>"$1"`, "attack", "/x/file"},
			"/usr/bin/bash: line 1: /x/file: Permission denied", 1, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			script := "set -euo pipefail\n" + stub + denied + "denied \"$@\"\n"
			cmd := exec.CommandContext(ctx, bash, append([]string{"-c", script, "attacks"}, tc.args...)...)
			cmd.Env = []string{"PATH=/usr/bin:/bin", "LC_ALL=C", "STUB_ERR=" + tc.errs, "STUB_STATUS=" + fmt.Sprint(tc.status)}
			out, err := cmd.CombinedOutput()
			var exit *exec.ExitError
			switch {
			case err == nil && !tc.pass:
				t.Errorf("denied passed\n%s", out)
			case err != nil && tc.pass:
				t.Errorf("denied failed: %v\n%s", err, out)
			case err != nil && (!errors.As(err, &exit) || exit.ExitCode() != 1):
				t.Errorf("denied ended with %v, not status 1\n%s", err, out)
			}
		})
	}
}

// stop_service of run.sh sends SIGTERM, waits up to its deadline, and
// kills a service that has not ended. The stop is clean only when the
// process ended in time with status 0 and service.json is exactly the one
// line {"stopped":true}. The service here is a stub child of the test
// shell, pkill is a stub that only notes its arguments, and the deadline is
// 1 second instead of 30.
func TestStopServiceWithinADeadline(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash is missing")
	}
	stop := shellFunction(t, "run.sh", "stop_service")
	tests := []struct {
		name   string
		onTerm string
		clean  bool
		killed bool
	}{
		{"ends with status 0 after its record", `echo '{"stopped":true}'; exit 0`, true, false},
		{"ends with status 4 after its record", `echo '{"stopped":true}'; exit 4`, false, false},
		{"writes its record twice", `echo '{"stopped":true}'; echo '{"stopped":true}'; exit 0`, false, false},
		{"ignores SIGTERM", `:`, false, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			script := "set -euo pipefail\n" +
				"run_dir=$1\n" +
				"readonly SERVICE=rltest-service\n" +
				"readonly STOP_DEADLINE=1\n" +
				"say() { printf 'run: %s\\n' \"$*\"; }\n" +
				"pkill() { printf '%s\\n' \"$*\" >>\"$run_dir/pkill.log\"; }\n" +
				"on_term() { " + tc.onTerm + "; }\n" +
				stop +
				"mkfifo \"$run_dir/ready\"\n" +
				"( trap on_term TERM; echo ready >\"$run_dir/ready\"; while :; do sleep 0.1; done ) >\"$run_dir/service.json\" 2>\"$run_dir/service.err\" &\n" +
				"service_pid=$!\n" +
				"child=$service_pid\n" +
				"read -r _ <\"$run_dir/ready\"\n" +
				"if stop_service; then echo 'result: clean'; else echo 'result: not clean'; fi\n" +
				"if kill -0 \"$child\" 2>/dev/null; then echo 'child: running'; else echo 'child: ended'; fi\n" +
				"echo \"pid left: [$service_pid]\"\n"
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			defer cancel()
			begin := time.Now()
			out, err := exec.CommandContext(ctx, bash, "-c", script, "run", dir).CombinedOutput()
			took := time.Since(begin)
			if err != nil {
				t.Fatalf("the script failed: %v\n%s", err, out)
			}
			text := string(out)
			want := "result: not clean"
			if tc.clean {
				want = "result: clean"
			}
			for _, line := range []string{want, "child: ended", "pid left: []"} {
				if !strings.Contains(text, line+"\n") {
					t.Errorf("the output does not say %q:\n%s", line, text)
				}
			}
			log, err := os.ReadFile(filepath.Join(dir, "pkill.log"))
			switch {
			case tc.killed && string(log) != "-KILL -u rltest-service\n":
				t.Errorf("pkill was called with %q, want every process of the service account: %v", log, err)
			case !tc.killed && err == nil:
				t.Errorf("pkill was called for a service that ended: %q", log)
			}
			if tc.killed && !strings.Contains(text, "did not end within 1 seconds") {
				t.Errorf("the output does not say that the service did not end in time:\n%s", text)
			}
			if took > 10*time.Second {
				t.Errorf("the stop took %v with a deadline of 1 second", took)
			}
		})
	}
}

// A worker of the service takes the name "exe", so run.sh and teardown.sh
// match every process of the service account, not the name reliance.
func TestScriptsMatchEveryServiceProcess(t *testing.T) {
	all := scripts(t)
	for name, want := range map[string]string{"run.sh": `pkill -KILL -u "$SERVICE" || true`, "teardown.sh": `if pgrep -u "$SERVICE" >/dev/null 2>&1; then`} {
		found := false
		for _, line := range code(all[name]) {
			if strings.Contains(line, "pkill") || strings.Contains(line, "pgrep") {
				if strings.TrimSpace(line) != want {
					t.Errorf("%s: %s, want %s", name, strings.TrimSpace(line), want)
				}
				found = true
			}
		}
		if !found {
			t.Errorf("%s matches no process of the service account", name)
		}
	}
}

// attacks.sh runs as root, and the folder of the fake server's log belongs
// to an assistant account, so the log is read as that account and never
// by root. Every line that names the log either gives it to the fake server
// or reads it through run_as.
func TestAttacksReadTheFakeLogAsItsOwner(t *testing.T) {
	text, ok := scripts(t)["attacks.sh"]
	if !ok {
		t.Fatal("attacks.sh is not there")
	}
	const read = `run_as "$ASSISTANT_B" /usr/bin/cat -- "$tmp/fake/log"`
	reads := 0
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "#") || !strings.Contains(line, "fake/log") {
			continue
		}
		switch {
		case strings.Contains(line, read):
			reads++
		case strings.Contains(line, `--log "$tmp/fake/log"`):
		default:
			t.Errorf("attacks.sh names the log of the fake server outside a read as its owner: %s", strings.TrimSpace(line))
		}
	}
	if reads != 1 {
		t.Errorf("attacks.sh reads the log of the fake server as its owner %d times, want once", reads)
	}
}

// public_key of setup.sh reads the maintainer's public key file as the
// maintainer and gives the type and the key of its first line, only when
// they are "ssh-ed25519 " and base64. run_as is a stub here that runs the
// program as the test's own account.
func TestSetupReadsThePublicKeyAsTheMaintainer(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash is missing")
	}
	publicKey := shellFunction(t, "setup.sh", "public_key")
	if !strings.Contains(publicKey, `run_as "$MAINTAINER" /usr/bin/cat -- "$1"`) {
		t.Fatalf("public_key does not read the file as the maintainer:\n%s", publicKey)
	}
	stub := "run_as() {\n\tprintf '%s\\n' \"$1\" >>\"$STUB_LOG\"\n\tshift\n\t\"$@\"\n}\n"
	// A text of every kind of base64 character, not a real key.
	blob := strings.Repeat("AbZz09+/", 8)
	tests := []struct {
		name, text, want string
	}{
		{"a key with a comment", "ssh-ed25519 " + blob + " maint@host\n", "ssh-ed25519 " + blob},
		{"a key with padding", "ssh-ed25519 AAAA+/09==\n", "ssh-ed25519 AAAA+/09=="},
		{"only the first line counts", "ssh-ed25519 " + blob + "\nssh-ed25519 \"x\"\n", "ssh-ed25519 " + blob},
		{"a quote", `ssh-ed25519 AAAA","accounts":[` + "\n", ""},
		{"a comma", "ssh-ed25519 AAA,B\n", ""},
		{"another type", "ssh-rsa " + blob + "\n", ""},
		{"no key", "ssh-ed25519\n", ""},
		{"three padding signs", "ssh-ed25519 AAAA===\n", ""},
		{"padding inside", "ssh-ed25519 AA=AA\n", ""},
		{"a byte that is not ASCII", "ssh-ed25519 AAAAé\n", ""},
		{"a bad first line", "ssh-ed25519 AA\"\nssh-ed25519 " + blob + "\n", ""},
		{"an empty file", "", ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "id_ed25519.pub")
			if err := os.WriteFile(path, []byte(tc.text), 0o644); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			script := "set -euo pipefail\nreadonly MAINTAINER=rltest-maint\n" + stub + publicKey + "public_key \"$1\"\n"
			cmd := exec.CommandContext(ctx, bash, "-c", script, "setup", path)
			cmd.Env = []string{"PATH=/usr/bin:/bin", "STUB_LOG=" + filepath.Join(dir, "run_as.log")}
			out, err := cmd.Output()
			switch {
			case tc.want == "" && err == nil:
				t.Errorf("public_key gave %q", out)
			case tc.want != "" && (err != nil || string(out) != tc.want+"\n"):
				t.Errorf("public_key gave %q, %v; want %q", out, err, tc.want)
			}
			if log, err := os.ReadFile(filepath.Join(dir, "run_as.log")); err != nil || string(log) != "rltest-maint\n" {
				t.Errorf("run_as ran for %q, %v; want the maintainer once", log, err)
			}
		})
	}
}

// Every command that a script runs as another account goes through the
// helper run_as, which runs "/usr/bin/sudo -n -u ACCOUNT PROGRAM" and
// refuses a program that is not an absolute path; every call of the helper
// names an absolute path. No script reaches the network.
func TestScriptsRunOtherAccountsThroughSudo(t *testing.T) {
	for name, text := range scripts(t) {
		if !strings.HasPrefix(text, "#!/bin/bash\n") || !strings.Contains(text, "\nset -euo pipefail\n") {
			t.Errorf("%s does not start with #!/bin/bash and set -euo pipefail", name)
		}
		calls := 0
		for _, line := range code(text) {
			faults, n := lineFaults(line)
			calls += n
			for _, f := range faults {
				t.Errorf("%s: %s: %s", name, f, line)
			}
		}
		helpers := strings.Count(text, "run_as()") + strings.Count(text, "start_as()")
		if helpers > 0 {
			if strings.Count(text, "\t/*) ;;\n") < helpers {
				t.Errorf("%s: a helper does not refuse a relative program", name)
			}
			if calls == 0 {
				t.Errorf("%s: a helper is defined but never called", name)
			}
		}
	}
}
