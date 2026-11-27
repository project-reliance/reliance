package table

import (
	"errors"
	"strings"
	"testing"

	"reliance/internal/format"
	"reliance/internal/scope"
)

// The documents of section 13.7, as the text shown there.
const (
	oppositeScopeText    = `{"filter":null,"format":1,"inputs":{"form":"bool"},"kind":"function","outcomes":{"form":"bool"},"type":"scope"}`
	oppositeTablesText   = `{"clauses":[{"about":"value","name":"gives the opposite","rows":["01","10"]}],"format":1,"scope":"33ae88504523cd95d9412763a72846085063f4e20a8ad291f4425d71dcc9b0c0","type":"function-tables"}`
	oppositeCoverageText = `{"format":1,"open":"00","tables":"74728e57f1e72eb4920e016028bf5619b193432ea3ab86eff54882983e95c9be","type":"coverage"}`
	oppositeP            = `{"format":1,"outcomes":[{"kind":"value","value":true},{"kind":"value","value":false}],"scope":"33ae88504523cd95d9412763a72846085063f4e20a8ad291f4425d71dcc9b0c0","type":"function-artifact-table"}`
	oppositeQ            = `{"format":1,"outcomes":[{"kind":"value","value":true},{"kind":"value","value":true}],"scope":"33ae88504523cd95d9412763a72846085063f4e20a8ad291f4425d71dcc9b0c0","type":"function-artifact-table"}`
	oppositeP2Hex        = "7b20227479706522203a202266756e6374696f6e2d61727469666163742d7461626c65222c092273636f7065223a2233336165383835303435323363643935643934313237363361373238343630383530363366346532306138616432393166343432356437316463633962306330222c20226f7574636f6d6573223a5b207b2276616c7565223a747275652c226b696e64223a2276616c7565227d2c207b226b696e64223a2276616c7565222c2276616c7565223a66616c73657d205d2c2022666f726d6174223a31207d"

	oppositeTablesHash   = "74728e57f1e72eb4920e016028bf5619b193432ea3ab86eff54882983e95c9be"
	oppositeCoverageHash = "cf9b3dfa4563d95266fa056875ca1148085a82f60089267f89f5545fd7a9d5fd"
	oppositePHash        = "5b4c1f59e9685eeb3068bc014969223a4ae314688dd26f3e0d33117fac141c94"
	oppositeQHash        = "83224afe3f4d1753123b50ce2c5b794f17ea21e8398afe3765081c62c475160f"
)

func expectRule(t *testing.T, err error, rules ...string) {
	t.Helper()
	var de *format.DocError
	if !errors.As(err, &de) {
		t.Fatalf("error %v is not a DocError, want %v", err, rules)
	}
	for _, rule := range rules {
		if de.Rule == rule {
			return
		}
	}
	t.Fatalf("rule %s (%v), want one of %v", de.Rule, err, rules)
}

func oppositeScope(t *testing.T) *scope.Function {
	t.Helper()
	sc, err := scope.ParseFunction(decodeText(t, oppositeScopeText), scope.DefaultSizes())
	if err != nil {
		t.Fatal(err)
	}
	return sc
}

func TestDedupTables(t *testing.T) {
	d := dedup(t)
	if n := len(format.Canonical(d.tables)); n != 45284 {
		t.Fatalf("canonical text of %d bytes", n)
	}
	tb := mustTables(t, d.tables, d.scope)
	if tb.Hash() != "6be432c08fa35fda376861355c9ff41f42eb0c913c338e4f7699cd5c08cb82ec" {
		t.Fatalf("hash %s", tb.Hash())
	}
	want := []string{"same IDs", "no duplicates", "first-seen order"}
	if got := tb.ClauseNames(); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("clause names %q", got)
	}
	if tb.HasErrorClause() {
		t.Fatal("the first tables have an error clause")
	}
}

// onesOf gives the positions of the 1 bits of clause c in row i.
func onesOf(tb *FunctionTables, c, i int) []int {
	var out []int
	for j := range tb.m {
		if tb.clauses[c].allowsValue(tb.m, i, j) {
			out = append(out, j)
		}
	}
	return out
}

func TestDedupRows(t *testing.T) {
	d := dedup(t)
	tb := mustTables(t, d.tables, d.scope)
	if ones := onesOf(tb, 0, 5); len(ones) < 2 || ones[0] != 5 || ones[1] != 7 {
		t.Fatalf("row 5 of same IDs has its 1 bits at %v", ones)
	}
	if ones := onesOf(tb, 2, 7); len(ones) != 1 || ones[0] != 7 {
		t.Fatalf("row 7 of first-seen order has its 1 bits at %v", ones)
	}
	if !tb.AllowsValue(7, 7) || tb.AllowsValue(7, 5) {
		t.Fatal("case 7 allows the wrong values")
	}
}

func TestDedupOtherTables(t *testing.T) {
	d := dedup(t)
	two := mustTables(t, d.twoClauses, d.scope)
	if two.Hash() != "e330922f9c9cf4b2ff0c4b7a8753af627bf12855926e19d5c83d6be3573208c2" {
		t.Fatalf("two clauses: hash %s", two.Hash())
	}
	withError := mustTables(t, d.withError, d.scope)
	if withError.Hash() != "0aa797788d8a336f7e75cb09cd1f5b154c6a3b2fe01344a01165246d0dd23ea0" {
		t.Fatalf("with the error clause: hash %s", withError.Hash())
	}
	if !withError.HasErrorClause() || !withError.AllowsError(0) || withError.AllowsError(1) {
		t.Fatal("the error clause allows the wrong cases")
	}
	if withError.AllowedCount(0) != 2 || withError.AllowedCount(1) != 1 {
		t.Fatalf("allowed counts %d and %d", withError.AllowedCount(0), withError.AllowedCount(1))
	}
}

func TestNoClauses(t *testing.T) {
	d := dedup(t)
	tb := mustTables(t, tablesDoc(d.scope.Hash()), d.scope)
	if len(tb.ClauseNames()) != 0 || tb.HasErrorClause() {
		t.Fatal("tables with no clause hold a clause")
	}
	for i := range 121 {
		if tb.AllowsError(i) || tb.AllowedCount(i) != 121 {
			t.Fatalf("case %d: error %v, %d allowed", i, tb.AllowsError(i), tb.AllowedCount(i))
		}
		for j := range 121 {
			if !tb.AllowsValue(i, j) {
				t.Fatalf("case %d does not allow value %d", i, j)
			}
		}
	}
}

func TestOppositeDocuments(t *testing.T) {
	sc := oppositeScope(t)
	tb := mustTables(t, decodeText(t, oppositeTablesText), sc)
	if tb.Hash() != oppositeTablesHash {
		t.Fatalf("tables hash %s", tb.Hash())
	}
	cov := mustCoverage(t, decodeText(t, oppositeCoverageText), tb.Hash(), sc.Cases())
	if cov.Hash() != oppositeCoverageHash || cov.Covered() != 2 {
		t.Fatalf("coverage hash %s, %d covered", cov.Hash(), cov.Covered())
	}
	p := mustArtifact(t, decodeText(t, oppositeP), sc)
	q := mustArtifact(t, decodeText(t, oppositeQ), sc)
	if p.Hash() != oppositePHash || q.Hash() != oppositeQHash {
		t.Fatalf("artifact hashes %s and %s", p.Hash(), q.Hash())
	}
	p2 := mustArtifact(t, decodeText(t, string(fromHex(t, oppositeP2Hex))), sc)
	if p2.Hash() != oppositePHash {
		t.Fatalf("P2 hash %s", p2.Hash())
	}
}

func fromHex(t *testing.T, s string) []byte {
	t.Helper()
	const digits = "0123456789abcdef"
	if len(s)%2 != 0 {
		t.Fatal("odd hex")
	}
	out := make([]byte, len(s)/2)
	for i := range out {
		hi, lo := strings.IndexByte(digits, s[2*i]), strings.IndexByte(digits, s[2*i+1])
		if hi < 0 || lo < 0 {
			t.Fatalf("bad hex at %d", 2*i)
		}
		out[i] = byte(hi<<4 | lo)
	}
	return out
}

func TestTablesRejects(t *testing.T) {
	d := dedup(t)
	h := d.scope.Hash()
	rows := func(n, bits int, last string) format.Value {
		items := make([]format.Value, n)
		for i := range items {
			items[i] = str(strings.Repeat("1", bits))
		}
		if last != "" {
			items[n-1] = str(last)
		}
		return format.MustRecord(field("name", str("c")), field("about", str("value")), field("rows", format.List(items)))
	}
	tests := []struct {
		name  string
		doc   format.Value
		rules []string
	}{
		{"another scope hash", tablesDoc(strings.Repeat("0", 64), d.sameIDs), []string{"S6"}},
		{"120 rows", tablesDoc(h, rows(120, 121, "")), []string{"S6"}},
		{"a row of 120 bits", tablesDoc(h, rows(121, 121, strings.Repeat("1", 120))), []string{"S6"}},
		{"a row that holds 2", tablesDoc(h, rows(121, 121, "2"+strings.Repeat("1", 120))), []string{"S6"}},
		{"an error clause of 120 bits", tablesDoc(h, errorClause("e", strings.Repeat("1", 120))), []string{"S6"}},
		{"two clauses named alike", tablesDoc(h, d.sameIDs, d.sameIDs), []string{"S6"}},
		{"a clause named gives an outcome", tablesDoc(h, errorClause(BuiltIn, strings.Repeat("1", 121))), []string{"S6"}},
		{"about other", tablesDoc(h, format.MustRecord(field("name", str("c")), field("about", str("other")), field("rows", format.List(nil)))), []string{"S6"}},
		{"a value clause with cases", tablesDoc(h, format.MustRecord(field("name", str("c")), field("about", str("value")), field("cases", str(strings.Repeat("1", 121))))), []string{"S4", "S5"}},
		{"an error clause with rows", tablesDoc(h, format.MustRecord(field("name", str("c")), field("about", str("error")), field("rows", format.List(nil)))), []string{"S4", "S5"}},
		{"a name with a space at its end", tablesDoc(h, errorClause("c ", strings.Repeat("1", 121))), []string{"S6"}},
		{"a clause that is not a record", tablesDoc(h, str("c")), []string{"S1"}},
		{"the type of a handler", format.MustRecord(field("format", format.MustInt(1)), field("type", str("handler-tables")), field("scope", str(h)), field("clauses", format.List(nil))), []string{"S3"}},
	}
	for _, tt := range tests {
		_, err := ParseFunctionTables(tt.doc, d.scope)
		if err == nil {
			t.Fatalf("%s: accepted", tt.name)
		}
		expectRule(t, err, tt.rules...)
	}
}

// A scope with 1 case and 9007199254740991 outcomes. N * M is at the
// largest pair limit, far more bits than memory holds.
const (
	wideScopeText      = `{"filter":null,"format":1,"inputs":{"form":"values","values":[0]},"kind":"function","outcomes":{"form":"int","max":9007199254740990,"min":0},"type":"scope"}`
	wideScopeHash      = "e87b6bac02a50017f6534060071e8caecc6da6bffdb6f32563f76bd524ca57db"
	wideShortRowText   = `{"clauses":[{"about":"value","name":"short row","rows":["01"]}],"format":1,"scope":"e87b6bac02a50017f6534060071e8caecc6da6bffdb6f32563f76bd524ca57db","type":"function-tables"}`
	wideErrorOnlyText  = `{"clauses":[{"about":"error","cases":"0","name":"never an error"}],"format":1,"scope":"e87b6bac02a50017f6534060071e8caecc6da6bffdb6f32563f76bd524ca57db","type":"function-tables"}`
	wideErrorOnlyHash  = "2cd9638c23b7438426b7d832d3730a897b6e18721cdaf3353eb5314058d6ecf2"
	wideOutcomeCount   = 9007199254740991
	wideScopeTextBytes = 156
)

func wideScope(t *testing.T) *scope.Function {
	t.Helper()
	sz := scope.DefaultSizes()
	sz.MaxPairs = format.MaxInt
	sc, err := scope.ParseFunction(decodeText(t, wideScopeText), sz)
	if err != nil {
		t.Fatal(err)
	}
	if len(wideScopeText) != wideScopeTextBytes || sc.Hash() != wideScopeHash || sc.Cases() != 1 || sc.Outcomes() != wideOutcomeCount {
		t.Fatalf("scope hash %s, %d cases, %d outcomes", sc.Hash(), sc.Cases(), sc.Outcomes())
	}
	return sc
}

// The rows are tested before their bits are sized, so a short row is a
// rejection and not a request for more memory than exists.
func TestRowsTestedBeforeBitsAreSized(t *testing.T) {
	sc := wideScope(t)
	if len(wideShortRowText) != 175 || len(wideErrorOnlyText) != 178 {
		t.Fatalf("tables of %d and %d bytes", len(wideShortRowText), len(wideErrorOnlyText))
	}
	_, err := ParseFunctionTables(decodeText(t, wideShortRowText), sc)
	expectRule(t, err, "S6")

	tb, err := ParseFunctionTables(decodeText(t, wideErrorOnlyText), sc)
	if err != nil {
		t.Fatal(err)
	}
	if tb.Hash() != wideErrorOnlyHash {
		t.Fatalf("hash %s", tb.Hash())
	}
	if !tb.AllowsValue(0, 5) || tb.AllowsError(0) || tb.AllowedCount(0) != wideOutcomeCount {
		t.Fatalf("AllowsValue %v, AllowsError %v, AllowedCount %d", tb.AllowsValue(0, 5), tb.AllowsError(0), tb.AllowedCount(0))
	}
}

func TestShortRowOfDedupTables(t *testing.T) {
	d := dedup(t)
	rows := make([]format.Value, 121)
	for i := range rows {
		rows[i] = str(strings.Repeat("1", 121))
	}
	rows[100] = str(strings.Repeat("1", 120))
	c := format.MustRecord(field("name", str("c")), field("about", str("value")), field("rows", format.List(rows)))
	_, err := ParseFunctionTables(tablesDoc(d.scope.Hash(), c), d.scope)
	expectRule(t, err, "S6")
}
