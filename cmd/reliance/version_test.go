package main

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"reliance/internal/format"
	"reliance/internal/profile"
)

func isRevision(s string) bool {
	s = strings.TrimSuffix(s, "+dirty")
	if len(s) != 40 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if !strings.ContainsRune("0123456789abcdef", rune(s[i])) {
			return false
		}
	}
	return true
}

func TestVersion(t *testing.T) {
	got := runArgs(nil, "version")
	if got.status != 0 || !strings.HasSuffix(got.out, "\n") {
		t.Fatalf("status %d, output %q", got.status, got.out)
	}
	v, err := format.Decode([]byte(strings.TrimSuffix(got.out, "\n")), format.DefaultLimits())
	if err != nil {
		t.Fatal(err)
	}
	f, err := format.ReadRecord(v, "", "format", "go", "interpreter", "revision", "version")
	if err != nil {
		t.Fatalf("the record does not have exactly the five fields: %v", err)
	}
	n, _ := f.Int("format")
	goVersion, _ := f.String("go")
	interpreter, _ := f.String("interpreter")
	revision, _ := f.String("revision")
	version, _ := f.String("version")
	// The program of the test names no module in its build information, so
	// the interpreter of its default profile is unknown.
	if n != 1 || goVersion != runtime.Version() || interpreter != profile.ThisGate().InterpreterVersion || version != "0.2.0-dev" {
		t.Fatalf("record %s", got.out)
	}
	if revision != "unknown" && !isRevision(revision) {
		t.Fatalf("revision %q", revision)
	}
	if got.out != string(format.Canonical(v))+"\n" {
		t.Fatalf("the record is not canonical: %q", got.out)
	}
}

func TestVersionRecord(t *testing.T) {
	// Section 4.7: a gate of stage 1 from a build that did not record the
	// revision.
	want := `{"format":1,"go":"go1.26.10","interpreter":"none","revision":"unknown","version":"0.1.0-dev"}`
	if got := string(format.Canonical(versionRecord("0.1.0-dev", "go1.26.10", "none", "unknown"))); got != want {
		t.Fatalf("section 4.7: %s", got)
	}
	// Section 10.10: a gate of stage 2.
	want = `{"format":1,"go":"go1.26.10-X:nodwarf5","interpreter":"v0.0.0-20261021141710-4f4267fb140d","revision":"d59e3c1c9774fd80242256ea9d79e14b626dc7db","version":"0.2.0-dev"}`
	if got := string(format.Canonical(versionRecord(gateVersion, "go1.26.10-X:nodwarf5", interpreterVersion, exampleRevision))); got != want {
		t.Fatalf("section 10.10: %s", got)
	}
}

// runBuilt runs the program that the test built from the source, with real
// pipes for its standard input and output. It gives the output and the
// exit status.
func runBuilt(t *testing.T, stdin string, args ...string) (string, int) {
	t.Helper()
	path, err := builtProgram()
	if err != nil {
		t.Fatalf("build the program: %v", err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Stdin = strings.NewReader(stdin)
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &cappedBuffer{cap: 1 << 20}
	err = cmd.Run()
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		t.Fatalf("run %v: %v", args, err)
	}
	return out.String(), cmd.ProcessState.ExitCode()
}

// The documents of a scope with 1 case and 9007199254740991 outcomes, and
// tables with a short row.
const (
	wideScope    = `{"filter":null,"format":1,"inputs":{"form":"values","values":[0]},"kind":"function","outcomes":{"form":"int","max":9007199254740990,"min":0},"type":"scope"}`
	wideShortRow = `{"clauses":[{"about":"value","name":"short row","rows":["01"]}],"format":1,"scope":"e87b6bac02a50017f6534060071e8caecc6da6bffdb6f32563f76bd524ca57db","type":"function-tables"}`
	wideCoverage = `{"format":1,"open":"0","tables":"2cd9638c23b7438426b7d832d3730a897b6e18721cdaf3353eb5314058d6ecf2","type":"coverage"}`
)

func TestBuiltProgram(t *testing.T) {
	sc, tb, cov := writeDocs(t, scopeText, tablesText, coverageText)
	wideSc, wideTb, wideCov := writeDocs(t, wideScope, wideShortRow, wideCoverage)
	dir := filepath.Join(t.TempDir(), "store")
	tests := []struct {
		name   string
		stdin  string
		args   []string
		status int
		check  func(out string) bool
	}{
		{"version", "", []string{"version"}, 0,
			func(out string) bool { return strings.Contains(out, `"version":"0.2.0-dev"`) }},
		{"judge on the stream of section 13.7", stream(t), []string{"judge", "--scope", sc, "--tables", tb, "--coverage", cov, "--max-bytes", "204"}, 0,
			func(out string) bool { return len(out) == 1774 && shaOf(out) == outputSHA }},
		{"judge with a byte limit of 0", "", []string{"judge", "--scope", sc, "--tables", tb, "--coverage", cov, "--max-bytes", "0"}, 2,
			func(out string) bool { return out == usage && len(out) == 20 }},
		{"judge on tables with a short row", "", []string{"judge", "--scope", wideSc, "--tables", wideTb, "--coverage", wideCov, "--max-pairs", "9007199254740991"}, 2,
			func(out string) bool { return out == `{"document":"tables","problem":"unusable"}`+"\n" }},
		{"store init", "", []string{"store", "init", "--store", dir, "--kind", "experiment"}, 0,
			func(out string) bool { return strings.HasSuffix(out, `","kind":"experiment"}`+"\n") }},
		{"store check", "", []string{"store", "check", "--store", dir}, 0,
			func(out string) bool { return out == newStoreRecord }},
		{"no command", "", nil, 2,
			func(out string) bool { return out == usage }},
	}
	for _, tt := range tests {
		out, status := runBuilt(t, tt.stdin, tt.args...)
		if status != tt.status || !tt.check(out) {
			t.Fatalf("%s: status %d, output %q", tt.name, status, out)
		}
	}
}
