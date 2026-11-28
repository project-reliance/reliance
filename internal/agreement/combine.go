package agreement

import (
	"errors"
	"fmt"
	"slices"
	"strconv"

	"reliance/internal/format"
	"reliance/internal/scope"
	"reliance/internal/table"
)

// maxNameLength is the most characters a name may have (section 4).
const maxNameLength = 64

// Combine builds the agreement that follows every candidate in alive: a
// tables document (format 7.2) and a coverage document (format 7.3) for it.
//   - With one candidate, the tables document is that candidate's Doc,
//     unchanged, so its hash is the candidate's hash.
//   - With more, the clauses of every candidate in alive are kept, in the
//     order of alive and then their own order, each named
//     "c<k>: <name>" where k is the candidate index plus 1. A name longer
//     than a name allows (format section 4) is an error "clause name too
//     long".
//
// A case is open when the candidates in alive do not all have the same
// allowed set, or when a Later decision in ds stands on it. alive must not
// be empty, and must name each candidate at most once, since a candidate
// listed twice would give two clauses of the same name.
//
// On a covered case every candidate in alive allows the same set, and the
// combined tables, which keep every clause, allow exactly that set. On an
// open case they may allow something else, but calls on it are refused.
func Combine(cands []Candidate, sc *scope.Function, alive []int, ds []Decision) (tables, coverage format.Value, err error) {
	if len(alive) == 0 {
		return format.Null(), format.Null(), errors.New("an agreement needs at least one candidate")
	}
	listed := make(map[int]bool, len(alive))
	for _, k := range alive {
		if k < 0 || k >= len(cands) {
			return format.Null(), format.Null(), fmt.Errorf("there is no candidate %d", k)
		}
		if listed[k] {
			return format.Null(), format.Null(), fmt.Errorf("candidate %d is listed twice", k)
		}
		listed[k] = true
	}

	if len(alive) == 1 {
		tables = cands[alive[0]].Doc
	} else if tables, err = joinClauses(cands, sc, alive); err != nil {
		return format.Null(), format.Null(), err
	}
	// The tables must be a document that the gate can read, whatever the
	// candidates held.
	if _, err := table.ParseFunctionTables(tables, sc); err != nil {
		return format.Null(), format.Null(), fmt.Errorf("the combined tables are not well formed: %w", err)
	}
	coverage = format.MustRecord(
		format.Field{Key: "format", Value: format.MustInt(1)},
		format.Field{Key: "type", Value: format.MustString("coverage")},
		format.Field{Key: "tables", Value: format.MustString(format.Hash(tables))},
		format.Field{Key: "open", Value: format.MustString(openBits(cands, sc, alive, ds))},
	)
	return tables, coverage, nil
}

// joinClauses builds one tables document from the clauses of the
// candidates in alive, each name marked with its candidate.
func joinClauses(cands []Candidate, sc *scope.Function, alive []int) (format.Value, error) {
	var clauses []format.Value
	for _, k := range alive {
		items, _ := cands[k].Doc.Get("clauses")
		list, ok := items.AsList()
		if !ok {
			return format.Null(), fmt.Errorf("candidate %d has no list of clauses", k)
		}
		prefix := "c" + strconv.Itoa(k+1) + ": "
		for _, c := range list {
			path := "clauses[" + strconv.Itoa(len(clauses)) + "].name"
			renamed, err := renameClause(c, prefix, path)
			if err != nil {
				return format.Null(), fmt.Errorf("candidate %d: %w", k, err)
			}
			clauses = append(clauses, renamed)
		}
	}
	return format.MustRecord(
		format.Field{Key: "format", Value: format.MustInt(1)},
		format.Field{Key: "type", Value: format.MustString("function-tables")},
		format.Field{Key: "scope", Value: format.MustString(sc.Hash())},
		format.Field{Key: "clauses", Value: format.List(clauses)},
	), nil
}

// renameClause gives the clause c with prefix put before its name. Path is
// where the name is in the combined document.
func renameClause(c format.Value, prefix, path string) (format.Value, error) {
	fields, ok := c.AsRecord()
	nameValue, hasName := c.Get("name")
	name, isString := nameValue.AsString()
	if !ok || !hasName || !isString {
		return format.Null(), errors.New("a clause has no name")
	}
	renamed := prefix + name
	if len(renamed) > maxNameLength {
		return format.Null(), &format.DocError{
			Rule:   "S6",
			Path:   path,
			Detail: fmt.Sprintf("clause name too long: %q has %d characters, and a name has at most %d", renamed, len(renamed), maxNameLength),
		}
	}
	out := slices.Clone(fields)
	for j := range out {
		if out[j].Key == "name" {
			out[j].Value = format.MustString(renamed)
		}
	}
	return format.Record(out)
}

// openBits gives the open field of the coverage: 1 for a case on which the
// candidates in alive differ or on which a Later decision stands.
func openBits(cands []Candidate, sc *scope.Function, alive []int, ds []Decision) string {
	deferred := make(map[int]bool)
	for _, d := range ds {
		if d.Kind == Later {
			deferred[d.Case] = true
		}
	}
	open := make([]byte, sc.Cases())
	for i := range open {
		open[i] = '0'
		if deferred[i] || !allSame(cands, alive, i) {
			open[i] = '1'
		}
	}
	return string(open)
}

// Freedom gives the covered cases that have more than one allowed outcome,
// in listing order.
func Freedom(t *table.FunctionTables, cov *table.Coverage, sc *scope.Function) []int {
	var free []int
	for i := range sc.Cases() {
		if !cov.Open(i) && t.AllowedCount(i) > 1 {
			free = append(free, i)
		}
	}
	return free
}
