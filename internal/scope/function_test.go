package scope

import (
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"reliance/internal/format"
)

const (
	// The scope of section 13.3, as canonical text.
	dedupScopeText = `{"filter":null,"format":1,"inputs":{"form":"list","item":{"form":"values","values":["A","B","C"]},"max_len":4,"min_len":0},"kind":"function","outcomes":{"form":"list","item":{"form":"values","values":["A","B","C"]},"max_len":4,"min_len":0},"type":"scope"}`
	dedupScopeHash = "6473ffcd362f0c0a609eff095fb2371c2bfb9a4901e86802d848f61a50da0a5a"

	// The scope of section 13.7.
	oppositeScopeText = `{"filter":null,"format":1,"inputs":{"form":"bool"},"kind":"function","outcomes":{"form":"bool"},"type":"scope"}`
	oppositeScopeHash = "33ae88504523cd95d9412763a72846085063f4e20a8ad291f4425d71dcc9b0c0"

	// The scope of section 13.5, a handler.
	doorScopeText = `{"events":{"form":"values","values":["open","close"]},"format":1,"kind":"handler","monitor":{"states":["closed","open"],"steps":[[[1,1],null],[null,[0,0]]]},"outputs":{"form":"values","values":["light-on","light-off"]},"type":"scope"}`

	// The scope of the large-length example: one string of 3,000,000,000
	// times a.
	longScopeText = `{"filter":null,"format":1,"inputs":{"alphabet":"a","form":"string","max_len":3000000000,"min_len":3000000000},"kind":"function","outcomes":{"form":"bool"},"type":"scope"}`
	longScopeHash = "9ae8de9a9198d6634caff95a861c7480544553fa0a991009aa714b36b5a67c2e"
)

// intScope gives a function scope whose inputs are the whole numbers from
// lo to hi, with the outcomes and the filter given as text.
func intScope(lo, hi int, filter, outcomes string) string {
	return `{"format":1,"type":"scope","kind":"function","inputs":{"form":"int","min":` +
		strconv.Itoa(lo) + `,"max":` + strconv.Itoa(hi) + `},"filter":` + filter + `,"outcomes":` + outcomes + `}`
}

func parseFunction(t *testing.T, text string, sz Sizes) (*Function, error) {
	t.Helper()
	return ParseFunction(decode(t, text), sz)
}

func mustFunction(t *testing.T, text string, sz Sizes) *Function {
	t.Helper()
	f, err := parseFunction(t, text, sz)
	if err != nil {
		t.Fatalf("parse %s: %v", text, err)
	}
	return f
}

func expectRule(t *testing.T, err error, rule string) {
	t.Helper()
	var de *format.DocError
	if !errors.As(err, &de) {
		t.Fatalf("error %v is not a DocError, want %s", err, rule)
	}
	if de.Rule != rule {
		t.Fatalf("rule %s (%v), want %s", de.Rule, err, rule)
	}
}

func expectTooLarge(t *testing.T, err error) {
	t.Helper()
	if !errors.Is(err, ErrTooLarge) {
		t.Fatalf("error %v does not wrap ErrTooLarge", err)
	}
}

func TestFunctionDedupScope(t *testing.T) {
	f := mustFunction(t, dedupScopeText, DefaultSizes())
	if f.Hash() != dedupScopeHash || f.Cases() != 121 || f.Outcomes() != 121 {
		t.Fatalf("hash %s, %d cases, %d outcomes", f.Hash(), f.Cases(), f.Outcomes())
	}
	if c, ok := f.CaseOf(decode(t, `["B","A"]`)); !ok || c != 7 {
		t.Fatalf("CaseOf([B,A]) = %d, %v", c, ok)
	}
	if _, ok := f.CaseOf(decode(t, `["D"]`)); ok {
		t.Fatal(`["D"] is a case`)
	}
	if got := string(format.Canonical(f.Input(7))); got != `["B","A"]` {
		t.Fatalf("Input(7) = %s", got)
	}
	if n, _ := f.OutcomeScope().Count(1000); n != 121 {
		t.Fatalf("outcome scope count %d", n)
	}
}

func TestFunctionHashIgnoresLayout(t *testing.T) {
	text := "{ \"type\" : \"scope\",\n\t\"outcomes\": {\"min_len\":0,\"max_len\":4,\"form\":\"list\",\"item\":{\"values\":[\"A\",\"B\",\"C\"],\"form\":\"values\"}},\r\n" +
		" \"kind\":\"function\", \"inputs\": {\"form\":\"list\", \"item\":{\"form\":\"values\",\"values\":[\"A\",\"B\",\"C\"]},\"min_len\":0,\"max_len\":4},\"filter\" :null, \"format\":1 }"
	f := mustFunction(t, text, DefaultSizes())
	if f.Hash() != dedupScopeHash {
		t.Fatalf("hash %s", f.Hash())
	}
}

func TestFunctionFilter(t *testing.T) {
	f := mustFunction(t, intScope(0, 9, `"0101010101"`, `{"form":"bool"}`), DefaultSizes())
	if f.Cases() != 5 {
		t.Fatalf("%d cases", f.Cases())
	}
	for _, tt := range []struct {
		input int64
		want  int
		ok    bool
	}{{1, 0, true}, {9, 4, true}, {0, 0, false}, {3, 1, true}, {8, 0, false}, {10, 0, false}} {
		got, ok := f.CaseOf(format.MustInt(tt.input))
		if ok != tt.ok || (ok && got != tt.want) {
			t.Fatalf("CaseOf(%d) = %d, %v, want %d, %v", tt.input, got, ok, tt.want, tt.ok)
		}
	}
	if got := string(format.Canonical(f.Input(2))); got != "5" {
		t.Fatalf("Input(2) = %s", got)
	}
}

func TestFunctionFilterRejects(t *testing.T) {
	for _, filter := range []string{
		`"010101010"`, `"01010101010"`, `"1111111111"`, `"0000000000"`, `"0101010102"`, `1`, `true`, `""`,
	} {
		_, err := parseFunction(t, intScope(0, 9, filter, `{"form":"bool"}`), DefaultSizes())
		expectRule(t, err, "S6")
	}
}

// The running counts must be right across word boundaries.
func TestFunctionFilterLong(t *testing.T) {
	var b strings.Builder
	for i := range 300 {
		if i%3 == 0 || i%7 == 0 {
			b.WriteByte('1')
		} else {
			b.WriteByte('0')
		}
	}
	filter := b.String()
	f := mustFunction(t, intScope(0, 299, `"`+filter+`"`, `{"form":"bool"}`), DefaultSizes())
	next := 0
	for i := range 300 {
		c, ok := f.CaseOf(format.MustInt(int64(i)))
		if filter[i] == '0' {
			if ok {
				t.Fatalf("input %d is a case", i)
			}
			continue
		}
		if !ok || c != next {
			t.Fatalf("CaseOf(%d) = %d, %v, want %d", i, c, ok, next)
		}
		if n, _ := f.Input(c).AsInt(); n != int64(i) {
			t.Fatalf("Input(%d) = %d, want %d", c, n, i)
		}
		next++
	}
	if f.Cases() != next {
		t.Fatalf("%d cases, want %d", f.Cases(), next)
	}
}

func TestFunctionKind(t *testing.T) {
	_, err := parseFunction(t, doorScopeText, DefaultSizes())
	expectRule(t, err, "S6")
	kind, err := DocumentKind(decode(t, doorScopeText))
	if err != nil || kind != "handler" {
		t.Fatalf("kind %q, %v", kind, err)
	}
	kind, err = DocumentKind(decode(t, dedupScopeText))
	if err != nil || kind != "function" {
		t.Fatalf("kind %q, %v", kind, err)
	}
}

func TestDocumentKindRejects(t *testing.T) {
	tests := []struct {
		text string
		rule string
	}{
		{`[]`, "S1"},
		{`{"type":"scope","kind":"function"}`, "S2"},
		{`{"format":2,"type":"scope","kind":"function"}`, "S2"},
		{`{"format":1,"kind":"function"}`, "S3"},
		{`{"format":1,"type":"function-tables","kind":"function"}`, "S3"},
		{`{"format":1,"type":"scope"}`, "S5"},
		{`{"format":1,"type":"scope","kind":1}`, "S6"},
		{`{"format":1,"type":"scope","kind":"other"}`, "S6"},
	}
	for _, tt := range tests {
		_, err := DocumentKind(decode(t, tt.text))
		expectRule(t, err, tt.rule)
	}
}

// manyFields gives a scope document with kind and n more fields with
// different names.
func manyFields(t *testing.T, n int) format.Value {
	t.Helper()
	var b strings.Builder
	b.WriteString(`{"format":1,"type":"scope","kind":"function"`)
	for i := range n {
		b.WriteString(`,"f` + strconv.Itoa(i) + `":0`)
	}
	b.WriteString("}")
	return decode(t, b.String())
}

// within runs f and fails the test when it does not end within 5 seconds.
func within(t *testing.T, name string, f func()) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		f()
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatalf("%s did not end within 5 seconds", name)
	}
}

func TestManyFieldsStayInStep(t *testing.T) {
	v := manyFields(t, 300000)
	var kind string
	var err error
	within(t, "DocumentKind", func() { kind, err = DocumentKind(v) })
	if err != nil || kind != "function" {
		t.Fatalf("kind %q, %v", kind, err)
	}
	within(t, "ParseFunction", func() { _, err = ParseFunction(v, DefaultSizes()) })
	expectRule(t, err, "S4")
}

func TestFunctionFields(t *testing.T) {
	missing := `{"format":1,"type":"scope","kind":"function","inputs":{"form":"bool"},"outcomes":{"form":"bool"}}`
	_, err := parseFunction(t, missing, DefaultSizes())
	expectRule(t, err, "S5")
	extra := `{"format":1,"type":"scope","kind":"function","inputs":{"form":"bool"},"filter":null,"outcomes":{"form":"bool"},"x":1}`
	_, err = parseFunction(t, extra, DefaultSizes())
	expectRule(t, err, "S4")
	badDesc := `{"format":1,"type":"scope","kind":"function","inputs":{"form":"other"},"filter":null,"outcomes":{"form":"bool"}}`
	_, err = parseFunction(t, badDesc, DefaultSizes())
	expectRule(t, err, "S6")
}

func TestFunctionSizeRules(t *testing.T) {
	values := func(n int) Sizes { s := DefaultSizes(); s.MaxValueBytes = n; return s }
	cases := func(n int) Sizes { s := DefaultSizes(); s.MaxCases = n; return s }
	pairs := DefaultSizes()
	pairs.MaxPairs = 9000000
	wide := DefaultSizes()
	wide.MaxCases, wide.MaxPairs = format.MaxInt, format.MaxInt
	int2999 := `{"form":"int","min":0,"max":2999}`
	ok := `{"form":"values","values":["ok"]}`
	wideInt := `{"form":"int","min":0,"max":4294967295}`

	tests := []struct {
		name  string
		text  string
		sz    Sizes
		large bool
	}{
		{"100001 inputs", intScope(0, 100000, "null", `{"form":"bool"}`), DefaultSizes(), true},
		{"9000000 pairs", intScope(0, 2999, "null", int2999), DefaultSizes(), true},
		{"9000000 pairs with a pair limit of 9000000", intScope(0, 2999, "null", int2999), pairs, false},
		{"section 13.7 with a value size limit of 4", oppositeScopeText, values(4), true},
		{"section 13.7 with a value size limit of 5", oppositeScopeText, values(5), false},
		{"a filter keeps the size of false", `{"format":1,"type":"scope","kind":"function","inputs":{"form":"bool"},"filter":"01","outcomes":{"form":"values","values":[1]}}`, values(4), true},
		{"ok with 3", `{"format":1,"type":"scope","kind":"function","inputs":` + ok + `,"filter":null,"outcomes":` + ok + `}`, values(3), true},
		{"ok with 4", `{"format":1,"type":"scope","kind":"function","inputs":` + ok + `,"filter":null,"outcomes":` + ok + `}`, values(4), false},
		{"100 inputs with a case limit of 100", intScope(0, 99, "null", `{"form":"bool"}`), cases(100), false},
		{"100 inputs with a case limit of 99", intScope(0, 99, "null", `{"form":"bool"}`), cases(99), true},
		{"2^64 pairs", `{"format":1,"type":"scope","kind":"function","inputs":` + wideInt + `,"filter":null,"outcomes":` + wideInt + `}`, wide, true},
	}
	for _, tt := range tests {
		_, err := parseFunction(t, tt.text, tt.sz)
		if tt.large {
			if !errors.Is(err, ErrTooLarge) {
				t.Fatalf("%s: error %v does not wrap ErrTooLarge", tt.name, err)
			}
		} else if err != nil {
			t.Fatalf("%s: %v", tt.name, err)
		}
	}
}

func TestFunctionOppositeScope(t *testing.T) {
	f := mustFunction(t, oppositeScopeText, DefaultSizes())
	if f.Hash() != oppositeScopeHash || f.Cases() != 2 || f.Outcomes() != 2 {
		t.Fatalf("hash %s, %d cases, %d outcomes", f.Hash(), f.Cases(), f.Outcomes())
	}
}

func TestFunctionLongInput(t *testing.T) {
	sz := DefaultSizes()
	sz.MaxValueBytes = 4000000000
	start := time.Now()
	f := mustFunction(t, longScopeText, sz)
	if took := time.Since(start); took > time.Second {
		t.Fatalf("parse took %v", took)
	}
	if f.Hash() != longScopeHash || f.Cases() != 1 || f.Outcomes() != 2 {
		t.Fatalf("hash %s, %d cases, %d outcomes", f.Hash(), f.Cases(), f.Outcomes())
	}
	_, err := parseFunction(t, longScopeText, DefaultSizes())
	expectTooLarge(t, err)
}

func TestFunctionBadSizes(t *testing.T) {
	if _, err := parseFunction(t, oppositeScopeText, Sizes{}); err == nil {
		t.Fatal("zero sizes were accepted")
	}
}
