package table

import "math/bits"

// AllowedCount gives the number of allowed outcomes of case i: the allowed
// values, plus 1 when an error is allowed.
func (t *FunctionTables) AllowedCount(i int) int {
	if i < 0 || i >= t.n {
		return 0
	}
	n := t.m
	if t.values != nil {
		n = countRange(t.values, i*t.m, (i+1)*t.m)
	}
	if t.AllowsError(i) {
		n++
	}
	return n
}

// SameAllowed tells whether two tables over the same scope allow the same
// outcomes for case i.
func SameAllowed(a, b *FunctionTables, i int) bool {
	if a.n != b.n || a.m != b.m || i < 0 || i >= a.n {
		return false
	}
	if a.AllowsError(i) != b.AllowsError(i) {
		return false
	}
	// Tables without a value clause allow every value, and the outcome
	// scope can hold 9007199254740991 values, so no bits are compared.
	if a.values == nil && b.values == nil {
		return true
	}
	start, end := i*a.m, (i+1)*a.m
	for s := start; s < end; s += 64 {
		n := min(64, end-s)
		if rowWord(a.values, s, n) != rowWord(b.values, s, n) {
			return false
		}
	}
	return true
}

// rowWord gives n bits of the allowed values from position start. Nil
// stands for tables without a value clause, which allow every value.
func rowWord(words []uint64, start, n int) uint64 {
	if words == nil {
		return lowBits(n)
	}
	return extract(words, start, n)
}

// lowBits gives a word whose lowest n bits are 1. Here n is 1 to 64.
func lowBits(n int) uint64 {
	if n >= 64 {
		return ^uint64(0)
	}
	return 1<<n - 1
}

// extract gives the n bits from position start as one word, with the bit at
// start lowest. Here n is 1 to 64, and the bits lie inside words.
func extract(words []uint64, start, n int) uint64 {
	w, off := start/64, start%64
	x := words[w] >> off
	if off != 0 && w+1 < len(words) {
		x |= words[w+1] << (64 - off)
	}
	return x & lowBits(n)
}

// countRange gives the number of 1 bits from position start up to, but not
// including, end.
func countRange(words []uint64, start, end int) int {
	n := 0
	for s := start; s < end; s += 64 {
		n += bits.OnesCount64(extract(words, s, min(64, end-s)))
	}
	return n
}
