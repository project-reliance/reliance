// Package scope reads scope descriptions (section 5 of the data format) and
// gives the count, the listing order and the index of their values.
package scope

import (
	"fmt"
	"strconv"

	"reliance/internal/format"
)

// form is the kind of a scope description.
type form uint8

const (
	formValues form = iota + 1
	formBool
	formInt
	formString
	formList
	formTuple
	formRecord
)

// Desc is one scope description that passed every rule of section 5.
type Desc struct {
	form  form
	value format.Value

	// values
	values  []format.Value
	indexOf map[string]uint64 // canonical text of a listed value to its index

	// int
	min, max int64

	// string
	alphabet string
	position [128]uint8 // 1 plus the position in the alphabet, or 0 when absent

	// string and list
	minLen, maxLen uint64
	item           *Desc

	// tuple items, or record field descriptions in ascending key order
	parts []*Desc
	keys  []string // record keys in ascending order

	// Computed once when the description is parsed. A value of saturated
	// stands for that number or more.
	count       uint64
	largestSize uint64
}

func docError(rule, path, detail string, args ...any) *format.DocError {
	return &format.DocError{Rule: rule, Path: path, Detail: fmt.Sprintf(detail, args...)}
}

func joinPath(path, key string) string {
	if path == "" {
		return key
	}
	return path + "." + key
}

func itemPath(path string, i int) string {
	return path + "[" + strconv.Itoa(i) + "]"
}

// Parse checks a scope description against the rules of section 5. Path is
// where v is in its document. The error is a *format.DocError.
func Parse(v format.Value, path string) (*Desc, error) {
	if v.Kind() != format.KindRecord {
		return nil, docError("S1", path, "a scope description is a record")
	}
	// A description holds only task values.
	if at, ok := firstOutsideTask(v, path); ok {
		return nil, docError("S6", at, "a string holds a character outside printable ASCII")
	}
	return parse(v, path)
}

// firstOutsideTask gives the path of the first string or key in v that uses
// a character outside U+0020 to U+007E.
func firstOutsideTask(v format.Value, path string) (string, bool) {
	switch v.Kind() {
	case format.KindString:
		s, _ := v.AsString()
		if !format.IsPrintableASCII(s) {
			return path, true
		}
	case format.KindList:
		items, _ := v.AsList()
		for i, item := range items {
			if at, ok := firstOutsideTask(item, itemPath(path, i)); ok {
				return at, true
			}
		}
	case format.KindRecord:
		fields, _ := v.AsRecord()
		for _, f := range fields {
			if !format.IsPrintableASCII(f.Key) {
				return joinPath(path, f.Key), true
			}
			if at, ok := firstOutsideTask(f.Value, joinPath(path, f.Key)); ok {
				return at, true
			}
		}
	}
	return "", false
}

func parse(v format.Value, path string) (*Desc, error) {
	if v.Kind() != format.KindRecord {
		return nil, docError("S1", path, "a scope description is a record")
	}
	formValue, ok := v.Get("form")
	if !ok {
		return nil, docError("S5", joinPath(path, "form"), "the field \"form\" is missing")
	}
	name, ok := formValue.AsString()
	if !ok {
		return nil, docError("S6", joinPath(path, "form"), "the field \"form\" is not a string")
	}
	d := &Desc{value: v}
	var err error
	switch name {
	case "values":
		err = d.parseValues(v, path)
	case "bool":
		d.form = formBool
		_, err = format.ReadRecord(v, path, "form")
	case "int":
		err = d.parseInt(v, path)
	case "string":
		err = d.parseString(v, path)
	case "list":
		err = d.parseList(v, path)
	case "tuple":
		err = d.parseTuple(v, path)
	case "record":
		err = d.parseRecord(v, path)
	default:
		return nil, docError("S6", joinPath(path, "form"), "%q is not a form of scope description", name)
	}
	if err != nil {
		return nil, err
	}
	d.count = d.computeCount()
	d.largestSize = d.computeLargestSize()
	return d, nil
}

func (d *Desc) parseValues(v format.Value, path string) error {
	d.form = formValues
	f, err := format.ReadRecord(v, path, "form", "values")
	if err != nil {
		return err
	}
	values, err := f.List("values")
	if err != nil {
		return err
	}
	if len(values) == 0 {
		return docError("S6", f.Path("values"), "the list of values is empty")
	}
	d.values = values
	d.indexOf = make(map[string]uint64, len(values))
	for i, value := range values {
		key := string(format.Canonical(value))
		if _, dup := d.indexOf[key]; dup {
			return docError("S6", itemPath(f.Path("values"), i), "the value %s is listed twice", key)
		}
		d.indexOf[key] = uint64(i)
	}
	return nil
}

func (d *Desc) parseInt(v format.Value, path string) error {
	d.form = formInt
	f, err := format.ReadRecord(v, path, "form", "min", "max")
	if err != nil {
		return err
	}
	if d.min, err = f.Int("min"); err != nil {
		return err
	}
	if d.max, err = f.Int("max"); err != nil {
		return err
	}
	if d.min > d.max {
		return docError("S6", f.Path("max"), "max %d is less than min %d", d.max, d.min)
	}
	return nil
}

// readLengths reads min_len and max_len, with min_len at most max_len.
func (d *Desc) readLengths(f *format.Fields) error {
	minLen, err := f.Count("min_len")
	if err != nil {
		return err
	}
	maxLen, err := f.Count("max_len")
	if err != nil {
		return err
	}
	if minLen > maxLen {
		return docError("S6", f.Path("max_len"), "max_len %d is less than min_len %d", maxLen, minLen)
	}
	d.minLen, d.maxLen = uint64(minLen), uint64(maxLen)
	return nil
}

func (d *Desc) parseString(v format.Value, path string) error {
	d.form = formString
	f, err := format.ReadRecord(v, path, "form", "alphabet", "min_len", "max_len")
	if err != nil {
		return err
	}
	alphabet, err := f.String("alphabet")
	if err != nil {
		return err
	}
	if len(alphabet) < 1 || len(alphabet) > 95 || !format.IsPrintableASCII(alphabet) {
		return docError("S6", f.Path("alphabet"), "the alphabet is not 1 to 95 printable ASCII characters")
	}
	for i := 0; i < len(alphabet); i++ {
		c := alphabet[i]
		if d.position[c] != 0 {
			return docError("S6", f.Path("alphabet"), "the character %q is in the alphabet twice", c)
		}
		d.position[c] = uint8(i + 1)
	}
	d.alphabet = alphabet
	return d.readLengths(f)
}

func (d *Desc) parseList(v format.Value, path string) error {
	d.form = formList
	f, err := format.ReadRecord(v, path, "form", "item", "min_len", "max_len")
	if err != nil {
		return err
	}
	if d.item, err = parse(f.Value("item"), f.Path("item")); err != nil {
		return err
	}
	return d.readLengths(f)
}

func (d *Desc) parseTuple(v format.Value, path string) error {
	d.form = formTuple
	f, err := format.ReadRecord(v, path, "form", "items")
	if err != nil {
		return err
	}
	items, err := f.List("items")
	if err != nil {
		return err
	}
	if len(items) == 0 {
		return docError("S6", f.Path("items"), "the list of items is empty")
	}
	for i, item := range items {
		part, err := parse(item, itemPath(f.Path("items"), i))
		if err != nil {
			return err
		}
		d.parts = append(d.parts, part)
	}
	return nil
}

func (d *Desc) parseRecord(v format.Value, path string) error {
	d.form = formRecord
	f, err := format.ReadRecord(v, path, "form", "fields")
	if err != nil {
		return err
	}
	fields, ok := f.Value("fields").AsRecord()
	if !ok {
		return docError("S6", f.Path("fields"), "the field \"fields\" is not a record")
	}
	if len(fields) == 0 {
		return docError("S6", f.Path("fields"), "the record of fields is empty")
	}
	// The fields of a record value are already in ascending key order.
	for _, field := range fields {
		at := joinPath(f.Path("fields"), field.Key)
		if !format.IsName(field.Key) {
			return docError("S6", at, "the key %q is not a name", field.Key)
		}
		part, err := parse(field.Value, at)
		if err != nil {
			return err
		}
		d.keys = append(d.keys, field.Key)
		d.parts = append(d.parts, part)
	}
	return nil
}

// Value gives the description as it was parsed.
func (d *Desc) Value() format.Value { return d.value }
