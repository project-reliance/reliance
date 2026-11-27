package dialect

import (
	"strings"
	"testing"

	"reliance/internal/format"
)

// indent puts four spaces in front of every line of body.
func indent(body string) string {
	lines := strings.Split(body, "\n")
	for i, line := range lines {
		lines[i] = "    " + line
	}
	return strings.Join(lines, "\n") + "\n"
}

// mustLoad loads a source and fails the test when it does not load.
func mustLoad(t *testing.T, source string, needs []Need, lim Limits) *Module {
	t.Helper()
	m, err := Load([]byte(source), needs, lim)
	if err != nil {
		t.Fatalf("%q does not load: %+v", source, *err)
	}
	return m
}

// decode gives the value of a canonical text.
func decode(t *testing.T, text string) format.Value {
	t.Helper()
	v, err := format.Decode([]byte(text), format.DefaultLimits())
	if err != nil {
		t.Fatalf("%q: %v", text, err)
	}
	return v
}

var kindNames = map[format.OutcomeKind]string{
	format.OutcomeValue: "value",
	format.OutcomeError: "error",
	format.OutcomeFault: "fault",
	format.OutcomeLimit: "limit",
}

// outcomeRow is one row of a table of section 10.3: the source, the input
// as canonical text, and the outcome. Value is the canonical text of the
// value, for the kind value only.
type outcomeRow struct {
	source string
	input  string
	kind   format.OutcomeKind
	value  string
}

// runRow gives a row whose source is the function run(x) with the body.
func runRow(body, input string, kind format.OutcomeKind, value string) outcomeRow {
	return outcomeRow{"def run(x):\n" + indent(body), input, kind, value}
}

// checkOutcomes runs every row under the limits and compares the outcome.
// A value must also equal the value that the strict decoder gives for its
// canonical text.
func checkOutcomes(t *testing.T, rows []outcomeRow, lim Limits) {
	t.Helper()
	for _, row := range rows {
		m := mustLoad(t, row.source, runNeed, lim)
		input := format.Null()
		if row.input != "" {
			input = decode(t, row.input)
		}
		got := m.Call("run", input)
		if got.Kind != row.kind {
			t.Errorf("%q with %s: kind %s, want %s", row.source, row.input, kindNames[got.Kind], kindNames[row.kind])
			continue
		}
		if row.kind != format.OutcomeValue {
			if got.Value.Kind() != format.KindNull {
				t.Errorf("%q: kind %s with a value that is not null", row.source, kindNames[got.Kind])
			}
			continue
		}
		text := string(format.Canonical(got.Value))
		if text != row.value {
			t.Errorf("%q with %s: value %.80s, want %.80s", row.source, row.input, text, row.value)
		}
		if !format.Equal(got.Value, decode(t, text)) {
			t.Errorf("%q: the value differs from the decoded value of its canonical text", row.source)
		}
	}
}

const (
	value = format.OutcomeValue
	erred = format.OutcomeError
	fault = format.OutcomeFault
	limit = format.OutcomeLimit
)

func TestCallOutcomes(t *testing.T) {
	nested := func(lists int) string {
		return "v = []\nfor i in range(" + itoa(lists) + "):\n    v = [v]\nreturn v"
	}
	rows := []outcomeRow{
		runRow("return x", `["B","A"]`, value, `["B","A"]`),
		runRow("return None", "", value, "null"),
		runRow("pass", "", value, "null"),
		runRow("return (1 << 53) - 1", "", value, "9007199254740991"),
		runRow("return 1 << 53", "", fault, ""),
		runRow("return -(1 << 53)", "", fault, ""),
		runRow("return 1.5", "", fault, ""),
		runRow("return 2.0", "", fault, ""),
		runRow("return 7 // 2", "", value, "3"),
		runRow("return (1, 2)", "", value, "[1,2]"),
		runRow("return ()", "", value, "[]"),
		runRow("d = {}\nd['b'] = 1\nd['a'] = 2\nreturn d", "", value, `{"a":2,"b":1}`),
		runRow("return {1: 2}", "", fault, ""),
		runRow("return {(1, 2): 3}", "", fault, ""),
		runRow("return len", "", fault, ""),
		runRow("return range(3)", "", fault, ""),
		runRow("return b'ab'", "", fault, ""),
		runRow("return x[0:1]", "\"\xc3\xa9\"", fault, ""),
		runRow("return len(x)", "\"\xc3\xa9\"", value, "2"),
		runRow("a = []\na.append(a)\nreturn a", "", limit, ""),
		runRow(nested(31), "", value, strings.Repeat("[", 32)+strings.Repeat("]", 32)),
		runRow(nested(32), "", limit, ""),
		runRow("return 'a' * 65534", "", value, `"`+strings.Repeat("a", 65534)+`"`),
		runRow("return 'a' * 65535", "", limit, ""),
		runRow("return [0] * 32767", "", value, "["+strings.Repeat("0,", 32766)+"0]"),
		runRow("return [0] * 32768", "", limit, ""),
		runRow("return [1.5, 'a' * 70000]", "", fault, ""),
		runRow("return ['a' * 70000, 1.5]", "", limit, ""),
		runRow("fail('no')", "", erred, ""),
		runRow("fail()", "", erred, ""),
		runRow("return sorted([2, 1], key = lambda v: fail('no'))", "", erred, ""),
		runRow("return x[5]", `["A"]`, fault, ""),
		runRow("return 1 // x", "0", fault, ""),
		runRow("x.append('C')", `["A"]`, fault, ""),
		{"def g(n):\n    return g(n - 1) if n else 0\ndef run(x):\n    return g(3)\n", "", fault, ""},
		runRow("for i in range(100000):\n    pass\nreturn 0", "", limit, ""),
		runRow("return [k for k in x]", `{"a":0,"b":0}`, value, `["a","b"]`),
		runRow("return [type(v) for v in x]", `[null,true,1,"s",[],{}]`, value, `["NoneType","bool","int","string","list","dict"]`),
		runRow("return hash('abc')", "", value, "96354"),
	}
	checkOutcomes(t, rows, defaultLimits)
}

// A value of depth 32 and 64 bytes, and the strings of 65,536 bytes, are
// shown with their sizes in section 10.3.
func TestCallValueSizes(t *testing.T) {
	m := mustLoad(t, "def run(x):\n"+indent("v = []\nfor i in range(31):\n    v = [v]\nreturn v"), runNeed, defaultLimits)
	text := format.Canonical(m.Call("run", format.Null()).Value)
	if len(text) != 64 {
		t.Fatalf("%d bytes", len(text))
	}
	if _, err := format.Decode(text, format.Limits{MaxBytes: 64, MaxDepth: 32, MaxElements: 32}); err != nil {
		t.Fatalf("not of depth 32: %v", err)
	}
	if _, err := format.Decode(text, format.Limits{MaxBytes: 64, MaxDepth: 31, MaxElements: 32}); err == nil {
		t.Fatal("of depth 31 or less")
	}
	for _, tt := range []struct {
		body string
		size int
	}{{"return 'a' * 65534", 65536}, {"return [0] * 32767", 65535}} {
		m := mustLoad(t, "def run(x):\n"+indent(tt.body), runNeed, defaultLimits)
		if n := len(format.Canonical(m.Call("run", format.Null()).Value)); n != tt.size {
			t.Errorf("%s: %d bytes, want %d", tt.body, n, tt.size)
		}
	}
}

func TestWalkOrder(t *testing.T) {
	rows := []outcomeRow{
		runRow("return []", "", value, "[]"),
		runRow("return {}", "", value, "{}"),
		runRow("return 12", "", value, "12"),
		runRow("return ''", "", value, `""`),
		runRow("return [1.5, 0]", "", fault, ""),
		runRow("return [0, 1.5]", "", limit, ""),
		runRow("return [[]]", "", limit, ""),
		runRow("return {1: 0}", "", fault, ""),
		runRow("return {'a': 1.5}", "", limit, ""),
		runRow("return 123", "", limit, ""),
		runRow("return 'a'", "", limit, ""),
		runRow("return '\xc3\xa9\xc3\xa9\xc3\xa9'[1:4]", "", limit, ""),
		runRow("return '\xc3\xa9\xc3\xa9'[1:3]", "", fault, ""),
	}
	checkOutcomes(t, rows, Limits{Steps: 1000000, ValueBytes: 2})
}

func TestStateBetweenCalls(t *testing.T) {
	shared := mustLoad(t, "seen = []\ndef run(x):\n"+indent("seen.append(x)\nreturn len(seen)"), runNeed, defaultLimits)
	own := mustLoad(t, "def run(x):\n"+indent("made = []\nmade.append(x)\nreturn len(made)"), runNeed, defaultLimits)
	for i := range 3 {
		if got := shared.Call("run", format.MustInt(int64(i))); got.Kind != fault {
			t.Fatalf("call %d of the function that changes a global: kind %s", i, kindNames[got.Kind])
		}
		got := own.Call("run", format.MustInt(int64(i)))
		if got.Kind != value || string(format.Canonical(got.Value)) != "1" {
			t.Fatalf("call %d of the function with its own list: %+v", i, got)
		}
	}
}

func TestArgumentsAreFrozen(t *testing.T) {
	tests := []struct {
		body, input string
	}{
		{"x.append(1)\nreturn x", `[0]`},
		{"x['k'] = 1\nreturn x", `{"a":0}`},
		{"x['l'].append(1)\nreturn x", `{"l":[0]}`},
	}
	for _, tt := range tests {
		m := mustLoad(t, "def run(x):\n"+indent(tt.body), runNeed, defaultLimits)
		if got := m.Call("run", decode(t, tt.input)); got.Kind != fault {
			t.Errorf("%q: kind %s, want fault", tt.body, kindNames[got.Kind])
		}
	}
}

func TestSourceFailIsOrdinary(t *testing.T) {
	m := mustLoad(t, "def fail(x):\n    return x\ndef run(x):\n    return fail(x)\n", runNeed, defaultLimits)
	got := m.Call("run", format.MustInt(7))
	if got.Kind != value || string(format.Canonical(got.Value)) != "7" {
		t.Fatalf("got %+v", got)
	}
}

func TestSteps(t *testing.T) {
	loop := "def run(x):\n" + indent("n = 0\nfor i in range(x):\n    n += 1\nreturn n")
	counts := []struct {
		source string
		input  string
		steps  uint64
	}{
		{loop, "1000", 10020},
		{"def run(x):\n    return x\n", "0", 10},
		{"def run(x):\n    return len(x)\n", "[1,2,3]", 20},
		{"def g(y):\n    return y\ndef run(x):\n    return g(x)\n", "0", 30},
		{"def run(x):\n" + indent("for v in x:\n    pass\nreturn 0"), "[1,2,3]", 40},
		{"def run(x):\n    return [v for v in x]\n", "[1,2,3]", 40},
	}
	for _, tt := range counts {
		m := mustLoad(t, tt.source, runNeed, defaultLimits)
		for range 3 {
			_, kind, steps := m.call(m.funcs["run"], []format.Value{decode(t, tt.input)})
			if kind != value || steps != tt.steps {
				t.Errorf("%q: kind %s, %d steps, want %d", tt.source, kindNames[kind], steps, tt.steps)
			}
		}
	}
	for _, tt := range []struct {
		steps uint64
		kind  format.OutcomeKind
	}{{10021, value}, {10020, limit}, {10019, limit}} {
		m := mustLoad(t, loop, runNeed, Limits{Steps: tt.steps, ValueBytes: 65536})
		got := m.Call("run", format.MustInt(1000))
		if got.Kind != tt.kind {
			t.Errorf("limit %d: kind %s, want %s", tt.steps, kindNames[got.Kind], kindNames[tt.kind])
		}
		if tt.kind == value && string(format.Canonical(got.Value)) != "1000" {
			t.Errorf("limit %d: value %s", tt.steps, format.Canonical(got.Value))
		}
	}
}

func TestPairs(t *testing.T) {
	stepNeed := []Need{{Name: "step", Params: 2}}
	lim := Limits{Steps: 1000000, ValueBytes: 20}
	tests := []struct {
		body          string
		kind          format.OutcomeKind
		first, second string
	}{
		{"return (state + 1, 'on')", value, "2", `"on"`},
		{"return [state + 1, 'on']", value, "2", `"on"`},
		{"return (state,)", fault, "", ""},
		{"return (state, 'on', 1)", fault, "", ""},
		{"return None", fault, "", ""},
		{"return {'a': 1, 'b': 2}", fault, "", ""},
		{"return 'ab'", fault, "", ""},
		{"return ('a' * 16, 'b' * 16)", value, `"` + strings.Repeat("a", 16) + `"`, `"` + strings.Repeat("b", 16) + `"`},
		{"return ('a' * 19, 'on')", limit, "", ""},
		{"return (1, 'a' * 19)", limit, "", ""},
		{"return (1.5, 'a' * 19)", fault, "", ""},
		{"return ('a' * 19, 1.5)", limit, "", ""},
		{"fail('stop')", erred, "", ""},
	}
	for _, tt := range tests {
		m := mustLoad(t, "def step(state, event):\n"+indent(tt.body), stepNeed, lim)
		kind, first, second := m.CallPair("step", format.MustInt(1), format.Null())
		if kind != tt.kind {
			t.Errorf("%q: kind %s, want %s", tt.body, kindNames[kind], kindNames[tt.kind])
			continue
		}
		if kind != value {
			if first.Kind() != format.KindNull || second.Kind() != format.KindNull {
				t.Errorf("%q: kind %s with values that are not null", tt.body, kindNames[kind])
			}
			continue
		}
		a, b := string(format.Canonical(first)), string(format.Canonical(second))
		if a != tt.first || b != tt.second {
			t.Errorf("%q: %s and %s, want %s and %s", tt.body, a, b, tt.first, tt.second)
		}
		if !format.Equal(first, decode(t, a)) || !format.Equal(second, decode(t, b)) {
			t.Errorf("%q: a value differs from the decoded value of its canonical text", tt.body)
		}
	}
}

func TestPredicates(t *testing.T) {
	pNeed := []Need{{Name: "p", Params: 1}}
	tests := []struct {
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
	for _, tt := range tests {
		m := mustLoad(t, "def p(x):\n"+indent(tt.body), pNeed, defaultLimits)
		result, decided := m.Decide("p", decode(t, tt.input))
		if result != tt.result || decided != tt.decided {
			t.Errorf("%q: %v, %v, want %v, %v", tt.body, result, decided, tt.result, tt.decided)
		}
	}
}

func TestCallsAreRepeatable(t *testing.T) {
	source := "def run(x):\n" + indent("d = {}\nfor i in range(len(x)):\n    d[x[i]] = [i, hash(x[i]), type(x)]\nreturn d")
	input := decode(t, `["b","a","c"]`)
	first := mustLoad(t, source, runNeed, defaultLimits)
	second := mustLoad(t, source, runNeed, defaultLimits)
	want := first.Call("run", input)
	if want.Kind != value {
		t.Fatalf("kind %s", kindNames[want.Kind])
	}
	for i := range 100 {
		for _, m := range []*Module{first, second} {
			if got := m.Call("run", input); got.Kind != want.Kind || !format.Equal(got.Value, want.Value) {
				t.Fatalf("call %d: %+v, want %+v", i, got, want)
			}
		}
	}
}

func TestCallOfAFunctionThatWasNotNeeded(t *testing.T) {
	m := mustLoad(t, "def run(x):\n    return x\ndef other(x):\n    return x\n", runNeed, defaultLimits)
	for _, call := range []func(){
		func() { m.Call("other", format.Null()) },
		func() { m.CallPair("other", format.Null()) },
		func() { m.Decide("other", format.Null()) },
	} {
		if got := panicOf(call); got != messageNotNeeded {
			t.Errorf("panic %v, want %q", got, messageNotNeeded)
		}
	}
	if got := panicOf(func() { m.Call("run") }); got != messageArguments {
		t.Errorf("a call with no argument: panic %v, want %q", got, messageArguments)
	}
}

func panicOf(f func()) (p any) {
	defer func() { p = recover() }()
	f()
	return nil
}

func itoa(n int) string {
	return string(format.Canonical(format.MustInt(int64(n))))
}
