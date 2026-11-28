package tabulate

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"reliance/internal/dialect"
	"reliance/internal/format"
	"reliance/internal/profile"
	"reliance/internal/scope"
)

// This file holds the fake runners of the tests: a runner that answers from
// a Go function and records what it was asked. No generated code runs.

// answerFunc gives the reply of a fake runner to one call: the index of the
// call among all calls, counted from 0, its name and its arguments.
type answerFunc func(ctx context.Context, k int, name string, args []format.Value) (format.OutcomeKind, []byte, error)

type fakeRunner struct {
	answer  answerFunc
	loadErr error
	// loadWait makes Load wait until its context ends, or ten seconds as a
	// guard against a hang in a broken build.
	loadWait bool

	sources   [][]byte
	needs     [][]dialect.Need
	calls     []string
	stops     int
	afterStop int // calls and loads that came after Stop
}

func (f *fakeRunner) Load(ctx context.Context, source []byte, needs []dialect.Need) error {
	if f.stops > 0 {
		f.afterStop++
	}
	f.sources = append(f.sources, source)
	f.needs = append(f.needs, needs)
	if f.loadWait {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(10 * time.Second):
			return errors.New("the fake waited ten seconds for the deadline")
		}
	}
	return f.loadErr
}

func (f *fakeRunner) Call(ctx context.Context, name string, args ...format.Value) (format.OutcomeKind, []byte, error) {
	if f.stops > 0 {
		f.afterStop++
	}
	k := len(f.calls)
	f.calls = append(f.calls, callText(name, args))
	return f.answer(ctx, k, name, args)
}

func (f *fakeRunner) Stop() { f.stops++ }

// callText writes one call as text, such as pv(1,"a").
func callText(name string, args []format.Value) string {
	parts := make([]string, len(args))
	for k, a := range args {
		parts[k] = string(format.Canonical(a))
	}
	return name + "(" + strings.Join(parts, ",") + ")"
}

// fakeStarter starts its one fake runner, or fails with err.
type fakeStarter struct {
	runner *fakeRunner
	err    error
	// both gives the runner together with the error, as a broken start
	// could.
	both bool

	starts   int
	roles    []Role
	deadline time.Duration // what was left of the deadline at the start
	hadLimit bool
}

func (s *fakeStarter) start(ctx context.Context, role Role, p *profile.Profile) (Runner, error) {
	s.starts++
	s.roles = append(s.roles, role)
	if d, ok := ctx.Deadline(); ok {
		s.hadLimit, s.deadline = true, time.Until(d)
	}
	if s.err != nil {
		if s.both {
			return s.runner, s.err
		}
		return nil, s.err
	}
	return s.runner, nil
}

// checkStopped fails the test unless the runner was started at most once,
// was stopped exactly as often as it was started, and got nothing after its
// stop.
func checkStopped(t *testing.T, s *fakeStarter, wantStarts int) {
	t.Helper()
	if s.starts != wantStarts {
		t.Fatalf("the runner was started %d times, want %d", s.starts, wantStarts)
	}
	wantStops := wantStarts
	if s.err != nil && !s.both {
		wantStops = 0
	}
	if s.runner.stops != wantStops {
		t.Fatalf("the runner was stopped %d times, want %d", s.runner.stops, wantStops)
	}
	if s.runner.afterStop != 0 {
		t.Fatalf("the runner got %d requests after its stop", s.runner.afterStop)
	}
}

// valueReply gives the reply of kind value with the canonical text of v.
func valueReply(v format.Value) (format.OutcomeKind, []byte, error) {
	return format.OutcomeValue, format.Canonical(v), nil
}

// waitForDeadline waits until ctx ends, or ten seconds as a guard against a
// hang in a broken build. It gives ctx.Err(), or an error from the guard.
func waitForDeadline(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(10 * time.Second):
		return errors.New("the fake waited ten seconds for the deadline")
	}
}

// testProfile gives the default profile with other totals and another
// source size limit.
func testProfile(t *testing.T, buildMS, tabulateMS, sourceBytes int64) *profile.Profile {
	t.Helper()
	doc := profile.Default(profile.ThisGate()).Value()
	limits, _ := doc.Get("limits")
	totals, _ := doc.Get("totals")
	limits = withField(limits, "source_bytes", format.MustInt(sourceBytes))
	totals = withField(totals, "build_ms", format.MustInt(buildMS))
	totals = withField(totals, "tabulate_ms", format.MustInt(tabulateMS))
	doc = withField(withField(doc, "limits", limits), "totals", totals)
	p, err := profile.Parse(doc)
	if err != nil {
		t.Fatalf("test profile: %v", err)
	}
	return p
}

// withField gives the record rec with the field key set to v.
func withField(rec format.Value, key string, v format.Value) format.Value {
	fields, _ := rec.AsRecord()
	out := make([]format.Field, 0, len(fields))
	for _, f := range fields {
		if f.Key != key {
			out = append(out, f)
		}
	}
	return format.MustRecord(append(out, field(key, v))...)
}

// smallScope gives a scope of three cases, the whole numbers 0 to 2, and the
// outcome scope "a", "b", "c".
func smallScope(t *testing.T) *scope.Function {
	t.Helper()
	doc := format.MustRecord(
		field("format", format.MustInt(1)),
		field("type", str("scope")),
		field("kind", str("function")),
		field("inputs", format.MustRecord(field("form", str("int")), field("min", format.MustInt(0)), field("max", format.MustInt(2)))),
		field("filter", format.Null()),
		field("outcomes", format.MustRecord(
			field("form", str("values")),
			field("values", format.List([]format.Value{str("a"), str("b"), str("c")})),
		)),
	)
	sc, err := scope.ParseFunction(doc, scope.DefaultSizes())
	if err != nil {
		t.Fatalf("small scope: %v", err)
	}
	return sc
}
