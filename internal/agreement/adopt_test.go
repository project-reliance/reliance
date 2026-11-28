package agreement

import (
	"testing"

	"reliance/internal/format"
	"reliance/internal/scope"
)

// oneCaseScope gives the smallest scope: the one input 0, and the outcome
// scope bool.
func oneCaseScope(t *testing.T) *scope.Function {
	t.Helper()
	doc := format.MustRecord(
		field("format", format.MustInt(1)),
		field("type", str("scope")),
		field("kind", str("function")),
		field("inputs", format.MustRecord(field("form", str("int")), field("min", format.MustInt(0)), field("max", format.MustInt(0)))),
		field("filter", format.Null()),
		field("outcomes", format.MustRecord(field("form", str("bool")))),
	)
	sc, err := scope.ParseFunction(doc, scope.DefaultSizes())
	if err != nil {
		t.Fatalf("one case scope: %v", err)
	}
	return sc
}

// adoption parses the tables and a coverage of them, and runs CheckAdoption.
func adoption(t *testing.T, sc *scope.Function, cand Candidate, open string, inForce []Decision) AdoptionRule {
	t.Helper()
	return CheckAdoption(cand.Tables, coverageOf(t, sc, cand.Tables, open), sc, inForce)
}

func TestAdoptionControlPassesAllRules(t *testing.T) {
	sc := oneCaseScope(t)
	cand := rowsCandidate(t, sc, "10")
	for _, inForce := range [][]Decision{nil, {accept(0, 0, isFalse), reject(1, 0, isTrue), reject(2, 0, isError)}} {
		if got, want := adoption(t, sc, cand, "0", inForce), (AdoptionRule{Rule: 0, Case: -1}); got != want {
			t.Fatalf("CheckAdoption with %v = %v, want %v", inForce, got, want)
		}
	}
}

// Rule 1: every covered case has at least one allowed outcome.
func TestAdoptionRule1(t *testing.T) {
	sc := oneCaseScope(t)
	got := adoption(t, sc, rowsCandidate(t, sc, "00"), "0", nil)
	if want := (AdoptionRule{Rule: 1, Case: 0}); got != want {
		t.Fatalf("CheckAdoption = %v, want %v", got, want)
	}
}

// Rule 2: every decision in force agrees with the tables, and the case of
// every Later decision in force is open.
func TestAdoptionRule2(t *testing.T) {
	sc := oneCaseScope(t)
	cand := rowsCandidate(t, sc, "10")
	tests := []struct {
		name    string
		inForce []Decision
	}{
		{"an accept the tables do not agree with", []Decision{accept(0, 0, isTrue)}},
		{"a reject the tables do not agree with", []Decision{reject(0, 0, isFalse)}},
		{"a later decision on a covered case", []Decision{later(0, 0)}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got, want := adoption(t, sc, cand, "0", tc.inForce), (AdoptionRule{Rule: 2, Case: 0}); got != want {
				t.Fatalf("CheckAdoption = %v, want %v", got, want)
			}
		})
	}
}

// Rule 3: no covered case has more than one allowed outcome.
func TestAdoptionRule3(t *testing.T) {
	sc := oneCaseScope(t)
	tests := []struct {
		name string
		cand Candidate
	}{
		{"two values", rowsCandidate(t, sc, "11")},
		{"a value and the error", candidate(t, sc, valueClause("rule", "10"), errorClause("errors", "1"))},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got, want := adoption(t, sc, tc.cand, "0", nil), (AdoptionRule{Rule: 3, Case: 0}); got != want {
				t.Fatalf("CheckAdoption = %v, want %v", got, want)
			}
		})
	}
}

// Rule 4: at least one case is covered.
func TestAdoptionRule4(t *testing.T) {
	sc := oneCaseScope(t)
	cand := rowsCandidate(t, sc, "10")
	for _, inForce := range [][]Decision{nil, {later(0, 0)}} {
		if got, want := adoption(t, sc, cand, "1", inForce), (AdoptionRule{Rule: 4, Case: -1}); got != want {
			t.Fatalf("CheckAdoption with %v = %v, want %v", inForce, got, want)
		}
	}
}

// The first rule that breaks is named, with the first case in listing
// order that breaks it. Open cases are not looked at by rules 1 and 3.
func TestAdoptionNamesTheFirstRuleAndCase(t *testing.T) {
	sc := smallScope(t)
	cand := rowsCandidate(t, sc, "10", "00", "11", "01", "00")
	tests := []struct {
		name    string
		open    string
		inForce []Decision
		want    AdoptionRule
	}{
		{"rule 1 before the others", "00000", []Decision{later(0, 0)}, AdoptionRule{Rule: 1, Case: 1}},
		{"rule 1 skips open cases", "01000", nil, AdoptionRule{Rule: 1, Case: 4}},
		{
			name:    "rule 2 names the first case in listing order, not in log order",
			open:    "01001",
			inForce: []Decision{accept(0, 3, isFalse), reject(1, 2, isTrue), later(2, 0)},
			want:    AdoptionRule{Rule: 2, Case: 0},
		},
		{"rule 2 allows a later decision on an open case", "01001", []Decision{later(0, 1), accept(1, 3, isTrue)}, AdoptionRule{Rule: 3, Case: 2}},
		{"rule 3 skips open cases", "01101", nil, AdoptionRule{Rule: 0, Case: -1}},
		{"rule 4", "11111", []Decision{accept(0, 2, isTrue)}, AdoptionRule{Rule: 4, Case: -1}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := adoption(t, sc, cand, tc.open, tc.inForce); got != tc.want {
				t.Fatalf("CheckAdoption = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestCoverageLine(t *testing.T) {
	sc := smallScope(t)
	tables := rowsCandidate(t, sc, "10", "00", "11", "01", "00").Tables
	tests := []struct {
		open string
		want string
	}{
		{"01001", "3 of 5 cases can be called, 2 are open and will be refused"},
		{"00000", "5 of 5 cases can be called, 0 are open and will be refused"},
		{"11111", "0 of 5 cases can be called, 5 are open and will be refused"},
	}
	for _, tc := range tests {
		cov := coverageOf(t, sc, tables, tc.open)
		if got := CoverageLine(cov, sc); got != tc.want {
			t.Fatalf("CoverageLine(%s) = %q, want %q", tc.open, got, tc.want)
		}
	}
}
