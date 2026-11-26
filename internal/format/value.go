// Package format implements the values, canonical text, strict decoder and
// document rules of the data format.
package format

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"
)

// Kind names one of the six kinds of value.
type Kind uint8

const (
	KindNull Kind = iota
	KindBool
	KindInt
	KindString
	KindList
	KindRecord
)

// MaxInt and MinInt bound the whole numbers of the format: 2^53 - 1 and its
// negative.
const (
	MaxInt = 1<<53 - 1
	MinInt = -MaxInt
)

// Value is one value of the data format. The zero Value is null. A Value is
// never changed after it is made.
type Value struct {
	kind Kind
	num  int64      // a boolean (0 or 1) or a whole number
	str  string     // a string, always valid UTF-8
	comp *composite // the items of a list or the fields of a record
}

// composite keeps lists and records out of line, so a Value stays small.
type composite struct {
	items  []Value
	fields []Field // in ascending key order, no key repeated
}

// Field is one field of a record.
type Field struct {
	Key   string
	Value Value
}

// Null gives the null value.
func Null() Value { return Value{} }

// Bool gives true or false.
func Bool(b bool) Value {
	v := Value{kind: KindBool}
	if b {
		v.num = 1
	}
	return v
}

// Int gives a whole number. It fails when n is outside MinInt..MaxInt.
func Int(n int64) (Value, error) {
	if n < MinInt || n > MaxInt {
		return Value{}, fmt.Errorf("whole number %d is outside the range of the format", n)
	}
	return Value{kind: KindInt, num: n}, nil
}

// MustInt is Int for constants in code and tests. It panics when n is out of
// range.
func MustInt(n int64) Value {
	v, err := Int(n)
	if err != nil {
		panic(err)
	}
	return v
}

// String gives a string. It fails when s is not valid UTF-8, which also
// excludes encoded surrogates.
func String(s string) (Value, error) {
	if !utf8.ValidString(s) {
		return Value{}, errors.New("string is not valid UTF-8")
	}
	return Value{kind: KindString, str: s}, nil
}

// MustString is String for constants in code and tests. It panics when s is
// not valid UTF-8.
func MustString(s string) Value {
	v, err := String(s)
	if err != nil {
		panic(err)
	}
	return v
}

// List gives a list of the items. It copies the slice.
func List(items []Value) Value {
	return Value{kind: KindList, comp: &composite{items: slices.Clone(items)}}
}

// Record gives a record of the fields, sorted by key. It copies the slice. It
// fails when a key is repeated or is not valid UTF-8.
func Record(fields []Field) (Value, error) {
	sorted := slices.Clone(fields)
	for _, f := range sorted {
		if !utf8.ValidString(f.Key) {
			return Value{}, errors.New("record key is not valid UTF-8")
		}
	}
	sortFields(sorted)
	for i := 1; i < len(sorted); i++ {
		if sorted[i].Key == sorted[i-1].Key {
			return Value{}, fmt.Errorf("record key %q is repeated", sorted[i].Key)
		}
	}
	return Value{kind: KindRecord, comp: &composite{fields: sorted}}, nil
}

// MustRecord is Record for constants in code and tests. It panics when a key
// is repeated or is not valid UTF-8.
func MustRecord(fields ...Field) Value {
	v, err := Record(fields)
	if err != nil {
		panic(err)
	}
	return v
}

// sortFields puts fields in canonical key order. Go string comparison is
// byte order of UTF-8, which is code point order.
func sortFields(fields []Field) {
	slices.SortFunc(fields, func(a, b Field) int { return strings.Compare(a.Key, b.Key) })
}

// Kind gives the kind of the value.
func (v Value) Kind() Kind { return v.kind }

// AsBool gives the boolean, and false as its second result when v is not a
// boolean.
func (v Value) AsBool() (bool, bool) {
	if v.kind != KindBool {
		return false, false
	}
	return v.num == 1, true
}

// AsInt gives the whole number, and false as its second result when v is not
// a whole number.
func (v Value) AsInt() (int64, bool) {
	if v.kind != KindInt {
		return 0, false
	}
	return v.num, true
}

// AsString gives the string, and false as its second result when v is not a
// string.
func (v Value) AsString() (string, bool) {
	if v.kind != KindString {
		return "", false
	}
	return v.str, true
}

// AsList gives the items of a list. The caller must not change the slice.
func (v Value) AsList() ([]Value, bool) {
	if v.kind != KindList {
		return nil, false
	}
	return v.comp.items, true
}

// AsRecord gives the fields of a record in ascending key order. The caller
// must not change the slice.
func (v Value) AsRecord() ([]Field, bool) {
	if v.kind != KindRecord {
		return nil, false
	}
	return v.comp.fields, true
}

// Get gives the value of the field with the key, when v is a record that has
// one.
func (v Value) Get(key string) (Value, bool) {
	if v.kind != KindRecord {
		return Value{}, false
	}
	fields := v.comp.fields
	i, found := slices.BinarySearchFunc(fields, key, func(f Field, k string) int { return strings.Compare(f.Key, k) })
	if !found {
		return Value{}, false
	}
	return fields[i].Value, true
}

// Equal reports whether a and b have the same canonical text. Every value
// has exactly one canonical text, so comparing the parts gives the same
// answer without writing the text.
func Equal(a, b Value) bool {
	if a.kind != b.kind {
		return false
	}
	switch a.kind {
	case KindNull:
		return true
	case KindBool, KindInt:
		return a.num == b.num
	case KindString:
		return a.str == b.str
	case KindList:
		x, y := a.comp.items, b.comp.items
		if len(x) != len(y) {
			return false
		}
		for i := range x {
			if !Equal(x[i], y[i]) {
				return false
			}
		}
		return true
	case KindRecord:
		x, y := a.comp.fields, b.comp.fields
		if len(x) != len(y) {
			return false
		}
		for i := range x {
			if x[i].Key != y[i].Key || !Equal(x[i].Value, y[i].Value) {
				return false
			}
		}
		return true
	}
	return false
}
