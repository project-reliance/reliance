package format

import "testing"

func TestIntRange(t *testing.T) {
	tests := []struct {
		name string
		n    int64
		ok   bool
	}{
		{"MaxInt", MaxInt, true},
		{"MinInt", MinInt, true},
		{"zero", 0, true},
		{"MaxInt + 1", MaxInt + 1, false},
		{"MinInt - 1", MinInt - 1, false},
	}
	for _, tt := range tests {
		v, err := Int(tt.n)
		if tt.ok {
			if err != nil {
				t.Errorf("%s: unexpected error %v", tt.name, err)
				continue
			}
			if n, ok := v.AsInt(); !ok || n != tt.n {
				t.Errorf("%s: AsInt gives %d, %v", tt.name, n, ok)
			}
		} else if err == nil {
			t.Errorf("%s: no error", tt.name)
		}
	}
}

func TestStringRejectsInvalidUTF8(t *testing.T) {
	tests := []struct {
		name string
		s    string
	}{
		{"the byte ff", "\xff"},
		{"an encoded surrogate", "\xed\xa0\x80"},
	}
	for _, tt := range tests {
		if _, err := String(tt.s); err == nil {
			t.Errorf("%s: no error", tt.name)
		}
	}
	if _, err := String("é\U0001F600"); err != nil {
		t.Errorf("valid UTF-8 rejected: %v", err)
	}
}

func TestRecordErrors(t *testing.T) {
	if _, err := Record([]Field{{"a", MustInt(1)}, {"a", MustInt(2)}}); err == nil {
		t.Error("a repeated key gives no error")
	}
	if _, err := Record([]Field{{"\xff", MustInt(1)}}); err == nil {
		t.Error("a key that is not valid UTF-8 gives no error")
	}
}

func TestRecordCopiesAndSorts(t *testing.T) {
	in := []Field{{"b", MustInt(1)}, {"a", MustInt(2)}}
	v, err := Record(in)
	if err != nil {
		t.Fatal(err)
	}
	if in[0].Key != "b" {
		t.Fatal("Record changed the slice it was given")
	}
	in[0].Key = "z"
	if got := string(Canonical(v)); got != `{"a":2,"b":1}` {
		t.Fatalf("canonical text %q", got)
	}
}

func TestListCopies(t *testing.T) {
	in := []Value{MustInt(1)}
	v := List(in)
	in[0] = MustInt(2)
	if got := string(Canonical(v)); got != `[1]` {
		t.Fatalf("canonical text %q", got)
	}
}

func TestAccessors(t *testing.T) {
	if Null().Kind() != KindNull || (Value{}).Kind() != KindNull {
		t.Error("null kind")
	}
	if b, ok := Bool(true).AsBool(); !ok || !b {
		t.Error("AsBool")
	}
	if _, ok := MustInt(1).AsBool(); ok {
		t.Error("a whole number is a boolean")
	}
	if _, ok := Bool(true).AsInt(); ok {
		t.Error("true is a whole number")
	}
	if s, ok := MustString("x").AsString(); !ok || s != "x" {
		t.Error("AsString")
	}
	if items, ok := List(nil).AsList(); !ok || len(items) != 0 {
		t.Error("AsList of the empty list")
	}
	if _, ok := MustRecord().AsList(); ok {
		t.Error("a record is a list")
	}
	r := MustRecord(Field{"b", MustInt(2)}, Field{"a", MustInt(1)})
	if r.Kind() != KindRecord {
		t.Error("record kind")
	}
	if v, ok := r.Get("b"); !ok || !Equal(v, MustInt(2)) {
		t.Error("Get b")
	}
	if _, ok := r.Get("c"); ok {
		t.Error("Get c")
	}
	if _, ok := MustInt(1).Get("a"); ok {
		t.Error("Get on a whole number")
	}
	if _, ok := MustInt(1).AsRecord(); ok {
		t.Error("a whole number is a record")
	}
}

func TestEqual(t *testing.T) {
	tests := []struct {
		name string
		a, b Value
		want bool
	}{
		{"1 and true", MustInt(1), Bool(true), false},
		{"empty list and empty record", List(nil), MustRecord(), false},
		{"records with fields in different orders",
			MustRecord(Field{"a", MustInt(1)}, Field{"b", List([]Value{Null()})}),
			MustRecord(Field{"b", List([]Value{Null()})}, Field{"a", MustInt(1)}),
			true},
		{"null and the zero value", Null(), Value{}, true},
		{"different strings", MustString("a"), MustString("b"), false},
		{"lists of different lengths", List([]Value{MustInt(1)}), List(nil), false},
		{"records with different keys", MustRecord(Field{"a", Null()}), MustRecord(Field{"b", Null()}), false},
	}
	for _, tt := range tests {
		if got := Equal(tt.a, tt.b); got != tt.want {
			t.Errorf("%s: Equal is %v, want %v", tt.name, got, tt.want)
		}
	}
}
