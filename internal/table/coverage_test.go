package table

import (
	"strings"
	"testing"

	"reliance/internal/format"
)

func TestDedupCoverage(t *testing.T) {
	d := dedup(t)
	th := format.Hash(d.tables)
	tests := []struct {
		name    string
		open    string
		hash    string
		covered int
	}{
		{"no open case", strings.Repeat("0", 121), "8ff2f7185be8fcc18433b06c4abdc5860e429bb7f29b7b6a781cdae19fa28cb8", 121},
		{"cases 0 to 7 open", strings.Repeat("1", 8) + strings.Repeat("0", 113), "a233c6d6fd75e6ca481124ca388acf5773e8cef46bed2673c98101629e7b6e0d", 113},
	}
	for _, tt := range tests {
		c := mustCoverage(t, coverageDoc(th, tt.open), th, 121)
		if c.Hash() != tt.hash || c.Covered() != tt.covered {
			t.Fatalf("%s: hash %s, %d covered", tt.name, c.Hash(), c.Covered())
		}
		for i := range 121 {
			if c.Open(i) != (tt.open[i] == '1') {
				t.Fatalf("%s: case %d open %v", tt.name, i, c.Open(i))
			}
		}
	}
}

func TestCoverageRejects(t *testing.T) {
	d := dedup(t)
	th := format.Hash(d.tables)
	tests := []struct {
		name string
		doc  format.Value
		rule string
	}{
		{"another tables hash", coverageDoc(strings.Repeat("a", 64), strings.Repeat("0", 121)), "S6"},
		{"120 bits", coverageDoc(th, strings.Repeat("0", 120)), "S6"},
		{"a bit that is 2", coverageDoc(th, strings.Repeat("0", 120)+"2"), "S6"},
		{"the tables in place of a coverage", d.tables, "S3"},
	}
	for _, tt := range tests {
		_, err := ParseCoverage(tt.doc, th, 121)
		if err == nil {
			t.Fatalf("%s: accepted", tt.name)
		}
		expectRule(t, err, tt.rule)
	}
}
