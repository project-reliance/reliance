package format

import (
	"fmt"
	"math/bits"
)

// Bits is a fixed-length sequence of bits, packed in memory. Position 0 is
// the first character of its text. The zero Bits has length 0.
type Bits struct {
	n     int
	words []uint64
}

// ParseBits reads a string in which every character is 0 or 1.
func ParseBits(s string) (Bits, error) {
	b := Bits{n: len(s), words: make([]uint64, (len(s)+63)/64)}
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '0':
		case '1':
			b.words[i/64] |= 1 << (i % 64)
		default:
			return Bits{}, fmt.Errorf("character %d of the bits is not 0 or 1", i)
		}
	}
	return b, nil
}

// Len gives the number of bits.
func (b Bits) Len() int { return b.n }

// Get gives the bit at position i. A position outside the bits gives false.
func (b Bits) Get(i int) bool {
	if i < 0 || i >= b.n {
		return false
	}
	return b.words[i/64]&(1<<(i%64)) != 0
}

// Ones gives the number of 1 bits.
func (b Bits) Ones() int {
	n := 0
	for _, w := range b.words {
		n += bits.OnesCount64(w)
	}
	return n
}

// String gives the bits as text of 0 and 1.
func (b Bits) String() string {
	out := make([]byte, b.n)
	for i := range out {
		if b.Get(i) {
			out[i] = '1'
		} else {
			out[i] = '0'
		}
	}
	return string(out)
}
