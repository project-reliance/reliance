package store

import (
	"math/rand/v2"
	"path/filepath"
	"strings"
	"testing"
)

func TestCleanPathTable(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{"store", "store"},
		{"store/", "store"},
		{"store//", "store"},
		{"./store", "store"},
		{"a//b", "a/b"},
		{"a/./b", "a/b"},
		{"a/b/..", "a"},
		{"a/b/../c", "a/c"},
		{"link/.", "link"},
		{"/tmp/x/", "/tmp/x"},
		{"/..", "/"},
		{"/", "/"},
		{"/../a", "/a"},
		{"../a", "../a"},
		{"a/../..", ".."},
		{".", "."},
		{"./", "."},
		{"--kind", "--kind"},
	}
	for _, c := range cases {
		got, ok := CleanPath(c.in)
		if !ok || got != c.want {
			t.Errorf("CleanPath(%q) = %q, %v; want %q, true", c.in, got, ok, c.want)
		}
	}
	if got, ok := CleanPath(""); ok {
		t.Errorf("CleanPath of the empty path = %q, true; want not ok", got)
	}
}

func TestCleanPathMatchesFilepathClean(t *testing.T) {
	parts := []string{"a", ".", "..", ""}
	rng := rand.New(rand.NewPCG(1, 2))
	for i := 0; i < 200; i++ {
		n := 1 + rng.IntN(6)
		var b []string
		for j := 0; j < n; j++ {
			b = append(b, parts[rng.IntN(len(parts))])
		}
		p := strings.Join(b, "/")
		got, ok := CleanPath(p)
		if p == "" {
			if ok {
				t.Errorf("CleanPath of the empty path is ok")
			}
			continue
		}
		if want := filepath.Clean(p); !ok || got != want {
			t.Errorf("CleanPath(%q) = %q, %v; want %q", p, got, ok, want)
		}
	}
}
