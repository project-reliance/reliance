package table

import (
	"slices"
	"strings"
	"sync"
	"testing"

	"reliance/internal/format"
	"reliance/internal/scope"
)

// This file builds the documents of section 13.3 in memory: a function that
// removes duplicate IDs from a list. The scope, the tables, the coverages
// and the seven artifact tables are made from plain Go functions over lists
// of strings, so that the expected hashes test the reading code and not a
// copy of it.

const (
	dedupScopeText = `{"filter":null,"format":1,"inputs":{"form":"list","item":{"form":"values","values":["A","B","C"]},"max_len":4,"min_len":0},"kind":"function","outcomes":{"form":"list","item":{"form":"values","values":["A","B","C"]},"max_len":4,"min_len":0},"type":"scope"}`
	dedupScopeHash = "6473ffcd362f0c0a609eff095fb2371c2bfb9a4901e86802d848f61a50da0a5a"
)

// dedupLists gives the 121 lists of LISTS in listing order: shorter lists
// first, and for the same length in the order of A, B and C from the left.
func dedupLists() [][]string {
	ids := []string{"A", "B", "C"}
	out := [][]string{{}}
	level := [][]string{{}}
	for range 4 {
		var next [][]string
		for _, prefix := range level {
			for _, id := range ids {
				next = append(next, append(slices.Clone(prefix), id))
			}
		}
		out = append(out, next...)
		level = next
	}
	return out
}

// firstSeen keeps each ID at its first place.
func firstSeen(x []string) []string {
	out := []string{}
	for _, id := range x {
		if !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out
}

// lastSeen keeps each ID at its last place.
func lastSeen(x []string) []string {
	out := []string{}
	for i, id := range x {
		if !slices.Contains(x[i+1:], id) {
			out = append(out, id)
		}
	}
	return out
}

// sortedIDs gives the IDs of x sorted, without repeats.
func sortedIDs(x []string) []string {
	out := firstSeen(x)
	slices.Sort(out)
	return out
}

func idSet(x []string) string {
	return strings.Join(sortedIDs(x), "")
}

// The clauses of section 13.3, as rules over an input x and an outcome y.
var (
	sameIDs        = func(x, y []string) bool { return idSet(x) == idSet(y) }
	noDuplicates   = func(_, y []string) bool { return len(firstSeen(y)) == len(y) }
	firstSeenOrder = func(x, y []string) bool { return slices.Equal(y, firstSeen(x)) }
	sortedOrder    = func(x, y []string) bool { return slices.Equal(y, sortedIDs(x)) }
)

func listValue(x []string) format.Value {
	items := make([]format.Value, len(x))
	for i, id := range x {
		items[i] = format.MustString(id)
	}
	return format.List(items)
}

func str(s string) format.Value { return format.MustString(s) }

func field(key string, v format.Value) format.Field { return format.Field{Key: key, Value: v} }

// valueClause gives a value clause whose rows say for each pair of case and
// outcome whether allow holds.
func valueClause(name string, lists [][]string, allow func(x, y []string) bool) format.Value {
	rows := make([]format.Value, len(lists))
	var b strings.Builder
	for i, x := range lists {
		b.Reset()
		for _, y := range lists {
			if allow(x, y) {
				b.WriteByte('1')
			} else {
				b.WriteByte('0')
			}
		}
		rows[i] = str(b.String())
	}
	return format.MustRecord(field("name", str(name)), field("about", str("value")), field("rows", format.List(rows)))
}

func errorClause(name, cases string) format.Value {
	return format.MustRecord(field("name", str(name)), field("about", str("error")), field("cases", str(cases)))
}

func tablesDoc(scopeHash string, clauses ...format.Value) format.Value {
	return format.MustRecord(
		field("format", format.MustInt(1)), field("type", str("function-tables")),
		field("scope", str(scopeHash)), field("clauses", format.List(clauses)))
}

func coverageDoc(tablesHash, open string) format.Value {
	return format.MustRecord(
		field("format", format.MustInt(1)), field("type", str("coverage")),
		field("tables", str(tablesHash)), field("open", str(open)))
}

func artifactDoc(scopeHash string, outcomes []format.Value) format.Value {
	return format.MustRecord(
		field("format", format.MustInt(1)), field("type", str("function-artifact-table")),
		field("scope", str(scopeHash)), field("outcomes", format.List(outcomes)))
}

func valueOutcome(v format.Value) format.Value {
	return format.Outcome{Kind: format.OutcomeValue, Value: v}.Record()
}

func kindOutcome(k format.OutcomeKind) format.Value {
	return format.Outcome{Kind: k}.Record()
}

// dedupArtifact is one of the seven artifact tables of section 13.3.
type dedupArtifact struct {
	about   string
	doc     format.Value
	hash    string
	refuted []refutation // the refuted clauses, in clause order
}

type refutation struct {
	name         string
	first, count int
}

// dedupDocs holds every document of section 13.3.
type dedupDocs struct {
	lists       [][]string
	scope       *scope.Function
	tables      format.Value // the first tables, with three value clauses
	twoClauses  format.Value
	withError   format.Value // the first tables and the error clause
	withSorted  format.Value // sorted in place of the third clause
	noOpen      format.Value // coverage of the first tables with no open case
	firstOpen   format.Value // coverage of the first tables with cases 0 to 7 open
	allOpen     format.Value // coverage of the first tables with every case open
	artifacts   []dedupArtifact
	sameIDs     format.Value
	noDups      format.Value
	firstSeen   format.Value
	sortedRule  format.Value
	errorOnlyAt format.Value
}

// buildOnce makes the documents once for each test binary, because the
// tables are large.
var buildOnce = sync.OnceValues(buildDedup)

func dedup(t *testing.T) *dedupDocs {
	t.Helper()
	d, err := buildOnce()
	if err != nil {
		t.Fatalf("build the documents of section 13.3: %v", err)
	}
	return d
}

func buildDedup() (*dedupDocs, error) {
	d := &dedupDocs{lists: dedupLists()}
	v, err := format.Decode([]byte(dedupScopeText), format.DefaultLimits())
	if err != nil {
		return nil, err
	}
	if d.scope, err = scope.ParseFunction(v, scope.DefaultSizes()); err != nil {
		return nil, err
	}
	h := d.scope.Hash()
	d.sameIDs = valueClause("same IDs", d.lists, sameIDs)
	d.noDups = valueClause("no duplicates", d.lists, noDuplicates)
	d.firstSeen = valueClause("first-seen order", d.lists, firstSeenOrder)
	d.sortedRule = valueClause("sorted", d.lists, sortedOrder)
	d.errorOnlyAt = errorClause("error only for the empty list", "1"+strings.Repeat("0", 120))
	d.tables = tablesDoc(h, d.sameIDs, d.noDups, d.firstSeen)
	d.twoClauses = tablesDoc(h, d.sameIDs, d.noDups)
	d.withError = tablesDoc(h, d.sameIDs, d.noDups, d.firstSeen, d.errorOnlyAt)
	d.withSorted = tablesDoc(h, d.sameIDs, d.noDups, d.sortedRule)
	th := format.Hash(d.tables)
	d.noOpen = coverageDoc(th, strings.Repeat("0", 121))
	d.firstOpen = coverageDoc(th, strings.Repeat("1", 8)+strings.Repeat("0", 113))
	d.allOpen = coverageDoc(th, strings.Repeat("1", 121))

	build := func(about, hash string, refuted []refutation, outcome func(i int, x []string) format.Value) {
		outcomes := make([]format.Value, len(d.lists))
		for i, x := range d.lists {
			outcomes[i] = outcome(i, x)
		}
		d.artifacts = append(d.artifacts, dedupArtifact{about, artifactDoc(h, outcomes), hash, refuted})
	}
	first := func(_ int, x []string) format.Value { return valueOutcome(listValue(firstSeen(x))) }
	build("gives first(x)", "ef21d748df880e0b5a88876801299d36bb5267d53f1cf90c89ccb79f276da27e", nil, first)
	build("gives the IDs sorted", "77d9362958dfaf22b18194c6bbb84cb8ead4228b3ff5f587158302ff01cfb815",
		[]refutation{{"first-seen order", 7, 68}},
		func(_ int, x []string) format.Value { return valueOutcome(listValue(sortedIDs(x))) })
	build("keeps each ID at its last place", "42af8a02d0e320cbe2defa01b2e8057d3b55960f6b75629fe41f9fc76ece430c",
		[]refutation{{"first-seen order", 16, 42}},
		func(_ int, x []string) format.Value { return valueOutcome(listValue(lastSeen(x))) })
	build("gives the empty list", "8a639148c682a6d0648a471d666b344156f763660ea22014d4c7f38fb76ac9bf",
		[]refutation{{"same IDs", 1, 120}, {"first-seen order", 1, 120}},
		func(_ int, _ []string) format.Value { return valueOutcome(listValue(nil)) })
	build("error for the empty list", "f038d543e802e03f2325400bebb5734516f8b2226f2af637f5c1dca53724ec4e",
		[]refutation{{BuiltIn, 0, 1}},
		func(i int, x []string) format.Value {
			if len(x) == 0 {
				return kindOutcome(format.OutcomeError)
			}
			return first(i, x)
		})
	build("fault for four equal IDs", "25811e6acd1bd0e8fcbf5ee1f6b349f8bd21550a148c146af0b2d5d1657884ef",
		[]refutation{{BuiltIn, 40, 3}},
		func(i int, x []string) format.Value {
			if len(x) == 4 && len(firstSeen(x)) == 1 {
				return kindOutcome(format.OutcomeFault)
			}
			return first(i, x)
		})
	build(`gives ["D"] for the empty list`, "3f6ea62f82afc420f04809398bf0355c7939536c4886fec0d2ac16ddecf02c79",
		[]refutation{{BuiltIn, 0, 1}},
		func(i int, x []string) format.Value {
			if len(x) == 0 {
				return valueOutcome(listValue([]string{"D"}))
			}
			return first(i, x)
		})
	return d, nil
}

// artifactWith gives the first artifact with the outcome of case i
// replaced.
func (d *dedupDocs) artifactWith(i int, outcome format.Value) format.Value {
	outcomes := make([]format.Value, len(d.lists))
	for k, x := range d.lists {
		outcomes[k] = valueOutcome(listValue(firstSeen(x)))
	}
	outcomes[i] = outcome
	return artifactDoc(d.scope.Hash(), outcomes)
}

func mustTables(t *testing.T, v format.Value, sc *scope.Function) *FunctionTables {
	t.Helper()
	tb, err := ParseFunctionTables(v, sc)
	if err != nil {
		t.Fatalf("tables: %v", err)
	}
	return tb
}

func mustCoverage(t *testing.T, v format.Value, tablesHash string, cases int) *Coverage {
	t.Helper()
	c, err := ParseCoverage(v, tablesHash, cases)
	if err != nil {
		t.Fatalf("coverage: %v", err)
	}
	return c
}

func mustArtifact(t *testing.T, v format.Value, sc *scope.Function) *FunctionArtifact {
	t.Helper()
	a, err := ParseFunctionArtifact(v, sc, scope.DefaultSizes())
	if err != nil {
		t.Fatalf("artifact: %v", err)
	}
	return a
}

func decodeText(t *testing.T, text string) format.Value {
	t.Helper()
	v, err := format.Decode([]byte(text), format.DefaultLimits())
	if err != nil {
		t.Fatalf("decode %q: %v", text, err)
	}
	return v
}
