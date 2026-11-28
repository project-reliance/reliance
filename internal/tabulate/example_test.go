package tabulate

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"unicode/utf8"

	"reliance/internal/dialect"
	"reliance/internal/format"
	"reliance/internal/profile"
	"reliance/internal/scope"
)

// This file reads the deploy window example from examples/deploy-window and
// checks that its files fit together.

const exampleDir = "../../examples/deploy-window"

const deployRequest = "Engineers can deploy from 9 to 5 on weekdays, unless there is a release freeze. Admins can deploy at any time."

var (
	deployDays     = []string{"Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Sun"}
	deployRoles    = []string{"admin", "engineer", "contractor"}
	deployReadings = []string{"r1", "r2", "r3", "r4"}
)

// deployTimes gives "00:00", "00:30", ... "23:30".
func deployTimes() []string {
	times := make([]string, 48)
	for k := range times {
		times[k] = fmt.Sprintf("%02d:%02d", k/2, k%2*30)
	}
	return times
}

func valuesDesc(items []string) format.Value {
	values := make([]format.Value, len(items))
	for k, s := range items {
		values[k] = str(s)
	}
	return format.MustRecord(field("form", str("values")), field("values", format.List(values)))
}

// deployScope builds the scope of the deploy window example, the same
// document as the deploy test of the agreement package builds, so it has
// the same hash.
func deployScope(t *testing.T) *scope.Function {
	t.Helper()
	inputs := format.MustRecord(
		field("form", str("record")),
		field("fields", format.MustRecord(
			field("day", valuesDesc(deployDays)),
			field("freeze", format.MustRecord(field("form", str("bool")))),
			field("role", valuesDesc(deployRoles)),
			field("time", valuesDesc(deployTimes())),
		)),
	)
	doc := format.MustRecord(
		field("format", format.MustInt(1)),
		field("type", str("scope")),
		field("kind", str("function")),
		field("inputs", inputs),
		field("filter", format.Null()),
		field("outcomes", format.MustRecord(field("form", str("bool")))),
	)
	sc, err := scope.ParseFunction(doc, scope.DefaultSizes())
	if err != nil {
		t.Fatalf("deploy scope: %v", err)
	}
	return sc
}

func readExample(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(exampleDir, name))
	if err != nil {
		t.Fatalf("the example file: %v", err)
	}
	return data
}

// exampleSource is one reading of the example: its source as read from its
// file, the hash of that document, and its module.
type exampleSource struct {
	name   string
	src    *AgreementSource
	hash   string
	module []byte
}

// readExampleSource reads rN.json with the strict decoder and rN.star as
// bytes, and checks that the source names this scope and this module.
func readExampleSource(t *testing.T, sc *scope.Function, name string) exampleSource {
	t.Helper()
	v, err := format.Decode(readExample(t, name+".json"), format.DefaultLimits())
	if err != nil {
		t.Fatalf("%s.json: %v", name, err)
	}
	src, err := ParseAgreementSource(v)
	if err != nil {
		t.Fatalf("%s.json: %v", name, err)
	}
	module := readExample(t, name+".star")
	if src.Scope != sc.Hash() {
		t.Fatalf("%s.json names the scope %s, want %s", name, src.Scope, sc.Hash())
	}
	if src.Module != format.HashBytes(module) {
		t.Fatalf("%s.json names the module %s, want the hash of %s.star %s", name, src.Module, name, format.HashBytes(module))
	}
	return exampleSource{name: name, src: src, hash: format.Hash(v), module: module}
}

func TestExampleFilesFitTogether(t *testing.T) {
	sc := deployScope(t)
	if sc.Cases() != 2016 || sc.Outcomes() != 2 {
		t.Fatalf("the scope has %d cases and %d outcomes, want 2016 and 2", sc.Cases(), sc.Outcomes())
	}
	statements := map[string]bool{}
	for _, name := range deployReadings {
		e := readExampleSource(t, sc, name)
		if e.src.Request != deployRequest {
			t.Fatalf("%s.json has the request %q", name, e.src.Request)
		}
		if len(e.src.Clauses) != 1 {
			t.Fatalf("%s.json has %d clauses, want 1", name, len(e.src.Clauses))
		}
		c := e.src.Clauses[0]
		if c.Name != "matches the reading" || c.About != "value" || c.Statement == "" {
			t.Fatalf("%s.json has the clause %+v", name, c)
		}
		if statements[c.Statement] {
			t.Fatalf("%s.json has the statement of another reading", name)
		}
		statements[c.Statement] = true
	}
	p := profile.Default(profile.ThisGate())
	for _, name := range []string{"a.star", "b.star", "README.md"} {
		data := readExample(t, name)
		if !utf8.Valid(data) || len(data) == 0 || len(data) > p.SourceBytes() {
			t.Fatalf("%s is empty, too long or not UTF-8", name)
		}
	}

	// Every module loads in the dialect with the functions it must have.
	lim := dialect.Limits{Steps: p.Steps(), ValueBytes: p.ValueBytes()}
	for _, c := range []struct {
		file string
		need dialect.Need
	}{
		{"r1.star", dialect.Need{Name: "matches_reading", Params: 2}},
		{"r2.star", dialect.Need{Name: "matches_reading", Params: 2}},
		{"r3.star", dialect.Need{Name: "matches_reading", Params: 2}},
		{"r4.star", dialect.Need{Name: "matches_reading", Params: 2}},
		{"a.star", dialect.Need{Name: "run", Params: 1}},
		{"b.star", dialect.Need{Name: "run", Params: 1}},
	} {
		if _, lerr := dialect.Load(readExample(t, c.file), []dialect.Need{c.need}, lim); lerr != nil {
			t.Fatalf("%s does not load: %v", c.file, lerr)
		}
	}
}
