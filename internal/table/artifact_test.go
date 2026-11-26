package table

import (
	"strings"
	"testing"

	"reliance/internal/format"
	"reliance/internal/scope"
)

func TestDedupArtifacts(t *testing.T) {
	d := dedup(t)
	if len(d.artifacts) != 7 {
		t.Fatalf("%d artifacts", len(d.artifacts))
	}
	for _, a := range d.artifacts {
		got := mustArtifact(t, a.doc, d.scope)
		if got.Hash() != a.hash {
			t.Fatalf("%s: hash %s, want %s", a.about, got.Hash(), a.hash)
		}
	}
	first := mustArtifact(t, d.artifacts[0].doc, d.scope)
	if o := first.Outcome(7); o.Kind != format.OutcomeValue || string(format.Canonical(o.Value)) != `["B","A"]` {
		t.Fatalf("outcome of case 7: %v", o)
	}
	errorFirst := mustArtifact(t, d.artifacts[4].doc, d.scope)
	if errorFirst.Outcome(0).Kind != format.OutcomeError {
		t.Fatal("the outcome of case 0 is not an error")
	}
}

// An outcome value may be outside the outcome scope and need not be a task
// value. Only its size is limited.
func TestArtifactValueOutsideScope(t *testing.T) {
	d := dedup(t)
	// The two bytes C3 A9 are the UTF-8 of U+00E9.
	v := format.MustRecord(field("x", str("\xc3\xa9")))
	a := mustArtifact(t, d.artifactWith(3, valueOutcome(v)), d.scope)
	if !format.Equal(a.Outcome(3).Value, v) {
		t.Fatal("the value was not kept")
	}
}

func TestArtifactRejects(t *testing.T) {
	d := dedup(t)
	h := d.scope.Hash()
	firstOutcomes := func(n int) []format.Value {
		out := make([]format.Value, n)
		for i := range out {
			out[i] = valueOutcome(listValue(firstSeen(d.lists[i%121])))
		}
		return out
	}
	big := str(strings.Repeat("x", 65535)) // a size of 65,537 bytes
	tests := []struct {
		name string
		doc  format.Value
		rule string
	}{
		{"120 outcomes", artifactDoc(h, firstOutcomes(120)), "S6"},
		{"122 outcomes", artifactDoc(h, firstOutcomes(122)), "S6"},
		{"another scope hash", artifactDoc(strings.Repeat("b", 64), firstOutcomes(121)), "S6"},
		{"an unknown kind", d.artifactWith(5, format.MustRecord(field("kind", str("crash")))), "S6"},
		{"a value over the size limit", d.artifactWith(5, valueOutcome(big)), "S6"},
		{"an outcome that is not a record", d.artifactWith(5, str("value")), "S1"},
		{"the type of a handler", format.MustRecord(
			field("format", format.MustInt(1)), field("type", str("handler-artifact-table")),
			field("scope", str(h)), field("outcomes", format.List(firstOutcomes(121)))), "S3"},
	}
	for _, tt := range tests {
		_, err := ParseFunctionArtifact(tt.doc, d.scope, scope.DefaultSizes())
		if err == nil {
			t.Fatalf("%s: accepted", tt.name)
		}
		expectRule(t, err, tt.rule)
	}
}

func TestArtifactValueSizeLimit(t *testing.T) {
	sc := oppositeScope(t)
	// The string of 20 times x has a size of 22.
	text := strings.Replace(oppositeP, `"value":false`, `"value":"`+strings.Repeat("x", 20)+`"`, 1)
	for _, tt := range []struct {
		limit int
		ok    bool
	}{{65536, true}, {22, true}, {21, false}} {
		sz := scope.DefaultSizes()
		sz.MaxValueBytes = tt.limit
		_, err := ParseFunctionArtifact(decodeText(t, text), sc, sz)
		if tt.ok && err != nil {
			t.Fatalf("limit %d: %v", tt.limit, err)
		}
		if !tt.ok {
			expectRule(t, err, "S6")
		}
	}
}
