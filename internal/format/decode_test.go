package format

import (
	"bytes"
	"encoding/hex"
	"errors"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
)

func fromHex(s string) []byte {
	b, err := hex.DecodeString(s)
	if err != nil {
		panic(err)
	}
	return b
}

// u gives the JSON escape of the code unit with the four hex digits h.
func u(h string) string { return `\u` + h }

func withBytes(n int) Limits    { l := DefaultLimits(); l.MaxBytes = n; return l }
func withDepth(n int) Limits    { l := DefaultLimits(); l.MaxDepth = n; return l }
func withElements(n int) Limits { l := DefaultLimits(); l.MaxElements = n; return l }

// expectRule checks that Decode rejects the input with one of the rules.
func expectRule(t *testing.T, input []byte, lim Limits, rules ...string) {
	t.Helper()
	v, err := Decode(input, lim)
	if err == nil {
		t.Errorf("input %q accepted as %s, want rule %v", input, Canonical(v), rules)
		return
	}
	var de *DecodeError
	if !errors.As(err, &de) {
		t.Errorf("input %q: error %v is not a DecodeError", input, err)
		return
	}
	if !slices.Contains(rules, de.Rule) {
		t.Errorf("input %q: rule %s (%v), want %v", input, de.Rule, err, rules)
	}
	if de.Offset < 0 || de.Offset > len(input) {
		t.Errorf("input %q: offset %d is outside the input", input, de.Offset)
	}
	if !strings.HasPrefix(de.Error(), de.Rule) {
		t.Errorf("input %q: message %q does not start with the rule", input, de.Error())
	}
}

// expectCanonical checks that Decode accepts the input and gives a value
// with the canonical text want.
func expectCanonical(t *testing.T, input []byte, lim Limits, want []byte) {
	t.Helper()
	v, err := Decode(input, lim)
	if err != nil {
		t.Errorf("input %q rejected: %v", input, err)
		return
	}
	if got := Canonical(v); want != nil && !bytes.Equal(got, want) {
		t.Errorf("input %q: canonical text %q, want %q", input, got, want)
	}
}

func TestDecodeRejections(t *testing.T) {
	def := DefaultLimits()
	tests := []struct {
		rule   string
		lim    Limits
		inputs []string
	}{
		{"D1", withBytes(10), []string{`[1,2,3,4,5,6]`}},
		{"D2", def, []string{"\"\xff\"", "\"\xc0\xaf\"", "\"\xed\xa0\x80\"", "\"\xf4\x90\x80\x80\""}},
		{"D3", def, []string{"\xef\xbb\xbf1"}},
		{"D4", def, []string{"", "   ", `[1,]`, `[1 2]`, `{'a':1}`, `[1, /*c*/ 2]`, `NaN`, `tru`, "\"a\x01b\"", `"\q"`, `{"a" 1}`, `[`}},
		{"D5", def, []string{`1.5`, `1e3`, `1E3`, `-0`, `0.0`, `1.0`}},
		{"D6", def, []string{`9007199254740992`, `-9007199254740992`, `123456789012345678901234567890`}},
		{"D7", def, []string{`"\ud800"`, `"\udc00"`, `"\ud800x"`, `"` + u("d800") + u("0041") + `"`, `"\udc00\ud800"`}},
		{"D8", def, []string{`{"a":1,"a":2}`, `{"a":1,"` + u("0061") + `":2}`}},
		{"D9", withDepth(2), []string{`[[[1]]]`}},
		{"D10", withElements(3), []string{`[1,2,3]`}},
		{"D11", def, []string{`1 2`, `{} x`, `[1]]`, `null,`}},
	}
	for _, tt := range tests {
		for _, in := range tt.inputs {
			expectRule(t, []byte(in), tt.lim, tt.rule)
		}
	}
	// A leading zero and a lone minus sign break the grammar and the
	// number form alike.
	expectRule(t, []byte(`01`), def, "D4", "D5")
	expectRule(t, []byte(`-`), def, "D4", "D5")
}

func TestDecodeWorkedExamples(t *testing.T) {
	def := DefaultLimits()
	deep64 := strings.Repeat("[", 64) + strings.Repeat("]", 64)
	deep65 := strings.Repeat("[", 65) + strings.Repeat("]", 65)
	type accept struct {
		input []byte
		canon []byte // nil when the row shows no canonical text
	}
	tests := []struct {
		row      string
		lim      Limits
		rule     string // empty when the inputs are accepted
		rejected [][]byte
		accepted []accept
	}{
		{row: "repeated key after an escape", lim: def, rule: "D8", rejected: [][]byte{[]byte(`{"a":1,"` + u("0061") + `":2}`)}},
		{row: "escaped key", lim: def, accepted: []accept{{[]byte(`{"` + u("0061") + `":1}`), []byte(`{"a":1}`)}}},
		{row: "keys out of order", lim: def, accepted: []accept{{[]byte(`{"b":1,"a":2}`), []byte(`{"a":2,"b":1}`)}}},
		{row: "repeated key inside", lim: def, rule: "D8", rejected: [][]byte{[]byte(`{"x":{"k":1,"k":1}}`)}},
		{row: "surrogate pair", lim: def, accepted: []accept{
			{[]byte(`"` + u("d83d") + u("de00") + `"`), fromHex("22f09f988022")},
			{[]byte(`"` + u("D83D") + u("DE00") + `"`), fromHex("22f09f988022")},
		}},
		{row: "lone surrogates", lim: def, rule: "D7", rejected: [][]byte{[]byte(`"\ud83d"`), []byte(`"\ude00\ud83d"`), []byte(`"\ud83dx"`)}},
		{row: "escaped NUL", lim: def, accepted: []accept{{[]byte(`"\u0000"`), []byte(`"\u0000"`)}}},
		{row: "uppercase hex escape", lim: def, accepted: []accept{{[]byte(`"\u001F"`), []byte(`"\u001f"`)}}},
		{row: "escaped solidus", lim: def, accepted: []accept{{[]byte(`"\/"`), []byte(`"/"`)}}},
		{row: "undefined escape and single quotes", lim: def, rule: "D4", rejected: [][]byte{[]byte(`"\x41"`), []byte(`'a'`)}},
		{row: "raw byte 7F", lim: def, accepted: []accept{{fromHex("227f22"), fromHex("227f22")}}},
		{row: "raw byte 1F", lim: def, rule: "D4", rejected: [][]byte{fromHex("221f22")}},
		{row: "invalid UTF-8", lim: def, rule: "D2", rejected: [][]byte{fromHex("22c0af22"), fromHex("22eda08022"), fromHex("22f490808022")}},
		{row: "U+FFFF", lim: def, accepted: []accept{{fromHex("22efbfbf22"), fromHex("22efbfbf22")}}},
		{row: "byte-order mark", lim: def, rule: "D3", rejected: [][]byte{fromHex("efbbbf31")}},
		{row: "zero", lim: def, accepted: []accept{{[]byte(`0`), []byte(`0`)}}},
		{row: "number forms", lim: def, rule: "D5", rejected: [][]byte{[]byte(`-0`), []byte(`1.0`), []byte(`1e2`), []byte(`1E2`)}},
		{row: "number grammar", lim: def, rule: "D4", rejected: [][]byte{[]byte(`01`), []byte(`+1`), []byte(`-`)}},
		{row: "range ends", lim: def, accepted: []accept{
			{[]byte(`9007199254740991`), []byte(`9007199254740991`)},
			{[]byte(`-9007199254740991`), []byte(`-9007199254740991`)},
		}},
		{row: "out of range", lim: def, rule: "D6", rejected: [][]byte{[]byte(`9007199254740992`), []byte(`-9007199254740992`)}},
		{row: "every kind of white space", lim: def, accepted: []accept{{fromHex("205b0931202c0d0a32205d200a"), []byte(`[1,2]`)}}},
		{row: "form feed after the value", lim: def, rule: "D11", rejected: [][]byte{fromHex("5b312c325d0c")}},
		{row: "text after the value", lim: def, rule: "D11", rejected: [][]byte{[]byte(`[1,2] x`), []byte(`1 2`)}},
		{row: "no value", lim: def, rule: "D4", rejected: [][]byte{{}, []byte(` `)}},
		{row: "grammar", lim: def, rule: "D4", rejected: [][]byte{[]byte(`[1,]`), []byte(`[1 2]`), []byte(`{"a":1,}`), []byte(`{a:1}`), []byte(`NaN`), []byte(`tru`), []byte(`True`)}},
		{row: "depth 64", lim: def, accepted: []accept{{[]byte(deep64), []byte(deep64)}}},
		{row: "depth 65", lim: def, rule: "D9", rejected: [][]byte{[]byte(deep65)}},
		{row: "depth limit 1 accepted", lim: withDepth(1), accepted: []accept{{[]byte(`[]`), []byte(`[]`)}, {[]byte(`[1]`), []byte(`[1]`)}}},
		{row: "depth limit 1 rejected", lim: withDepth(1), rule: "D9", rejected: [][]byte{[]byte(`[[]]`), []byte(`{"a":[]}`)}},
		{row: "element limit 4", lim: withElements(4), accepted: []accept{{[]byte(`[1,2,3]`), []byte(`[1,2,3]`)}, {[]byte(`{"a":[true,null]}`), []byte(`{"a":[true,null]}`)}}},
		{row: "element limit 3", lim: withElements(3), rule: "D10", rejected: [][]byte{[]byte(`[1,2,3]`), []byte(`{"a":[true,null]}`)}},
		{row: "byte limit 7", lim: withBytes(7), accepted: []accept{{[]byte(`[1,2,3]`), []byte(`[1,2,3]`)}}},
		{row: "byte limit 6", lim: withBytes(6), rule: "D1", rejected: [][]byte{[]byte(`[1,2,3]`)}},
		{row: "byte limit 7 with a space", lim: withBytes(7), rule: "D1", rejected: [][]byte{[]byte(`[1,2,3] `)}},
	}
	rows, inputs := 0, 0
	for _, tt := range tests {
		rows++
		inputs += len(tt.rejected) + len(tt.accepted)
		t.Run(tt.row, func(t *testing.T) {
			for _, in := range tt.rejected {
				rules := []string{tt.rule}
				// The plan of this package names D4 or D5 for these two.
				if s := string(in); s == "01" || s == "-" {
					rules = append(rules, "D5")
				}
				expectRule(t, in, tt.lim, rules...)
			}
			for _, a := range tt.accepted {
				expectCanonical(t, a.input, tt.lim, a.canon)
			}
		})
	}
	if rows != 34 || inputs != 59 {
		t.Fatalf("the table has %d rows and %d inputs, want 34 and 59", rows, inputs)
	}
}

func TestDecodeAcceptances(t *testing.T) {
	def := DefaultLimits()
	expectCanonical(t, []byte(" \t\r\n[1 , 2]\n"), def, []byte(`[1,2]`))
	expectCanonical(t, []byte(`{"b":1,"a":2}`), def, []byte(`{"a":2,"b":1}`))
	for _, n := range []string{`9007199254740991`, `-9007199254740991`, `0`, `-1`} {
		expectCanonical(t, []byte(n), def, []byte(n))
	}
	expectCanonical(t, []byte(`[[1]]`), withDepth(2), []byte(`[[1]]`))
	expectCanonical(t, []byte(`[1,2]`), withElements(3), []byte(`[1,2]`))

	in := []byte(`"` + u("d83d") + u("de00") + `"`)
	if len(in) != 14 {
		t.Fatalf("input has %d bytes", len(in))
	}
	v, err := Decode(in, def)
	if err != nil {
		t.Fatal(err)
	}
	if s, ok := v.AsString(); !ok || s != "\U0001F600" {
		t.Fatalf("got %q", s)
	}

	in = []byte(`"A\/"`)
	if len(in) != 5 {
		t.Fatalf("input has %d bytes", len(in))
	}
	v, err = Decode(in, def)
	if err != nil {
		t.Fatal(err)
	}
	if s, ok := v.AsString(); !ok || s != "A/" {
		t.Fatalf("got %q", s)
	}

	v, err = Decode([]byte(`[1,-1,true,false,null,"s",{"k":[]}]`), def)
	if err != nil {
		t.Fatal(err)
	}
	want := List([]Value{MustInt(1), MustInt(-1), Bool(true), Bool(false), Null(), MustString("s"), MustRecord(Field{"k", List(nil)})})
	if !Equal(v, want) {
		t.Fatalf("got %s", Canonical(v))
	}
}

func TestDecodeEscapes(t *testing.T) {
	def := DefaultLimits()
	v, err := Decode([]byte(`"\"\\\/\b\f\n\r\t`+u("00e9")+u("00E9")+`"`), def)
	if err != nil {
		t.Fatal(err)
	}
	if s, _ := v.AsString(); s != "\"\\/\b\f\n\r\téé" {
		t.Fatalf("got %q", s)
	}
	expectRule(t, []byte(`"\u12"`), def, "D4")
	expectRule(t, []byte(`"\u12g4"`), def, "D4")
	expectRule(t, []byte(`"abc`), def, "D4")
	expectRule(t, []byte(`"\`), def, "D4")
}

// The canonical texts of section 13.1 decode back to themselves.
func TestDecodeCanonicalTexts(t *testing.T) {
	texts := [][]byte{
		[]byte(`0`), []byte(`-1`), []byte(`9007199254740991`), []byte(`""`), []byte(`[]`), []byte(`{}`),
		[]byte(`["A","B"]`), []byte(`{"k":null}`),
		fromHex("225c625c745c6e5c665c725c75303031667f22"),
		[]byte("{\"B\":4,\"a\":2,\"aa\":3,\"～\":1,\"\U0001F600\":0}"),
		[]byte("{\"a\":\"x\\ny\",\"b\":[1,-2,true,null],\"é\":\"\\u0001\\\"\\\\\",\"～\":1,\"\U0001F600\":0}"),
		[]byte(`{"a":1}`), []byte(`{"a":2,"b":1}`), fromHex("22f09f988022"), []byte(`"\u0000"`), []byte(`"\u001f"`),
		[]byte(`"/"`), fromHex("227f22"), fromHex("22efbfbf22"), []byte(`-9007199254740991`), []byte(`[1,2]`),
	}
	for _, text := range texts {
		expectCanonical(t, text, DefaultLimits(), text)
	}
}

// randomString gives a string of code points from U+0000 to U+10FFFF
// without surrogates.
func randomString(r *rand.Rand) string {
	var b strings.Builder
	n := r.IntN(6)
	for range n {
		var c rune
		switch r.IntN(3) {
		case 0:
			c = rune(r.IntN(0x80))
		case 1:
			c = rune(r.IntN(0x800))
		default:
			c = rune(r.IntN(0x10FFFF - 0x800 + 1))
			if c >= 0xD800 {
				c += 0x800
			}
		}
		b.WriteRune(c)
	}
	return b.String()
}

func randomValue(r *rand.Rand, depth int) Value {
	k := r.IntN(6)
	if depth == 0 && k >= 4 {
		k = r.IntN(4)
	}
	switch Kind(k) {
	case KindNull:
		return Null()
	case KindBool:
		return Bool(r.IntN(2) == 1)
	case KindInt:
		switch r.IntN(3) {
		case 0:
			return MustInt(int64(r.IntN(21)) - 10)
		case 1:
			return MustInt(r.Int64N(2*MaxInt+1) - MaxInt)
		default:
			return MustInt([]int64{MaxInt, MinInt, 0}[r.IntN(3)])
		}
	case KindString:
		return MustString(randomString(r))
	case KindList:
		items := make([]Value, r.IntN(4))
		for i := range items {
			items[i] = randomValue(r, depth-1)
		}
		return List(items)
	default:
		seen := map[string]bool{}
		var fields []Field
		for range r.IntN(4) {
			key := randomString(r)
			if seen[key] {
				continue
			}
			seen[key] = true
			fields = append(fields, Field{key, randomValue(r, depth-1)})
		}
		return MustRecord(fields...)
	}
}

func TestDecodeRandomRoundTrip(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for i := range 2000 {
		v := randomValue(r, 4)
		text := Canonical(v)
		got, err := Decode(text, DefaultLimits())
		if err != nil {
			t.Fatalf("value %d: %q rejected: %v", i, text, err)
		}
		if !Equal(got, v) {
			t.Fatalf("value %d: %q decodes to %q", i, text, Canonical(got))
		}
	}
}

// Deep nesting far beyond the depth limit is rejected without deep
// recursion.
func TestDecodeDeepInputRejected(t *testing.T) {
	in := []byte(strings.Repeat("[", 200_000))
	expectRule(t, in, DefaultLimits(), "D9")
	lim := DefaultLimits()
	lim.MaxDepth = LargestDepth
	expectRule(t, in, lim, "D9")
	expectRule(t, in[:LargestDepth], lim, "D4")
}

func fuzzSeeds() [][]byte {
	seeds := [][]byte{
		[]byte(`[1,2,3,4,5,6]`), []byte("\"\xff\""), []byte("\"\xc0\xaf\""), []byte("\"\xed\xa0\x80\""),
		[]byte("\"\xf4\x90\x80\x80\""), []byte("\xef\xbb\xbf1"), {}, []byte("   "), []byte(`[1,]`), []byte(`[1 2]`),
		[]byte(`{'a':1}`), []byte(`[1, /*c*/ 2]`), []byte(`NaN`), []byte(`tru`), []byte("\"a\x01b\""), []byte(`"\q"`),
		[]byte(`{"a" 1}`), []byte(`[`), []byte(`1.5`), []byte(`1e3`), []byte(`1E3`), []byte(`-0`), []byte(`0.0`),
		[]byte(`1.0`), []byte(`9007199254740992`), []byte(`-9007199254740992`), []byte(`123456789012345678901234567890`),
		[]byte(`"\ud800"`), []byte(`"\udc00"`), []byte(`"\ud800x"`), []byte(`"\ud800A"`), []byte(`"\udc00\ud800"`),
		[]byte(`{"a":1,"a":2}`), []byte(`{"a":1,"` + u("0061") + `":2}`), []byte(`[[[1]]]`), []byte(`[1,2,3]`), []byte(`1 2`),
		[]byte(`{} x`), []byte(`[1]]`), []byte(`null,`), []byte(`01`), []byte(`-`), []byte(" \t\r\n[1 , 2]\n"),
		[]byte(`"` + u("d83d") + u("de00") + `"`), []byte(`"A\/"`), []byte(`{"b":1,"a":2}`), []byte(`9007199254740991`),
		[]byte(`-9007199254740991`), []byte(`0`), []byte(`-1`), []byte(`[[1]]`), []byte(`[1,2]`),
		[]byte(`{"x":{"k":1,"k":1}}`), []byte(`"\u0000"`), []byte(`"\u001F"`), []byte(`"\x41"`), []byte(`'a'`),
		fromHex("227f22"), fromHex("221f22"), fromHex("22efbfbf22"), []byte(`+1`), fromHex("5b312c325d0c"),
		[]byte(`True`), []byte(`{"a":1,}`), []byte(`{a:1}`), []byte(`{"a":[true,null]}`),
		[]byte(strings.Repeat("[", 65) + strings.Repeat("]", 65)),
	}
	return seeds
}

func FuzzDecode(f *testing.F) {
	for _, s := range fuzzSeeds() {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		lim := DefaultLimits()
		v, err := Decode(data, lim)
		if err != nil {
			var de *DecodeError
			if !errors.As(err, &de) {
				t.Fatalf("error %v is not a DecodeError", err)
			}
			return
		}
		text := Canonical(v)
		again, err := Decode(text, lim)
		if err != nil {
			t.Fatalf("canonical text %q of %q rejected: %v", text, data, err)
		}
		if !Equal(v, again) || !bytes.Equal(Canonical(again), text) {
			t.Fatalf("canonical text %q of %q decodes to %q", text, data, Canonical(again))
		}
	})
}
