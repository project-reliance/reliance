package dialect

import (
	"slices"
	"strings"
	"testing"

	"go.starlark.net/starlark"
)

// builtins are the 31 names of section 5.2, as the document lists them.
const builtins = "False None True abs all any bool bytes chr dict dir enumerate fail float getattr hasattr hash int len list max min ord range repr reversed sorted str tuple type zip"

func TestNames(t *testing.T) {
	want := strings.Fields(builtins)
	if len(want) != 31 {
		t.Fatalf("the list has %d names", len(want))
	}
	if got := Names(); !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

// The universe of the interpreter must hold the 31 names and set, and
// nothing else. A later interpreter that adds a name fails here.
func TestUniverse(t *testing.T) {
	want := append(strings.Fields(builtins), "set")
	slices.Sort(want)
	if got := starlark.Universe.Keys(); !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestFunctionNames(t *testing.T) {
	for _, s := range []string{"distinct", "_", "a1", "A_b", "fail", strings.Repeat("x", 64)} {
		if !IsFunctionName(s) {
			t.Errorf("%q is a function name", s)
		}
	}
	for _, s := range []string{"", "1a", "a-b", "a b", "\xc3\xa9", strings.Repeat("x", 65)} {
		if IsFunctionName(s) {
			t.Errorf("%q is not a function name", s)
		}
	}
}

func TestEscape(t *testing.T) {
	tests := []struct {
		name, in, want string
	}{
		{"two bytes of one letter", "\xc3\xa9", `\xc3\xa9`},
		{"a backslash", `\`, `\x5c`},
		{"a line feed", "\n", `\x0a`},
		{"300 letters", strings.Repeat("a", 300), strings.Repeat("a", 256)},
		{"a cut inside an escape", strings.Repeat("a", 255) + "\xff", strings.Repeat("a", 255) + `\`},
		{"printable text", "got ':', want ')'", "got ':', want ')'"},
		{"the delete character and a space", "\x7f ~", `\x7f ~`},
	}
	for _, tt := range tests {
		if got := Escape(tt.in); got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.name, got, tt.want)
		}
	}
}
