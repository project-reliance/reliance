package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// buildDocument gives a build script with these steps.
func buildDocument(steps ...string) string {
	return `{"format":1,"type":"demo-build","account":"rltest-ci","task":"ops/deploy-window@1","steps":[` +
		strings.Join(steps, ",") + `]}`
}

const (
	acceptStep = `{"note":"accept","command":"accept","source":"b-fixed.star","status":0,"expect":{}}`
	callStep   = `{"note":"call","command":"call","input":{"role":"admin"},"status":0,"expect":{}}`
)

// A build script must accept first, accept once, and call at least once,
// so the story cannot end as told without a release and a call of it.
func TestReadBuildNeedsAnAcceptAndACall(t *testing.T) {
	tests := []struct {
		name  string
		steps []string
		rule  string
	}{
		{"an empty list", nil, "the build script does not start with an accept"},
		{"an accept with no call", []string{acceptStep}, "the build script has no call step"},
		{"a call before the accept", []string{callStep, acceptStep}, "the build script does not start with an accept"},
		{"two accepts", []string{acceptStep, acceptStep, callStep}, "the build script has more than one accept"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "build.json")
			if err := os.WriteFile(path, []byte(buildDocument(tc.steps...)), 0o644); err != nil {
				t.Fatal(err)
			}
			b, err := readBuild(path)
			if err == nil {
				t.Fatalf("the build script was read with %d steps", len(b.steps))
			}
			if !strings.Contains(err.Error(), tc.rule) {
				t.Fatalf("the error %q does not name the rule %q", err, tc.rule)
			}
		})
	}

	// One accept and then calls reads.
	path := filepath.Join(t.TempDir(), "build.json")
	if err := os.WriteFile(path, []byte(buildDocument(acceptStep, callStep, callStep)), 0o644); err != nil {
		t.Fatal(err)
	}
	if b, err := readBuild(path); err != nil || len(b.steps) != 3 {
		t.Fatalf("an accept and two calls: %v", err)
	}
}

// The shipped build script reads.
func TestReadShippedBuild(t *testing.T) {
	if _, err := readBuild(filepath.Join(dataDir, "build.json")); err != nil {
		t.Fatal(err)
	}
}
