package agreement

import (
	"bytes"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"reliance/internal/format"
	"reliance/internal/scope"
	"reliance/internal/table"
)

// This file is the deploy window example. Four candidate rules say when a
// deploy is allowed, by day, freeze, role and time. Two answers pick one of
// them, and the agreement that follows is checked against a faulty and a
// corrected implementation. Every document is built here in Go.

var (
	deployDays  = []string{"Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Sun"}
	deployRoles = []string{"admin", "engineer", "contractor"}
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

// candidateRule gives one candidate rule as a Go function of the day by its
// place in the week, the freeze, the role and the time in minutes after
// midnight. Admins are always allowed, or only without a freeze. Engineers
// are allowed on Mon to Fri without a freeze from 09:00 to before 17:00,
// or to 17:00 included. Contractors never are.
func candidateRule(adminIgnoresFreeze, fiveIncluded bool) func(day int, freeze bool, role string, minute int) bool {
	return func(day int, freeze bool, role string, minute int) bool {
		switch role {
		case "admin":
			return adminIgnoresFreeze || !freeze
		case "engineer":
			end := 17 * 60
			inHours := minute >= 9*60 && (minute < end || (fiveIncluded && minute == end))
			return day < 5 && !freeze && inHours
		}
		return false
	}
}

var (
	ruleR1 = candidateRule(true, false)  // admins ignore a freeze, 17:00 closed
	ruleR2 = candidateRule(false, false) // a freeze stops admins, 17:00 closed
	ruleR3 = candidateRule(true, true)   // admins ignore a freeze, 17:00 open
	ruleR4 = candidateRule(false, true)  // a freeze stops admins, 17:00 open
)

// deployCandidate builds the tables of one rule: one value clause named
// "deploy rule", whose rows come in listing order, which takes the keys
// in ascending order: day, freeze, role, time.
func deployCandidate(t *testing.T, sc *scope.Function, rule func(int, bool, string, int) bool) Candidate {
	t.Helper()
	var rows []string
	for day := range deployDays {
		for _, freeze := range []bool{false, true} {
			for _, role := range deployRoles {
				for k := range 48 {
					if rule(day, freeze, role, k*30) {
						rows = append(rows, "01")
					} else {
						rows = append(rows, "10")
					}
				}
			}
		}
	}
	return candidate(t, sc, valueClause("deploy rule", rows...))
}

// deployInput is one input record, read back from the scope.
type deployInput struct {
	day    string
	freeze bool
	role   string
	clock  string
}

func readDeployInput(t *testing.T, v format.Value) deployInput {
	t.Helper()
	var in deployInput
	var ok [4]bool
	get := func(key string) format.Value { f, _ := v.Get(key); return f }
	in.day, ok[0] = get("day").AsString()
	in.freeze, ok[1] = get("freeze").AsBool()
	in.role, ok[2] = get("role").AsString()
	in.clock, ok[3] = get("time").AsString()
	if ok != [4]bool{true, true, true, true} {
		t.Fatalf("the input %s is not a deploy input", format.Canonical(v))
	}
	return in
}

func (in deployInput) weekday() bool { return in.day != "Sat" && in.day != "Sun" }

// intendedR2 gives the value that R2 means for one input. It is written
// apart from candidateRule: it reads the input record and compares the
// times as text.
func intendedR2(in deployInput) bool {
	if in.role == "admin" {
		return !in.freeze
	}
	if in.role == "engineer" {
		return in.weekday() && !in.freeze && in.clock >= "09:00" && in.clock < "17:00"
	}
	return false
}

// faultyB is the code of B: a freeze gives false; else an admin gives true;
// else any role gives true on Mon to Fri from 09:00 to before 17:00, and
// false otherwise.
func faultyB(in deployInput) bool {
	if in.freeze {
		return false
	}
	if in.role == "admin" {
		return true
	}
	return in.weekday() && in.clock >= "09:00" && in.clock < "17:00"
}

// correctedB is the code of B with contractors never allowed.
func correctedB(in deployInput) bool {
	if in.freeze {
		return false
	}
	if in.role == "admin" {
		return true
	}
	if in.role == "contractor" {
		return false
	}
	return in.weekday() && in.clock >= "09:00" && in.clock < "17:00"
}

// deployArtifact builds the artifact table of code over every case and
// parses it.
func deployArtifact(t *testing.T, sc *scope.Function, code func(deployInput) bool) *table.FunctionArtifact {
	t.Helper()
	outcomes := make([]format.Value, sc.Cases())
	for i := range outcomes {
		v := format.Bool(code(readDeployInput(t, sc.Input(i))))
		outcomes[i] = format.Outcome{Kind: format.OutcomeValue, Value: v}.Record()
	}
	doc := format.MustRecord(
		field("format", format.MustInt(1)),
		field("type", str("function-artifact-table")),
		field("scope", str(sc.Hash())),
		field("outcomes", format.List(outcomes)),
	)
	a, err := table.ParseFunctionArtifact(doc, sc, scope.DefaultSizes())
	if err != nil {
		t.Fatalf("artifact table: %v", err)
	}
	return a
}

// clauseStatus is one clause of a verdict, read as section 8 defines it.
type clauseStatus struct {
	name, status string
	first, count int64
}

func readVerdict(t *testing.T, v format.Value) (verdict string, covered int64, clauses []clauseStatus) {
	t.Helper()
	get := func(r format.Value, key string) format.Value { f, _ := r.Get(key); return f }
	verdict, _ = get(v, "verdict").AsString()
	covered, _ = get(v, "covered").AsInt()
	items, _ := get(v, "clauses").AsList()
	for _, item := range items {
		var c clauseStatus
		c.name, _ = get(item, "name").AsString()
		c.status, _ = get(item, "status").AsString()
		c.first, _ = get(item, "first").AsInt()
		c.count, _ = get(item, "count").AsInt()
		clauses = append(clauses, c)
	}
	return verdict, covered, clauses
}

func deployRecord(day string, freeze bool, role, clock string) format.Value {
	return format.MustRecord(field("day", str(day)), field("freeze", format.Bool(freeze)), field("role", str(role)), field("time", str(clock)))
}

func TestDeployWindow(t *testing.T) {
	sc := deployScope(t)
	if sc.Cases() != 2016 || sc.Outcomes() != 2 {
		t.Fatalf("the scope has %d cases and %d outcomes, want 2016 and 2", sc.Cases(), sc.Outcomes())
	}
	t.Logf("scope: %d cases, %d outcomes", sc.Cases(), sc.Outcomes())
	for _, c := range []struct {
		i    int
		want format.Value
	}{
		{82, deployRecord("Mon", false, "engineer", "17:00")},
		{144, deployRecord("Mon", true, "admin", "00:00")},
		{114, deployRecord("Mon", false, "contractor", "09:00")},
	} {
		if got := sc.Input(c.i); !format.Equal(got, c.want) {
			t.Fatalf("case %d is %s, want %s", c.i, format.Canonical(got), format.Canonical(c.want))
		}
		t.Logf("case %d is %s", c.i, format.Canonical(sc.Input(c.i)))
	}

	cands := []Candidate{
		deployCandidate(t, sc, ruleR1),
		deployCandidate(t, sc, ruleR2),
		deployCandidate(t, sc, ruleR3),
		deployCandidate(t, sc, ruleR4),
	}
	alive := Alive(cands, sc, nil)
	if !slices.Equal(alive, []int{0, 1, 2, 3}) {
		t.Fatalf("Alive = %v, want all four", alive)
	}
	if got := Disagreements(cands, sc, alive); got != 341 {
		t.Fatalf("Disagreements = %d, want 341", got)
	}
	t.Logf("disagreements over R1 to R4: 341")

	// The first question and its answer.
	q, ok := NextQuestion(cands, sc, alive, nil)
	want := Question{Case: 82, Options: []Option{
		{Outcomes: []Outcome{isFalse}, Candidates: []int{0, 1}},
		{Outcomes: []Outcome{isTrue}, Candidates: []int{2, 3}},
	}}
	if !ok || !reflect.DeepEqual(q, want) {
		t.Fatalf("the first question = %v, %v, want %v", q, ok, want)
	}
	t.Logf("first question: case 82, options {false} from R1 and R2, then {true} from R3 and R4")
	log, err := Answer(q, []Outcome{isFalse}, 0)
	if err != nil {
		t.Fatalf("Answer: %v", err)
	}
	if !slices.Equal(log, []Decision{accept(0, 82, isFalse), reject(1, 82, isTrue)}) {
		t.Fatalf("the first answer = %v", log)
	}
	ds, err := InForce(log, sc)
	if err != nil {
		t.Fatalf("InForce: %v", err)
	}
	alive = Alive(cands, sc, ds)
	if !slices.Equal(alive, []int{0, 1}) {
		t.Fatalf("Alive after the first answer = %v, want R1 and R2", alive)
	}
	t.Logf("answer {false}: R1 and R2 are left")

	// The second question and its answer.
	q, ok = NextQuestion(cands, sc, alive, ds)
	want = Question{Case: 144, Options: []Option{
		{Outcomes: []Outcome{isTrue}, Candidates: []int{0}},
		{Outcomes: []Outcome{isFalse}, Candidates: []int{1}},
	}}
	if !ok || !reflect.DeepEqual(q, want) {
		t.Fatalf("the second question = %v, %v, want %v", q, ok, want)
	}
	t.Logf("second question: case 144, options {true} from R1, then {false} from R2")
	more, err := Answer(q, []Outcome{isFalse}, len(log))
	if err != nil {
		t.Fatalf("Answer: %v", err)
	}
	log = append(log, more...)
	if ds, err = InForce(log, sc); err != nil {
		t.Fatalf("InForce: %v", err)
	}
	if len(ds) != 4 {
		t.Fatalf("decisions in force = %v, want four", ds)
	}
	alive = Alive(cands, sc, ds)
	if !slices.Equal(alive, []int{1}) {
		t.Fatalf("Alive after the second answer = %v, want R2 alone", alive)
	}
	if q, ok := NextQuestion(cands, sc, alive, ds); ok {
		t.Fatalf("a further question = %v, want none", q)
	}
	t.Logf("answer {false}: R2 alone is left, and there is no further question")

	// The agreement.
	tablesValue, coverageValue, err := Combine(cands, sc, alive, ds)
	if err != nil {
		t.Fatalf("Combine: %v", err)
	}
	if !bytes.Equal(format.Canonical(tablesValue), format.Canonical(cands[1].Doc)) {
		t.Fatalf("the combined tables are not the document of R2")
	}
	tables, err := table.ParseFunctionTables(tablesValue, sc)
	if err != nil {
		t.Fatalf("the combined tables do not parse: %v", err)
	}
	if tables.Hash() != cands[1].Tables.Hash() {
		t.Fatalf("the combined hash is %s, want the hash of R2 %s", tables.Hash(), cands[1].Tables.Hash())
	}
	cov, err := table.ParseCoverage(coverageValue, tables.Hash(), sc.Cases())
	if err != nil {
		t.Fatalf("the coverage does not parse: %v", err)
	}
	if want := coverageDoc(tables.Hash(), strings.Repeat("0", 2016)); !format.Equal(coverageValue, want) {
		t.Fatalf("the coverage has an open case")
	}
	t.Logf("Combine gives the document of R2 unchanged (hash %s), with no open case", tables.Hash())
	if got := CheckAdoption(tables, cov, sc, ds); got != (AdoptionRule{Rule: 0, Case: -1}) {
		t.Fatalf("CheckAdoption = %v, want rule 0", got)
	}
	t.Logf("CheckAdoption: rule 0")
	line := CoverageLine(cov, sc)
	if line != "2016 of 2016 cases can be called, 0 are open and will be refused" {
		t.Fatalf("CoverageLine = %q", line)
	}
	t.Logf("coverage line: %s", line)

	// The intended table, computed apart.
	trues, falses, adminNoFreeze, engineerHours := 0, 0, 0, 0
	for i := range sc.Cases() {
		in := readDeployInput(t, sc.Input(i))
		value := intendedR2(in)
		wantSet := []Outcome{isFalse}
		if value {
			wantSet = []Outcome{isTrue}
		}
		if got := Allowed(tables, sc, i); !slices.Equal(got, wantSet) {
			t.Fatalf("case %d %v: the tables allow %v, want %v", i, in, got, wantSet)
		}
		if !value {
			falses++
			continue
		}
		trues++
		switch {
		case in.role == "admin" && !in.freeze:
			adminNoFreeze++
		case in.role == "engineer" && !in.freeze && in.weekday() && in.clock >= "09:00" && in.clock <= "16:30":
			engineerHours++
		default:
			t.Fatalf("case %d %v allows true, outside the two groups", i, in)
		}
	}
	if trues != 416 || falses != 1600 || adminNoFreeze != 336 || engineerHours != 80 {
		t.Fatalf("true %d, false %d, admin without freeze %d, engineer in hours %d; want 416, 1600, 336, 80", trues, falses, adminNoFreeze, engineerHours)
	}
	t.Logf("intended table: every case allows exactly the value of R2; %d true, %d false; the true are %d admin cases without a freeze and %d engineer cases on weekdays from 09:00 to 16:30 without a freeze", trues, falses, adminNoFreeze, engineerHours)

	// B's faulty code.
	faulty := deployArtifact(t, sc, faultyB)
	verdict, covered, clauses := readVerdict(t, table.CheckFunction(sc, tables, cov, faulty))
	wantClauses := []clauseStatus{
		{name: table.BuiltIn, status: "established"},
		{name: "deploy rule", status: "refuted", first: 114, count: 80},
	}
	if verdict != "rejected" || covered != 2016 || !slices.Equal(clauses, wantClauses) {
		t.Fatalf("the check of the faulty code = %s, %d, %v; want rejected, 2016, %v", verdict, covered, clauses, wantClauses)
	}
	var violating []int
	for i := range sc.Cases() {
		j, ok := sc.OutcomeScope().Index(faulty.Outcome(i).Value)
		if !ok {
			t.Fatalf("case %d: the faulty code gives a value outside the outcome scope", i)
		}
		if !tables.AllowsValue(i, int(j)) {
			violating = append(violating, i)
		}
	}
	if len(violating) != 80 || violating[0] != 114 {
		t.Fatalf("violating cases = %v, want 80 from case 114", violating)
	}
	for _, i := range violating {
		if in := readDeployInput(t, sc.Input(i)); in.role != "contractor" {
			t.Fatalf("violating case %d is %v, not a contractor case", i, in)
		}
	}
	t.Logf("faulty B: verdict %s, %q refuted with %d violating cases, first case %d, all %d contractor cases", verdict, clauses[1].name, clauses[1].count, clauses[1].first, len(violating))

	// B's corrected code.
	verdict, covered, clauses = readVerdict(t, table.CheckFunction(sc, tables, cov, deployArtifact(t, sc, correctedB)))
	wantClauses = []clauseStatus{
		{name: table.BuiltIn, status: "established"},
		{name: "deploy rule", status: "established"},
	}
	if verdict != "accepted" || covered != 2016 || !slices.Equal(clauses, wantClauses) {
		t.Fatalf("the check of the corrected code = %s, %d, %v; want accepted, 2016, %v", verdict, covered, clauses, wantClauses)
	}
	t.Logf("corrected B: verdict %s, every clause established", verdict)
}
