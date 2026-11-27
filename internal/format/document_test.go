package format

import (
	"errors"
	"strings"
	"testing"
)

func mustDecode(t *testing.T, text string) Value {
	t.Helper()
	v, err := Decode([]byte(text), DefaultLimits())
	if err != nil {
		t.Fatalf("decode %q: %v", text, err)
	}
	return v
}

// expectDocError checks that err is a *DocError with the rule, and with the
// path when path is not "-".
func expectDocError(t *testing.T, err error, rule, path string) {
	t.Helper()
	var de *DocError
	if !errors.As(err, &de) {
		t.Fatalf("error %v is not a DocError, want %s", err, rule)
	}
	if de.Rule != rule {
		t.Fatalf("rule %s (%v), want %s", de.Rule, err, rule)
	}
	if path != "-" && de.Path != path {
		t.Fatalf("path %q (%v), want %q", de.Path, err, path)
	}
	if !strings.HasPrefix(de.Error(), rule) {
		t.Fatalf("message %q does not start with the rule", de.Error())
	}
}

func TestReadDocumentRules(t *testing.T) {
	tests := []struct {
		name  string
		text  string
		names []string
		rule  string
		path  string
	}{
		{"a list", `[]`, nil, "S1", ""},
		{"format missing", `{"type":"x"}`, nil, "S2", "format"},
		{"format 2", `{"format":2,"type":"x"}`, nil, "S2", "format"},
		{"format a string", `{"format":"1","type":"x"}`, nil, "S2", "format"},
		{"type missing", `{"format":1}`, nil, "S3", "type"},
		{"type a number", `{"format":1,"type":7}`, nil, "S3", "type"},
		{"type y", `{"format":1,"type":"y"}`, nil, "S3", "type"},
		{"field not defined", `{"format":1,"type":"x","a":1,"b":2}`, []string{"a"}, "S4", "b"},
		{"field missing", `{"format":1,"type":"x","a":1,"b":2}`, []string{"a", "b", "c"}, "S5", "c"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := ReadDocument(mustDecode(t, tt.text), "x", tt.names...)
			expectDocError(t, err, tt.rule, tt.path)
		})
	}
}

func TestCheckDocumentType(t *testing.T) {
	tests := []struct {
		name string
		text string
		rule string
	}{
		{"a value that is not a record", `[]`, "S1"},
		{"format missing", `{"type":"x"}`, "S2"},
		{"format 2", `{"format":2,"type":"x"}`, "S2"},
		{"type missing", `{"format":1}`, "S3"},
		{"type a number", `{"format":1,"type":7}`, "S3"},
		{"another type", `{"format":1,"type":"y"}`, "S3"},
		{"a right document with fields that the type does not define", `{"format":1,"type":"x","a":1,"b":2}`, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := CheckDocumentType(mustDecode(t, tt.text), "x")
			if tt.rule == "" {
				if err != nil {
					t.Fatalf("error %v", err)
				}
				return
			}
			expectDocError(t, err, tt.rule, "-")
		})
	}
}

func TestReadDocumentAccepted(t *testing.T) {
	f, err := ReadDocument(mustDecode(t, `{"type":"x","a":"s","format":1}`), "x", "a")
	if err != nil {
		t.Fatal(err)
	}
	if s, err := f.String("a"); err != nil || s != "s" {
		t.Fatalf("String gives %q, %v", s, err)
	}
	if f.Path("a") != "a" {
		t.Fatalf("path %q", f.Path("a"))
	}
}

func TestReadRecord(t *testing.T) {
	_, err := ReadRecord(mustDecode(t, `{"a":1}`), "clauses[2]", "a", "b")
	expectDocError(t, err, "S5", "clauses[2].b")

	_, err = ReadRecord(mustDecode(t, `{"a":1,"z":2}`), "clauses[2]", "a")
	expectDocError(t, err, "S4", "clauses[2].z")

	_, err = ReadRecord(mustDecode(t, `"a"`), "clauses[2]", "a")
	expectDocError(t, err, "S1", "clauses[2]")

	f, err := ReadRecord(mustDecode(t, `{"a":1}`), "clauses[2]", "a")
	if err != nil {
		t.Fatal(err)
	}
	if f.Path("a") != "clauses[2].a" {
		t.Fatalf("path %q", f.Path("a"))
	}
	if !Equal(f.Value("a"), MustInt(1)) {
		t.Fatal("Value of a")
	}
}

const hex64 = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func TestFieldsKinds(t *testing.T) {
	text := `{"int":5,"neg":-1,"str":"s","big":2147483648,"max":2147483647,` +
		`"h63":"` + hex64[:63] + `","hup":"` + strings.ToUpper(hex64[:1]) + hex64[1:63] + `A",` +
		`"h64":"` + hex64 + `","empty":"","long":"` + strings.Repeat("a", 65) + `","space":" a",` +
		`"trail":"a ","accent":"caf` + "\xc3\xa9" + `","name":"same IDs","n64":"` + strings.Repeat("a", 64) + `",` +
		`"bits":"0102","bits2":"01","bits3":"011","list":[1],"rec":{}}`
	v := mustDecode(t, text)
	fields, _ := v.AsRecord()
	var names []string
	for _, f := range fields {
		names = append(names, f.Key)
	}
	f, err := ReadRecord(v, "", names...)
	if err != nil {
		t.Fatal(err)
	}

	bad := []struct {
		name string
		call func() error
	}{
		{"String on a whole number", func() error { _, err := f.String("int"); return err }},
		{"Int on a string", func() error { _, err := f.Int("str"); return err }},
		{"Count on -1", func() error { _, err := f.Count("neg"); return err }},
		{"Count on a string", func() error { _, err := f.Count("str"); return err }},
		{"Hash on 63 hex digits", func() error { _, err := f.Hash("h63"); return err }},
		{"Hash with an uppercase letter", func() error { _, err := f.Hash("hup"); return err }},
		{"Hash on a whole number", func() error { _, err := f.Hash("int"); return err }},
		{"Name on the empty string", func() error { _, err := f.Name("empty"); return err }},
		{"Name of 65 characters", func() error { _, err := f.Name("long"); return err }},
		{"Name that starts with a space", func() error { _, err := f.Name("space"); return err }},
		{"Name that ends with a space", func() error { _, err := f.Name("trail"); return err }},
		{"Name with U+00E9", func() error { _, err := f.Name("accent"); return err }},
		{"Bits on 0102", func() error { _, err := f.Bits("bits", 4); return err }},
		{"Bits on 01 when 3 are wanted", func() error { _, err := f.Bits("bits2", 3); return err }},
		{"Bits on a whole number", func() error { _, err := f.Bits("int", 1); return err }},
		{"List on a record", func() error { _, err := f.List("rec"); return err }},
	}
	for _, tt := range bad {
		t.Run(tt.name, func(t *testing.T) {
			expectDocError(t, tt.call(), "S6", "-")
		})
	}

	if n, err := f.Int("neg"); err != nil || n != -1 {
		t.Errorf("Int gives %d, %v", n, err)
	}
	if n, err := f.Count("max"); err != nil || n != 2147483647 {
		t.Errorf("Count gives %d, %v", n, err)
	}
	if h, err := f.Hash("h64"); err != nil || h != hex64 {
		t.Errorf("Hash gives %q, %v", h, err)
	}
	if s, err := f.Name("name"); err != nil || s != "same IDs" {
		t.Errorf("Name gives %q, %v", s, err)
	}
	if s, err := f.Name("n64"); err != nil || len(s) != 64 {
		t.Errorf("Name of 64 characters gives %v", err)
	}
	if b, err := f.Bits("bits3", 3); err != nil || b.String() != "011" {
		t.Errorf("Bits gives %v, %v", b, err)
	}
	if l, err := f.List("list"); err != nil || len(l) != 1 {
		t.Errorf("List gives %v, %v", l, err)
	}
	_, err = f.Count("neg")
	expectDocError(t, err, "S6", "neg")
}

func TestFieldsCount(t *testing.T) {
	v := mustDecode(t, `{"zero":0,"a":2147483647,"b":2147483648,"top":9007199254740991,"neg":-1,"yes":true,"str":"1"}`)
	f, err := ReadRecord(v, "", "zero", "a", "b", "top", "neg", "yes", "str")
	if err != nil {
		t.Fatal(err)
	}
	accepted := []struct {
		name string
		want int
	}{
		{"zero", 0},
		{"a", 2147483647},
		{"b", 2147483648},
		{"top", 9007199254740991},
	}
	for _, tt := range accepted {
		if n, err := f.Count(tt.name); err != nil || n != tt.want {
			t.Errorf("Count(%s) gives %d, %v, want %d", tt.name, n, err, tt.want)
		}
	}
	for _, name := range []string{"neg", "yes", "str"} {
		_, err := f.Count(name)
		expectDocError(t, err, "S6", name)
	}
}

func TestIsName(t *testing.T) {
	tests := []struct {
		s    string
		want bool
	}{
		{"same IDs", true},
		{"a", true},
		{strings.Repeat("x", 64), true},
		{"", false},
		{strings.Repeat("x", 65), false},
		{" a", false},
		{"a ", false},
		{"caf\xc3\xa9", false},
		{"a\tb", false},
	}
	for _, tt := range tests {
		if got := IsName(tt.s); got != tt.want {
			t.Errorf("IsName(%q) is %v, want %v", tt.s, got, tt.want)
		}
	}
}

func TestIsPrintableASCII(t *testing.T) {
	tests := []struct {
		s    string
		want bool
	}{
		{"", true},
		{" ~A b", true},
		{"\x7f", false},
		{"\x1f", false},
		{"\xc3\xa9", false},
	}
	for _, tt := range tests {
		if got := IsPrintableASCII(tt.s); got != tt.want {
			t.Errorf("IsPrintableASCII(%q) is %v, want %v", tt.s, got, tt.want)
		}
	}
}

func TestIsTaskValue(t *testing.T) {
	tests := []struct {
		name string
		v    Value
		want bool
	}{
		{"a list that holds a record with the key U+00E9", List([]Value{MustRecord(Field{"\xc3\xa9", Null()})}), false},
		{"a string with U+007F", MustString("a\x7f"), false},
		{"the string A b~", MustString("A b~"), true},
		{"a record with a value that is not printable", MustRecord(Field{"k", MustString("\n")}), false},
		{"scalars and containers", List([]Value{Null(), Bool(true), MustInt(3), MustRecord(Field{"k", List(nil)})}), true},
	}
	for _, tt := range tests {
		if got := IsTaskValue(tt.v); got != tt.want {
			t.Errorf("%s: IsTaskValue is %v, want %v", tt.name, got, tt.want)
		}
	}
}
