package table

import (
	"reliance/internal/format"
	"reliance/internal/scope"
)

// breaks counts the covered cases that break one clause.
type breaks struct {
	first int // the smallest case number that breaks the clause
	count int
}

func (b *breaks) add(i int) {
	if b.count == 0 {
		b.first = i
	}
	b.count++
}

// CheckFunction runs the function check of section 8 and gives the verdict
// record of section 11.5, with the field `table`. The four documents must
// fit together, as their parsers make sure.
func CheckFunction(sc *scope.Function, t *FunctionTables, cov *Coverage, a *FunctionArtifact) format.Value {
	// Entry 0 is the built-in clause. Entry k + 1 is clause k of the tables.
	broken := make([]breaks, 1+len(t.clauses))
	covered := 0
	for i := range sc.Cases() {
		if cov.Open(i) {
			continue
		}
		covered++
		o := a.Outcome(i)
		switch o.Kind {
		case format.OutcomeValue:
			j, ok := sc.OutcomeScope().Index(o.Value)
			if !ok {
				broken[0].add(i)
				break
			}
			if t.AllowsValue(i, int(j)) {
				break
			}
			for k := range t.clauses {
				c := &t.clauses[k]
				if !c.isError && !c.allowsValue(t.m, i, int(j)) {
					broken[k+1].add(i)
				}
			}
		case format.OutcomeError:
			if !t.HasErrorClause() {
				broken[0].add(i)
				break
			}
			for k := range t.clauses {
				c := &t.clauses[k]
				if c.isError && !c.allowsError(i) {
					broken[k+1].add(i)
				}
			}
		default:
			// A fault or a limit.
			broken[0].add(i)
		}
	}

	table := format.MustString(a.Hash())
	if covered == 0 {
		return format.MustRecord(
			format.Field{Key: "covered", Value: format.MustInt(0)},
			format.Field{Key: "table", Value: table},
			format.Field{Key: "verdict", Value: format.MustString("nothing-covered")},
		)
	}
	statuses := make([]format.Value, len(broken))
	verdict := "accepted"
	for k, b := range broken {
		name := BuiltIn
		if k > 0 {
			name = t.clauses[k-1].name
		}
		if b.count == 0 {
			statuses[k] = format.MustRecord(
				format.Field{Key: "name", Value: format.MustString(name)},
				format.Field{Key: "status", Value: format.MustString("established")},
			)
			continue
		}
		verdict = "rejected"
		statuses[k] = format.MustRecord(
			format.Field{Key: "count", Value: format.MustInt(int64(b.count))},
			format.Field{Key: "first", Value: format.MustInt(int64(b.first))},
			format.Field{Key: "name", Value: format.MustString(name)},
			format.Field{Key: "status", Value: format.MustString("refuted")},
		)
	}
	return format.MustRecord(
		format.Field{Key: "clauses", Value: format.List(statuses)},
		format.Field{Key: "covered", Value: format.MustInt(int64(covered))},
		format.Field{Key: "table", Value: table},
		format.Field{Key: "verdict", Value: format.MustString(verdict)},
	)
}
