package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"testing"
	"time"

	"reliance/internal/format"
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
	if n != 1 || goVersion != runtime.Version() || interpreter != "none" || version != "0.1.0-dev" {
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
	const rev = "0123456789abcdef0123456789abcdef01234567"
	tests := []struct {
		name     string
		settings []debug.BuildSetting
		want     string
	}{
		{"section 4.7", nil, `{"format":1,"go":"go1.26.10","interpreter":"none","revision":"unknown","version":"0.1.0-dev"}`},
		{"modified", []debug.BuildSetting{{Key: "vcs.revision", Value: rev}, {Key: "vcs.modified", Value: "true"}},
			`{"format":1,"go":"go1.26.10","interpreter":"none","revision":"` + rev + `+dirty","version":"0.1.0-dev"}`},
		{"clean", []debug.BuildSetting{{Key: "vcs", Value: "git"}, {Key: "vcs.revision", Value: rev}, {Key: "vcs.modified", Value: "false"}},
			`{"format":1,"go":"go1.26.10","interpreter":"none","revision":"` + rev + `","version":"0.1.0-dev"}`},
		{"a revision that is not 40 hex digits", []debug.BuildSetting{{Key: "vcs.revision", Value: strings.ToUpper(rev)}},
			`{"format":1,"go":"go1.26.10","interpreter":"none","revision":"unknown","version":"0.1.0-dev"}`},
		{"modified without a revision", []debug.BuildSetting{{Key: "vcs.modified", Value: "true"}},
			`{"format":1,"go":"go1.26.10","interpreter":"none","revision":"unknown","version":"0.1.0-dev"}`},
	}
	for _, tt := range tests {
		if got := string(format.Canonical(versionRecord("go1.26.10", tt.settings))); got != tt.want {
			t.Fatalf("%s: %s", tt.name, got)
		}
	}
}

// The built program is run once, when a gate has built it.
func TestBuiltProgram(t *testing.T) {
	path, err := filepath.Abs(filepath.Join("..", "..", "bin", "reliance"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Skip("bin/reliance is not built")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, path, "version").Output()
	if err != nil {
		t.Fatalf("bin/reliance version: %v", err)
	}
	if !strings.Contains(string(out), `"version":"0.1.0-dev"`) {
		t.Fatalf("output %q", out)
	}
}
