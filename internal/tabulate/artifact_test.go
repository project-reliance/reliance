package tabulate

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"reliance/internal/dialect"
	"reliance/internal/format"
	"reliance/internal/profile"
	"reliance/internal/scope"
	"reliance/internal/table"
)

// artifactSource stands for an artifact source. The fakes never read it;
// only its hash matters.
var artifactSource = []byte("def run(x):\n    return x\n")

// intScope gives a scope whose cases are the whole numbers 0 to n - 1, with
// the outcome scope bool.
func intScope(t *testing.T, n int64) *scope.Function {
	t.Helper()
	doc := format.MustRecord(
		field("format", format.MustInt(1)),
		field("type", str("scope")),
		field("kind", str("function")),
		field("inputs", format.MustRecord(field("form", str("int")), field("min", format.MustInt(0)), field("max", format.MustInt(n-1)))),
		field("filter", format.Null()),
		field("outcomes", format.MustRecord(field("form", str("bool")))),
	)
	sc, err := scope.ParseFunction(doc, scope.DefaultSizes())
	if err != nil {
		t.Fatalf("int scope: %v", err)
	}
	return sc
}

// repliesByCase answers run(x) with the reply of the case x.
func repliesByCase(replies ...answerFunc) answerFunc {
	return func(ctx context.Context, k int, name string, args []format.Value) (format.OutcomeKind, []byte, error) {
		x, _ := args[0].AsInt()
		if name != "run" || x < 0 || int(x) >= len(replies) {
			return 0, nil, errors.New("a call the fake does not know")
		}
		return replies[x](ctx, k, name, args)
	}
}

// nested gives depth lists inside each other, the innermost empty.
func nested(depth int) string {
	return strings.Repeat("[", depth) + strings.Repeat("]", depth)
}

func TestTabulateOutcomeKinds(t *testing.T) {
	sc := intScope(t, 4)
	p := testProfile(t, 600000, 5000, 65536)
	s := &fakeStarter{runner: &fakeRunner{answer: repliesByCase(
		reply(format.OutcomeValue, `{"a":[1,"x"],"b":null}`),
		reply(format.OutcomeError, ""),
		reply(format.OutcomeFault, ""),
		reply(format.OutcomeLimit, ""),
	)}}
	doc, record, prob, err := Tabulate(context.Background(), s.start, p, testGate, sc, artifactSource)
	if err != nil || prob != nil {
		t.Fatalf("Tabulate: %v, %+v", err, prob)
	}
	checkStopped(t, s, 1)
	if !slices.Equal(s.roles, []Role{RoleArtifact}) {
		t.Fatalf("roles %v, want artifact", s.roles)
	}
	if !s.hadLimit || s.deadline <= 0 || s.deadline > p.TabulateTime() {
		t.Fatalf("the start had the deadline %v (%v), want at most %v", s.deadline, s.hadLimit, p.TabulateTime())
	}
	if !reflect.DeepEqual(s.runner.needs, [][]dialect.Need{{{Name: "run", Params: 1}}}) {
		t.Fatalf("needs %v", s.runner.needs)
	}
	if !slices.Equal(s.runner.calls, []string{"run(0)", "run(1)", "run(2)", "run(3)"}) {
		t.Fatalf("calls %v", s.runner.calls)
	}
	wantTable := `{"format":1,"outcomes":[{"kind":"value","value":{"a":[1,"x"],"b":null}},` +
		`{"kind":"error"},{"kind":"fault"},{"kind":"limit"}],"scope":"` + sc.Hash() + `","type":"function-artifact-table"}`
	if got := string(format.Canonical(doc)); got != wantTable {
		t.Fatalf("artifact table\n%s\nwant\n%s", got, wantTable)
	}
	wantRecord := `{"format":1,"gate":{"revision":"rev1","version":"0.3.0"},"made":"artifact-table",` +
		`"module":"` + format.HashBytes(artifactSource) + `","profile":"` + p.Hash() + `",` +
		`"result":"` + format.HashBytes([]byte(wantTable)) + `","source":"` + sc.Hash() + `","type":"build"}`
	if got := string(format.Canonical(record)); got != wantRecord {
		t.Fatalf("record\n%s\nwant\n%s", got, wantRecord)
	}
}

func TestTabulateKeepsTheRunnerBytes(t *testing.T) {
	texts := []string{
		`"\u001f"`,
		"\"é\u007f\"",
		`{"":0,"a":[]}`,
		`-9007199254740991`,
		nested(32),
		`"` + strings.Repeat("x", 65534) + `"`, // exactly 65,536 bytes
		`[true,false,null,"\\\"\b\t\n\f\r"]`,
	}
	sc := intScope(t, int64(len(texts)))
	replies := make([]answerFunc, len(texts))
	for k, text := range texts {
		replies[k] = reply(format.OutcomeValue, text)
	}
	s := &fakeStarter{runner: &fakeRunner{answer: repliesByCase(replies...)}}
	doc, _, prob, err := Tabulate(context.Background(), s.start, profile.Default(profile.ThisGate()), testGate, sc, artifactSource)
	if err != nil || prob != nil {
		t.Fatalf("Tabulate: %v, %+v", err, prob)
	}
	checkStopped(t, s, 1)
	a, err := table.ParseFunctionArtifact(doc, sc, scope.DefaultSizes())
	if err != nil {
		t.Fatalf("the artifact table does not parse: %v", err)
	}
	for i, text := range texts {
		o := a.Outcome(i)
		if o.Kind != format.OutcomeValue || string(format.Canonical(o.Value)) != text {
			t.Fatalf("case %d: the table holds %s, want the runner's bytes %s", i, format.Canonical(o.Value), text)
		}
	}
}

func TestTabulateNoResult(t *testing.T) {
	sc := intScope(t, 3)
	quick := testProfile(t, 600000, 100, 65536)
	for _, c := range []struct {
		name  string
		p     *profile.Profile
		reply answerFunc
	}{
		{"fields out of order", nil, reply(format.OutcomeValue, `{"b":1,"a":2}`)},
		{"white space", nil, reply(format.OutcomeValue, ` true`)},
		// The letter a written as an escape. The text is joined from parts
		// so that the escape stays an escape in this file.
		{"an escape that is not needed", nil, reply(format.OutcomeValue, `"`+`\`+`u0061"`)},
		{"an upper case escape", nil, reply(format.OutcomeValue, `"\u001F"`)},
		{"a fraction", nil, reply(format.OutcomeValue, `1.0`)},
		{"minus zero", nil, reply(format.OutcomeValue, `-0`)},
		{"no bytes", nil, reply(format.OutcomeValue, ``)},
		{"two values", nil, reply(format.OutcomeValue, `1 2`)},
		{"a value over the size limit", nil, reply(format.OutcomeValue, `"`+strings.Repeat("x", 65535)+`"`)},
		{"a value deeper than 32", nil, reply(format.OutcomeValue, nested(33))},
		{"an error that carries bytes", nil, reply(format.OutcomeError, `null`)},
		{"a limit that carries bytes", nil, reply(format.OutcomeLimit, `1`)},
		{"an unknown kind", nil, reply(format.OutcomeKind(4), ``)},
		{"a runner error", nil, func(context.Context, int, string, []format.Value) (format.OutcomeKind, []byte, error) {
			return format.OutcomeValue, []byte("true"), errors.New("the worker ended")
		}},
		{"a deadline while a call waits", quick, func(ctx context.Context, _ int, _ string, _ []format.Value) (format.OutcomeKind, []byte, error) {
			return format.OutcomeValue, nil, waitForDeadline(ctx)
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := c.p
			if p == nil {
				p = profile.Default(profile.ThisGate())
			}
			good := reply(format.OutcomeValue, "true")
			s := &fakeStarter{runner: &fakeRunner{answer: repliesByCase(good, c.reply, good)}}
			begin := time.Now()
			doc, record, prob, err := Tabulate(context.Background(), s.start, p, testGate, sc, artifactSource)
			if err != nil {
				t.Fatalf("Tabulate: %v", err)
			}
			checkStopped(t, s, 1)
			if prob == nil || !reflect.DeepEqual(*prob, Problem{Reason: "no result"}) {
				t.Fatalf("problem %+v, want no result", prob)
			}
			if doc.Kind() != format.KindNull || record.Kind() != format.KindNull {
				t.Fatalf("a tabulation with no result gave documents")
			}
			if len(s.runner.calls) != 2 {
				t.Fatalf("%d calls, want the tabulation to stop at case 1", len(s.runner.calls))
			}
			if took := time.Since(begin); took > 5*time.Second {
				t.Fatalf("the tabulation took %v", took)
			}
		})
	}
}

func TestTabulateOtherProblems(t *testing.T) {
	sc := intScope(t, 3)
	p := profile.Default(profile.ThisGate())
	lerr := &dialect.LoadError{Step: "parse", Line: 1, Column: 5, Message: "got newline, want colon"}

	s := &fakeStarter{runner: &fakeRunner{answer: orderAnswer, loadErr: lerr}}
	_, _, prob, err := Tabulate(context.Background(), s.start, p, testGate, sc, artifactSource)
	if err != nil || prob == nil || !reflect.DeepEqual(*prob, Problem{Reason: "source does not load", Load: lerr}) {
		t.Fatalf("a source that does not load: %v, %+v", err, prob)
	}
	checkStopped(t, s, 1)

	s = &fakeStarter{runner: &fakeRunner{answer: orderAnswer}, err: errors.New("no worker")}
	_, _, prob, err = Tabulate(context.Background(), s.start, p, testGate, sc, artifactSource)
	if err != nil || prob == nil || !reflect.DeepEqual(*prob, Problem{Reason: "workers unavailable"}) {
		t.Fatalf("a runner that does not start: %v, %+v", err, prob)
	}
	checkStopped(t, s, 1)

	s = &fakeStarter{runner: &fakeRunner{answer: orderAnswer}}
	_, _, prob, err = Tabulate(context.Background(), s.start, testProfile(t, 600000, 600000, 4), testGate, sc, artifactSource)
	if err != nil || prob == nil || prob.Reason != "source does not load" || prob.Load == nil || prob.Load.Step != "size" {
		t.Fatalf("a source over the size limit: %v, %+v", err, prob)
	}
	checkStopped(t, s, 0)

	s = &fakeStarter{runner: &fakeRunner{answer: orderAnswer}}
	if _, _, prob, err = Tabulate(context.Background(), s.start, p, testGate, nil, artifactSource); err == nil || prob != nil {
		t.Fatalf("no scope: %v, %+v, want an error", err, prob)
	}
	checkStopped(t, s, 0)
}

func TestVerdict(t *testing.T) {
	sc := smallScope(t)
	tables := format.MustRecord(
		field("format", format.MustInt(1)),
		field("type", str("function-tables")),
		field("scope", str(sc.Hash())),
		field("clauses", format.List([]format.Value{format.MustRecord(
			field("name", str("rule")), field("about", str("value")),
			field("rows", format.List([]format.Value{str("100"), str("010"), str("001")})),
		)})),
	)
	coverage := format.MustRecord(
		field("format", format.MustInt(1)),
		field("type", str("coverage")),
		field("tables", str(format.Hash(tables))),
		field("open", str("000")),
	)
	artifact := func(values ...string) format.Value {
		outcomes := make([]format.Value, len(values))
		for i, v := range values {
			outcomes[i] = format.Outcome{Kind: format.OutcomeValue, Value: str(v)}.Record()
		}
		return format.MustRecord(
			field("format", format.MustInt(1)),
			field("type", str("function-artifact-table")),
			field("scope", str(sc.Hash())),
			field("outcomes", format.List(outcomes)),
		)
	}
	for _, c := range []struct {
		name     string
		artifact format.Value
		want     string
	}{
		{"accepted", artifact("a", "b", "c"), `{"clauses":[{"name":"gives an outcome","status":"established"},` +
			`{"name":"rule","status":"established"}],"covered":3,"table":"` + format.Hash(artifact("a", "b", "c")) + `","verdict":"accepted"}`},
		{"rejected", artifact("a", "a", "z"), `{"clauses":[{"count":1,"first":2,"name":"gives an outcome","status":"refuted"},` +
			`{"count":1,"first":1,"name":"rule","status":"refuted"}],"covered":3,"table":"` + format.Hash(artifact("a", "a", "z")) + `","verdict":"rejected"}`},
	} {
		t.Run(c.name, func(t *testing.T) {
			v, err := Verdict(sc, tables, coverage, c.artifact)
			if err != nil {
				t.Fatalf("Verdict: %v", err)
			}
			if got := string(format.Canonical(v)); got != c.want {
				t.Fatalf("verdict\n%s\nwant\n%s", got, c.want)
			}
		})
	}
	otherCoverage := withField(coverage, "tables", str(hashScope))
	if _, err := Verdict(sc, tables, otherCoverage, artifact("a", "b", "c")); err == nil {
		t.Fatalf("a coverage of other tables gave a verdict")
	}
	if _, err := Verdict(sc, tables, coverage, artifact("a", "b")); err == nil {
		t.Fatalf("an artifact table of two outcomes gave a verdict")
	}
	if _, err := Verdict(nil, tables, coverage, artifact("a", "b", "c")); err == nil {
		t.Fatalf("no scope gave a verdict")
	}
}
