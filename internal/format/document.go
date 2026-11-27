package format

import (
	"fmt"
	"slices"
)

// DocError is a rejection of a document by a rule of section 4. Path says
// where in the document the problem is.
type DocError struct {
	Rule   string // "S1" to "S6"
	Path   string // where in the document, such as "clauses[2].name"
	Detail string
}

func (e *DocError) Error() string {
	if e.Path == "" {
		return fmt.Sprintf("%s: %s", e.Rule, e.Detail)
	}
	return fmt.Sprintf("%s at %s: %s", e.Rule, e.Path, e.Detail)
}

func docError(rule, path, format string, args ...any) *DocError {
	return &DocError{Rule: rule, Path: path, Detail: fmt.Sprintf(format, args...)}
}

// joinPath gives the path of the field key inside the record at path.
func joinPath(path, key string) string {
	if path == "" {
		return key
	}
	return path + "." + key
}

// Fields gives strict access to one record: exactly the named fields must be
// present.
type Fields struct {
	rec  Value
	path string
}

// ReadRecord checks that v is a record (S1) with exactly the named fields:
// none other (S4) and none missing (S5). Path is where v is in its document.
func ReadRecord(v Value, path string, names ...string) (*Fields, error) {
	fields, ok := v.AsRecord()
	if !ok {
		return nil, docError("S1", path, "a record is expected")
	}
	for _, f := range fields {
		if !slices.Contains(names, f.Key) {
			return nil, docError("S4", joinPath(path, f.Key), "the field %q is not defined here", f.Key)
		}
	}
	for _, name := range names {
		if _, ok := v.Get(name); !ok {
			return nil, docError("S5", joinPath(path, name), "the field %q is missing", name)
		}
	}
	return &Fields{rec: v, path: path}, nil
}

// CheckDocumentType checks the rules S1 to S3 for a document of the type
// wantType, and nothing else. The other fields are not looked at.
func CheckDocumentType(v Value, wantType string) error {
	if v.Kind() != KindRecord {
		return docError("S1", "", "a document is a record")
	}
	format, ok := v.Get("format")
	if !ok {
		return docError("S2", "format", "the field \"format\" is missing")
	}
	if n, isInt := format.AsInt(); !isInt || n != 1 {
		return docError("S2", "format", "the format is not the number 1")
	}
	typ, ok := v.Get("type")
	if !ok {
		return docError("S3", "type", "the field \"type\" is missing")
	}
	s, isString := typ.AsString()
	if !isString {
		return docError("S3", "type", "the type is not a string")
	}
	if s != wantType {
		return docError("S3", "type", "the type is %q, not %q", s, wantType)
	}
	return nil
}

// ReadDocument checks the rules S1 to S3 for a document of the type
// wantType, then S4 and S5 for its fields. Names lists the fields of the
// type other than "format" and "type".
func ReadDocument(v Value, wantType string, names ...string) (*Fields, error) {
	if err := CheckDocumentType(v, wantType); err != nil {
		return nil, err
	}
	all := append([]string{"format", "type"}, names...)
	return ReadRecord(v, "", all...)
}

// Value gives the value of the named field. It is null for a name that the
// record was not read with.
func (f *Fields) Value(name string) Value {
	v, _ := f.rec.Get(name)
	return v
}

// Path gives the path of the named field.
func (f *Fields) Path(name string) string {
	return joinPath(f.path, name)
}

func (f *Fields) wrongKind(name, want string) error {
	return docError("S6", f.Path(name), "the field %q is not %s", name, want)
}

// String gives the field as a string.
func (f *Fields) String(name string) (string, error) {
	s, ok := f.Value(name).AsString()
	if !ok {
		return "", f.wrongKind(name, "a string")
	}
	return s, nil
}

// Int gives the field as a whole number.
func (f *Fields) Int(name string) (int64, error) {
	n, ok := f.Value(name).AsInt()
	if !ok {
		return 0, f.wrongKind(name, "a whole number")
	}
	return n, nil
}

// Count gives a count as an int. The build fails here on a platform where an
// int cannot hold every whole number of the format, so no count is cut short.
const _ int = MaxInt

// Count gives the field as a count: a whole number of 0 or more.
func (f *Fields) Count(name string) (int, error) {
	n, ok := f.Value(name).AsInt()
	if !ok || n < 0 {
		return 0, f.wrongKind(name, "a whole number of 0 or more")
	}
	return int(n), nil
}

// Hash gives the field as a hash.
func (f *Fields) Hash(name string) (string, error) {
	s, ok := f.Value(name).AsString()
	if !ok || !IsHash(s) {
		return "", f.wrongKind(name, "a hash")
	}
	return s, nil
}

// Name gives the field as a name (section 4).
func (f *Fields) Name(name string) (string, error) {
	s, ok := f.Value(name).AsString()
	if !ok || !IsName(s) {
		return "", f.wrongKind(name, "a name of 1 to 64 printable ASCII characters without a space at either end")
	}
	return s, nil
}

// List gives the field as a list. The caller must not change the slice.
func (f *Fields) List(name string) ([]Value, error) {
	items, ok := f.Value(name).AsList()
	if !ok {
		return nil, f.wrongKind(name, "a list")
	}
	return items, nil
}

// Bits gives the field as bits of exactly the given length.
func (f *Fields) Bits(name string, length int) (Bits, error) {
	s, ok := f.Value(name).AsString()
	if !ok {
		return Bits{}, f.wrongKind(name, "a string of bits")
	}
	b, err := ParseBits(s)
	if err != nil {
		return Bits{}, f.wrongKind(name, "a string of only 0 and 1")
	}
	if b.Len() != length {
		return Bits{}, docError("S6", f.Path(name), "the field %q has %d bits, not %d", name, b.Len(), length)
	}
	return b, nil
}

// IsName reports whether s is a name: 1 to 64 printable ASCII characters
// that neither start nor end with a space.
func IsName(s string) bool {
	return len(s) >= 1 && len(s) <= 64 && IsPrintableASCII(s) && s[0] != ' ' && s[len(s)-1] != ' '
}

// IsPrintableASCII reports whether every code point of s is from U+0020 to
// U+007E.
func IsPrintableASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] > 0x7E {
			return false
		}
	}
	return true
}

// IsTaskValue reports whether every string and every record key in v uses
// only printable ASCII (section 1).
func IsTaskValue(v Value) bool {
	switch v.Kind() {
	case KindString:
		return IsPrintableASCII(v.str)
	case KindList:
		for _, item := range v.comp.items {
			if !IsTaskValue(item) {
				return false
			}
		}
	case KindRecord:
		for _, f := range v.comp.fields {
			if !IsPrintableASCII(f.Key) || !IsTaskValue(f.Value) {
				return false
			}
		}
	}
	return true
}
