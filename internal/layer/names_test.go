package layer

import (
	"strings"
	"testing"
)

func TestProjectAndTaskNames(t *testing.T) {
	tests := []struct {
		name string
		ok   bool
	}{
		{"a", true},
		{"billing", true},
		{"deploy-window-2", true},
		{"a-", true},
		{"z9", true},
		{"a" + strings.Repeat("b", 63), true},
		{"a" + strings.Repeat("b", 64), false},
		{"", false},
		{"9lives", false},
		{"-a", false},
		{"Billing", false},
		{"bil_ling", false},
		{"bil ling", false},
		{"bil.ling", false},
		{"bil/ling", false},
		{"bil@ling", false},
		{"café", false},
	}
	for _, tc := range tests {
		if got := IsProjectName(tc.name); got != tc.ok {
			t.Errorf("IsProjectName(%q) = %v; want %v", tc.name, got, tc.ok)
		}
		if got := IsTaskName(tc.name); got != tc.ok {
			t.Errorf("IsTaskName(%q) = %v; want %v", tc.name, got, tc.ok)
		}
	}
}

func TestParseRef(t *testing.T) {
	tests := []struct {
		ref      string
		ok       bool
		project  string
		task     string
		revision int
	}{
		{"billing/limits@1", true, "billing", "limits", 1},
		{"a/b@42", true, "a", "b", 42},
		{"a/b@9007199254740991", true, "a", "b", 9007199254740991},
		{"a/b@9007199254740992", false, "", "", 0},
		{"a/b@99999999999999999999", false, "", "", 0},
		{"a/b@0", false, "", "", 0},
		{"a/b@01", false, "", "", 0},
		{"a/b@-1", false, "", "", 0},
		{"a/b@+1", false, "", "", 0},
		{"a/b@", false, "", "", 0},
		{"a/b", false, "", "", 0},
		{"a@1", false, "", "", 0},
		{"/b@1", false, "", "", 0},
		{"a/@1", false, "", "", 0},
		{"a/b/c@1", false, "", "", 0},
		{"a/b@1@2", false, "", "", 0},
		{"A/b@1", false, "", "", 0},
		{"a/B@1", false, "", "", 0},
		{"a/b@1 ", false, "", "", 0},
		{" a/b@1", false, "", "", 0},
		{"", false, "", "", 0},
	}
	for _, tc := range tests {
		project, task, revision, ok := ParseRef(tc.ref)
		if ok != tc.ok || project != tc.project || task != tc.task || revision != tc.revision {
			t.Errorf("ParseRef(%q) = %q, %q, %d, %v; want %q, %q, %d, %v",
				tc.ref, project, task, revision, ok, tc.project, tc.task, tc.revision, tc.ok)
		}
	}
}
