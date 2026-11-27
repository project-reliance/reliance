package dialect

import (
	"strings"
	"testing"
)

// runNeed is the need of every source of section 10.2: the function run
// with one parameter.
var runNeed = []Need{{Name: "run", Params: 1}}

// defaultLimits are the limits of the default profile.
var defaultLimits = Limits{Steps: 1000000, ValueBytes: 65536}

func TestSourcesThatDoNotLoad(t *testing.T) {
	tests := []struct {
		source  string
		step    string
		line    int
		column  int
		message string
	}{
		{"def run(x:\n    return x\n", "parse", 1, 11, `got ':', want ')'`},
		{"def run(x):\n    print(x)\n    return x\n", "parse", 2, 5, `undefined: print`},
		{"def run(x):\n    return y\n", "parse", 2, 12, `undefined: y`},
		{"def run(x):\n    while x:\n        x = 0\n    return x\n", "parse", 2, 5, `this Starlark dialect does not support while loops`},
		{"def run(x):\n    return len(set(x))\n", "parse", 2, 16, `this Starlark dialect does not support sets`},
		{"if True:\n    a = 1\ndef run(x):\n    return x\n", "parse", 1, 1, `if statement not within a function`},
		{"for i in range(3):\n    pass\ndef run(x):\n    return x\n", "parse", 1, 1, `for loop not within a function`},
		{"a = 1\na = 2\ndef run(x):\n    return x\n", "parse", 2, 1, `cannot reassign global a declared at source:1:1`},
		{"def run(x):\n    return \xc3\xa9\n", "parse", 2, 12, `undefined: \xc3\xa9`},
		{"load('other', 'f')\ndef run(x):\n    return x\n", "run", 1, 1, `load not implemented by this application`},
		{"a = [1, 2][5]\ndef run(x):\n    return x\n", "run", 1, 11, `list index 5 out of range [-2:1]`},
		{"def g(n):\n    return 1 // n\nb = g(0)\ndef run(x):\n    return x\n", "run", 2, 14, `floored division by zero`},
		{"fail('no', 1)\ndef run(x):\n    return x\n", "run", 1, 5, `fail was called`},
		{"def g():\n    fail('no')\ng()\ndef run(x):\n    return x\n", "run", 2, 9, `fail was called`},
		{"a = [i for i in range(10000000)]\ndef run(x):\n    return x\n", "run", 1, 6, `the step limit was reached`},
		{"def g(n):\n    return g(n - 1) if n else 0\nb = g(3)\ndef run(x):\n    return x\n", "run", 2, 24, `function g called recursively`},
		{"def other(x):\n    return x\n", "functions", 0, 0, `the function run is missing`},
		{"run = 1\n", "functions", 0, 0, `run is not a function of the source`},
		{"run = len\n", "functions", 0, 0, `run is not a function of the source`},
		{"def run(x, y):\n    return x\n", "functions", 0, 0, `the function run does not take exactly 1 parameters`},
		{"def run():\n    return 1\n", "functions", 0, 0, `the function run does not take exactly 1 parameters`},
		{"def run(*args):\n    return 1\n", "functions", 0, 0, `the function run does not take exactly 1 parameters`},
		{"def run(x, **kw):\n    return x\n", "functions", 0, 0, `the function run does not take exactly 1 parameters`},
		{"def run(x, *, y = 1):\n    return x\n", "functions", 0, 0, `the function run does not take exactly 1 parameters`},
	}
	for _, tt := range tests {
		m, err := Load([]byte(tt.source), runNeed, defaultLimits)
		if err == nil {
			t.Errorf("%q: loads, want step %s", tt.source, tt.step)
			continue
		}
		if m != nil {
			t.Errorf("%q: a module together with an error", tt.source)
		}
		want := LoadError{Step: tt.step, Line: tt.line, Column: tt.column, Message: tt.message}
		if *err != want {
			t.Errorf("%q: got %+v, want %+v", tt.source, *err, want)
		}
		_, again := Load([]byte(tt.source), runNeed, defaultLimits)
		if again == nil || *again != *err {
			t.Errorf("%q: a second load gave %+v, the first %+v", tt.source, again, *err)
		}
	}
}

func TestSourcesThatLoad(t *testing.T) {
	sources := []string{
		"def run(x = 1):\n    return x\n",
		"run = lambda x: x\n",
		"def g(n):\n    return g(n - 1) if n else 0\ndef run(x):\n    return x\n",
		"a = 1.5 + 2\ndef run(x):\n    return x\n",
		"def fail(x):\n    return x\ndef run(x):\n    return fail(x)\n",
		"print = 1\ndef run(x):\n    return x\n",
		"a = [i for i in range(3)]\ndef run(x):\n    return x\n",
		"def run(x):\n    def inner(y):\n        return y\n    return inner(x)\n",
	}
	for _, source := range sources {
		for range 2 {
			m, err := Load([]byte(source), runNeed, defaultLimits)
			if err != nil {
				t.Errorf("%q: %+v", source, *err)
			} else if m == nil {
				t.Errorf("%q: no module and no error", source)
			}
		}
	}
}

func TestSourceOfTheLimitLoads(t *testing.T) {
	head := "def run(x):\n    return x\n#"
	source := head + strings.Repeat("a", 65536-len(head)-1) + "\n"
	if len(source) != 65536 {
		t.Fatalf("the source has %d bytes", len(source))
	}
	if _, err := Load([]byte(source), runNeed, defaultLimits); err != nil {
		t.Fatalf("%+v", *err)
	}
}

func TestNeedsInOrder(t *testing.T) {
	source := "def a(x):\n    return x\nb = 1\n"
	needs := []Need{{"a", 1}, {"c", 2}, {"b", 1}}
	_, err := Load([]byte(source), needs, defaultLimits)
	if err == nil || err.Message != "the function c is missing" {
		t.Fatalf("got %+v, want the first failing need in the order given", err)
	}
	needs = []Need{{"a", 2}, {"b", 1}}
	_, err = Load([]byte(source), needs, defaultLimits)
	if err == nil || err.Message != "the function a does not take exactly 2 parameters" {
		t.Fatalf("got %+v", err)
	}
}

func TestSplitPlace(t *testing.T) {
	tests := []struct {
		text         string
		line, column int
		msg          string
	}{
		{"source:2:5: undefined: print", 2, 5, "undefined: print"},
		{"source:12:345: a: b", 12, 345, "a: b"},
		{"source:2: undefined: print", 0, 0, "source:2: undefined: print"},
		{"source: undefined: print", 0, 0, "source: undefined: print"},
		{"source:0:1: x", 0, 0, "source:0:1: x"},
		{"source:1234567890:1: x", 0, 0, "source:1234567890:1: x"},
		{"other:2:5: x", 0, 0, "other:2:5: x"},
		{"", 0, 0, ""},
	}
	for _, tt := range tests {
		line, column, msg := splitPlace(tt.text)
		if line != tt.line || column != tt.column || msg != tt.msg {
			t.Errorf("%q: got %d, %d, %q", tt.text, line, column, msg)
		}
	}
}

func TestLoadErrorText(t *testing.T) {
	e := &LoadError{Step: "parse", Line: 2, Column: 5, Message: "undefined: print"}
	if got := e.Error(); got != "source does not load: parse at 2:5: undefined: print" {
		t.Fatalf("got %q", got)
	}
	e = &LoadError{Step: "functions", Message: "the function run is missing"}
	if got := e.Error(); got != "source does not load: functions: the function run is missing" {
		t.Fatalf("got %q", got)
	}
}
