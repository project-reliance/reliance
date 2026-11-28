package agreement

import (
	"bytes"
	"errors"
	"slices"
	"strings"
	"testing"

	"reliance/internal/format"
	"reliance/internal/scope"
	"reliance/internal/table"
)

func coverageDoc(tablesHash, open string) format.Value {
	return format.MustRecord(
		field("format", format.MustInt(1)),
		field("type", str("coverage")),
		field("tables", str(tablesHash)),
		field("open", str(open)),
	)
}

// coverageOf builds a coverage of the tables and parses it.
func coverageOf(t *testing.T, sc *scope.Function, tables *table.FunctionTables, open string) *table.Coverage {
	t.Helper()
	cov, err := table.ParseCoverage(coverageDoc(tables.Hash(), open), tables.Hash(), sc.Cases())
	if err != nil {
		t.Fatalf("coverage: %v", err)
	}
	return cov
}

// combined runs Combine, checks that both documents parse, and checks that
// the coverage document is the one of section 7.3 with the open bits.
func combined(t *testing.T, cands []Candidate, sc *scope.Function, alive []int, ds []Decision, wantOpen string) (format.Value, *table.FunctionTables, *table.Coverage) {
	t.Helper()
	tablesValue, coverageValue, err := Combine(cands, sc, alive, ds)
	if err != nil {
		t.Fatalf("Combine: %v", err)
	}
	tables, err := table.ParseFunctionTables(tablesValue, sc)
	if err != nil {
		t.Fatalf("the combined tables do not parse: %v", err)
	}
	cov, err := table.ParseCoverage(coverageValue, tables.Hash(), sc.Cases())
	if err != nil {
		t.Fatalf("the coverage does not parse: %v", err)
	}
	if want := coverageDoc(format.Hash(tablesValue), wantOpen); !bytes.Equal(format.Canonical(coverageValue), format.Canonical(want)) {
		t.Fatalf("coverage = %s, want %s", format.Canonical(coverageValue), format.Canonical(want))
	}
	return tablesValue, tables, cov
}

// sameOnCovered checks that the combined tables allow, on every covered
// case, exactly what each candidate in alive allows.
func sameOnCovered(t *testing.T, cands []Candidate, sc *scope.Function, alive []int, tables *table.FunctionTables, cov *table.Coverage) {
	t.Helper()
	for i := range sc.Cases() {
		if cov.Open(i) {
			continue
		}
		got := Allowed(tables, sc, i)
		for _, k := range alive {
			if want := Allowed(cands[k].Tables, sc, i); !slices.Equal(got, want) {
				t.Fatalf("case %d: the combined tables allow %v, candidate %d allows %v", i, got, k, want)
			}
		}
	}
}

func TestCombineOneCandidateKeepsItsDocument(t *testing.T) {
	sc := smallScope(t)
	cands := []Candidate{
		rowsCandidate(t, sc, "10", "01", "10", "01", "10"),
		candidate(t, sc, valueClause("values", "11", "01", "10", "01", "11"), errorClause("errors", "10001")),
	}
	tablesValue, tables, _ := combined(t, cands, sc, []int{1}, nil, "00000")
	if !bytes.Equal(format.Canonical(tablesValue), format.Canonical(cands[1].Doc)) {
		t.Fatalf("tables = %s, want the document of the candidate", format.Canonical(tablesValue))
	}
	if tables.Hash() != cands[1].Tables.Hash() {
		t.Fatalf("hash = %s, want %s", tables.Hash(), cands[1].Tables.Hash())
	}
}

// A clause name may already be at the limit, because one candidate is not
// renamed.
func TestCombineOneCandidateWithALongName(t *testing.T) {
	sc := smallScope(t)
	long := strings.Repeat("n", 64)
	cands := []Candidate{rowsCandidate(t, sc, "10", "01", "10", "01", "10"), candidate(t, sc, valueClause(long, "10", "01", "10", "01", "10"))}
	tablesValue, _, _ := combined(t, cands, sc, []int{1}, nil, "00000")
	if !bytes.Equal(format.Canonical(tablesValue), format.Canonical(cands[1].Doc)) {
		t.Fatalf("tables = %s, want the document of the candidate", format.Canonical(tablesValue))
	}
}

func TestCombineCandidatesThatAgree(t *testing.T) {
	sc := smallScope(t)
	// The same allowed sets from different clauses: candidate 0 forbids
	// every error with an error clause, candidate 1 has no error clause,
	// and candidate 2 splits its values over two clauses.
	cands := []Candidate{
		candidate(t, sc, valueClause("rule", "10", "01", "11", "01", "10"), errorClause("no error", "00000")),
		candidate(t, sc, valueClause("rule", "10", "01", "11", "01", "10")),
		candidate(t, sc, valueClause("one", "11", "01", "11", "11", "10"), valueClause("two", "10", "11", "11", "01", "11")),
	}

	tests := []struct {
		name  string
		alive []int
		want  format.Value
	}{
		{
			name:  "in the order of alive",
			alive: []int{0, 1},
			want: tablesDoc(sc,
				valueClause("c1: rule", "10", "01", "11", "01", "10"),
				errorClause("c1: no error", "00000"),
				valueClause("c2: rule", "10", "01", "11", "01", "10"),
			),
		},
		{
			name:  "alive in another order",
			alive: []int{2, 0},
			want: tablesDoc(sc,
				valueClause("c3: one", "11", "01", "11", "11", "10"),
				valueClause("c3: two", "10", "11", "11", "01", "11"),
				valueClause("c1: rule", "10", "01", "11", "01", "10"),
				errorClause("c1: no error", "00000"),
			),
		},
		{
			name:  "three candidates",
			alive: []int{0, 1, 2},
			want: tablesDoc(sc,
				valueClause("c1: rule", "10", "01", "11", "01", "10"),
				errorClause("c1: no error", "00000"),
				valueClause("c2: rule", "10", "01", "11", "01", "10"),
				valueClause("c3: one", "11", "01", "11", "11", "10"),
				valueClause("c3: two", "10", "11", "11", "01", "11"),
			),
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tablesValue, tables, cov := combined(t, cands, sc, tc.alive, nil, "00000")
			if !bytes.Equal(format.Canonical(tablesValue), format.Canonical(tc.want)) {
				t.Fatalf("tables = %s\nwant %s", format.Canonical(tablesValue), format.Canonical(tc.want))
			}
			sameOnCovered(t, cands, sc, tc.alive, tables, cov)
		})
	}
}

func TestCombineCandidatesThatDiffer(t *testing.T) {
	sc := smallScope(t)
	cands := []Candidate{
		rowsCandidate(t, sc, "10", "10", "01", "10", "10"),
		candidate(t, sc, valueClause("rule", "10", "01", "01", "10", "11"), errorClause("errors", "00000")),
	}
	tablesValue, tables, cov := combined(t, cands, sc, []int{0, 1}, nil, "01001")
	want := tablesDoc(sc,
		valueClause("c1: rule", "10", "10", "01", "10", "10"),
		valueClause("c2: rule", "10", "01", "01", "10", "11"),
		errorClause("c2: errors", "00000"),
	)
	if !bytes.Equal(format.Canonical(tablesValue), format.Canonical(want)) {
		t.Fatalf("tables = %s\nwant %s", format.Canonical(tablesValue), format.Canonical(want))
	}
	if cov.Covered() != 3 {
		t.Fatalf("covered = %d, want 3", cov.Covered())
	}
	sameOnCovered(t, cands, sc, []int{0, 1}, tables, cov)
}

func TestCombineLaterOpensItsCase(t *testing.T) {
	sc := smallScope(t)
	cands := []Candidate{
		rowsCandidate(t, sc, "10", "10", "01", "10", "10"),
		rowsCandidate(t, sc, "10", "10", "01", "10", "11"),
	}
	tests := []struct {
		name  string
		alive []int
		ds    []Decision
		open  string
	}{
		{"one candidate", []int{0}, []Decision{later(0, 3)}, "00010"},
		{"two candidates", []int{0, 1}, []Decision{later(0, 1)}, "01001"},
		{"a later decision on a case that is open anyway", []int{0, 1}, []Decision{later(0, 4)}, "00001"},
		{"other kinds open nothing", []int{0}, []Decision{accept(0, 2, isTrue), reject(1, 2, isFalse)}, "00000"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			combined(t, cands, sc, tc.alive, tc.ds, tc.open)
		})
	}
}

func TestCombineRefusesANameOverTheLimit(t *testing.T) {
	sc := smallScope(t)
	rows := []string{"10", "10", "01", "10", "10"}
	at60 := strings.Repeat("x", 60)
	at61 := strings.Repeat("y", 61)
	cands := make([]Candidate, 10)
	for k := range cands {
		cands[k] = rowsCandidate(t, sc, rows...)
	}
	cands[0] = candidate(t, sc, valueClause(at60, rows...))
	cands[1] = candidate(t, sc, valueClause("short", rows...), valueClause(at61, rows...))
	cands[9] = candidate(t, sc, valueClause(at60, rows...))

	// "c1: " and 60 characters make 64, which a name allows.
	combined(t, cands, sc, []int{0, 2}, nil, "00000")

	tests := []struct {
		name  string
		alive []int
		path  string
	}{
		{"65 characters with c1", []int{2, 1}, "clauses[2].name"},
		{"65 characters with c10", []int{0, 9}, "clauses[1].name"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := Combine(cands, sc, tc.alive, nil)
			var de *format.DocError
			if !errors.As(err, &de) || de.Rule != "S6" || de.Path != tc.path {
				t.Fatalf("Combine error = %v, want S6 at %s", err, tc.path)
			}
			if !strings.Contains(err.Error(), "clause name too long") {
				t.Fatalf("Combine error = %q, want it to say clause name too long", err)
			}
		})
	}
}

func TestCombineRefusesABadAlive(t *testing.T) {
	sc := smallScope(t)
	cands := []Candidate{
		rowsCandidate(t, sc, "10", "10", "01", "10", "10"),
		rowsCandidate(t, sc, "10", "10", "01", "10", "10"),
	}
	for _, alive := range [][]int{nil, {}, {2}, {0, -1}, {1, 1}} {
		if tablesValue, _, err := Combine(cands, sc, alive, nil); err == nil {
			t.Fatalf("Combine over %v = %s, want an error", alive, format.Canonical(tablesValue))
		}
	}
}

// A candidate whose document does not match the tables it was parsed into
// cannot slip a malformed document through.
func TestCombineRefusesTablesThatDoNotParse(t *testing.T) {
	sc := smallScope(t)
	good := rowsCandidate(t, sc, "10", "10", "01", "10", "10")
	broken := Candidate{Doc: tablesDoc(sc, valueClause("rule", "10", "10", "01", "10")), Tables: good.Tables}
	noClauses := Candidate{Doc: format.MustRecord(field("format", format.MustInt(1))), Tables: good.Tables}
	cands := []Candidate{good, broken, noClauses}
	for _, alive := range [][]int{{1}, {0, 1}, {2}, {0, 2}} {
		if tablesValue, _, err := Combine(cands, sc, alive, nil); err == nil {
			t.Fatalf("Combine over %v = %s, want an error", alive, format.Canonical(tablesValue))
		}
	}
}

func TestFreedom(t *testing.T) {
	sc := smallScope(t)
	tables := candidate(t, sc, valueClause("values", "11", "10", "11", "00", "01"), errorClause("errors", "01001")).Tables
	single := rowsCandidate(t, sc, "10", "01", "00", "01", "10").Tables

	tests := []struct {
		name   string
		tables *table.FunctionTables
		open   string
		want   []int
	}{
		{"two values, or a value and the error", tables, "00000", []int{0, 1, 2, 4}},
		{"an open case does not count", tables, "00100", []int{0, 1, 4}},
		{"every case open", tables, "11111", nil},
		{"at most one outcome everywhere", single, "00000", nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cov := coverageOf(t, sc, tc.tables, tc.open)
			if got := Freedom(tc.tables, cov, sc); !slices.Equal(got, tc.want) {
				t.Fatalf("Freedom = %v, want %v", got, tc.want)
			}
		})
	}
}
