package table

import (
	"strings"
	"testing"
	"time"
)

func TestAllowedCountTwoClauses(t *testing.T) {
	d := dedup(t)
	two := mustTables(t, d.twoClauses, d.scope)
	several, largest := 0, 0
	for i := range 121 {
		n := two.AllowedCount(i)
		if n > 1 {
			several++
		}
		largest = max(largest, n)
	}
	if several != 108 || largest != 6 {
		t.Fatalf("%d cases with more than one allowed outcome, largest set %d", several, largest)
	}
}

func TestAllowedCountFirstTables(t *testing.T) {
	d := dedup(t)
	tb := mustTables(t, d.tables, d.scope)
	for i := range 121 {
		if n := tb.AllowedCount(i); n != 1 {
			t.Fatalf("case %d allows %d outcomes", i, n)
		}
	}
}

func TestSameAllowed(t *testing.T) {
	d := dedup(t)
	first := mustTables(t, d.tables, d.scope)
	sorted := mustTables(t, d.withSorted, d.scope)
	differ := 0
	for i := range 121 {
		if !SameAllowed(first, sorted, i) {
			differ++
		}
		if !SameAllowed(first, first, i) {
			t.Fatalf("case %d differs from itself", i)
		}
	}
	if differ != 68 {
		t.Fatalf("the allowed sets differ on %d cases", differ)
	}
	withError := mustTables(t, d.withError, d.scope)
	if SameAllowed(first, withError, 0) || !SameAllowed(first, withError, 1) {
		t.Fatal("an allowed error does not count")
	}
}

// Over the wide scope, tables with only an error clause allow every value,
// so SameAllowed needs only the error permissions and must not walk the
// 9007199254740991 outcomes.
func TestSameAllowedWithoutValueClauses(t *testing.T) {
	sc := wideScope(t)
	never := mustTables(t, decodeText(t, wideErrorOnlyText), sc)
	renamed := mustTables(t, decodeText(t, strings.Replace(wideErrorOnlyText, "never an error", "no error", 1)), sc)
	always := mustTables(t, decodeText(t, strings.Replace(wideErrorOnlyText, `"cases":"0"`, `"cases":"1"`, 1)), sc)
	tests := []struct {
		name string
		a, b *FunctionTables
		want bool
	}{
		{"the same tables", never, never, true},
		{"error clauses that agree", never, renamed, true},
		{"error clauses that differ", never, always, false},
	}
	for _, tt := range tests {
		done := make(chan bool, 1)
		go func() { done <- SameAllowed(tt.a, tt.b, 0) }()
		select {
		case got := <-done:
			if got != tt.want {
				t.Fatalf("%s: SameAllowed gives %v", tt.name, got)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: SameAllowed did not end within 5 seconds", tt.name)
		}
	}
}

// The range helpers must agree with a bit by bit count at every offset.
func TestBitRanges(t *testing.T) {
	words := []uint64{0xf0f0f0f0f0f0f0f1, 0x8000000000000001, 0x00ff00ff00ff00ff}
	get := func(k int) bool { return words[k/64]&(1<<(k%64)) != 0 }
	for start := 0; start < 192; start++ {
		for end := start; end <= 192; end++ {
			want := 0
			for k := start; k < end; k++ {
				if get(k) {
					want++
				}
			}
			if got := countRange(words, start, end); got != want {
				t.Fatalf("countRange(%d, %d) = %d, want %d", start, end, got, want)
			}
		}
	}
}
