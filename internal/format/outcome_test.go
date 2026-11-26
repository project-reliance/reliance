package format

import (
	"strings"
	"testing"
)

func TestParseOutcomeKinds(t *testing.T) {
	tests := []struct {
		text  string
		kind  OutcomeKind
		value string
	}{
		{`{"kind":"value","value":[1,"a"]}`, OutcomeValue, `[1,"a"]`},
		{`{"kind":"error"}`, OutcomeError, ""},
		{`{"kind":"fault"}`, OutcomeFault, ""},
		{`{"kind":"limit"}`, OutcomeLimit, ""},
	}
	for _, tt := range tests {
		o, err := ParseOutcome(mustDecode(t, tt.text), "outcomes[0]", 65536)
		if err != nil {
			t.Fatalf("%s: %v", tt.text, err)
		}
		if o.Kind != tt.kind {
			t.Fatalf("%s: kind %d, want %d", tt.text, o.Kind, tt.kind)
		}
		if tt.kind == OutcomeValue && string(Canonical(o.Value)) != tt.value {
			t.Fatalf("%s: value %s, want %s", tt.text, Canonical(o.Value), tt.value)
		}
	}
}

func TestParseOutcomeRejects(t *testing.T) {
	tests := []struct {
		text string
		rule string
	}{
		{`{"kind":"value"}`, "S5"},
		{`{"kind":"error","value":1}`, "S4"},
		{`{"kind":"other"}`, "S6"},
		{`{"kind":7}`, "S6"},
		{`{}`, "S5"},
		{`[]`, "S1"},
	}
	for _, tt := range tests {
		_, err := ParseOutcome(mustDecode(t, tt.text), "outcomes[0]", 65536)
		expectDocError(t, err, tt.rule, "-")
	}
}

func TestParseOutcomeValueSize(t *testing.T) {
	// The string of 20 times x has a canonical text of 22 bytes.
	text := `{"kind":"value","value":"` + strings.Repeat("x", 20) + `"}`
	v := mustDecode(t, text)
	_, err := ParseOutcome(v, "outcomes[1]", 21)
	expectDocError(t, err, "S6", "outcomes[1].value")
	if _, err := ParseOutcome(v, "outcomes[1]", 22); err != nil {
		t.Fatalf("limit 22: %v", err)
	}
}

func TestParseOutcomeValueNeedNotBeTaskValue(t *testing.T) {
	// The two bytes C3 A9 are the UTF-8 of U+00E9.
	const eAcute = "\xc3\xa9"
	v := MustRecord(Field{"kind", MustString("value")}, Field{"value", MustString(eAcute)})
	o, err := ParseOutcome(v, "outcomes[0]", 65536)
	if err != nil {
		t.Fatal(err)
	}
	if s, _ := o.Value.AsString(); s != eAcute {
		t.Fatalf("value %q", s)
	}
}

func TestOutcomeRecord(t *testing.T) {
	tests := []struct {
		o    Outcome
		want string
	}{
		{Outcome{Kind: OutcomeValue, Value: List([]Value{MustInt(1), MustString("a")})}, `{"kind":"value","value":[1,"a"]}`},
		{Outcome{Kind: OutcomeValue}, `{"kind":"value","value":null}`},
		{Outcome{Kind: OutcomeError}, `{"kind":"error"}`},
		{Outcome{Kind: OutcomeFault}, `{"kind":"fault"}`},
		{Outcome{Kind: OutcomeLimit}, `{"kind":"limit"}`},
	}
	for _, tt := range tests {
		if got := string(Canonical(tt.o.Record())); got != tt.want {
			t.Fatalf("record %s, want %s", got, tt.want)
		}
	}
}

func TestValueSizeWithin(t *testing.T) {
	values := []string{
		`null`, `true`, `false`, `0`, `-12`, `9007199254740991`, `""`, `"a\"b"`,
		`[]`, `[1,[2,"x"],{}]`, `{"a":1,"b":[true,null]}`, `"\u0001\n"`,
	}
	for _, text := range values {
		v := mustDecode(t, text)
		n := len(Canonical(v))
		if !valueSizeWithin(v, n) {
			t.Fatalf("%s: size %d is not within %d", text, n, n)
		}
		if valueSizeWithin(v, n-1) {
			t.Fatalf("%s: size %d is within %d", text, n, n-1)
		}
	}
}
