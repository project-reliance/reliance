package tabulate

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"testing"
	"time"

	"reliance/internal/dialect"
	"reliance/internal/format"
	"reliance/internal/profile"
	"reliance/internal/scope"
)

const hashSource = "3333333333333333333333333333333333333333333333333333333333333333"

var testGate = Identity{Version: "0.3.0", Revision: "rev1"}

// orderModule stands for the predicates of orderSource. The fakes never read
// it; only its hash matters.
var orderModule = []byte("def pv(x, y):\n    return True\n")

// orderSource gives a source over smallScope with two value clauses on one
// function, an error clause between them, and a third value clause.
func orderSource(sc *scope.Function) *AgreementSource {
	return &AgreementSource{
		Request: "r", Scope: sc.Hash(), Module: format.HashBytes(orderModule),
		Clauses: []Clause{
			{Name: "v one", About: "value", Predicate: "pv", Statement: "s"},
			{Name: "e one", About: "error", Predicate: "pe", Statement: "s"},
			{Name: "v two", About: "value", Predicate: "pw", Statement: "s"},
			{Name: "v again", About: "value", Predicate: "pv", Statement: "s"},
		},
	}
}

// orderCalls are the 30 calls of orderSource over smallScope, in the order
// case, clause, outcome.
var orderCalls = []string{
	`pv(0,"a")`, `pv(0,"b")`, `pv(0,"c")`, `pe(0)`, `pw(0,"a")`, `pw(0,"b")`, `pw(0,"c")`, `pv(0,"a")`, `pv(0,"b")`, `pv(0,"c")`,
	`pv(1,"a")`, `pv(1,"b")`, `pv(1,"c")`, `pe(1)`, `pw(1,"a")`, `pw(1,"b")`, `pw(1,"c")`, `pv(1,"a")`, `pv(1,"b")`, `pv(1,"c")`,
	`pv(2,"a")`, `pv(2,"b")`, `pv(2,"c")`, `pe(2)`, `pw(2,"a")`, `pw(2,"b")`, `pw(2,"c")`, `pv(2,"a")`, `pv(2,"b")`, `pv(2,"c")`,
}

// orderDecides answers the predicates of orderSource: pv(x, y) is true for
// "a" and for every outcome of case 1; pe(x) is true for case 2; pw(x, y) is
// true when y has the index x.
func orderDecides(name string, args []format.Value) bool {
	x, _ := args[0].AsInt()
	switch name {
	case "pv":
		y, _ := args[1].AsString()
		return y == "a" || x == 1
	case "pe":
		return x == 2
	case "pw":
		y, _ := args[1].AsString()
		return y == string(rune('a'+x))
	}
	return false
}

func orderAnswer(ctx context.Context, k int, name string, args []format.Value) (format.OutcomeKind, []byte, error) {
	return valueReply(format.Bool(orderDecides(name, args)))
}

// answerAt answers like orderAnswer, but the call with index at gets the
// reply of special.
func answerAt(at int, special answerFunc) answerFunc {
	return func(ctx context.Context, k int, name string, args []format.Value) (format.OutcomeKind, []byte, error) {
		if k == at {
			return special(ctx, k, name, args)
		}
		return orderAnswer(ctx, k, name, args)
	}
}

func reply(kind format.OutcomeKind, text string) answerFunc {
	return func(context.Context, int, string, []format.Value) (format.OutcomeKind, []byte, error) {
		var b []byte
		if text != "" {
			b = []byte(text)
		}
		return kind, b, nil
	}
}

func TestBuildTablesCallOrder(t *testing.T) {
	sc := smallScope(t)
	p := profile.Default(profile.ThisGate())
	s := &fakeStarter{runner: &fakeRunner{answer: orderAnswer}}
	tables, record, prob, err := BuildTables(context.Background(), s.start, p, testGate, sc, orderSource(sc), hashSource, orderModule)
	if err != nil || prob != nil {
		t.Fatalf("BuildTables: %v, %+v", err, prob)
	}
	checkStopped(t, s, 1)
	if !slices.Equal(s.roles, []Role{RolePredicates}) {
		t.Fatalf("roles %v, want predicates", s.roles)
	}
	if !s.hadLimit || s.deadline <= 0 || s.deadline > p.BuildTime() {
		t.Fatalf("the start had the deadline %v (%v), want at most %v", s.deadline, s.hadLimit, p.BuildTime())
	}
	if !reflect.DeepEqual(s.runner.needs, [][]dialect.Need{{{Name: "pv", Params: 2}, {Name: "pe", Params: 1}, {Name: "pw", Params: 2}}}) {
		t.Fatalf("needs %v", s.runner.needs)
	}
	if len(s.runner.sources) != 1 || string(s.runner.sources[0]) != string(orderModule) {
		t.Fatalf("the runner loaded %q, want the module once", s.runner.sources)
	}
	if !slices.Equal(s.runner.calls, orderCalls) {
		t.Fatalf("calls\n%v\nwant\n%v", s.runner.calls, orderCalls)
	}

	wantTables := `{"clauses":[{"about":"value","name":"v one","rows":["100","111","100"]},` +
		`{"about":"error","cases":"001","name":"e one"},` +
		`{"about":"value","name":"v two","rows":["100","010","001"]},` +
		`{"about":"value","name":"v again","rows":["100","111","100"]}],` +
		`"format":1,"scope":"` + sc.Hash() + `","type":"function-tables"}`
	if got := string(format.Canonical(tables)); got != wantTables {
		t.Fatalf("tables\n%s\nwant\n%s", got, wantTables)
	}
	wantRecord := `{"format":1,"gate":{"revision":"rev1","version":"0.3.0"},"made":"tables",` +
		`"module":"` + format.HashBytes(orderModule) + `","profile":"` + p.Hash() + `",` +
		`"result":"` + format.HashBytes([]byte(wantTables)) + `","source":"` + hashSource + `","type":"build"}`
	if got := string(format.Canonical(record)); got != wantRecord {
		t.Fatalf("record\n%s\nwant\n%s", got, wantRecord)
	}
}

func TestBuildTablesNoClauses(t *testing.T) {
	sc := smallScope(t)
	p := profile.Default(profile.ThisGate())
	s := &fakeStarter{runner: &fakeRunner{answer: orderAnswer}}
	src := orderSource(sc)
	src.Clauses = nil
	tables, _, prob, err := BuildTables(context.Background(), s.start, p, testGate, sc, src, hashSource, orderModule)
	if err != nil || prob != nil {
		t.Fatalf("BuildTables: %v, %+v", err, prob)
	}
	checkStopped(t, s, 1)
	want := `{"clauses":[],"format":1,"scope":"` + sc.Hash() + `","type":"function-tables"}`
	if got := string(format.Canonical(tables)); got != want || len(s.runner.calls) != 0 {
		t.Fatalf("tables %s with %d calls, want %s with none", got, len(s.runner.calls), want)
	}
}

func TestBuildTablesCannotDecide(t *testing.T) {
	sc := smallScope(t)
	p := profile.Default(profile.ThisGate())
	outcome := func(s string) *format.Outcome { return &format.Outcome{Kind: format.OutcomeValue, Value: str(s)} }
	for _, c := range []struct {
		name  string
		at    int // the index of the call in orderCalls
		reply answerFunc
		want  At
	}{
		{"a value 1", 11, reply(format.OutcomeValue, "1"), At{Clause: "v one", Case: 1, Outcome: outcome("b")}},
		{"an error", 23, reply(format.OutcomeError, ""), At{Clause: "e one", Case: 2}},
		{"a fault", 6, reply(format.OutcomeFault, ""), At{Clause: "v two", Case: 0, Outcome: outcome("c")}},
		{"a limit", 27, reply(format.OutcomeLimit, ""), At{Clause: "v again", Case: 2, Outcome: outcome("a")}},
		{"a value null", 0, reply(format.OutcomeValue, "null"), At{Clause: "v one", Case: 0, Outcome: outcome("a")}},
		{"the string true", 13, reply(format.OutcomeValue, `"true"`), At{Clause: "e one", Case: 1}},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := &fakeStarter{runner: &fakeRunner{answer: answerAt(c.at, c.reply)}}
			tables, record, prob, err := BuildTables(context.Background(), s.start, p, testGate, sc, orderSource(sc), hashSource, orderModule)
			if err != nil {
				t.Fatalf("BuildTables: %v", err)
			}
			checkStopped(t, s, 1)
			if prob == nil || prob.Reason != "predicate cannot decide" || prob.Load != nil || prob.At == nil || !reflect.DeepEqual(*prob.At, c.want) {
				t.Fatalf("problem %+v (at %+v), want predicate cannot decide at %+v", prob, prob.At, c.want)
			}
			if len(s.runner.calls) != c.at+1 {
				t.Fatalf("%d calls, want the build to stop after call %d", len(s.runner.calls), c.at)
			}
			if tables.Kind() != format.KindNull || record.Kind() != format.KindNull {
				t.Fatalf("a build with a problem gave documents")
			}
		})
	}
}

func TestBuildTablesNoResult(t *testing.T) {
	sc := smallScope(t)
	quick := testProfile(t, 100, 100, 65536)
	for _, c := range []struct {
		name   string
		p      *profile.Profile
		runner *fakeRunner
	}{
		{"a runner error", nil, &fakeRunner{answer: answerAt(5, func(context.Context, int, string, []format.Value) (format.OutcomeKind, []byte, error) {
			return format.OutcomeValue, []byte("true"), errors.New("the worker ended")
		})}},
		{"a deadline while a call waits", quick, &fakeRunner{answer: answerAt(5, func(ctx context.Context, _ int, _ string, _ []format.Value) (format.OutcomeKind, []byte, error) {
			return format.OutcomeValue, nil, waitForDeadline(ctx)
		})}},
		// The last call, so that no later call can stop the build instead.
		{"a reply that comes after the deadline", quick, &fakeRunner{answer: answerAt(len(orderCalls)-1, func(ctx context.Context, _ int, _ string, _ []format.Value) (format.OutcomeKind, []byte, error) {
			if err := waitForDeadline(ctx); !errors.Is(err, context.DeadlineExceeded) {
				return format.OutcomeValue, nil, err
			}
			return valueReply(format.Bool(true))
		})}},
		{"a deadline while the source loads", quick, &fakeRunner{answer: orderAnswer, loadWait: true}},
		{"a load that fails without a report", nil, &fakeRunner{answer: orderAnswer, loadErr: errors.New("the reply could not be used")}},
		{"a value that is not canonical", nil, &fakeRunner{answer: answerAt(2, reply(format.OutcomeValue, " true"))}},
		{"a value that does not decode", nil, &fakeRunner{answer: answerAt(2, reply(format.OutcomeValue, "tru"))}},
		{"an empty value", nil, &fakeRunner{answer: answerAt(2, reply(format.OutcomeValue, ""))}},
		{"an error that carries bytes", nil, &fakeRunner{answer: answerAt(3, reply(format.OutcomeError, "true"))}},
		{"an unknown kind", nil, &fakeRunner{answer: answerAt(4, reply(format.OutcomeKind(9), ""))}},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := c.p
			if p == nil {
				p = profile.Default(profile.ThisGate())
			}
			s := &fakeStarter{runner: c.runner}
			begin := time.Now()
			tables, record, prob, err := BuildTables(context.Background(), s.start, p, testGate, sc, orderSource(sc), hashSource, orderModule)
			if err != nil {
				t.Fatalf("BuildTables: %v", err)
			}
			checkStopped(t, s, 1)
			if prob == nil || !reflect.DeepEqual(*prob, Problem{Reason: "no result"}) {
				t.Fatalf("problem %+v, want no result", prob)
			}
			if tables.Kind() != format.KindNull || record.Kind() != format.KindNull {
				t.Fatalf("a build with no result gave documents")
			}
			if took := time.Since(begin); took > 5*time.Second {
				t.Fatalf("the build took %v", took)
			}
		})
	}
}

func TestBuildTablesSourceDoesNotLoad(t *testing.T) {
	sc := smallScope(t)
	lerr := &dialect.LoadError{Step: "functions", Message: "the function pe is missing"}
	for _, c := range []struct {
		name       string
		p          *profile.Profile
		module     []byte
		loadErr    error
		want       *dialect.LoadError
		wantStarts int
	}{
		{"a load error", nil, orderModule, lerr, lerr, 1},
		{"a wrapped load error", nil, orderModule, fmt.Errorf("worker: %w", lerr), lerr, 1},
		{"a source over the size limit", testProfile(t, 600000, 600000, 8), []byte("def p(x):\n"), nil,
			&dialect.LoadError{Step: "size", Message: "the source has more bytes than the limit"}, 0},
		{"a source that is not UTF-8", nil, []byte("def p(x):\xff\n"), nil,
			&dialect.LoadError{Step: "text", Message: "the source is not valid UTF-8"}, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := c.p
			if p == nil {
				p = profile.Default(profile.ThisGate())
			}
			src := orderSource(sc)
			src.Module = format.HashBytes(c.module)
			s := &fakeStarter{runner: &fakeRunner{answer: orderAnswer, loadErr: c.loadErr}}
			_, _, prob, err := BuildTables(context.Background(), s.start, p, testGate, sc, src, hashSource, c.module)
			if err != nil {
				t.Fatalf("BuildTables: %v", err)
			}
			checkStopped(t, s, c.wantStarts)
			if prob == nil || prob.Reason != "source does not load" || prob.At != nil || prob.Load == nil || *prob.Load != *c.want {
				t.Fatalf("problem %+v, want source does not load with %+v", prob, c.want)
			}
			if len(s.runner.calls) != 0 {
				t.Fatalf("%d calls after a source that does not load", len(s.runner.calls))
			}
		})
	}
}

func TestBuildTablesRefusedBeforeStart(t *testing.T) {
	sc := smallScope(t)
	p := profile.Default(profile.ThisGate())
	other := orderSource(sc)
	other.Scope = hashScope
	// Sources made by hand that ParseAgreementSource would refuse.
	badName := orderSource(sc)
	badName.Clauses[1].Name = "\xff"
	twice := orderSource(sc)
	twice.Clauses[1].Name = "v one"
	shapes := orderSource(sc)
	shapes.Clauses[1].Predicate = "pv"
	for _, c := range []struct {
		name    string
		src     *AgreementSource
		srcHash string
		module  []byte
		gate    Identity
	}{
		{"a wrong module hash", orderSource(sc), hashSource, []byte("def pv(x, y):\n    return False\n"), testGate},
		{"a wrong scope", other, hashSource, orderModule, testGate},
		{"no source", nil, hashSource, orderModule, testGate},
		{"a source hash that is not a hash", orderSource(sc), "abc", orderModule, testGate},
		{"a gate version that is not UTF-8", orderSource(sc), hashSource, orderModule, Identity{Version: "\xff", Revision: "r"}},
		{"a clause name that is not UTF-8", badName, hashSource, orderModule, testGate},
		{"two clauses with one name", twice, hashSource, orderModule, testGate},
		{"one function for a value and an error clause", shapes, hashSource, orderModule, testGate},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := &fakeStarter{runner: &fakeRunner{answer: orderAnswer}}
			tables, record, prob, err := BuildTables(context.Background(), s.start, p, c.gate, sc, c.src, c.srcHash, c.module)
			if err == nil || prob != nil {
				t.Fatalf("BuildTables: %v, %+v, want an error", err, prob)
			}
			checkStopped(t, s, 0)
			if tables.Kind() != format.KindNull || record.Kind() != format.KindNull {
				t.Fatalf("a refused build gave documents")
			}
		})
	}
}

func TestBuildTablesWorkersUnavailable(t *testing.T) {
	sc := smallScope(t)
	p := profile.Default(profile.ThisGate())
	for _, both := range []bool{false, true} {
		s := &fakeStarter{runner: &fakeRunner{answer: orderAnswer}, err: errors.New("the worker was not ready"), both: both}
		_, _, prob, err := BuildTables(context.Background(), s.start, p, testGate, sc, orderSource(sc), hashSource, orderModule)
		if err != nil {
			t.Fatalf("BuildTables: %v", err)
		}
		checkStopped(t, s, 1)
		if prob == nil || !reflect.DeepEqual(*prob, Problem{Reason: "workers unavailable"}) {
			t.Fatalf("problem %+v, want workers unavailable", prob)
		}
		if len(s.runner.sources) != 0 || len(s.runner.calls) != 0 {
			t.Fatalf("a runner that did not start was used")
		}
	}
}
