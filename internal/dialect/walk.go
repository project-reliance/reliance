package dialect

import (
	"go.starlark.net/starlark"

	"reliance/internal/format"
)

// maxAround is the most lists and records that may be around a list or a
// dict of a result. So a value that the walk gives has a depth of at most
// 32.
const maxAround = 31

// walk turns a result of a program into a value by the walk of interface
// section 5.4. It gives the kind value with the value, the kind fault when
// the result is not a value, or the kind limit when it is too large. It
// stops at the first part that decides, and the value is null for every
// kind but value.
//
// The walk takes the items of a list and the entries of a dict one at a
// time from the iterators of the interpreter. Each part adds at least one
// byte to the running size, so before the walk stops, its work and its
// memory depend on the value size limit and not on the length of a list or
// a dict of the program. It builds no string: a string of the result is
// used as it is, after its length was tested. The depth rule ends it on a
// list that holds itself.
func walk(x starlark.Value, limit int) (format.Value, format.OutcomeKind) {
	size := 0
	// fits counts n more bytes and tells whether the size is still within
	// the limit. A size equal to the limit is not too large.
	fits := func(n int) bool {
		size += n
		return size <= limit
	}
	tooLarge := func() (format.Value, format.OutcomeKind) { return format.Null(), format.OutcomeLimit }
	notValue := func() (format.Value, format.OutcomeKind) { return format.Null(), format.OutcomeFault }

	// text tests and counts a string, as the value of a part or as a key.
	// Its length is tested first, so a long string that is not valid UTF-8
	// is too large.
	text := func(s string) (format.Value, format.OutcomeKind) {
		if len(s) > limit {
			return tooLarge()
		}
		v, err := format.String(s)
		if err != nil {
			return notValue()
		}
		if !fits(canonicalStringSize(s)) {
			return tooLarge()
		}
		return v, format.OutcomeValue
	}

	var visit func(x starlark.Value, around int) (format.Value, format.OutcomeKind)

	// entries visits the entries of a dict in the order in which the program
	// put them in. It is apart from visit because a return from inside the
	// loop moves the results of its function to the heap, and visit runs
	// once for every part.
	entries := func(d *starlark.Dict, around int) (format.Value, format.OutcomeKind) {
		var fields parts[format.Field]
		i := 0
		for k, v := range d.Entries() {
			if i > 0 && !fits(1) {
				return tooLarge()
			}
			i++
			key, ok := k.(starlark.String)
			if !ok {
				return notValue()
			}
			if _, kind := text(string(key)); kind != format.OutcomeValue {
				return format.Null(), kind
			}
			if !fits(1) {
				return tooLarge()
			}
			fv, kind := visit(v, around+1)
			if kind != format.OutcomeValue {
				return fv, kind
			}
			fields.add(format.Field{Key: string(key), Value: fv})
		}
		// The keys of a dict are distinct and were tested as strings, so
		// this does not fail.
		rec, err := format.Record(fields.all())
		if err != nil {
			return notValue()
		}
		return rec, format.OutcomeValue
	}

	visit = func(x starlark.Value, around int) (format.Value, format.OutcomeKind) {
		switch x := x.(type) {
		case starlark.NoneType:
			if !fits(4) {
				return tooLarge()
			}
			return format.Null(), format.OutcomeValue
		case starlark.Bool:
			n := 5
			if x {
				n = 4
			}
			if !fits(n) {
				return tooLarge()
			}
			return format.Bool(bool(x)), format.OutcomeValue
		case starlark.Int:
			n, ok := x.Int64()
			if !ok {
				return notValue()
			}
			v, err := format.Int(n)
			if err != nil {
				return notValue()
			}
			if !fits(decimalSize(n)) {
				return tooLarge()
			}
			return v, format.OutcomeValue
		case starlark.String:
			return text(string(x))
		case *starlark.List, starlark.Tuple:
			if around > maxAround || !fits(2) {
				return tooLarge()
			}
			var items parts[format.Value]
			iter := starlark.Iterate(x)
			defer iter.Done()
			var item starlark.Value
			for i := 0; iter.Next(&item); i++ {
				if i > 0 && !fits(1) {
					return tooLarge()
				}
				v, kind := visit(item, around+1)
				if kind != format.OutcomeValue {
					return v, kind
				}
				items.add(v)
			}
			return format.List(items.all()), format.OutcomeValue
		case *starlark.Dict:
			if around > maxAround || !fits(2) {
				return tooLarge()
			}
			return entries(x, around)
		}
		// Every number of the float type, a function, a range, bytes, and
		// everything else.
		return notValue()
	}
	return visit(x, 0)
}

// parts collects the items of one list, or the fields of one record, while
// the walk goes on. It keeps them in chunks that it never copies, so the
// memory it takes stays close to what the parts need, and the walk of a
// long list stops with little memory used. The first chunk is small, and
// each next one is twice as large, up to maxChunk.
type parts[T any] struct {
	chunks [][]T
	n      int
}

const (
	firstChunk = 4
	maxChunk   = 1024
)

func (p *parts[T]) add(x T) {
	k := len(p.chunks)
	if k == 0 || len(p.chunks[k-1]) == cap(p.chunks[k-1]) {
		size := firstChunk
		if k > 0 {
			size = min(2*cap(p.chunks[k-1]), maxChunk)
		}
		p.chunks = append(p.chunks, make([]T, 0, size))
		k++
	}
	p.chunks[k-1] = append(p.chunks[k-1], x)
	p.n++
}

// all gives every part in order, in one slice. The walk calls it only once
// the whole list or dict was visited, so the number of parts is bounded by
// the value size limit.
func (p *parts[T]) all() []T {
	if len(p.chunks) == 1 {
		return p.chunks[0]
	}
	out := make([]T, 0, p.n)
	for _, c := range p.chunks {
		out = append(out, c...)
	}
	return out
}

// decimalSize gives the number of characters of the decimal form of n,
// with the minus sign of a negative number.
func decimalSize(n int64) int {
	size := 1
	if n < 0 {
		size++
	}
	for n /= 10; n != 0; n /= 10 {
		size++
	}
	return size
}

// canonicalStringSize gives the size of the canonical text of the string s
// (data format section 2): the two quotes, and each byte as itself, as a
// two-byte escape, or as a six-byte escape.
func canonicalStringSize(s string) int {
	n := 2
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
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
