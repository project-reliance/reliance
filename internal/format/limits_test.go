package format

import (
	"strings"
	"testing"
)

func TestDefaultLimits(t *testing.T) {
	got := DefaultLimits()
	want := Limits{MaxBytes: 67108864, MaxDepth: 64, MaxElements: 8000000}
	if got != want {
		t.Fatalf("DefaultLimits is %+v, want %+v", got, want)
	}
	if err := got.Check(); err != nil {
		t.Fatalf("Check of the default limits: %v", err)
	}
}

func TestLimitsCheck(t *testing.T) {
	tests := []struct {
		name string
		lim  Limits
	}{
		{"zero bytes", Limits{MaxBytes: 0, MaxDepth: 64, MaxElements: 10}},
		{"negative bytes", Limits{MaxBytes: -1, MaxDepth: 64, MaxElements: 10}},
		{"zero depth", Limits{MaxBytes: 10, MaxDepth: 0, MaxElements: 10}},
		{"negative depth", Limits{MaxBytes: 10, MaxDepth: -5, MaxElements: 10}},
		{"zero elements", Limits{MaxBytes: 10, MaxDepth: 64, MaxElements: 0}},
		{"negative elements", Limits{MaxBytes: 10, MaxDepth: 64, MaxElements: -1}},
		{"all zero", Limits{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			checkErr := tt.lim.Check()
			if checkErr == nil {
				t.Fatal("Check gives no error")
			}
			_, err := Decode([]byte("1"), tt.lim)
			if err == nil {
				t.Fatal("Decode gives no error")
			}
			if err.Error() != checkErr.Error() {
				t.Fatalf("Decode gives %v, Check gives %v", err, checkErr)
			}
			if _, ok := err.(*DecodeError); ok {
				t.Fatal("a limits error is a DecodeError")
			}
		})
	}
	if err := (Limits{MaxBytes: 1, MaxDepth: 1, MaxElements: 1}).Check(); err != nil {
		t.Fatalf("limits of 1 rejected: %v", err)
	}
}

func withDepthLimit(n int) Limits { l := DefaultLimits(); l.MaxDepth = n; return l }

func TestLargestDepth(t *testing.T) {
	if LargestDepth != 10000 {
		t.Fatalf("LargestDepth is %d", LargestDepth)
	}
	if err := withDepthLimit(10000).Check(); err != nil {
		t.Fatalf("a depth limit of 10000: %v", err)
	}
	checkErr := withDepthLimit(10001).Check()
	if checkErr == nil {
		t.Fatal("a depth limit of 10001 passed the check")
	}
	_, err := Decode([]byte("1"), withDepthLimit(10001))
	if err == nil || err.Error() != checkErr.Error() {
		t.Fatalf("Decode gives %v, Check gives %v", err, checkErr)
	}
	if _, ok := err.(*DecodeError); ok {
		t.Fatal("a limits error is a DecodeError")
	}
}

func TestDeepestValue(t *testing.T) {
	text := strings.Repeat("[", 10000) + strings.Repeat("]", 10000)
	v, err := Decode([]byte(text), withDepthLimit(10000))
	if err != nil {
		t.Fatal(err)
	}
	canonical := Canonical(v)
	if len(canonical) != 20000 || string(canonical) != text {
		t.Fatalf("canonical text of %d bytes", len(canonical))
	}
	if Hash(v) != HashBytes([]byte(text)) || !Equal(v, v) {
		t.Fatal("Hash or Equal failed on the deepest value")
	}
	if _, err := Decode([]byte("["+text+"]"), withDepthLimit(10000)); err == nil {
		t.Fatal("a depth of 10001 was accepted")
	}
}
