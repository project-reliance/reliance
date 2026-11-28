package worker

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"reliance/internal/dialect"
	"reliance/internal/format"
)

// defaultLimits are the limits of the default profile.
var defaultLimits = Limits{Steps: 1000000, ValueBytes: 65536, WorkerBytes: 536870912, CallTime: 3 * time.Second}

// use makes the tests start workers of the program, with the extra
// arguments, until the test ends.
func use(t *testing.T, path string, extra ...string) {
	t.Helper()
	oldProgram, oldExtra := program, extraArgs
	program, extraArgs = path, extra
	t.Cleanup(func() { program, extraArgs = oldProgram, oldExtra })
}

// startWorker starts a worker and stops it when the test ends.
func startWorker(t *testing.T, role Role, lim Limits) *Worker {
	t.Helper()
	w, err := Start(t.Context(), role, lim)
	if err != nil {
		t.Fatalf("start a worker: %v", err)
	}
	t.Cleanup(w.Stop)
	return w
}

// loaded starts a worker of the program of the gate and loads the source.
func loaded(t *testing.T, role Role, lim Limits, source string, needs ...dialect.Need) *Worker {
	t.Helper()
	requireLandlock(t)
	use(t, mustPrograms(t).gate)
	w := startWorker(t, role, lim)
	if err := w.Load(t.Context(), []byte(source), needs); err != nil {
		t.Fatalf("load: %v", err)
	}
	return w
}

// gone tells whether the process has ended: it is not there any more, or
// it has ended and waits to be reaped.
func gone(pid int) bool {
	data, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return true
	}
	i := bytes.LastIndexByte(data, ')')
	return i < 0 || i+2 >= len(data) || data[i+2] == 'Z' || data[i+2] == 'X'
}

// waitGone tells whether the process ends within the time.
func waitGone(pid int, within time.Duration) bool {
	deadline := time.Now().Add(within)
	for !gone(pid) {
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(10 * time.Millisecond)
	}
	return true
}

// expectNoResult checks that an error wraps ErrNoResult, that the worker
// process is gone, and that every later call gives ErrNoResult at once.
func expectNoResult(t *testing.T, w *Worker, err error, what string) {
	t.Helper()
	if !errors.Is(err, ErrNoResult) {
		t.Fatalf("%s: error %v, want one that wraps ErrNoResult", what, err)
	}
	if !gone(w.cmd.Process.Pid) {
		t.Fatalf("%s: the worker process is still there", what)
	}
	start := time.Now()
	if _, _, err := w.Call(t.Context(), "run", format.Null()); !errors.Is(err, ErrNoResult) {
		t.Fatalf("%s: a later call gives %v", what, err)
	}
	if err := w.Load(t.Context(), []byte("def run(x):\n    return x\n"), nil); !errors.Is(err, ErrNoResult) {
		t.Fatalf("%s: a later load gives %v", what, err)
	}
	if elapsed := time.Since(start); elapsed > 100*time.Millisecond {
		t.Fatalf("%s: the later calls took %v", what, elapsed)
	}
}

// baseInputs are the 121 base inputs of LISTS (format document section
// 13.2) in the order of their base numbers: by length, then each place
// in the order of the values A, B and C.
func baseInputs() []format.Value {
	ids := []format.Value{format.MustString("A"), format.MustString("B"), format.MustString("C")}
	var out []format.Value
	for length := 0; length <= 4; length++ {
		count := 1
		for range length {
			count *= 3
		}
		for n := range count {
			items := make([]format.Value, length)
			for place, rest := length-1, n; place >= 0; place, rest = place-1, rest/3 {
				items[place] = ids[rest%3]
			}
			out = append(out, format.List(items))
		}
	}
	return out
}

func TestFilterOfSection10_6(t *testing.T) {
	w := loaded(t, RoleScopeModule, defaultLimits, distinctModule, dialect.Need{Name: "distinct", Params: 1})
	var bits strings.Builder
	var kept []string
	for i, input := range baseInputs() {
		kind, value, err := w.Call(t.Context(), "distinct", input)
		if err != nil || kind != format.OutcomeValue {
			t.Fatalf("input %d: %v, %v", i, kind, err)
		}
		switch string(value) {
		case "true":
			bits.WriteByte('1')
			kept = append(kept, strconv.Itoa(i))
		case "false":
			bits.WriteByte('0')
		default:
			t.Fatalf("input %d: value %s", i, value)
		}
	}
	const want = "1111011101110000001010001000100010100000000000000000000000000000000000000000000000000000000000000000000000000000000000000"
	if bits.String() != want {
		t.Fatalf("filter\n%s\nwant\n%s", bits.String(), want)
	}
	if got := strings.Join(kept, " "); got != "0 1 2 3 5 6 7 9 10 11 18 20 24 28 32 34" {
		t.Fatalf("kept %s", got)
	}
}

// indent puts four spaces in front of every line of a body.
func indent(body string) string {
	lines := strings.Split(body, "\n")
	for i, line := range lines {
		lines[i] = "    " + line
	}
	return strings.Join(lines, "\n") + "\n"
}

// outcomeRow is a row of the first table of section 10.3: the body of a
// function of one parameter, the input as canonical text, and the outcome.
type outcomeRow struct {
	body, input string
	kind        format.OutcomeKind
	value       string
}

// The first table of section 10.3.
func outcomeRows() []outcomeRow {
	nested := func(lists int) string {
		return "v = []\nfor i in range(" + strconv.Itoa(lists) + "):\n    v = [v]\nreturn v"
	}
	const v, e, f, l = format.OutcomeValue, format.OutcomeError, format.OutcomeFault, format.OutcomeLimit
	return []outcomeRow{
		{"return x", `["B","A"]`, v, `["B","A"]`},
		{"return None", "", v, "null"},
		{"pass", "", v, "null"},
		{"return (1 << 53) - 1", "", v, "9007199254740991"},
		{"return 1 << 53", "", f, ""},
		{"return -(1 << 53)", "", f, ""},
		{"return 1.5", "", f, ""},
		{"return 2.0", "", f, ""},
		{"return 7 // 2", "", v, "3"},
		{"return (1, 2)", "", v, "[1,2]"},
		{"return ()", "", v, "[]"},
		{"d = {}\nd['b'] = 1\nd['a'] = 2\nreturn d", "", v, `{"a":2,"b":1}`},
		{"return {1: 2}", "", f, ""},
		{"return {(1, 2): 3}", "", f, ""},
		{"return len", "", f, ""},
		{"return range(3)", "", f, ""},
		{"return b'ab'", "", f, ""},
		{"return x[0:1]", "\"\xc3\xa9\"", f, ""},
		{"return len(x)", "\"\xc3\xa9\"", v, "2"},
		{"a = []\na.append(a)\nreturn a", "", l, ""},
		{nested(31), "", v, strings.Repeat("[", 32) + strings.Repeat("]", 32)},
		{nested(32), "", l, ""},
		{"return 'a' * 65534", "", v, `"` + strings.Repeat("a", 65534) + `"`},
		{"return 'a' * 65535", "", l, ""},
		{"return [0] * 32767", "", v, "[" + strings.Repeat("0,", 32766) + "0]"},
		{"return [0] * 32768", "", l, ""},
		{"return [1.5, 'a' * 70000]", "", f, ""},
		{"return ['a' * 70000, 1.5]", "", l, ""},
		{"fail('no')", "", e, ""},
		{"fail()", "", e, ""},
		{"return sorted([2, 1], key = lambda v: fail('no'))", "", e, ""},
		{"return x[5]", `["A"]`, f, ""},
		{"return 1 // x", "0", f, ""},
		{"x.append('C')", `["A"]`, f, ""},
		{"return g(3)", "", f, ""},
		{"for i in range(100000):\n    pass\nreturn 0", "", l, ""},
		{"return [k for k in x]", `{"a":0,"b":0}`, v, `["a","b"]`},
		{"return [type(v) for v in x]", `[null,true,1,"s",[],{}]`, v, `["NoneType","bool","int","string","list","dict"]`},
		{"return hash('abc')", "", v, "96354"},
	}
}

// sourceOf puts the bodies into one source, as the functions f0, f1 and
// so on, each with the parameters, after the function g that calls itself.
func sourceOf(params string, bodies []string) (string, []dialect.Need) {
	var b strings.Builder
	b.WriteString("def g(n):\n    return g(n - 1) if n else 0\n")
	var needs []dialect.Need
	for i, body := range bodies {
		fmt.Fprintf(&b, "def f%d(%s):\n%s", i, params, indent(body))
		needs = append(needs, dialect.Need{Name: "f" + strconv.Itoa(i), Params: strings.Count(params, ",") + 1})
	}
	return b.String(), needs
}

func TestOutcomesThroughAWorker(t *testing.T) {
	rows := outcomeRows()
	bodies := make([]string, len(rows))
	for i, r := range rows {
		bodies[i] = r.body
	}
	source, needs := sourceOf("x", bodies)
	m, lerr := dialect.Load([]byte(source), needs, dialect.Limits{Steps: defaultLimits.Steps, ValueBytes: defaultLimits.ValueBytes})
	if lerr != nil {
		t.Fatalf("load in process: %v", lerr)
	}
	w := loaded(t, RoleArtifact, defaultLimits, source, needs...)
	for i, r := range rows {
		input := format.Null()
		if r.input != "" {
			input = mustDecode(t, r.input)
		}
		name := needs[i].Name
		want := m.Call(name, input)
		kind, value, err := w.Call(t.Context(), name, input)
		if err != nil {
			t.Fatalf("%q: %v", r.body, err)
		}
		if kind != want.Kind || kind != r.kind {
			t.Errorf("%q: kind %v, in process %v, in the table %v", r.body, kind, want.Kind, r.kind)
			continue
		}
		if kind == format.OutcomeValue && (string(value) != string(format.Canonical(want.Value)) || string(value) != r.value) {
			t.Errorf("%q: value %.60s, in process %.60s, in the table %.60s", r.body, value, format.Canonical(want.Value), r.value)
		}
		if kind != format.OutcomeValue && value != nil {
			t.Errorf("%q: kind %v with the bytes %q", r.body, kind, value)
		}
	}
}

func TestPairsThroughAWorker(t *testing.T) {
	const v, e, f, l = format.OutcomeValue, format.OutcomeError, format.OutcomeFault, format.OutcomeLimit
	rows := []struct {
		body          string
		kind          format.OutcomeKind
		first, second string
	}{
		{"return (state + 1, 'on')", v, "2", `"on"`},
		{"return [state + 1, 'on']", v, "2", `"on"`},
		{"return (state,)", f, "", ""},
		{"return (state, 'on', 1)", f, "", ""},
		{"return None", f, "", ""},
		{"return {'a': 1, 'b': 2}", f, "", ""},
		{"return 'ab'", f, "", ""},
		{"return ('a' * 16, 'b' * 16)", v, `"` + strings.Repeat("a", 16) + `"`, `"` + strings.Repeat("b", 16) + `"`},
		{"return ('a' * 19, 'on')", l, "", ""},
		{"return (1, 'a' * 19)", l, "", ""},
		{"return (1.5, 'a' * 19)", f, "", ""},
		{"return ('a' * 19, 1.5)", l, "", ""},
		{"fail('stop')", e, "", ""},
	}
	bodies := make([]string, len(rows))
	for i, r := range rows {
		bodies[i] = r.body
	}
	source, needs := sourceOf("state, event", bodies)
	lim := defaultLimits
	lim.ValueBytes = 20
	m, lerr := dialect.Load([]byte(source), needs, dialect.Limits{Steps: lim.Steps, ValueBytes: lim.ValueBytes})
	if lerr != nil {
		t.Fatalf("load in process: %v", lerr)
	}
	w := loaded(t, RoleArtifact, lim, source, needs...)
	state, event := format.MustInt(1), format.Null()
	for i, r := range rows {
		name := needs[i].Name
		wantKind, wantFirst, wantSecond := m.CallPair(name, state, event)
		kind, first, second, err := w.CallPair(t.Context(), name, state, event)
		if err != nil {
			t.Fatalf("%q: %v", r.body, err)
		}
		if kind != wantKind || kind != r.kind {
			t.Errorf("%q: kind %v, in process %v, in the table %v", r.body, kind, wantKind, r.kind)
			continue
		}
		if kind != format.OutcomeValue {
			if first != nil || second != nil {
				t.Errorf("%q: kind %v with bytes", r.body, kind)
			}
			continue
		}
		if string(first) != string(format.Canonical(wantFirst)) || string(second) != string(format.Canonical(wantSecond)) || string(first) != r.first || string(second) != r.second {
			t.Errorf("%q: %s and %s, want %s and %s", r.body, first, second, r.first, r.second)
		}
	}
}

func TestPredicatesThroughAWorker(t *testing.T) {
	rows := []struct {
		body, input     string
		result, decided bool
	}{
		{"return True", "0", true, true},
		{"return False", "0", false, true},
		{"return x == 1", "1", true, true},
		{"return 1", "0", false, false},
		{"return 0", "0", false, false},
		{"return None", "0", false, false},
		{"return 'True'", "0", false, false},
		{"return [True]", "0", false, false},
		{"fail('no')", "0", false, false},
		{"return [][1]", "0", false, false},
		{"for i in range(10000000):\n    pass\nreturn True", "0", false, false},
	}
	bodies := make([]string, len(rows))
	for i, r := range rows {
		bodies[i] = r.body
	}
	source, needs := sourceOf("x", bodies)
	m, lerr := dialect.Load([]byte(source), needs, dialect.Limits{Steps: defaultLimits.Steps, ValueBytes: defaultLimits.ValueBytes})
	if lerr != nil {
		t.Fatalf("load in process: %v", lerr)
	}
	w := loaded(t, RolePredicates, defaultLimits, source, needs...)
	for i, r := range rows {
		name := needs[i].Name
		input := mustDecode(t, r.input)
		wantResult, wantDecided := m.Decide(name, input)
		kind, value, err := w.Call(t.Context(), name, input)
		if err != nil {
			t.Fatalf("%q: %v", r.body, err)
		}
		result, decided := false, false
		if kind == format.OutcomeValue && (string(value) == "true" || string(value) == "false") {
			result, decided = string(value) == "true", true
		}
		if result != wantResult || decided != wantDecided || result != r.result || decided != r.decided {
			t.Errorf("%q: %v, %v; in process %v, %v; in the table %v, %v", r.body, result, decided, wantResult, wantDecided, r.result, r.decided)
		}
	}
}

func TestSourcesThatDoNotLoad(t *testing.T) {
	requireLandlock(t)
	use(t, mustPrograms(t).gate)
	need := []dialect.Need{{Name: "run", Params: 1}}
	rows := []struct {
		source string
		want   dialect.LoadError
	}{
		{"def run(x:\n    return x\n", dialect.LoadError{Step: "parse", Line: 1, Column: 11, Message: "got ':', want ')'"}},
		{"fail('no', 1)\ndef run(x):\n    return x\n", dialect.LoadError{Step: "run", Line: 1, Column: 5, Message: "fail was called"}},
		{"def other(x):\n    return x\n", dialect.LoadError{Step: "functions", Message: "the function run is missing"}},
	}
	for _, r := range rows {
		_, inProcess := dialect.Load([]byte(r.source), need, dialect.Limits{Steps: defaultLimits.Steps, ValueBytes: defaultLimits.ValueBytes})
		w := startWorker(t, RoleArtifact, defaultLimits)
		err := w.Load(t.Context(), []byte(r.source), need)
		var lerr *dialect.LoadError
		if !errors.As(err, &lerr) || *lerr != r.want || inProcess == nil || *lerr != *inProcess {
			t.Errorf("%q: %v, in process %v, want %+v", r.source, err, inProcess, r.want)
		}
		w.Stop()
	}
	// The parent tests the text of a source before it sends it.
	w := startWorker(t, RoleArtifact, defaultLimits)
	err := w.Load(t.Context(), []byte("def run(x):\n    return '\xff'\n"), need)
	var lerr *dialect.LoadError
	if !errors.As(err, &lerr) || *lerr != (dialect.LoadError{Step: "text", Message: "the source is not valid UTF-8"}) {
		t.Fatalf("a source with the byte FF: %v", err)
	}
}

func TestProbesThroughTheParent(t *testing.T) {
	requireLandlock(t)
	use(t, mustPrograms(t).test)
	w := startWorker(t, RolePredicates, defaultLimits)
	body, id, err := w.request(t.Context(), probeRequest)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range parseProbeReply(t, body, id) {
		for i, e := range r.errnos {
			if e != syscall.EPERM {
				t.Errorf("%s: %s gave error number %d", r.thread, probeChecks(0)[i].name, int(e))
			}
		}
	}
}

func TestCallTimeLimit(t *testing.T) {
	lim := defaultLimits
	lim.Steps, lim.CallTime = maxSteps, 200*time.Millisecond
	w := loaded(t, RoleArtifact, lim, endlessLoop, dialect.Need{Name: "run", Params: 1})
	start := time.Now()
	_, _, err := w.Call(t.Context(), "run", format.Null())
	elapsed := time.Since(start)
	if elapsed > 2*time.Second || elapsed < lim.CallTime {
		t.Fatalf("the call ended after %v", elapsed)
	}
	if CommandTimeUp(err) {
		t.Fatalf("%v: the limit of the command", err)
	}
	expectNoResult(t, w, err, "a call past its time")
	t.Logf("the call ended after %v", elapsed)
}

func TestMemoryLimit(t *testing.T) {
	lim := defaultLimits
	lim.WorkerBytes, lim.CallTime = 268435456, 30*time.Second
	w := loaded(t, RoleArtifact, lim, "def run(x):\n    return list(range(1 << 34))\n", dialect.Need{Name: "run", Params: 1})
	_, _, err := w.Call(t.Context(), "run", format.Null())
	expectNoResult(t, w, err, "a call past the memory limit")
	if !strings.Contains(string(w.Stderr()), "out of memory") {
		t.Fatalf("standard error of the worker:\n%.2000s", w.Stderr())
	}
}

func TestCommandTimeLimit(t *testing.T) {
	lim := defaultLimits
	lim.Steps, lim.CallTime = maxSteps, time.Minute
	for _, end := range []string{"deadline", "cancel"} {
		w := loaded(t, RoleArtifact, lim, endlessLoop, dialect.Need{Name: "run", Params: 1})
		var ctx context.Context
		var cancel context.CancelFunc
		cause := context.DeadlineExceeded
		if end == "deadline" {
			ctx, cancel = context.WithTimeout(t.Context(), 300*time.Millisecond)
		} else {
			ctx, cancel = context.WithCancel(t.Context())
			time.AfterFunc(300*time.Millisecond, cancel)
			cause = context.Canceled
		}
		start := time.Now()
		_, _, err := w.Call(ctx, "run", format.Null())
		cancel()
		if !CommandTimeUp(err) || !errors.Is(err, cause) {
			t.Fatalf("%s: %v", end, err)
		}
		if elapsed := time.Since(start); elapsed > 2*time.Second {
			t.Fatalf("%s: the call ended after %v", end, elapsed)
		}
		expectNoResult(t, w, err, end)
	}
}

// When the time of the command and the time of the call end at the same
// moment, the limit of the command counts.
func TestBothLimitsAtOnce(t *testing.T) {
	lim := defaultLimits
	lim.Steps, lim.CallTime = maxSteps, 300*time.Millisecond
	w := loaded(t, RoleArtifact, lim, endlessLoop, dialect.Need{Name: "run", Params: 1})
	t0 := time.Now()
	ctx, cancel := context.WithDeadline(t.Context(), t0.Add(lim.CallTime))
	defer cancel()
	old := now
	now = func() time.Time { return t0 }
	defer func() { now = old }()
	_, _, err := w.Call(ctx, "run", format.Null())
	if !CommandTimeUp(err) || !errors.Is(err, context.DeadlineExceeded) || !errors.Is(err, ErrNoResult) {
		t.Fatalf("%v", err)
	}
}

func TestFakeChildrenThatAreNotReady(t *testing.T) {
	use(t, os.Args[0])
	old := readyTime
	readyTime = 300 * time.Millisecond
	defer func() { readyTime = old }()
	for _, behavior := range []string{fakeNotReady, fakeEndsBeforeReady, fakeWrongReady} {
		extraArgs = []string{behavior}
		start := time.Now()
		w, err := Start(t.Context(), RoleArtifact, defaultLimits)
		if w != nil || !errors.Is(err, ErrUnavailable) || CommandTimeUp(err) {
			t.Fatalf("%s: %v, %v", behavior, w, err)
		}
		if elapsed := time.Since(start); elapsed > 3*time.Second {
			t.Fatalf("%s: Start took %v", behavior, elapsed)
		}
	}
	// The time of the command also covers the start of a worker.
	extraArgs = []string{fakeNotReady}
	readyTime = time.Minute
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	if _, err := Start(ctx, RoleArtifact, defaultLimits); !errors.Is(err, ErrUnavailable) || !CommandTimeUp(err) || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("the command time ends during the start: %v", err)
	}
	if old != 10*time.Second {
		t.Fatalf("the parent waits %v for a worker to be ready", old)
	}
}

// A start or a call that ends without a reply names how the child ended
// and shows up to 4,096 bytes of its standard error, escaped.
func TestHowAWorkerEndedWithoutAReply(t *testing.T) {
	const escaped = `"a line\x01 with \x5c and \x22 and \xff\x0a"`
	// The fake writes 400 lines of 17 bytes. The first 4,096 bytes are 240
	// whole lines and 16 bytes of the next.
	long := `"` + strings.Repeat(`0123456789abcdef\x0a`, 240) + `0123456789abcdef"`
	old := readyTime
	readyTime = 300 * time.Millisecond
	defer func() { readyTime = old }()
	for _, tt := range []struct {
		behavior string
		call     bool
		want     string
	}{
		{fakeExitBeforeReady, false, "workers unavailable: EOF; the worker ended with exit status 3, and its standard error is " + escaped},
		{fakeKillBeforeReady, false, "workers unavailable: EOF; the worker was ended by the signal 9 (killed), and its standard error is empty"},
		{fakeLongStderrAndExit, false, "workers unavailable: EOF; the worker ended with exit status 3, and the first 4096 bytes of its standard error are " + long},
		{fakeExitInCall, true, "no result: EOF; the worker ended with exit status 3, and its standard error is " + escaped},
		{fakeKillInCall, true, "no result: EOF; the worker was ended by the signal 9 (killed), and its standard error is empty"},
		{fakeHangs, false, "workers unavailable: the time limit of 300ms passed; the parent ended the worker by the signal 9 (killed), because it did not end within 2s after it was stopped, and its standard error is empty"},
	} {
		use(t, os.Args[0], tt.behavior)
		w, err := Start(t.Context(), RoleArtifact, defaultLimits)
		base := ErrUnavailable
		if tt.call {
			if err != nil {
				t.Fatalf("%s: start: %v", tt.behavior, err)
			}
			_, _, err = w.Call(t.Context(), "run", format.Null())
			base = ErrNoResult
		}
		if !errors.Is(err, base) || CommandTimeUp(err) {
			t.Errorf("%s: %v, want an error that wraps %v", tt.behavior, err, base)
			continue
		}
		if err.Error() != tt.want {
			t.Errorf("%s:\n%s\nwant\n%s", tt.behavior, err, tt.want)
		}
	}
}

func TestStartRefusesWhatCannotRun(t *testing.T) {
	use(t, "/nonexistent/reliance")
	if _, err := Start(t.Context(), RoleArtifact, defaultLimits); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("a program that is not there: %v", err)
	}
	use(t, os.Args[0], fakeNotReady)
	for _, tt := range []struct {
		role Role
		lim  Limits
	}{
		{"other", defaultLimits},
		{RoleArtifact, Limits{Steps: 0, ValueBytes: 65536, WorkerBytes: 1, CallTime: time.Second}},
		{RoleArtifact, Limits{Steps: maxSteps + 1, ValueBytes: 65536, WorkerBytes: 1, CallTime: time.Second}},
		{RoleArtifact, Limits{Steps: 1, ValueBytes: 0, WorkerBytes: 1, CallTime: time.Second}},
		{RoleArtifact, Limits{Steps: 1, ValueBytes: 65537, WorkerBytes: 1, CallTime: time.Second}},
		{RoleArtifact, Limits{Steps: 1, ValueBytes: 65536, WorkerBytes: 0, CallTime: time.Second}},
		{RoleArtifact, Limits{Steps: 1, ValueBytes: 65536, WorkerBytes: maxWorkerBytes + 1, CallTime: time.Second}},
		{RoleArtifact, Limits{Steps: 1, ValueBytes: 65536, WorkerBytes: 1, CallTime: 0}},
	} {
		if _, err := Start(t.Context(), tt.role, tt.lim); !errors.Is(err, ErrUnavailable) {
			t.Errorf("%q %+v: %v", tt.role, tt.lim, err)
		}
	}
}

func TestFakeRepliesThatCannotBeUsed(t *testing.T) {
	for _, behavior := range []string{
		fakeTooLong, fakeCutShort, fakeWrongNumber, fakeFieldTooMany, fakeFieldTwice,
		fakeNotCanonical, fakeValueTooLarge, fakeValueTooDeep, fakeErrorWithValue, fakeTwoReplies,
	} {
		use(t, os.Args[0], behavior)
		w := startWorker(t, RoleArtifact, defaultLimits)
		start := time.Now()
		_, _, err := w.Call(t.Context(), "run", format.Null())
		if elapsed := time.Since(start); elapsed > 2*time.Second {
			t.Errorf("%s: the call took %v", behavior, elapsed)
		}
		if CommandTimeUp(err) {
			t.Errorf("%s: %v", behavior, err)
		}
		expectNoResult(t, w, err, behavior)
	}
}

func TestFakeReplyOfTheLargestSize(t *testing.T) {
	use(t, os.Args[0], fakeLargestReply)
	w := startWorker(t, RoleArtifact, defaultLimits)
	_, wantFirst, wantSecond := largestPair()
	kind, first, second, err := w.CallPair(t.Context(), "step", format.MustInt(1), format.Null())
	if err != nil || kind != format.OutcomeValue || string(first) != wantFirst || string(second) != wantSecond {
		t.Fatalf("a reply of 135,168 bytes: %v, %v", kind, err)
	}
}

func TestStderrOfAWorker(t *testing.T) {
	use(t, os.Args[0], fakeLongStderr)
	w := startWorker(t, RoleArtifact, defaultLimits)
	w.Stop()
	want := strings.Repeat(fakeStderrLine, 65536/len(fakeStderrLine)+1)[:65536]
	if got := string(w.Stderr()); got != want {
		t.Fatalf("standard error of %d bytes, want the first 65,536 of 1,000,000", len(got))
	}
	w.Stop()
}

func TestSecondLoad(t *testing.T) {
	need := dialect.Need{Name: "run", Params: 1}
	w := loaded(t, RoleArtifact, defaultLimits, "def run(x):\n    return x\n", need)
	err := w.Load(t.Context(), []byte("def run(x):\n    return 1\n"), []dialect.Need{need})
	expectNoResult(t, w, err, "a second load")
}

// A parent that is killed while a call runs leaves no worker behind: the
// standard input of the worker ends, and the worker ends at once.
func TestParentKilledDuringACall(t *testing.T) {
	requireLandlock(t)
	progs := mustPrograms(t)
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^$")
	cmd.Env = append(os.Environ(), parentVariable+"="+progs.gate)
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stderr = &cappedBuffer{cap: 1 << 16}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer cmd.Wait()
	defer cmd.Process.Kill()
	line, err := bufio.NewReader(out).ReadString('\n')
	if err != nil {
		t.Fatalf("the parent wrote %q: %v; standard error:\n%s", line, err, cmd.Stderr)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(line))
	if err != nil {
		t.Fatalf("the parent wrote %q", line)
	}
	// The call has been sent once this time has passed.
	time.Sleep(300 * time.Millisecond)
	if gone(pid) {
		t.Fatal("the worker ended before its parent")
	}
	cmd.Process.Kill()
	killed := time.Now()
	if !waitGone(pid, 2*time.Second) {
		syscall.Kill(pid, syscall.SIGKILL)
		t.Fatal("the worker is still there 2 seconds after its parent was killed")
	}
	t.Logf("the worker ended %v after its parent was killed", time.Since(killed))
}

// children counts the processes whose parent is this process.
func children(t *testing.T) int {
	t.Helper()
	entries, err := os.ReadDir("/proc")
	if err != nil {
		t.Fatal(err)
	}
	self := []byte(") ")
	n := 0
	for _, e := range entries {
		if _, err := strconv.Atoi(e.Name()); err != nil {
			continue
		}
		data, err := os.ReadFile("/proc/" + e.Name() + "/stat")
		if err != nil {
			continue
		}
		i := bytes.LastIndex(data, self)
		if i < 0 {
			continue
		}
		fields := strings.Fields(string(data[i+2:]))
		if len(fields) > 1 && fields[1] == strconv.Itoa(os.Getpid()) {
			n++
		}
	}
	return n
}

func descriptors(t *testing.T) int {
	t.Helper()
	entries, err := os.ReadDir("/proc/self/fd")
	if err != nil {
		t.Fatal(err)
	}
	return len(entries)
}

func TestManyWorkersLeaveNothing(t *testing.T) {
	requireLandlock(t)
	use(t, mustPrograms(t).gate)
	beforeChildren, beforeFDs := children(t), descriptors(t)
	start := time.Now()
	const n = 200
	for i := range n {
		w, err := Start(t.Context(), RoleScopeModule, defaultLimits)
		if err != nil {
			t.Fatalf("worker %d: %v", i, err)
		}
		w.Stop()
	}
	elapsed := time.Since(start)
	if got := children(t); got != beforeChildren {
		t.Fatalf("%d child processes after the workers, %d before", got, beforeChildren)
	}
	if got := descriptors(t); got != beforeFDs {
		t.Fatalf("%d open descriptors after the workers, %d before", got, beforeFDs)
	}
	t.Logf("%d workers started and stopped in %v, %v for each", n, elapsed, elapsed/n)
}

// stressVariable turns on the test that starts many workers under load.
const stressVariable = "RELIANCE_STRESS"

// burn keeps one processor busy and makes the collector work until stop
// is closed: it fills new blocks of memory and keeps the last few alive.
func burn(stop <-chan struct{}) {
	var kept [16][]byte
	for i := 0; ; i++ {
		select {
		case <-stop:
			return
		default:
		}
		block := make([]byte, 1<<20)
		for j := 0; j < len(block); j += 4096 {
			block[j] = byte(i + j)
		}
		kept[i%len(kept)] = block
	}
}

// failureKind is the error of a failed start with its standard error cut
// to the first line, so failures of one cause count together.
func failureKind(err error) string {
	text := err.Error()
	if i := strings.Index(text, `\x0a`); i >= 0 {
		text = text[:i] + `..."`
	}
	return text
}

// A start must not fail on a loaded machine. The test starts 2,000
// workers while every processor is busy and the collector works, and
// counts the failures by how the child ended. It runs only when
// RELIANCE_STRESS is set. With the value trap it starts workers of the
// test program with trap, so a call outside the list that the runtime
// makes only under load ends the worker by a signal.
func TestStartsUnderLoad(t *testing.T) {
	mode := os.Getenv(stressVariable)
	if mode == "" {
		t.Skip("set " + stressVariable + " to start 2,000 workers under load")
	}
	requireLandlock(t)
	if mode == trapArgument {
		use(t, mustPrograms(t).test, trapArgument)
	} else {
		use(t, mustPrograms(t).gate)
	}
	stop := make(chan struct{})
	var wg sync.WaitGroup
	for range runtime.NumCPU() {
		wg.Go(func() { burn(stop) })
	}
	const n = 2000
	counts := map[string]int{}
	failed := 0
	start := time.Now()
	for i := range n {
		w, err := Start(t.Context(), RoleScopeModule, defaultLimits)
		if err != nil {
			failed++
			counts[failureKind(err)]++
			if failed <= 5 {
				t.Logf("worker %d: %v", i, err)
			}
			continue
		}
		w.Stop()
	}
	close(stop)
	wg.Wait()
	t.Logf("%d of %d starts failed in %v", failed, n, time.Since(start))
	for kind, count := range counts {
		t.Logf("%d times: %s", count, kind)
	}
	if failed != 0 {
		t.Fatalf("%d of %d starts failed", failed, n)
	}
}

func TestStopTwice(t *testing.T) {
	use(t, os.Args[0], fakeLongStderr)
	w := startWorker(t, RoleArtifact, defaultLimits)
	done := make(chan struct{})
	go func() {
		w.Stop()
		close(done)
	}()
	w.Stop()
	<-done
	w.Stop()
	if !gone(w.cmd.Process.Pid) {
		t.Fatal("the worker is still there")
	}
}

// In a test program with trap, the filter ends the worker at the first
// call that is not on its list. A worker that loads, calls and collects
// garbage for more than the one second after which the runtime would read
// its CPU limit again shows that the runtime makes no such call.
func TestNoCallOutsideTheListWhileWorking(t *testing.T) {
	requireLandlock(t)
	use(t, mustPrograms(t).test, trapArgument)
	lim := defaultLimits
	lim.Steps, lim.CallTime = maxSteps, 20*time.Second
	w := startWorker(t, RoleArtifact, lim)
	source := distinctModule + "def churn(x):\n    n = 0\n    for i in range(x):\n        n += len([i, i, i])\n    return n\n"
	if err := w.Load(t.Context(), []byte(source), []dialect.Need{{Name: "distinct", Params: 1}, {Name: "churn", Params: 1}}); err != nil {
		t.Fatalf("load: %v; standard error:\n%s", err, w.Stderr())
	}
	start := time.Now()
	for time.Since(start) < 1500*time.Millisecond {
		for _, input := range baseInputs() {
			if _, _, err := w.Call(t.Context(), "distinct", input); err != nil {
				w.Stop()
				t.Fatalf("%v; standard error:\n%.3000s", err, w.Stderr())
			}
		}
		if _, _, err := w.Call(t.Context(), "churn", format.MustInt(200000)); err != nil {
			w.Stop()
			t.Fatalf("%v; standard error:\n%.3000s", err, w.Stderr())
		}
	}
	w.Stop()
	if len(w.Stderr()) != 0 {
		t.Fatalf("standard error:\n%.3000s", w.Stderr())
	}
}
