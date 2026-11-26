package format

import "strconv"

// OutcomeKind is one of the four kinds of outcome (section 6).
type OutcomeKind uint8

const (
	OutcomeValue OutcomeKind = iota
	OutcomeError
	OutcomeFault
	OutcomeLimit
)

// Outcome is the outcome of a function for one case. Value is used only for
// OutcomeValue.
type Outcome struct {
	Kind  OutcomeKind
	Value Value
}

// ParseOutcome reads an outcome record of a function. The canonical text of
// its value must fit in maxValueBytes. The error is a *DocError.
func ParseOutcome(v Value, path string, maxValueBytes int) (Outcome, error) {
	if v.Kind() != KindRecord {
		return Outcome{}, docError("S1", path, "an outcome is a record")
	}
	kindValue, ok := v.Get("kind")
	if !ok {
		return Outcome{}, docError("S5", joinPath(path, "kind"), "the field \"kind\" is missing")
	}
	kind, ok := kindValue.AsString()
	if !ok {
		return Outcome{}, docError("S6", joinPath(path, "kind"), "the field \"kind\" is not a string")
	}
	var o Outcome
	switch kind {
	case "value":
		f, err := ReadRecord(v, path, "kind", "value")
		if err != nil {
			return Outcome{}, err
		}
		o.Kind, o.Value = OutcomeValue, f.Value("value")
		if !valueSizeWithin(o.Value, maxValueBytes) {
			return Outcome{}, docError("S6", f.Path("value"), "the value is larger than the value size limit of %d bytes", maxValueBytes)
		}
		return o, nil
	case "error":
		o.Kind = OutcomeError
	case "fault":
		o.Kind = OutcomeFault
	case "limit":
		o.Kind = OutcomeLimit
	default:
		return Outcome{}, docError("S6", joinPath(path, "kind"), "the kind is not one of value, error, fault and limit")
	}
	if _, err := ReadRecord(v, path, "kind"); err != nil {
		return Outcome{}, err
	}
	return o, nil
}

// Record gives the outcome as the record of section 6.
func (o Outcome) Record() Value {
	switch o.Kind {
	case OutcomeValue:
		return MustRecord(Field{"kind", MustString("value")}, Field{"value", o.Value})
	case OutcomeError:
		return MustRecord(Field{"kind", MustString("error")})
	case OutcomeFault:
		return MustRecord(Field{"kind", MustString("fault")})
	}
	return MustRecord(Field{"kind", MustString("limit")})
}

// valueSizeWithin reports whether the canonical text of v has at most limit
// bytes. It counts without writing the text and stops once the count passes
// the limit.
func valueSizeWithin(v Value, limit int) bool {
	_, ok := sizeUpTo(v, limit)
	return ok
}

// sizeUpTo gives the size of the canonical text of v, and false as soon as
// the size passes room.
func sizeUpTo(v Value, room int) (int, bool) {
	n := 0
	switch v.kind {
	case KindNull, KindBool:
		n = len(string(AppendCanonical(nil, v)))
	case KindInt:
		n = len(strconv.FormatInt(v.num, 10))
	case KindString:
		n = stringSize(v.str)
	case KindList:
		n = 1 + max(len(v.comp.items), 1)
		for _, item := range v.comp.items {
			if n > room {
				return 0, false
			}
			m, ok := sizeUpTo(item, room-n)
			if !ok {
				return 0, false
			}
			n += m
		}
	case KindRecord:
		n = 1 + max(len(v.comp.fields), 1)
		for _, f := range v.comp.fields {
			n += stringSize(f.Key) + 1
			if n > room {
				return 0, false
			}
			m, ok := sizeUpTo(f.Value, room-n)
			if !ok {
				return 0, false
			}
			n += m
		}
	}
	if n > room {
		return 0, false
	}
	return n, true
}

// stringSize gives the size of the canonical text of the string s.
func stringSize(s string) int {
	n := 2
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '"' || c == '\\' || c == '\b' || c == '\t' || c == '\n' || c == '\f' || c == '\r':
			n += 2
		case c < 0x20:
			n += 6
		default:
			n++
		}
	}
	return n
}
