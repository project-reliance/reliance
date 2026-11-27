package profile

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
	"testing"
	"time"

	"reliance/internal/format"
)

// exampleGate is the gate of interface section 10.1.
var exampleGate = Gate{
	Dialect:            "reliance-1",
	GoVersion:          "go1.26.10-X:nodwarf5",
	Platform:           "linux/amd64",
	WorkerPolicy:       "linux-amd64-1",
	InterpreterModule:  "go.starlark.net",
	InterpreterVersion: "v0.0.0-20261021141710-4f4267fb140d",
	InterpreterSum:     "h1:wmJ4xTYwnBup3nwA+3OtmpaCwd90YXVyyCHZQoiD0+0=",
}

// exampleText is the default profile of that gate, byte for byte.
const exampleText = `{"dialect":"reliance-1","format":1,"go":"go1.26.10-X:nodwarf5","interpreter":{"module":"go.starlark.net","sum":"h1:wmJ4xTYwnBup3nwA+3OtmpaCwd90YXVyyCHZQoiD0+0=","version":"v0.0.0-20261021141710-4f4267fb140d"},"limits":{"call_ms":3000,"source_bytes":65536,"steps":1000000,"value_bytes":65536,"worker_bytes":536870912},"platform":"linux/amd64","totals":{"build_ms":600000,"tabulate_ms":600000,"workers":2},"type":"runtime-profile","worker_policy":"linux-amd64-1"}`

const exampleHash = "c0a1bd23547c44becf319cc3656e484ef5f569630450feb992c2931fbbe5abcc"

func decode(t *testing.T, text string) format.Value {
	t.Helper()
	v, err := format.Decode([]byte(text), format.DefaultLimits())
	if err != nil {
		t.Fatalf("%q: %v", text, err)
	}
	return v
}

func TestDefault(t *testing.T) {
	p := Default(exampleGate)
	text := string(format.Canonical(p.Value()))
	if len(text) != 461 || text != exampleText {
		t.Fatalf("%d bytes:\n%s", len(text), text)
	}
	if p.Hash() != exampleHash {
		t.Fatalf("hash %s", p.Hash())
	}
	if !p.Fits(exampleGate) {
		t.Fatal("the default does not fit its gate")
	}
	checkLimits(t, p, limitsOf{1000000, 3 * time.Second, 536870912, 65536, 65536, 600 * time.Second, 600 * time.Second, 2})
	parsed, err := Parse(p.Value())
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Hash() != exampleHash {
		t.Fatalf("parsed again: hash %s", parsed.Hash())
	}
}

type limitsOf struct {
	steps       uint64
	call        time.Duration
	workerBytes uint64
	valueBytes  int
	sourceBytes int
	build       time.Duration
	tabulate    time.Duration
	workers     int
}

func checkLimits(t *testing.T, p *Profile, want limitsOf) {
	t.Helper()
	got := limitsOf{p.Steps(), p.CallTime(), p.WorkerBytes(), p.ValueBytes(), p.SourceBytes(), p.BuildTime(), p.TabulateTime(), p.Workers()}
	if got != want {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

// changed gives the example text with each old part replaced by its new
// part. Each old part must occur exactly once.
func changed(t *testing.T, pairs ...string) string {
	t.Helper()
	text := exampleText
	for i := 0; i+1 < len(pairs); i += 2 {
		if n := strings.Count(text, pairs[i]); n != 1 {
			t.Fatalf("%q occurs %d times", pairs[i], n)
		}
		text = strings.Replace(text, pairs[i], pairs[i+1], 1)
	}
	return text
}

type result int

const (
	accepted result = iota
	notValid
	doesNotFit
)

func TestProfilesFromAFile(t *testing.T) {
	const otherSum = "h1:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="
	tests := []struct {
		name    string
		changes []string
		want    result
		rule    string
	}{
		{"steps 1", []string{`"steps":1000000`, `"steps":1`}, accepted, ""},
		{"steps 9007199254740991", []string{`"steps":1000000`, `"steps":9007199254740991`}, accepted, ""},
		{"call_ms 3600000", []string{`"call_ms":3000`, `"call_ms":3600000`}, accepted, ""},
		{"worker_bytes 1", []string{`"worker_bytes":536870912`, `"worker_bytes":1`}, accepted, ""},
		{"worker_bytes 68719476736", []string{`"worker_bytes":536870912`, `"worker_bytes":68719476736`}, accepted, ""},
		{"source_bytes 1048576", []string{`"source_bytes":65536`, `"source_bytes":1048576`}, accepted, ""},
		{"workers 64", []string{`"workers":2`, `"workers":64`}, accepted, ""},

		{"steps 0", []string{`"steps":1000000`, `"steps":0`}, notValid, "S6"},
		{"steps as the string 5", []string{`"steps":1000000`, `"steps":"5"`}, notValid, "S6"},
		{"call_ms 3600001", []string{`"call_ms":3000`, `"call_ms":3600001`}, notValid, "S6"},
		{"worker_bytes 68719476737", []string{`"worker_bytes":536870912`, `"worker_bytes":68719476737`}, notValid, "S6"},
		{"value_bytes 65535", []string{`"value_bytes":65536`, `"value_bytes":65535`}, notValid, "S6"},
		{"value_bytes 65537", []string{`"value_bytes":65536`, `"value_bytes":65537`}, notValid, "S6"},
		{"source_bytes 1048577", []string{`"source_bytes":65536`, `"source_bytes":1048577`}, notValid, "S6"},
		{"build_ms 86400001", []string{`"build_ms":600000`, `"build_ms":86400001`}, notValid, "S6"},
		{"tabulate_ms 0", []string{`"tabulate_ms":600000`, `"tabulate_ms":0`}, notValid, "S6"},
		{"workers 65", []string{`"workers":2`, `"workers":65`}, notValid, "S6"},
		{"workers true", []string{`"workers":2`, `"workers":true`}, notValid, "S6"},
		{"one more field in limits", []string{`"limits":{`, `"limits":{"extra":1,`}, notValid, "S4"},
		{"no field workers", []string{`,"workers":2`, ``}, notValid, "S5"},

		{"go as go1.26.11", []string{`"go":"go1.26.10-X:nodwarf5"`, `"go":"go1.26.11"`}, doesNotFit, ""},
		{"platform as linux/arm64", []string{`"platform":"linux/amd64"`, `"platform":"linux/arm64"`}, doesNotFit, ""},
		{"worker_policy as linux-amd64-2", []string{`"worker_policy":"linux-amd64-1"`, `"worker_policy":"linux-amd64-2"`}, doesNotFit, ""},
		{"dialect as reliance-2", []string{`"dialect":"reliance-1"`, `"dialect":"reliance-2"`}, doesNotFit, ""},
		{"another sum of the interpreter", []string{exampleGate.InterpreterSum, otherSum}, doesNotFit, ""},

		{"steps 0 together with go as go1.26.11", []string{`"steps":1000000`, `"steps":0`, `"go":"go1.26.10-X:nodwarf5"`, `"go":"go1.26.11"`}, notValid, "S6"},
	}
	for _, tt := range tests {
		text := changed(t, tt.changes...)
		p, err := Parse(decode(t, text))
		switch tt.want {
		case accepted, doesNotFit:
			if err != nil {
				t.Errorf("%s: %v", tt.name, err)
				continue
			}
			if fits := p.Fits(exampleGate); fits != (tt.want == accepted) {
				t.Errorf("%s: fits %v", tt.name, fits)
			}
			if p.Hash() != format.HashBytes([]byte(text)) {
				t.Errorf("%s: the hash is not that of the text", tt.name)
			}
		case notValid:
			var docErr *format.DocError
			if !errors.As(err, &docErr) || docErr.Rule != tt.rule {
				t.Errorf("%s: error %v, want a document error of rule %s", tt.name, err, tt.rule)
			}
			if p != nil {
				t.Errorf("%s: a profile together with an error", tt.name)
			}
		}
	}
}

func TestAcceptedLimits(t *testing.T) {
	text := changed(t, `"steps":1000000`, `"steps":9007199254740991`, `"call_ms":3000`, `"call_ms":3600000`,
		`"worker_bytes":536870912`, `"worker_bytes":68719476736`, `"source_bytes":65536`, `"source_bytes":1048576`,
		`"build_ms":600000`, `"build_ms":86400000`, `"tabulate_ms":600000`, `"tabulate_ms":1`, `"workers":2`, `"workers":64`)
	p, err := Parse(decode(t, text))
	if err != nil {
		t.Fatal(err)
	}
	checkLimits(t, p, limitsOf{9007199254740991, time.Hour, 68719476736, 65536, 1048576, 24 * time.Hour, time.Millisecond, 64})
}

func TestOrderAndWhiteSpace(t *testing.T) {
	text := `{ "type" : "runtime-profile", "format": 1,
  "totals": {"workers": 2, "tabulate_ms": 600000, "build_ms": 600000},
  "worker_policy": "linux-amd64-1", "platform": "linux/amd64",
  "limits": {"worker_bytes": 536870912, "value_bytes": 65536, "steps": 1000000,
             "source_bytes": 65536, "call_ms": 3000},
  "interpreter": {"version": "v0.0.0-20261021141710-4f4267fb140d",
                  "sum": "h1:wmJ4xTYwnBup3nwA+3OtmpaCwd90YXVyyCHZQoiD0+0=", "module": "go.starlark.net"},
  "go": "go1.26.10-X:nodwarf5", "dialect": "reliance-1" }
`
	p, err := Parse(decode(t, text))
	if err != nil {
		t.Fatal(err)
	}
	if p.Hash() != exampleHash || string(format.Canonical(p.Value())) != exampleText {
		t.Fatalf("hash %s", p.Hash())
	}
}

func TestNotAProfile(t *testing.T) {
	tests := []struct {
		text, rule string
	}{
		{`[]`, "S1"},
		{`{"format":2,"type":"runtime-profile"}`, "S2"},
		{`{"format":1,"type":"build"}`, "S3"},
		{changed(t, `"interpreter":{"module":"go.starlark.net",`, `"interpreter":{`), "S5"},
		{changed(t, `"totals":{`, `"totals":{"other":1,`), "S4"},
		{changed(t, `"dialect":"reliance-1"`, `"dialect":1`), "S6"},
		{changed(t, `"platform":"linux/amd64"`, `"platform":null`), "S6"},
		{changed(t, `"limits":{"call_ms":3000,"source_bytes":65536,"steps":1000000,"value_bytes":65536,"worker_bytes":536870912}`, `"limits":[]`), "S1"},
	}
	for _, tt := range tests {
		_, err := Parse(decode(t, tt.text))
		var docErr *format.DocError
		if !errors.As(err, &docErr) || docErr.Rule != tt.rule {
			t.Errorf("%s: error %v, want rule %s", tt.text, err, tt.rule)
		}
	}
}

// goTool runs the go command in dir and gives its trimmed output.
func goTool(t *testing.T, dir string, args ...string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 120*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "go", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOTOOLCHAIN=local", "GOPROXY=off")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// thisGate is the gate that the toolchain of the test builds.
func thisGate(t *testing.T) Gate {
	return Gate{
		Dialect:            "reliance-1",
		GoVersion:          goTool(t, ".", "env", "GOVERSION"),
		Platform:           "linux/amd64",
		WorkerPolicy:       "linux-amd64-1",
		InterpreterModule:  "go.starlark.net",
		InterpreterVersion: "v0.0.0-20261021141710-4f4267fb140d",
		InterpreterSum:     "h1:wmJ4xTYwnBup3nwA+3OtmpaCwd90YXVyyCHZQoiD0+0=",
	}
}

// The go command writes no module of a test program into its build
// information, so the test program itself knows the interpreter only as
// unknown. Its other fields are those of the gate.
func TestThisGate(t *testing.T) {
	g, want := ThisGate(), thisGate(t)
	if g.GoVersion != runtime.Version() {
		t.Fatalf("Go version %q, the runtime says %q", g.GoVersion, runtime.Version())
	}
	g.InterpreterVersion, g.InterpreterSum = want.InterpreterVersion, want.InterpreterSum
	if g != want {
		t.Fatalf("got %+v, want %+v", g, want)
	}
}

// gateProgram prints the gate of the program that it is built into, one
// field on each line.
const gateProgram = `package main

import (
	"fmt"

	"reliance/internal/profile"
)

func main() {
	g := profile.ThisGate()
	for _, s := range []string{g.Dialect, g.GoVersion, g.Platform, g.WorkerPolicy, g.InterpreterModule, g.InterpreterVersion, g.InterpreterSum} {
		fmt.Println(s)
	}
	fmt.Println(profile.Default(g).Fits(g))
}
`

// A program built with this package names the pinned interpreter in its
// build information, so ThisGate gives its version and sum. The program
// is added to the module through an overlay of the go command, so nothing
// is written into the source tree.
func TestThisGateOfABuiltProgram(t *testing.T) {
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		t.Fatalf("no go.mod in %s: %v", root, err)
	}
	dir := t.TempDir()
	source := filepath.Join(dir, "main.go")
	if err := os.WriteFile(source, []byte(gateProgram), 0o644); err != nil {
		t.Fatal(err)
	}
	overlay := filepath.Join(dir, "overlay.json")
	target := filepath.Join(root, "internal", "profile", "gateprogram", "main.go")
	if _, err := os.Stat(filepath.Dir(target)); err == nil {
		t.Fatalf("%s is there already", filepath.Dir(target))
	}
	if err := os.WriteFile(overlay, []byte(`{"Replace":{`+strconv.Quote(target)+`:`+strconv.Quote(source)+`}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	program := filepath.Join(dir, "gate")
	goTool(t, root, "build", "-overlay", overlay, "-o", program, "./internal/profile/gateprogram")

	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, program).Output()
	if err != nil {
		t.Fatal(err)
	}
	want := thisGate(t)
	lines := []string{want.Dialect, want.GoVersion, want.Platform, want.WorkerPolicy, want.InterpreterModule, want.InterpreterVersion, want.InterpreterSum, "true"}
	if got := string(out); got != strings.Join(lines, "\n")+"\n" {
		t.Fatalf("got\n%s", got)
	}
}

func TestGateWithoutTheInterpreter(t *testing.T) {
	info := &debug.BuildInfo{Deps: []*debug.Module{{Path: "example.com/other", Version: "v1.0.0", Sum: "h1:x"}}}
	replaced := &debug.BuildInfo{Deps: []*debug.Module{{
		Path: "go.starlark.net", Version: exampleGate.InterpreterVersion, Sum: exampleGate.InterpreterSum,
		Replace: &debug.Module{Path: "../starlark"},
	}}}
	for _, tt := range []struct {
		name string
		info *debug.BuildInfo
		ok   bool
	}{{"no build information", nil, false}, {"another module", info, true}, {"a replaced interpreter", replaced, true}} {
		g := describe(tt.info, tt.ok, "go1.26.10-X:nodwarf5", "linux", "amd64")
		if g.InterpreterModule != "go.starlark.net" || g.InterpreterVersion != "unknown" || g.InterpreterSum != "unknown" {
			t.Errorf("%s: %+v", tt.name, g)
		}
		if !Default(g).Fits(g) {
			t.Errorf("%s: the default of the gate does not fit it", tt.name)
		}
		if Default(exampleGate).Fits(g) {
			t.Errorf("%s: the default of another gate fits it", tt.name)
		}
	}
}

func TestGateOfAnotherPlatform(t *testing.T) {
	g := describe(nil, false, "go1.26.10", "linux", "arm64")
	if g.Platform != "linux/arm64" || g.WorkerPolicy != "none" || g.GoVersion != "go1.26.10" {
		t.Fatalf("%+v", g)
	}
	if g := describe(nil, false, "go1.26.10", "darwin", "amd64"); g.WorkerPolicy != "none" {
		t.Fatalf("%+v", g)
	}
}
