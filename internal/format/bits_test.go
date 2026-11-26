package format

import (
	"strings"
	"testing"
)

func TestParseBits(t *testing.T) {
	b, err := ParseBits("0110")
	if err != nil {
		t.Fatal(err)
	}
	if b.Len() != 4 {
		t.Fatalf("length %d", b.Len())
	}
	want := []bool{false, true, true, false}
	for i, w := range want {
		if b.Get(i) != w {
			t.Errorf("bit %d is %v", i, b.Get(i))
		}
	}
	if b.Ones() != 2 {
		t.Errorf("ones %d", b.Ones())
	}
	if b.String() != "0110" {
		t.Errorf("String gives %q", b.String())
	}
}

func TestParseBitsEmpty(t *testing.T) {
	b, err := ParseBits("")
	if err != nil {
		t.Fatal(err)
	}
	if b.Len() != 0 || b.Ones() != 0 || b.String() != "" {
		t.Fatalf("got length %d, ones %d, %q", b.Len(), b.Ones(), b.String())
	}
	var zero Bits
	if zero.Len() != 0 || zero.String() != "" {
		t.Fatal("the zero Bits is not empty")
	}
}

func TestParseBitsLong(t *testing.T) {
	s := []byte(strings.Repeat("0", 130))
	ones := map[int]bool{0: true, 63: true, 64: true, 129: true}
	for i := range ones {
		s[i] = '1'
	}
	b, err := ParseBits(string(s))
	if err != nil {
		t.Fatal(err)
	}
	if b.Len() != 130 {
		t.Fatalf("length %d", b.Len())
	}
	for i := range 130 {
		if b.Get(i) != ones[i] {
			t.Errorf("bit %d is %v", i, b.Get(i))
		}
	}
	if b.Ones() != 4 {
		t.Errorf("ones %d", b.Ones())
	}
	if b.String() != string(s) {
		t.Error("String does not give the input back")
	}
}

func TestParseBitsRejects(t *testing.T) {
	for _, s := range []string{"0102", "01 ", "x", "\xc3\xa9"} {
		if _, err := ParseBits(s); err == nil {
			t.Errorf("ParseBits(%q) gives no error", s)
		}
	}
}

func TestBitsGetOutOfRange(t *testing.T) {
	b, _ := ParseBits("11")
	if b.Get(-1) || b.Get(2) || b.Get(1000) {
		t.Fatal("a position outside the bits is true")
	}
}
