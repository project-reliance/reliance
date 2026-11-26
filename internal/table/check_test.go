package table

import (
	"strconv"
	"strings"
	"testing"

	"reliance/internal/format"
)

// expectedLine writes a verdict line of section 11.5 by hand, so that the
// test does not use the code it tests. Every clause not in refuted is
// established.
func expectedLine(names []string, refuted []refutation, covered int, hash string) string {
	var parts []string
	for _, name := range names {
		part := `{"name":"` + name + `","status":"established"}`
		for _, r := range refuted {
			if r.name == name {
				part = `{"count":` + strconv.Itoa(r.count) + `,"first":` + strconv.Itoa(r.first) +
					`,"name":"` + name + `","status":"refuted"}`
			}
		}
		parts = append(parts, part)
	}
	verdict := "accepted"
	if len(refuted) > 0 {
		verdict = "rejected"
	}
	return `{"clauses":[` + strings.Join(parts, ",") + `],"covered":` + strconv.Itoa(covered) +
		`,"table":"` + hash + `","verdict":"` + verdict + `"}`
}

var firstNames = []string{BuiltIn, "same IDs", "no duplicates", "first-seen order"}

func check(t *testing.T, tablesDoc, coverageDoc, artifactDoc format.Value) string {
	t.Helper()
	d := dedup(t)
	tb := mustTables(t, tablesDoc, d.scope)
	cov := mustCoverage(t, coverageDoc, tb.Hash(), d.scope.Cases())
	a := mustArtifact(t, artifactDoc, d.scope)
	return string(format.Canonical(CheckFunction(d.scope, tb, cov, a)))
}

func expectLine(t *testing.T, name, got, want string) {
	t.Helper()
	if got != want {
		t.Fatalf("%s:\n got %s\nwant %s", name, got, want)
	}
}

func TestCheckSecondArtifactLine(t *testing.T) {
	d := dedup(t)
	got := check(t, d.tables, d.noOpen, d.artifacts[1].doc)
	want := `{"clauses":[{"name":"gives an outcome","status":"established"},{"name":"same IDs","status":"established"},{"name":"no duplicates","status":"established"},{"count":68,"first":7,"name":"first-seen order","status":"refuted"}],"covered":121,"table":"77d9362958dfaf22b18194c6bbb84cb8ead4228b3ff5f587158302ff01cfb815","verdict":"rejected"}`
	expectLine(t, "the second artifact", got, want)
}

func TestCheckSevenArtifacts(t *testing.T) {
	d := dedup(t)
	for _, a := range d.artifacts {
		got := check(t, d.tables, d.noOpen, a.doc)
		expectLine(t, a.about, got, expectedLine(firstNames, a.refuted, 121, a.hash))
	}
}

func TestCheckOtherTables(t *testing.T) {
	d := dedup(t)
	two := format.Hash(d.twoClauses)
	got := check(t, d.twoClauses, coverageDoc(two, strings.Repeat("0", 121)), d.artifacts[1].doc)
	expectLine(t, "the sorted artifact under two clauses", got,
		expectedLine([]string{BuiltIn, "same IDs", "no duplicates"}, nil, 121, d.artifacts[1].hash))

	withError := format.Hash(d.withError)
	errorNames := append(append([]string{}, firstNames...), "error only for the empty list")
	got = check(t, d.withError, coverageDoc(withError, strings.Repeat("0", 121)), d.artifacts[4].doc)
	expectLine(t, "the error artifact under the error clause", got,
		expectedLine(errorNames, nil, 121, d.artifacts[4].hash))
	if n := strings.Count(got, `"established"`); n != 5 {
		t.Fatalf("%d established clauses", n)
	}

	errorAt1 := d.artifactWith(1, kindOutcome(format.OutcomeError))
	got = check(t, d.withError, coverageDoc(withError, strings.Repeat("0", 121)), errorAt1)
	expectLine(t, "an error for case 1", got,
		expectedLine(errorNames, []refutation{{"error only for the empty list", 1, 1}}, 121, format.Hash(errorAt1)))
}

func TestCheckOpenCases(t *testing.T) {
	d := dedup(t)
	got := check(t, d.tables, d.firstOpen, d.artifacts[1].doc)
	expectLine(t, "the sorted artifact with cases 0 to 7 open", got,
		expectedLine(firstNames, []refutation{{"first-seen order", 10, 67}}, 113, d.artifacts[1].hash))

	got = check(t, d.tables, d.allOpen, d.artifacts[0].doc)
	expectLine(t, "every case open", got,
		`{"covered":0,"table":"ef21d748df880e0b5a88876801299d36bb5267d53f1cf90c89ccb79f276da27e","verdict":"nothing-covered"}`)

	// Wrong on the open cases 0 to 7 only: a fault, an error, a value
	// outside the scope and a wrong value.
	outcomes := make([]format.Value, len(d.lists))
	for i, x := range d.lists {
		outcomes[i] = valueOutcome(listValue(firstSeen(x)))
	}
	outcomes[0] = kindOutcome(format.OutcomeFault)
	outcomes[1] = kindOutcome(format.OutcomeError)
	outcomes[2] = valueOutcome(listValue([]string{"D"}))
	outcomes[7] = valueOutcome(listValue([]string{"A", "B"}))
	wrongOnOpen := artifactDoc(d.scope.Hash(), outcomes)
	got = check(t, d.tables, d.firstOpen, wrongOnOpen)
	expectLine(t, "wrong only on open cases", got, expectedLine(firstNames, nil, 113, format.Hash(wrongOnOpen)))
}

func TestCheckLimit(t *testing.T) {
	d := dedup(t)
	limitAt3 := d.artifactWith(3, kindOutcome(format.OutcomeLimit))
	got := check(t, d.tables, d.noOpen, limitAt3)
	expectLine(t, "a limit for case 3", got,
		expectedLine(firstNames, []refutation{{BuiltIn, 3, 1}}, 121, format.Hash(limitAt3)))
}

func TestCheckOpposite(t *testing.T) {
	sc := oppositeScope(t)
	tb := mustTables(t, decodeText(t, oppositeTablesText), sc)
	cov := mustCoverage(t, decodeText(t, oppositeCoverageText), tb.Hash(), sc.Cases())
	tests := []struct {
		text string
		want string
	}{
		{oppositeP, `{"clauses":[{"name":"gives an outcome","status":"established"},{"name":"gives the opposite","status":"established"}],"covered":2,"table":"5b4c1f59e9685eeb3068bc014969223a4ae314688dd26f3e0d33117fac141c94","verdict":"accepted"}`},
		{oppositeQ, `{"clauses":[{"name":"gives an outcome","status":"established"},{"count":1,"first":1,"name":"gives the opposite","status":"refuted"}],"covered":2,"table":"83224afe3f4d1753123b50ce2c5b794f17ea21e8398afe3765081c62c475160f","verdict":"rejected"}`},
	}
	for _, tt := range tests {
		a := mustArtifact(t, decodeText(t, tt.text), sc)
		expectLine(t, "opposite", string(format.Canonical(CheckFunction(sc, tb, cov, a))), tt.want)
	}
}
