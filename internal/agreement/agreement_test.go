package agreement

import (
	"errors"
	"slices"
	"testing"

	"reliance/internal/format"
	"reliance/internal/scope"
	"reliance/internal/table"
)

func str(s string) format.Value { return format.MustString(s) }

func field(key string, v format.Value) format.Field { return format.Field{Key: key, Value: v} }

// smallScope gives the scope of the hand-made tests: the inputs are the
// whole numbers 0 to 4 and the outcome scope is bool. So N is 5 and M is 2,
// and in a row the first bit is false and the second is true.
func smallScope(t *testing.T) *scope.Function {
	t.Helper()
	doc := format.MustRecord(
		field("format", format.MustInt(1)),
		field("type", str("scope")),
		field("kind", str("function")),
		field("inputs", format.MustRecord(field("form", str("int")), field("min", format.MustInt(0)), field("max", format.MustInt(4)))),
		field("filter", format.Null()),
		field("outcomes", format.MustRecord(field("form", str("bool")))),
	)
	sc, err := scope.ParseFunction(doc, scope.DefaultSizes())
	if err != nil {
		t.Fatalf("small scope: %v", err)
	}
	return sc
}

func valueClause(name string, rows ...string) format.Value {
	items := make([]format.Value, len(rows))
	for i, r := range rows {
		items[i] = str(r)
	}
	return format.MustRecord(field("name", str(name)), field("about", str("value")), field("rows", format.List(items)))
}

func errorClause(name, cases string) format.Value {
	return format.MustRecord(field("name", str(name)), field("about", str("error")), field("cases", str(cases)))
}

func tablesDoc(sc *scope.Function, clauses ...format.Value) format.Value {
	return format.MustRecord(
		field("format", format.MustInt(1)),
		field("type", str("function-tables")),
		field("scope", str(sc.Hash())),
		field("clauses", format.List(clauses)),
	)
}

// candidate builds a tables document from the clauses and parses it.
func candidate(t *testing.T, sc *scope.Function, clauses ...format.Value) Candidate {
	t.Helper()
	doc := tablesDoc(sc, clauses...)
	tables, err := table.ParseFunctionTables(doc, sc)
	if err != nil {
		t.Fatalf("tables: %v", err)
	}
	return Candidate{Doc: doc, Tables: tables}
}

// rowsCandidate gives a candidate with one value clause named "rule".
func rowsCandidate(t *testing.T, sc *scope.Function, rows ...string) Candidate {
	t.Helper()
	return candidate(t, sc, valueClause("rule", rows...))
}

var (
	isFalse = Outcome{Index: 0}
	isTrue  = Outcome{Index: 1}
	isError = Outcome{Error: true}
)

func accept(seq, c int, o Outcome) Decision {
	return Decision{Seq: seq, Kind: Accept, Case: c, Outcome: o, Replaces: -1}
}

func reject(seq, c int, o Outcome) Decision {
	return Decision{Seq: seq, Kind: Reject, Case: c, Outcome: o, Replaces: -1}
}

func later(seq, c int) Decision {
	return Decision{Seq: seq, Kind: Later, Case: c, Replaces: -1}
}

func replacing(d Decision, seq int) Decision {
	d.Replaces = seq
	return d
}

func TestAllowed(t *testing.T) {
	sc := smallScope(t)
	mixed := candidate(t, sc,
		valueClause("values", "10", "01", "11", "00", "01"),
		errorClause("errors", "10100"),
	).Tables
	open := candidate(t, sc).Tables

	tests := []struct {
		name   string
		tables *table.FunctionTables
		i      int
		want   []Outcome
	}{
		{"a value and the error", mixed, 0, []Outcome{isFalse, isError}},
		{"one value", mixed, 1, []Outcome{isTrue}},
		{"both values by ascending index, then the error", mixed, 2, []Outcome{isFalse, isTrue, isError}},
		{"nothing", mixed, 3, nil},
		{"the last case", mixed, 4, []Outcome{isTrue}},
		{"no clause allows every value and no error", open, 3, []Outcome{isFalse, isTrue}},
		{"a case below the scope", mixed, -1, nil},
		{"a case above the scope", mixed, 5, nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := Allowed(tc.tables, sc, tc.i)
			if !slices.Equal(got, tc.want) {
				t.Fatalf("Allowed(%d) = %v, want %v", tc.i, got, tc.want)
			}
		})
	}
}

func TestInForce(t *testing.T) {
	sc := smallScope(t)

	tests := []struct {
		name   string
		log    []Decision
		want   []Decision // the decisions in force when the log is good
		bad    int        // the position of the bad decision
		reason string     // empty for a good log
	}{
		{name: "empty log", log: nil, want: nil},
		{
			name: "decisions on two cases",
			log:  []Decision{accept(0, 0, isTrue), reject(1, 0, isFalse), later(2, 1), accept(3, 4, isError)},
			want: []Decision{accept(0, 0, isTrue), reject(1, 0, isFalse), later(2, 1), accept(3, 4, isError)},
		},
		{
			name: "a replaced decision is not in force",
			log:  []Decision{reject(0, 2, isTrue), replacing(accept(1, 2, isTrue), 0), later(2, 3)},
			want: []Decision{replacing(accept(1, 2, isTrue), 0), later(2, 3)},
		},
		{
			name: "a chain of replacements leaves the last",
			log:  []Decision{later(0, 3), replacing(accept(1, 3, isFalse), 0), replacing(reject(2, 3, isFalse), 1)},
			want: []Decision{replacing(reject(2, 3, isFalse), 1)},
		},
		{
			name: "a later decision does not use its outcome",
			log:  []Decision{{Seq: 0, Kind: Later, Case: 4, Outcome: Outcome{Index: 9}, Replaces: -1}},
			want: []Decision{{Seq: 0, Kind: Later, Case: 4, Outcome: Outcome{Index: 9}, Replaces: -1}},
		},
		{
			name:   "seq out of order",
			log:    []Decision{accept(0, 0, isTrue), accept(5, 1, isTrue)},
			bad:    1,
			reason: "seq out of order",
		},
		{
			name:   "case out of range above",
			log:    []Decision{accept(0, 5, isTrue)},
			bad:    0,
			reason: "case out of range",
		},
		{
			name:   "case out of range below",
			log:    []Decision{accept(0, 1, isTrue), later(1, -1)},
			bad:    1,
			reason: "case out of range",
		},
		{
			name:   "outcome out of range above",
			log:    []Decision{reject(0, 0, Outcome{Index: 2})},
			bad:    0,
			reason: "outcome out of range",
		},
		{
			name:   "outcome out of range below",
			log:    []Decision{accept(0, 0, Outcome{Index: -1})},
			bad:    0,
			reason: "outcome out of range",
		},
		{
			name:   "outcome out of range for the error",
			log:    []Decision{accept(0, 0, Outcome{Error: true, Index: 1})},
			bad:    0,
			reason: "outcome out of range",
		},
		{
			name:   "replaces nothing: itself",
			log:    []Decision{accept(0, 0, isTrue), replacing(accept(1, 0, isFalse), 1)},
			bad:    1,
			reason: "replaces nothing",
		},
		{
			name:   "replaces nothing: a later decision",
			log:    []Decision{replacing(accept(0, 0, isFalse), 1), accept(1, 0, isTrue)},
			bad:    0,
			reason: "replaces nothing",
		},
		{
			name:   "replaces nothing: below -1",
			log:    []Decision{replacing(later(0, 0), -2)},
			bad:    0,
			reason: "replaces nothing",
		},
		{
			name:   "replaces another case",
			log:    []Decision{accept(0, 0, isTrue), replacing(accept(1, 1, isTrue), 0)},
			bad:    1,
			reason: "replaces another case",
		},
		{
			name:   "already replaced",
			log:    []Decision{later(0, 0), replacing(accept(1, 0, isTrue), 0), replacing(reject(2, 0, isFalse), 0)},
			bad:    2,
			reason: "already replaced",
		},
		{
			name:   "unknown kind zero",
			log:    []Decision{{Seq: 0, Kind: 0, Case: 0, Replaces: -1}},
			bad:    0,
			reason: "unknown kind",
		},
		{
			name:   "unknown kind above",
			log:    []Decision{accept(0, 0, isTrue), {Seq: 1, Kind: Later + 1, Case: 0, Replaces: -1}},
			bad:    1,
			reason: "unknown kind",
		},
		{
			name:   "the first bad decision in log order is reported",
			log:    []Decision{accept(0, 9, isTrue), accept(7, 0, isTrue)},
			bad:    0,
			reason: "case out of range",
		},
		{
			name:   "the reasons are checked in their listed order",
			log:    []Decision{{Seq: 3, Kind: 0, Case: 9, Outcome: Outcome{Index: 9}, Replaces: 4}},
			bad:    0,
			reason: "seq out of order",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := InForce(tc.log, sc)
			if tc.reason == "" {
				if err != nil {
					t.Fatalf("InForce: %v", err)
				}
				if !slices.Equal(got, tc.want) {
					t.Fatalf("InForce = %v, want %v", got, tc.want)
				}
				return
			}
			var le *LogError
			if !errors.As(err, &le) {
				t.Fatalf("InForce error = %v, want a *LogError", err)
			}
			if le.Seq != tc.bad || le.Reason != tc.reason {
				t.Fatalf("InForce error = {%d %q}, want {%d %q}", le.Seq, le.Reason, tc.bad, tc.reason)
			}
			if got != nil {
				t.Fatalf("InForce gave decisions %v with an error", got)
			}
		})
	}
}

func TestLogErrorMessage(t *testing.T) {
	err := &LogError{Seq: 3, Reason: "already replaced"}
	if got, want := err.Error(), "decision 3: already replaced"; got != want {
		t.Fatalf("Error() = %q, want %q", got, want)
	}
}

func TestAgrees(t *testing.T) {
	sc := smallScope(t)
	tables := candidate(t, sc,
		valueClause("values", "10", "01", "11", "00", "01"),
		errorClause("errors", "10100"),
	).Tables

	tests := []struct {
		name string
		d    Decision
		want bool
	}{
		{"accept an allowed value", accept(0, 0, isFalse), true},
		{"accept a value that is not allowed", accept(0, 0, isTrue), false},
		{"reject a value that is not allowed", reject(0, 0, isTrue), true},
		{"reject an allowed value", reject(0, 0, isFalse), false},
		{"accept an allowed error", accept(0, 2, isError), true},
		{"accept an error that is not allowed", accept(0, 1, isError), false},
		{"reject an error that is not allowed", reject(0, 1, isError), true},
		{"reject an allowed error", reject(0, 0, isError), false},
		{"accept on a case with nothing allowed", accept(0, 3, isFalse), false},
		{"later on a case with nothing allowed", later(0, 3), true},
		{"later on a case outside the scope", later(0, 9), true},
		{"accept on a case outside the scope", accept(0, 9, isTrue), false},
		{"an unknown kind agrees with nothing", Decision{Kind: 0, Case: 0, Outcome: isFalse, Replaces: -1}, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := Agrees(tables, sc, tc.d); got != tc.want {
				t.Fatalf("Agrees(%v) = %v, want %v", tc.d, got, tc.want)
			}
		})
	}
}

func TestAlive(t *testing.T) {
	sc := smallScope(t)
	cands := []Candidate{
		rowsCandidate(t, sc, "10", "10", "01", "10", "10"),
		rowsCandidate(t, sc, "10", "10", "10", "10", "10"),
		rowsCandidate(t, sc, "10", "10", "11", "10", "01"),
	}

	tests := []struct {
		name string
		ds   []Decision
		want []int
	}{
		{"no decision keeps every candidate", nil, []int{0, 1, 2}},
		{"a reject drops the candidates that allow it", []Decision{reject(0, 2, isTrue)}, []int{1}},
		{"an accept drops the candidates that do not allow it", []Decision{accept(0, 2, isFalse)}, []int{1, 2}},
		{"every decision must agree", []Decision{accept(0, 2, isFalse), accept(1, 4, isFalse)}, []int{1}},
		{"a later decision drops nothing", []Decision{later(0, 2), later(1, 4)}, []int{0, 1, 2}},
		{"a decision no candidate agrees with", []Decision{accept(0, 0, isTrue)}, nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := Alive(cands, sc, tc.ds); !slices.Equal(got, tc.want) {
				t.Fatalf("Alive = %v, want %v", got, tc.want)
			}
		})
	}

	if got := Alive(nil, sc, []Decision{later(0, 0)}); len(got) != 0 {
		t.Fatalf("Alive of no candidate = %v, want none", got)
	}
}

// A replaced decision stops counting, so a candidate that it dropped comes
// back.
func TestAliveAfterReplacement(t *testing.T) {
	sc := smallScope(t)
	cands := []Candidate{
		rowsCandidate(t, sc, "10", "10", "01", "10", "10"),
		rowsCandidate(t, sc, "10", "10", "10", "10", "10"),
	}

	log := []Decision{reject(0, 2, isTrue)}
	ds, err := InForce(log, sc)
	if err != nil {
		t.Fatalf("InForce: %v", err)
	}
	if got := Alive(cands, sc, ds); !slices.Equal(got, []int{1}) {
		t.Fatalf("Alive before the replacement = %v, want [1]", got)
	}

	log = append(log, replacing(later(1, 2), 0))
	ds, err = InForce(log, sc)
	if err != nil {
		t.Fatalf("InForce: %v", err)
	}
	if !slices.Equal(ds, []Decision{replacing(later(1, 2), 0)}) {
		t.Fatalf("in force after the replacement = %v", ds)
	}
	if got := Alive(cands, sc, ds); !slices.Equal(got, []int{0, 1}) {
		t.Fatalf("Alive after the replacement = %v, want [0 1]", got)
	}
}
