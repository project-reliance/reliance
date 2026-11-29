package scope

import (
	"math"
	"math/bits"
	"strconv"

	"reliance/internal/format"
)

// saturated stands for a number that does not fit in a uint64. Counts and
// sizes stop growing there, so they never wrap around. Every limit that
// callers check is far below it.
const saturated = math.MaxUint64

func addSat(a, b uint64) uint64 {
	s, carry := bits.Add64(a, b, 0)
	if carry != 0 {
		return saturated
	}
	return s
}

func mulSat(a, b uint64) uint64 {
	hi, lo := bits.Mul64(a, b)
	if hi != 0 {
		return saturated
	}
	return lo
}

// sumPowers gives the sum of k^n for n from minLen to maxLen, or saturated.
// Here k is at least 1.
func sumPowers(k, minLen, maxLen uint64) uint64 {
	if k == 1 {
		return addSat(maxLen-minLen, 1)
	}
	total, p := uint64(0), uint64(1)
	for n := uint64(0); ; n++ {
		if n >= minLen {
			total = addSat(total, p)
			if total == saturated {
				return saturated
			}
		}
		if n == maxLen {
			return total
		}
		p = mulSat(p, k)
		if p == saturated {
			// A later term of the sum is at least p, so the sum is too.
			// With k at least 2 this happens within 64 steps.
			return saturated
		}
	}
}

// computeCount gives the number of values of d, or saturated. The counts of
// the parts are already known.
func (d *Desc) computeCount() uint64 {
	switch d.form {
	case formValues:
		return uint64(len(d.values))
	case formBool:
		return 2
	case formInt:
		return uint64(d.max-d.min) + 1
	case formString:
		return sumPowers(uint64(len(d.alphabet)), d.minLen, d.maxLen)
	case formList:
		return sumPowers(d.item.count, d.minLen, d.maxLen)
	case formTuple, formRecord:
		n := uint64(1)
		for _, part := range d.parts {
			n = mulSat(n, part.count)
		}
		return n
	}
	return saturated
}

// Count gives the number of values of d. When the number passes limit,
// over is true and n is 0. Otherwise n is exact. It never overflows.
func (d *Desc) Count(limit uint64) (n uint64, over bool) {
	if d.count == saturated || d.count > limit {
		return 0, true
	}
	return d.count, false
}

// stringSize gives the size of the canonical text of a string of printable
// ASCII.
func stringSize(s string) uint64 {
	n := uint64(2 + len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '"' || s[i] == '\\' {
			n++
		}
	}
	return n
}

// computeLargestSize gives the largest size of a value of d (section 5), or
// saturated. It works on the description and never lists values.
func (d *Desc) computeLargestSize() uint64 {
	switch d.form {
	case formValues:
		largest := uint64(0)
		for _, v := range d.values {
			if n := uint64(len(canonical(v))); n > largest {
				largest = n
			}
		}
		return largest
	case formBool:
		return 5
	case formInt:
		return uint64(max(len(strconv.FormatInt(d.min, 10)), len(strconv.FormatInt(d.max, 10))))
	case formString:
		c := uint64(1)
		for i := 0; i < len(d.alphabet); i++ {
			if d.alphabet[i] == '"' || d.alphabet[i] == '\\' {
				c = 2
			}
		}
		return addSat(2, mulSat(d.maxLen, c))
	case formList:
		if d.maxLen == 0 {
			return 2
		}
		return addSat(addSat(2, mulSat(d.maxLen, d.item.largestSize)), d.maxLen-1)
	case formTuple, formRecord:
		n := uint64(2 + len(d.parts) - 1)
		for i, part := range d.parts {
			n = addSat(n, part.largestSize)
			if d.form == formRecord {
				n = addSat(n, stringSize(d.keys[i])+1)
			}
		}
		return n
	}
	return saturated
}

// LargestDepth gives the largest depth of a value of d, by rule D9 of the
// format document. A build of a scope refuses a description whose values can
// be deeper than generated code may take (interface section 9.3, step 5).
//
// Only values that d holds count. Every description holds at least one
// value, so a list description with max_len 1 or more holds a list with an
// item of the largest depth of its item description. A list description with
// max_len 0 holds the empty list alone, of depth 1. It never lists values.
func (d *Desc) LargestDepth() int {
	switch d.form {
	case formValues:
		deepest := 0
		for _, v := range d.values {
			deepest = max(deepest, valueDepth(v))
		}
		return deepest
	case formList:
		if d.maxLen == 0 {
			return 1
		}
		return 1 + d.item.LargestDepth()
	case formTuple, formRecord:
		deepest := 0
		for _, part := range d.parts {
			deepest = max(deepest, part.LargestDepth())
		}
		return 1 + deepest
	}
	// bool, int and string hold no list and no record.
	return 0
}

// valueDepth gives the depth of v by rule D9: 0 for a value that is not a
// list or a record, 1 for an empty list or record, and otherwise 1 more than
// its deepest member.
func valueDepth(v format.Value) int {
	deepest := 0
	switch v.Kind() {
	case format.KindList:
		items, _ := v.AsList()
		for _, item := range items {
			deepest = max(deepest, valueDepth(item))
		}
	case format.KindRecord:
		fields, _ := v.AsRecord()
		for _, f := range fields {
			deepest = max(deepest, valueDepth(f.Value))
		}
	default:
		return 0
	}
	return 1 + deepest
}

// LargestSize gives the largest size of a value of d (section 5). When the
// size passes limit, over is true and n is 0. Otherwise n is exact. It never
// lists values and never overflows.
func (d *Desc) LargestSize(limit uint64) (n uint64, over bool) {
	if d.largestSize == saturated || d.largestSize > limit {
		return 0, true
	}
	return d.largestSize, false
}
