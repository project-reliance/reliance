package tabulate

import (
	"bytes"
	"context"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"reliance/internal/agreement"
	"reliance/internal/format"
	"reliance/internal/profile"
	"reliance/internal/scope"
	"reliance/internal/table"
)

// This file runs the deploy window example end to end, from the files of
// examples/deploy-window: it builds the tables of the four readings with
// the in-process runner, asks the two questions, freezes the agreement,
// and checks both implementations against it.

var (
	isFalse = agreement.Outcome{Index: 0}
	isTrue  = agreement.Outcome{Index: 1}
)

// deployRun is everything one pass over the example builds.
type deployRun struct {
	sources        []exampleSource
	tables         []format.Value
	tableRecords   []format.Value
	artifacts      []format.Value // a.star, then b.star
	artifactRecord []format.Value
	tablesTime     time.Duration
	artifactTime   time.Duration
}

// readingRule gives what a reading allows, written in Go apart from the
// Starlark of the example: admins may deploy unless the reading lets a
// freeze stop them and there is one; engineers may deploy on Mon to Fri
// without a freeze from 09:00 up to 17:00, and at 17:00 when it is open;
// contractors never may.
func readingRule(freezeStopsAdmins, fiveOpen bool) func(format.Value) bool {
	return func(x format.Value) bool {
		get := func(key string) format.Value { v, _ := x.Get(key); return v }
		day, _ := get("day").AsString()
		freeze, _ := get("freeze").AsBool()
		role, _ := get("role").AsString()
		clock, _ := get("time").AsString()
		switch role {
		case "admin":
			return !freeze || !freezeStopsAdmins
		case "engineer":
			weekday := day != "Sat" && day != "Sun"
			inHours := clock >= "09:00" && (clock < "17:00" || (fiveOpen && clock == "17:00"))
			return weekday && !freeze && inHours
		}
		return false
	}
}

var deployRules = []func(format.Value) bool{
	readingRule(false, false), // r1
	readingRule(true, false),  // r2
	readingRule(false, true),  // r3
	readingRule(true, true),   // r4
}

// buildDeploy builds the tables of the four readings and the artifact
// tables of a.star and b.star. It checks that every build used one runner
// of the right role, loaded once and stopped.
func buildDeploy(t *testing.T, sc *scope.Function, p *profile.Profile, gate Identity) deployRun {
	t.Helper()
	var run deployRun
	begin := time.Now()
	for _, name := range deployReadings {
		e := readExampleSource(t, sc, name)
		s := &inProcessStarter{}
		tables, record, prob, err := BuildTables(context.Background(), s.start, p, gate, sc, e.src, e.hash, e.module)
		if err != nil || prob != nil {
			t.Fatalf("BuildTables %s: %v, %+v", name, err, prob)
		}
		checkInProcess(t, s, RolePredicates)
		run.sources = append(run.sources, e)
		run.tables = append(run.tables, tables)
		run.tableRecords = append(run.tableRecords, record)
	}
	run.tablesTime = time.Since(begin)

	begin = time.Now()
	for _, name := range []string{"a.star", "b.star"} {
		s := &inProcessStarter{}
		doc, record, prob, err := Tabulate(context.Background(), s.start, p, gate, sc, readExample(t, name))
		if err != nil || prob != nil {
			t.Fatalf("Tabulate %s: %v, %+v", name, err, prob)
		}
		checkInProcess(t, s, RoleArtifact)
		checkRunnerBytes(t, name, sc, doc, s.runners[0].replies)
		run.artifacts = append(run.artifacts, doc)
		run.artifactRecord = append(run.artifactRecord, record)
	}
	run.artifactTime = time.Since(begin)
	return run
}

func checkInProcess(t *testing.T, s *inProcessStarter, role Role) {
	t.Helper()
	if len(s.runners) != 1 {
		t.Fatalf("%d runners were started, want 1", len(s.runners))
	}
	r := s.runners[0]
	if r.role != role || r.loads != 1 || !r.stopped {
		t.Fatalf("the runner had the role %s, %d loads and stopped %v; want %s, 1 load, stopped", r.role, r.loads, r.stopped, role)
	}
}

// checkRunnerBytes checks, for every case, that the value of the outcome in
// the artifact table has exactly the bytes that the runner gave.
func checkRunnerBytes(t *testing.T, name string, sc *scope.Function, doc format.Value, replies [][]byte) {
	t.Helper()
	a, err := table.ParseFunctionArtifact(doc, sc, scope.DefaultSizes())
	if err != nil {
		t.Fatalf("%s: the artifact table does not parse: %v", name, err)
	}
	if len(replies) != sc.Cases() {
		t.Fatalf("%s: the runner gave %d values, want one for each of the %d cases", name, len(replies), sc.Cases())
	}
	for i := range sc.Cases() {
		o := a.Outcome(i)
		if o.Kind != format.OutcomeValue || !bytes.Equal(format.Canonical(o.Value), replies[i]) {
			t.Fatalf("%s case %d: the table holds %s, the runner gave %s", name, i, format.Canonical(o.Value), replies[i])
		}
	}
}

func deployInput(day string, freeze bool, role, clock string) format.Value {
	return format.MustRecord(field("day", str(day)), field("freeze", format.Bool(freeze)), field("role", str(role)), field("time", str(clock)))
}

func TestDeployWindowEndToEnd(t *testing.T) {
	sc := deployScope(t)
	p := profile.Default(profile.ThisGate())
	gate := Identity{Version: "0.3.0", Revision: strings.Repeat("0123456789", 4)}
	run := buildDeploy(t, sc, p, gate)
	t.Logf("built the tables of 4 readings in %v (%d predicate calls) and 2 artifact tables in %v (%d calls)",
		run.tablesTime, 4*sc.Cases()*sc.Outcomes(), run.artifactTime, 2*sc.Cases())

	// Every reading's tables say what the reading means, case by case.
	cands := make([]agreement.Candidate, len(run.tables))
	for k, doc := range run.tables {
		tables, err := table.ParseFunctionTables(doc, sc)
		if err != nil {
			t.Fatalf("the tables of %s do not parse: %v", deployReadings[k], err)
		}
		cands[k] = agreement.Candidate{Doc: doc, Tables: tables}
		for i := range sc.Cases() {
			want := []agreement.Outcome{isFalse}
			if deployRules[k](sc.Input(i)) {
				want = []agreement.Outcome{isTrue}
			}
			if got := agreement.Allowed(tables, sc, i); !slices.Equal(got, want) {
				t.Fatalf("%s case %d %s: the tables allow %v, want %v", deployReadings[k], i, format.Canonical(sc.Input(i)), got, want)
			}
		}
	}

	alive := agreement.Alive(cands, sc, nil)
	if got := agreement.Disagreements(cands, sc, alive); got != 341 {
		t.Fatalf("the four readings disagree on %d cases, want 341", got)
	}
	t.Logf("the four readings disagree on 341 of %d cases", sc.Cases())

	// The first question and its answer "refused".
	q, ok := agreement.NextQuestion(cands, sc, alive, nil)
	want := agreement.Question{Case: 82, Options: []agreement.Option{
		{Outcomes: []agreement.Outcome{isFalse}, Candidates: []int{0, 1}},
		{Outcomes: []agreement.Outcome{isTrue}, Candidates: []int{2, 3}},
	}}
	if !ok || !reflect.DeepEqual(q, want) || !format.Equal(sc.Input(82), deployInput("Mon", false, "engineer", "17:00")) {
		t.Fatalf("the first question = %v, %v on %s, want %v", q, ok, format.Canonical(sc.Input(q.Case)), want)
	}
	log, err := agreement.Answer(q, []agreement.Outcome{isFalse}, 0)
	if err != nil {
		t.Fatalf("Answer: %v", err)
	}
	ds, err := agreement.InForce(log, sc)
	if err != nil {
		t.Fatalf("InForce: %v", err)
	}
	if alive = agreement.Alive(cands, sc, ds); !slices.Equal(alive, []int{0, 1}) {
		t.Fatalf("after the first answer %v are left, want r1 and r2", alive)
	}
	t.Logf("first question: case 82 %s; answer refused leaves r1 and r2", format.Canonical(sc.Input(82)))

	// The next question and its answer "refused".
	q, ok = agreement.NextQuestion(cands, sc, alive, ds)
	want = agreement.Question{Case: 144, Options: []agreement.Option{
		{Outcomes: []agreement.Outcome{isTrue}, Candidates: []int{0}},
		{Outcomes: []agreement.Outcome{isFalse}, Candidates: []int{1}},
	}}
	if !ok || !reflect.DeepEqual(q, want) || !format.Equal(sc.Input(144), deployInput("Mon", true, "admin", "00:00")) {
		t.Fatalf("the next question = %v, %v on %s, want %v", q, ok, format.Canonical(sc.Input(q.Case)), want)
	}
	more, err := agreement.Answer(q, []agreement.Outcome{isFalse}, len(log))
	if err != nil {
		t.Fatalf("Answer: %v", err)
	}
	log = append(log, more...)
	if ds, err = agreement.InForce(log, sc); err != nil {
		t.Fatalf("InForce: %v", err)
	}
	if alive = agreement.Alive(cands, sc, ds); !slices.Equal(alive, []int{1}) {
		t.Fatalf("after the next answer %v are left, want r2", alive)
	}
	if q, ok := agreement.NextQuestion(cands, sc, alive, ds); ok {
		t.Fatalf("a further question %v, want none", q)
	}
	t.Logf("next question: case 144 %s; answer refused leaves r2", format.Canonical(sc.Input(144)))

	// Freezing.
	frozen, coverage, err := agreement.Combine(cands, sc, alive, ds)
	if err != nil {
		t.Fatalf("Combine: %v", err)
	}
	if !bytes.Equal(format.Canonical(frozen), format.Canonical(run.tables[1])) {
		t.Fatalf("the frozen tables are not the tables of r2 unchanged")
	}
	frozenTables, err := table.ParseFunctionTables(frozen, sc)
	if err != nil {
		t.Fatalf("the frozen tables do not parse: %v", err)
	}
	cov, err := table.ParseCoverage(coverage, frozenTables.Hash(), sc.Cases())
	if err != nil {
		t.Fatalf("the coverage does not parse: %v", err)
	}
	if cov.Covered() != sc.Cases() {
		t.Fatalf("%d cases are covered, want all %d", cov.Covered(), sc.Cases())
	}
	if got := agreement.CheckAdoption(frozenTables, cov, sc, ds); got != (agreement.AdoptionRule{Rule: 0, Case: -1}) {
		t.Fatalf("CheckAdoption = %+v, want every rule to pass", got)
	}
	allowed, refused := 0, 0
	for i := range sc.Cases() {
		switch got := agreement.Allowed(frozenTables, sc, i); {
		case slices.Equal(got, []agreement.Outcome{isTrue}):
			allowed++
		case slices.Equal(got, []agreement.Outcome{isFalse}):
			refused++
		default:
			t.Fatalf("case %d allows %v, want exactly one outcome", i, got)
		}
	}
	if allowed != 416 || refused != 1600 {
		t.Fatalf("r2 allows %d cases and refuses %d, want 416 and 1600", allowed, refused)
	}
	t.Logf("frozen: the tables of r2 unchanged (hash %s), %s; adoption rules 1 to 4 pass; r2 allows %d cases and refuses %d",
		frozenTables.Hash(), agreement.CoverageLine(cov, sc), allowed, refused)

	// a.star is accepted.
	verdictA, err := Verdict(sc, frozen, coverage, run.artifacts[0])
	if err != nil {
		t.Fatalf("Verdict a.star: %v", err)
	}
	wantA := `{"clauses":[{"name":"gives an outcome","status":"established"},{"name":"matches the reading","status":"established"}],` +
		`"covered":2016,"table":"` + format.Hash(run.artifacts[0]) + `","verdict":"accepted"}`
	if got := string(format.Canonical(verdictA)); got != wantA {
		t.Fatalf("the verdict on a.star\n%s\nwant\n%s", got, wantA)
	}
	t.Logf("a.star: %s", format.Canonical(verdictA))

	// b.star is rejected, though it answers the two questions right.
	verdictB, err := Verdict(sc, frozen, coverage, run.artifacts[1])
	if err != nil {
		t.Fatalf("Verdict b.star: %v", err)
	}
	wantB := `{"clauses":[{"name":"gives an outcome","status":"established"},{"count":80,"first":114,"name":"matches the reading","status":"refuted"}],` +
		`"covered":2016,"table":"` + format.Hash(run.artifacts[1]) + `","verdict":"rejected"}`
	if got := string(format.Canonical(verdictB)); got != wantB {
		t.Fatalf("the verdict on b.star\n%s\nwant\n%s", got, wantB)
	}
	b, err := table.ParseFunctionArtifact(run.artifacts[1], sc, scope.DefaultSizes())
	if err != nil {
		t.Fatalf("the artifact table of b.star does not parse: %v", err)
	}
	for _, i := range []int{82, 144} {
		o := b.Outcome(i)
		j, ok := sc.OutcomeScope().Index(o.Value)
		if o.Kind != format.OutcomeValue || !ok || !frozenTables.AllowsValue(i, int(j)) {
			t.Fatalf("b.star gives %s on case %d, which the agreement does not allow", format.Canonical(o.Value), i)
		}
	}
	t.Logf("b.star: %s; it answers cases 82 and 144 right", format.Canonical(verdictB))

	// The same inputs give the same documents again, byte for byte.
	again := buildDeploy(t, sc, p, gate)
	same := func(what string, a, b []format.Value) {
		t.Helper()
		if len(a) != len(b) {
			t.Fatalf("%s: %d documents, then %d", what, len(a), len(b))
		}
		for k := range a {
			if !bytes.Equal(format.Canonical(a[k]), format.Canonical(b[k])) {
				t.Fatalf("%s %d differs between two builds", what, k)
			}
		}
	}
	same("tables", run.tables, again.tables)
	same("build record of tables", run.tableRecords, again.tableRecords)
	same("artifact table", run.artifacts, again.artifacts)
	same("build record of an artifact table", run.artifactRecord, again.artifactRecord)
	for k, record := range run.tableRecords {
		wantRecord := `{"format":1,"gate":{"revision":"` + gate.Revision + `","version":"0.3.0"},"made":"tables",` +
			`"module":"` + run.sources[k].src.Module + `","profile":"` + p.Hash() + `",` +
			`"result":"` + format.Hash(run.tables[k]) + `","source":"` + run.sources[k].hash + `","type":"build"}`
		if got := string(format.Canonical(record)); got != wantRecord {
			t.Fatalf("the build record of %s\n%s\nwant\n%s", deployReadings[k], got, wantRecord)
		}
	}
	for k, name := range []string{"a.star", "b.star"} {
		wantRecord := `{"format":1,"gate":{"revision":"` + gate.Revision + `","version":"0.3.0"},"made":"artifact-table",` +
			`"module":"` + format.HashBytes(readExample(t, name)) + `","profile":"` + p.Hash() + `",` +
			`"result":"` + format.Hash(run.artifacts[k]) + `","source":"` + sc.Hash() + `","type":"build"}`
		if got := string(format.Canonical(run.artifactRecord[k])); got != wantRecord {
			t.Fatalf("the build record of %s\n%s\nwant\n%s", name, got, wantRecord)
		}
	}
	t.Logf("a second pass gave the same 4 tables, 2 artifact tables and 6 build records, byte for byte (second pass: %v and %v)",
		again.tablesTime, again.artifactTime)
}
