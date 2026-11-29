package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"reliance/internal/format"
	"reliance/internal/profile"
)

// stepFile writes a file for an in-process test and gives its path.
func stepFile(t *testing.T, name, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestScopeUsage(t *testing.T) {
	dir := newStore(t)
	src := stepFile(t, "source.json", sourceDoc(listsText, "null", listsText))
	hash := strings.Repeat("a", 64)
	for _, args := range [][]string{
		{"scope"},
		{"scope", "other"},
		{"scopes", "build"},
		{"scope", "build"},
		{"scope", "build", "--store", dir},
		{"scope", "build", "--source", src},
		{"scope", "build", "--store", "", "--source", src},
		{"scope", "build", "--store", dir, "--source", ""},
		{"scope", "build", "--store", dir, "--source", src, "--module", ""},
		{"scope", "build", "--store", dir, "--source", src, "--profile", ""},
		{"scope", "build", "--store", dir, "--source", src, "--source", src},
		{"scope", "build", "--store", dir, "--source", src, "--scope", hash},
		{"scope", "build", "--store", dir, "--source"},
		{"scope", "build", "--store", dir, "--source=" + src},
		{"scope", "build", "extra", "--store", dir, "--source", src},
		{"scope", "list", "--store", dir, "--part", "cases"},
		{"scope", "list", "--store", dir, "--scope", hash},
		{"scope", "list", "--scope", hash, "--part", "cases"},
		{"scope", "list", "--store", "", "--scope", hash, "--part", "cases"},
		{"scope", "list", "--store", dir, "--scope", hash, "--part", "other"},
		{"scope", "list", "--store", dir, "--scope", hash, "--part", "Cases"},
		{"scope", "list", "--store", dir, "--scope", hash[:63], "--part", "cases"},
		{"scope", "list", "--store", dir, "--scope", hash + "a", "--part", "cases"},
		{"scope", "list", "--store", dir, "--scope", "A" + hash[1:], "--part", "cases"},
		{"scope", "list", "--store", dir, "--scope", "g" + hash[1:], "--part", "cases"},
		{"scope", "list", "--store", dir, "--scope", hash, "--part", "cases", "--from", ""},
		{"scope", "list", "--store", dir, "--scope", hash, "--part", "cases", "--from", "01"},
		{"scope", "list", "--store", dir, "--scope", hash, "--part", "cases", "--from", "-1"},
		{"scope", "list", "--store", dir, "--scope", hash, "--part", "cases", "--from", "+1"},
		{"scope", "list", "--store", dir, "--scope", hash, "--part", "cases", "--from", "1.0"},
		{"scope", "list", "--store", dir, "--scope", hash, "--part", "cases", "--from", "9007199254740992"},
		{"scope", "list", "--store", dir, "--scope", hash, "--part", "cases", "--from", "99999999999999999999"},
		{"scope", "list", "--store", dir, "--scope", hash, "--part", "cases", "--count", "0"},
		{"scope", "list", "--store", dir, "--scope", hash, "--part", "cases", "--count", "1001"},
		{"scope", "list", "--store", dir, "--scope", hash, "--part", "cases", "--count", "01"},
		{"scope", "list", "--store", dir, "--scope", hash, "--part", "cases", "--count", ""},
		{"scope", "list", "--store", dir, "--scope", hash, "--part", "cases", "--module", src},
	} {
		expect(t, fmt.Sprintf("%q", args), runArgs(nil, args...), usage, 2)
	}
	// The forms that are right reach the store.
	unknown := `{"option":"--scope","problem":"unknown object"}` + "\n"
	for _, extra := range [][]string{
		{"--from", "0"}, {"--from", "9007199254740991"}, {"--count", "1"}, {"--count", "1000"}, {"--from", "10", "--count", "999"},
	} {
		args := append([]string{"scope", "list", "--store", dir, "--scope", hash, "--part", "base"}, extra...)
		expect(t, fmt.Sprintf("%q", extra), runArgs(nil, args...), unknown, 2)
	}
}

// For every two neighbouring steps of scope build up to step 6, an input
// that fails both gives the problem of the earlier one (interface section
// 9.3). None of these inputs starts a worker.
func TestScopeBuildStepOrder(t *testing.T) {
	dir := newStore(t)
	notAStoreDir := filepath.Join(t.TempDir(), "absent")
	good := profile.Default(profile.ThisGate())
	goodProfile := stepFile(t, "profile.json", string(format.Canonical(good.Value())))
	badProfile := stepFile(t, "bad-profile.json", "{}")
	otherGate := stepFile(t, "other-profile.json", strings.Replace(string(format.Canonical(good.Value())), `"platform":"linux/amd64"`, `"platform":"linux/arm64"`, 1))
	absent := filepath.Join(t.TempDir(), "absent")
	badSource := stepFile(t, "bad-source.json", `{"format":1,"type":"scope-source"}`)
	plain := stepFile(t, "plain.json", sourceDoc(listsText, "null", listsText))
	tooMany := `{"form":"int","min":0,"max":100000}`
	manyPlain := stepFile(t, "many-plain.json", sourceDoc(tooMany, "null", listsText))
	manyFiltered := stepFile(t, "many-filtered.json", sourceDoc(tooMany, `"distinct"`, listsText))
	module := stepFile(t, "module.star", distinctModule)
	longModule := stepFile(t, "long.star", strings.Repeat("#", 65537))
	notUTF8 := stepFile(t, "bytes.star", distinctModule+"\xff")

	tests := []struct {
		name   string
		args   []string
		record string
		status int
	}{
		{"a wrong command line and a profile that is not valid",
			[]string{"--store", dir, "--source", plain, "--profile", badProfile, "--other", "x"}, `{"problem":"usage"}`, 2},
		{"not a store and a profile that is not valid",
			[]string{"--store", notAStoreDir, "--source", plain, "--profile", badProfile}, `{"problem":"not a store"}`, 3},
		{"a profile that is not valid and a source that is absent",
			[]string{"--store", dir, "--source", absent, "--profile", badProfile}, `{"option":"--profile","problem":"document is not valid"}`, 2},
		{"a profile that is absent and a source that is absent",
			[]string{"--store", dir, "--source", absent, "--profile", absent}, `{"option":"--profile","problem":"input file cannot be used"}`, 2},
		{"a profile of another gate and a source that is not valid",
			[]string{"--store", dir, "--source", badSource, "--profile", otherGate}, `{"problem":"profile does not fit this gate"}`, 2},
		{"a source that is absent and a module mismatch",
			[]string{"--store", dir, "--source", absent, "--module", module, "--profile", goodProfile}, `{"option":"--source","problem":"input file cannot be used"}`, 2},
		{"a source that is not valid and a module that is absent",
			[]string{"--store", dir, "--source", badSource, "--module", absent}, `{"option":"--source","problem":"document is not valid"}`, 2},
		{"a module mismatch and too many cases",
			[]string{"--store", dir, "--source", manyPlain, "--module", module}, `{"problem":"module mismatch"}`, 2},
		{"no module where one is needed, and too many cases",
			[]string{"--store", dir, "--source", manyFiltered}, `{"problem":"module mismatch"}`, 2},
		{"a module that is absent and too many cases",
			[]string{"--store", dir, "--source", manyFiltered, "--module", absent}, `{"option":"--module","problem":"input file cannot be used"}`, 2},
		{"a module over the limit and too many cases",
			[]string{"--store", dir, "--source", manyFiltered, "--module", longModule},
			`{"column":null,"line":null,"message":"the source has more bytes than the limit","option":"--module","problem":"source does not load","step":"size"}`, 2},
		{"a module that is not UTF-8 and too many cases",
			[]string{"--store", dir, "--source", manyFiltered, "--module", notUTF8},
			`{"column":null,"line":null,"message":"the source is not valid UTF-8","option":"--module","problem":"source does not load","step":"text"}`, 2},
		{"too many cases and a filter",
			[]string{"--store", dir, "--source", manyFiltered, "--module", module}, `{"at":null,"problem":"scope cannot be built","reason":"too many cases"}`, 2},
	}
	for _, tt := range tests {
		expect(t, tt.name, runArgs(nil, append([]string{"scope", "build"}, tt.args...)...), tt.record+"\n", tt.status)
	}
	expect(t, "store check", runArgs(nil, "store", "check", "--store", dir), newStoreRecord, 0)
}

// A build without a filter in the process of the test, with a profile of
// the gate.
func TestScopeBuildInProcess(t *testing.T) {
	dir := newStore(t)
	p := profile.Default(profile.ThisGate())
	src := stepFile(t, "source.json", sourceDoc(listsText, "null", listsText))
	// The program of the test carries no revision stamp.
	_, command := gateFacts{profileHash: p.Hash(), revision: "unknown"}.buildRecords(t, plainSourceText, "", plainScopeText, 121, 121, 121)
	expect(t, "scope build", runArgs(nil, "scope", "build", "--store", dir, "--source", src), command+"\n", 0)
	expect(t, "store check", runArgs(nil, "store", "check", "--store", dir), `{"fault_count":0,"faults":[],"objects":4}`+"\n", 0)
	got := runArgs(nil, "scope", "list", "--store", dir, "--scope", plainScopeHash, "--part", "cases", "--from", "120")
	expect(t, "scope list", got, `{"from":120,"items":[{"base":120,"case":120,"value":["C","C","C","C"]}],"next":null,"part":"cases","scope":"`+plainScopeHash+`","total":121}`+"\n", 0)
}
