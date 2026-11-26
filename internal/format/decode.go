package format

import (
	"bytes"
	"fmt"
	"unicode/utf8"
)

// DecodeError is a rejection by the strict decoder. Rule names the rule of
// section 3 that the input breaks.
type DecodeError struct {
	Rule   string // "D1" to "D11"
	Offset int    // byte offset where the problem was seen
	Detail string
}

func (e *DecodeError) Error() string {
	return fmt.Sprintf("%s at byte %d: %s", e.Rule, e.Offset, e.Detail)
}

// Decode reads one value from data with the strict decoder of section 3. The
// error is a *DecodeError, or the error of lim.Check.
//
// The parser keeps its own stack instead of recursing, and it checks the
// depth and element limits as each value starts. So a hostile input is
// rejected before it can cost deep recursion or much memory.
func Decode(data []byte, lim Limits) (Value, error) {
	if err := lim.Check(); err != nil {
		return Value{}, err
	}
	if len(data) > lim.MaxBytes {
		return Value{}, &DecodeError{"D1", lim.MaxBytes, fmt.Sprintf("input has %d bytes, more than the limit of %d", len(data), lim.MaxBytes)}
	}
	if at := invalidUTF8(data); at >= 0 {
		return Value{}, &DecodeError{"D2", at, "input is not valid UTF-8"}
	}
	if bytes.HasPrefix(data, []byte{0xEF, 0xBB, 0xBF}) {
		return Value{}, &DecodeError{"D3", 0, "input starts with a byte-order mark"}
	}
	d := &decoder{data: data, lim: lim}
	return d.run()
}

// invalidUTF8 gives the offset of the first byte that is not part of valid
// UTF-8, or -1. Overlong forms, encoded surrogates and code points above
// U+10FFFF are not valid.
func invalidUTF8(data []byte) int {
	if utf8.Valid(data) {
		return -1
	}
	for i := 0; i < len(data); {
		r, size := utf8.DecodeRune(data[i:])
		if r == utf8.RuneError && size == 1 {
			return i
		}
		i += size
	}
	return -1
}

type decoder struct {
	data     []byte
	pos      int
	lim      Limits
	elements int
}

// frame is one list or record that is still open.
type frame struct {
	record bool
	items  []Value
	fields []Field
	key    string              // the key of the field whose value comes next
	seen   map[string]struct{} // the keys so far, once a record is large
}

// seenMapFrom is the number of fields after which a record looks up
// repeated keys in a map instead of a scan.
const seenMapFrom = 16

func (d *decoder) fail(rule string, at int, format string, args ...any) error {
	return &DecodeError{Rule: rule, Offset: at, Detail: fmt.Sprintf(format, args...)}
}

func (d *decoder) skipSpace() {
	for d.pos < len(d.data) {
		switch d.data[d.pos] {
		case ' ', '\t', '\n', '\r':
			d.pos++
		default:
			return
		}
	}
}

// count counts one more value against the element limit (D10).
func (d *decoder) count(at int) error {
	d.elements++
	if d.elements > d.lim.MaxElements {
		return d.fail("D10", at, "input holds more than %d values", d.lim.MaxElements)
	}
	return nil
}

func (d *decoder) run() (Value, error) {
	var stack []frame
	for {
		// A value starts here.
		d.skipSpace()
		if d.pos >= len(d.data) {
			return Value{}, d.fail("D4", d.pos, "a value is expected")
		}
		start := d.pos
		c := d.data[d.pos]
		var v Value
		switch {
		case c == '[' || c == '{':
			if err := d.count(start); err != nil {
				return Value{}, err
			}
			if len(stack)+1 > d.lim.MaxDepth {
				return Value{}, d.fail("D9", start, "nesting is deeper than %d", d.lim.MaxDepth)
			}
			d.pos++
			d.skipSpace()
			f := frame{record: c == '{'}
			if f.record && d.pos < len(d.data) && d.data[d.pos] == '}' {
				d.pos++
				v = Value{kind: KindRecord, comp: &composite{}}
				break
			}
			if !f.record && d.pos < len(d.data) && d.data[d.pos] == ']' {
				d.pos++
				v = Value{kind: KindList, comp: &composite{}}
				break
			}
			if f.record {
				if err := d.readKey(&f); err != nil {
					return Value{}, err
				}
			}
			stack = append(stack, f)
			continue
		case c == '"':
			s, err := d.readString()
			if err != nil {
				return Value{}, err
			}
			v = Value{kind: KindString, str: s}
		case c == '-' || (c >= '0' && c <= '9'):
			n, err := d.readNumber()
			if err != nil {
				return Value{}, err
			}
			v = Value{kind: KindInt, num: n}
		case c == 't' && bytes.HasPrefix(d.data[d.pos:], []byte("true")):
			d.pos += 4
			v = Bool(true)
		case c == 'f' && bytes.HasPrefix(d.data[d.pos:], []byte("false")):
			d.pos += 5
			v = Bool(false)
		case c == 'n' && bytes.HasPrefix(d.data[d.pos:], []byte("null")):
			d.pos += 4
		default:
			return Value{}, d.fail("D4", start, "a value is expected")
		}
		if c != '[' && c != '{' {
			if err := d.count(start); err != nil {
				return Value{}, err
			}
		}

		// The value v is complete. Add it to the open containers, and
		// close each one that ends here.
		for {
			if len(stack) == 0 {
				d.skipSpace()
				if d.pos < len(d.data) {
					return Value{}, d.fail("D11", d.pos, "only white space may follow the value")
				}
				return v, nil
			}
			top := &stack[len(stack)-1]
			if top.record {
				top.fields = append(top.fields, Field{Key: top.key, Value: v})
			} else {
				top.items = append(top.items, v)
			}
			d.skipSpace()
			if d.pos >= len(d.data) {
				return Value{}, d.fail("D4", d.pos, "the input ends inside a list or record")
			}
			next := d.data[d.pos]
			if next == ',' {
				d.pos++
				if top.record {
					d.skipSpace()
					if err := d.readKey(top); err != nil {
						return Value{}, err
					}
				}
				break
			}
			if top.record && next == '}' {
				d.pos++
				sortFields(top.fields)
				v = Value{kind: KindRecord, comp: &composite{fields: top.fields}}
			} else if !top.record && next == ']' {
				d.pos++
				v = Value{kind: KindList, comp: &composite{items: top.items}}
			} else {
				return Value{}, d.fail("D4", d.pos, "a comma or the end of the list or record is expected")
			}
			stack[len(stack)-1] = frame{}
			stack = stack[:len(stack)-1]
		}
	}
}

// readKey reads a key and the colon after it. It rejects a key that the
// record already has (D8). Keys are compared after their escapes are
// decoded.
func (d *decoder) readKey(f *frame) error {
	if d.pos >= len(d.data) || d.data[d.pos] != '"' {
		return d.fail("D4", d.pos, "a key is expected")
	}
	at := d.pos
	key, err := d.readString()
	if err != nil {
		return err
	}
	if f.seen != nil {
		if _, dup := f.seen[key]; dup {
			return d.fail("D8", at, "key %q is repeated", key)
		}
		f.seen[key] = struct{}{}
	} else {
		for _, fl := range f.fields {
			if fl.Key == key {
				return d.fail("D8", at, "key %q is repeated", key)
			}
		}
		if len(f.fields)+1 >= seenMapFrom {
			f.seen = make(map[string]struct{}, 2*seenMapFrom)
			for _, fl := range f.fields {
				f.seen[fl.Key] = struct{}{}
			}
			f.seen[key] = struct{}{}
		}
	}
	d.skipSpace()
	if d.pos >= len(d.data) || d.data[d.pos] != ':' {
		return d.fail("D4", d.pos, "a colon is expected after the key")
	}
	d.pos++
	f.key = key
	return nil
}

// readString reads a string that starts at the current double quote. The
// input is already known to be valid UTF-8, so raw bytes are copied as they
// are.
func (d *decoder) readString() (string, error) {
	d.pos++
	start := d.pos
	var buf []byte
	for {
		if d.pos >= len(d.data) {
			return "", d.fail("D4", d.pos, "the string is not closed")
		}
		c := d.data[d.pos]
		switch {
		case c == '"':
			var s string
			if buf == nil {
				s = string(d.data[start:d.pos])
			} else {
				s = string(append(buf, d.data[start:d.pos]...))
			}
			d.pos++
			return s, nil
		case c < 0x20:
			return "", d.fail("D4", d.pos, "a code point below U+0020 is inside a string")
		case c == '\\':
			buf = append(buf, d.data[start:d.pos]...)
			var err error
			buf, err = d.readEscape(buf)
			if err != nil {
				return "", err
			}
			start = d.pos
		default:
			d.pos++
		}
	}
}

// readEscape reads one escape that starts at the current backslash and
// appends what it stands for to buf.
func (d *decoder) readEscape(buf []byte) ([]byte, error) {
	at := d.pos
	if at+1 >= len(d.data) {
		return nil, d.fail("D4", at, "the escape is not complete")
	}
	switch e := d.data[at+1]; e {
	case '"', '\\', '/':
		d.pos += 2
		return append(buf, e), nil
	case 'b':
		d.pos += 2
		return append(buf, '\b'), nil
	case 'f':
		d.pos += 2
		return append(buf, '\f'), nil
	case 'n':
		d.pos += 2
		return append(buf, '\n'), nil
	case 'r':
		d.pos += 2
		return append(buf, '\r'), nil
	case 't':
		d.pos += 2
		return append(buf, '\t'), nil
	case 'u':
	default:
		return nil, d.fail("D4", at, "JSON does not define the escape \\%c", e)
	}
	r := d.hex4(at + 2)
	if r < 0 {
		return nil, d.fail("D4", at, "a \\u escape needs four hex digits")
	}
	d.pos = at + 6
	switch {
	case r >= 0xDC00 && r <= 0xDFFF:
		return nil, d.fail("D7", at, "a low surrogate does not follow a high one")
	case r >= 0xD800 && r <= 0xDBFF:
		// A low surrogate escape must follow at once.
		p := d.pos
		if p+1 >= len(d.data) || d.data[p] != '\\' || d.data[p+1] != 'u' {
			return nil, d.fail("D7", at, "a high surrogate is not followed by a low surrogate")
		}
		lo := d.hex4(p + 2)
		if lo < 0 {
			return nil, d.fail("D4", p, "a \\u escape needs four hex digits")
		}
		if lo < 0xDC00 || lo > 0xDFFF {
			return nil, d.fail("D7", at, "a high surrogate is not followed by a low surrogate")
		}
		d.pos = p + 6
		r = 0x10000 + (r-0xD800)<<10 + (lo - 0xDC00)
	}
	return utf8.AppendRune(buf, r), nil
}

// hex4 gives the value of four hex digits at offset at, or -1.
func (d *decoder) hex4(at int) rune {
	if at+4 > len(d.data) {
		return -1
	}
	var r rune
	for _, c := range d.data[at : at+4] {
		switch {
		case c >= '0' && c <= '9':
			r = r<<4 | rune(c-'0')
		case c >= 'a' && c <= 'f':
			r = r<<4 | rune(c-'a'+10)
		case c >= 'A' && c <= 'F':
			r = r<<4 | rune(c-'A'+10)
		default:
			return -1
		}
	}
	return r
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

// readNumber reads a number. A number that breaks the JSON grammar is D4. A
// number that JSON allows but this format does not, with a fraction, an
// exponent or the form -0, is D5. A number outside the range is D6. No
// number is ever built through a float.
func (d *decoder) readNumber() (int64, error) {
	start := d.pos
	neg := false
	if d.data[d.pos] == '-' {
		neg = true
		d.pos++
	}
	if d.pos >= len(d.data) || !isDigit(d.data[d.pos]) {
		return 0, d.fail("D4", d.pos, "a digit is expected")
	}
	digitsAt := d.pos
	if d.data[d.pos] == '0' {
		d.pos++
		if d.pos < len(d.data) && isDigit(d.data[d.pos]) {
			return 0, d.fail("D4", start, "a number has a leading zero")
		}
	} else {
		for d.pos < len(d.data) && isDigit(d.data[d.pos]) {
			d.pos++
		}
	}
	digits := d.data[digitsAt:d.pos]

	notWhole := false
	if d.pos < len(d.data) && d.data[d.pos] == '.' {
		d.pos++
		if d.pos >= len(d.data) || !isDigit(d.data[d.pos]) {
			return 0, d.fail("D4", d.pos, "a digit is expected after the decimal point")
		}
		for d.pos < len(d.data) && isDigit(d.data[d.pos]) {
			d.pos++
		}
		notWhole = true
	}
	if d.pos < len(d.data) && (d.data[d.pos] == 'e' || d.data[d.pos] == 'E') {
		d.pos++
		if d.pos < len(d.data) && (d.data[d.pos] == '+' || d.data[d.pos] == '-') {
			d.pos++
		}
		if d.pos >= len(d.data) || !isDigit(d.data[d.pos]) {
			return 0, d.fail("D4", d.pos, "a digit is expected in the exponent")
		}
		for d.pos < len(d.data) && isDigit(d.data[d.pos]) {
			d.pos++
		}
		notWhole = true
	}
	if notWhole {
		return 0, d.fail("D5", start, "a number has a fraction or an exponent")
	}
	if neg && len(digits) == 1 && digits[0] == '0' {
		return 0, d.fail("D5", start, "-0 is not a number of the format")
	}
	// MaxInt has 16 digits, so a number with more is out of range.
	if len(digits) > 16 {
		return 0, d.fail("D6", start, "a number is outside the range of the format")
	}
	var n int64
	for _, c := range digits {
		n = n*10 + int64(c-'0')
	}
	if n > MaxInt {
		return 0, d.fail("D6", start, "a number is outside the range of the format")
	}
	if neg {
		n = -n
	}
	return n, nil
}
