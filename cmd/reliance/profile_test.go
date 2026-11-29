package main

import (
	"context"
	"fmt"
	"os/exec"
	"runtime"
	"strings"
	"testing"
	"time"

	"reliance/internal/format"
	"reliance/internal/profile"
)

// The pinned interpreter, as the module system records it.
const (
	interpreterModule  = "go.starlark.net"
	interpreterVersion = "v0.0.0-20261021141710-4f4267fb140d"
	interpreterSum     = "h1:wmJ4xTYwnBup3nwA+3OtmpaCwd90YXVyyCHZQoiD0+0="
)

// Section 10.1: the default profile of the gate of the examples, and the
// record of profile default.
const (
	exampleProfileText = `{"dialect":"reliance-1","format":1,"go":"go1.26.10-X:nodwarf5","interpreter":{"module":"go.starlark.net","sum":"h1:wmJ4xTYwnBup3nwA+3OtmpaCwd90YXVyyCHZQoiD0+0=","version":"v0.0.0-20261021141710-4f4267fb140d"},"limits":{"call_ms":3000,"source_bytes":65536,"steps":1000000,"value_bytes":65536,"worker_bytes":536870912},"platform":"linux/amd64","totals":{"build_ms":600000,"tabulate_ms":600000,"workers":2},"type":"runtime-profile","worker_policy":"linux-amd64-1"}`
	profileRecordSHA   = "39ad5d0eab5bd32c34f34ec957fac51275ad702d7835d46f9585a47bfcbf403b"
)

// The built program links the pinned interpreter, and its module list
// names it with its sum.
func TestBuiltProgramNamesTheInterpreter(t *testing.T) {
	path, err := builtProgram()
	if err != nil {
		t.Fatalf("build the program: %v", err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "go", "version", "-m", path)
	cmd.Env = isolatedEnv()
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("go version -m: %v", err)
	}
	want := "\tdep\t" + interpreterModule + "\t" + interpreterVersion + "\t" + interpreterSum
	found := false
	for _, line := range strings.Split(string(out), "\n") {
		if strings.HasPrefix(line, "\tdep\t"+interpreterModule+"\t") {
			if line != want {
				t.Fatalf("the module line is %q, want %q", line, want)
			}
			found = true
		}
	}
	if !found {
		t.Fatalf("the module list does not name %s:\n%s", interpreterModule, out)
	}
}

// buildGate is the gate that the toolchain of the test builds, with the
// pinned interpreter.
func buildGate() profile.Gate {
	return profile.Gate{
		Dialect:            "reliance-1",
		GoVersion:          runtime.Version(),
		Platform:           "linux/amd64",
		WorkerPolicy:       "linux-amd64-1",
		InterpreterModule:  interpreterModule,
		InterpreterVersion: interpreterVersion,
		InterpreterSum:     interpreterSum,
	}
}

func profileRecord(p *profile.Profile) string {
	return `{"hash":"` + p.Hash() + `","profile":` + string(format.Canonical(p.Value())) + `}`
}

// Section 10.1 on the built program.
func TestProfileDefaultOfTheBuiltProgram(t *testing.T) {
	t.Parallel()
	got := procRun(t, "profile", "default")
	want := profileRecord(profile.Default(buildGate()))
	wantRecord(t, "profile default", got, want, 0)
	if runtime.Version() == exampleGo {
		fixed := `{"hash":"` + exampleProfileHash + `","profile":` + exampleProfileText + `}` + "\n"
		if got.out != fixed || len(got.out) != 548 || shaOf(got.out) != profileRecordSHA || len(exampleProfileText) != 461 {
			t.Fatalf("under %s: %d bytes, SHA-256 %s:\n%s", exampleGo, len(got.out), shaOf(got.out), got.out)
		}
	}
}

func TestProfileDefault(t *testing.T) {
	expect(t, "profile default", runArgs(nil, "profile", "default"), profileRecord(profile.Default(profile.ThisGate()))+"\n", 0)
	for _, args := range [][]string{
		{"profile"},
		{"profile", "other"},
		{"profile", "default", "--store", "x"},
		{"profile", "default", "extra"},
		{"profiles", "default"},
	} {
		expect(t, fmt.Sprint(args), runArgs(nil, args...), usage, 2)
	}
}

// Section 10.10 on the built program, and section 9.6.
func TestVersionOfTheBuiltProgram(t *testing.T) {
	t.Parallel()
	want := `{"format":1,"go":"` + runtime.Version() + `","interpreter":"` + interpreterVersion + `","revision":"` + exampleRevision + `","version":"0.2.0-dev"}`
	got := procRun(t, "version")
	wantRecord(t, "version", got, want, 0)
	if runtime.Version() == exampleGo {
		fixed := `{"format":1,"go":"go1.26.10-X:nodwarf5","interpreter":"v0.0.0-20261021141710-4f4267fb140d","revision":"d59e3c1c9774fd80242256ea9d79e14b626dc7db","version":"0.2.0-dev"}`
		wantRecord(t, "version under "+exampleGo, got, fixed, 0)
	}
}

// The profiles of the table of section 10.1, each the default with one
// change, through scope build on the built program.
func TestProfileOption(t *testing.T) {
	t.Parallel()
	g := gate(t)
	const (
		accepted = iota
		notValid
		doesNotFit
	)
	change := func(pairs ...string) string {
		text := g.profileText
		for i := 0; i < len(pairs); i += 2 {
			if !strings.Contains(text, pairs[i]) {
				t.Fatalf("the profile has no %q", pairs[i])
			}
			text = strings.Replace(text, pairs[i], pairs[i+1], 1)
		}
		return text
	}
	goField := `"go":"` + runtime.Version() + `"`
	tests := []struct {
		name   string
		text   string
		result int
	}{
		{"steps 1", change(`"steps":1000000`, `"steps":1`), accepted},
		{"steps 9007199254740991", change(`"steps":1000000`, `"steps":9007199254740991`), accepted},
		{"call_ms 3600000", change(`"call_ms":3000`, `"call_ms":3600000`), accepted},
		{"worker_bytes 1", change(`"worker_bytes":536870912`, `"worker_bytes":1`), accepted},
		{"worker_bytes 68719476736", change(`"worker_bytes":536870912`, `"worker_bytes":68719476736`), accepted},
		{"source_bytes 1048576", change(`"source_bytes":65536`, `"source_bytes":1048576`), accepted},
		{"workers 64", change(`"workers":2`, `"workers":64`), accepted},
		{"the default itself, with white space", " " + strings.ReplaceAll(g.profileText, ",", " ,\n") + "\t", accepted},
		{"steps 0", change(`"steps":1000000`, `"steps":0`), notValid},
		{"steps as the string 5", change(`"steps":1000000`, `"steps":"5"`), notValid},
		{"call_ms 3600001", change(`"call_ms":3000`, `"call_ms":3600001`), notValid},
		{"worker_bytes 68719476737", change(`"worker_bytes":536870912`, `"worker_bytes":68719476737`), notValid},
		{"value_bytes 65535", change(`"value_bytes":65536`, `"value_bytes":65535`), notValid},
		{"value_bytes 65537", change(`"value_bytes":65536`, `"value_bytes":65537`), notValid},
		{"source_bytes 1048577", change(`"source_bytes":65536`, `"source_bytes":1048577`), notValid},
		{"build_ms 86400001", change(`"build_ms":600000`, `"build_ms":86400001`), notValid},
		{"tabulate_ms 0", change(`"tabulate_ms":600000`, `"tabulate_ms":0`), notValid},
		{"workers 65", change(`"workers":2`, `"workers":65`), notValid},
		{"workers true", change(`"workers":2`, `"workers":true`), notValid},
		{"one more field in limits", change(`"call_ms":3000`, `"call_ms":3000,"memory":1`), notValid},
		{"no field workers", change(`,"workers":2`, ``), notValid},
		{"go as go1.26.11", change(goField, `"go":"go1.26.11"`), doesNotFit},
		{"platform as linux/arm64", change(`"platform":"linux/amd64"`, `"platform":"linux/arm64"`), doesNotFit},
		{"worker_policy as linux-amd64-2", change(`"worker_policy":"linux-amd64-1"`, `"worker_policy":"linux-amd64-2"`), doesNotFit},
		{"dialect as reliance-2", change(`"dialect":"reliance-1"`, `"dialect":"reliance-2"`), doesNotFit},
		{"another sum of the interpreter", change(interpreterSum, "h1:"+strings.Repeat("A", 43)+"="), doesNotFit},
		{"steps 0 together with go as go1.26.11", change(`"steps":1000000`, `"steps":0`, goField, `"go":"go1.26.11"`), notValid},
		{"not a document", "[]", notValid},
		{"the type scope", change(`"type":"runtime-profile"`, `"type":"scope"`), notValid},
	}
	dir := procStore(t)
	src := procFile(t, "source.json", sourceDoc(listsText, "null", listsText))
	for _, tt := range tests {
		got := procRun(t, "scope", "build", "--store", dir, "--source", src, "--profile", procFile(t, "profile.json", tt.text))
		switch tt.result {
		case accepted:
			p := canonicalOf(t, tt.text)
			_, command := gateFacts{profileText: p, profileHash: shaOf(p), revision: exampleRevision}.buildRecords(t, plainSourceText, "", plainScopeText, 121, 121, 121)
			wantRecord(t, tt.name, got, command, 0)
			wantObject(t, dir, p)
		case notValid:
			wantRecord(t, tt.name, got, `{"option":"--profile","problem":"document is not valid"}`, 2)
		case doesNotFit:
			wantRecord(t, tt.name, got, `{"problem":"profile does not fit this gate"}`, 2)
		}
	}
}
