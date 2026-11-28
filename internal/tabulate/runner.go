package tabulate

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"time"
	"unicode/utf8"

	"reliance/internal/dialect"
	"reliance/internal/format"
	"reliance/internal/profile"
)

// Runner is one restricted process that loads one source once and then
// answers calls. *worker.Worker has these methods.
type Runner interface {
	Load(ctx context.Context, source []byte, needs []dialect.Need) error
	Call(ctx context.Context, name string, args ...format.Value) (kind format.OutcomeKind, value []byte, err error)
	Stop()
}

// Role is the role of a runner: "predicates" or "artifact". An artifact and
// the predicates that judge it never run in one process.
type Role string

const (
	RolePredicates Role = "predicates"
	RoleArtifact   Role = "artifact"
)

// Start starts one runner of a role under a profile. An error means the
// runner could not be started; the caller reports "workers unavailable".
type Start func(ctx context.Context, role Role, p *profile.Profile) (Runner, error)

// The reasons of a Problem.
const (
	reasonDoesNotLoad  = "source does not load"
	reasonCannotDecide = "predicate cannot decide"
	reasonNoResult     = "no result"
	reasonUnavailable  = "workers unavailable"
)

// Problem is why a build had no result that can be used. Exactly one of the
// cases holds: Load is set (the source did not load), At is set (a predicate
// could not decide), or neither (Reason "no result" or "workers
// unavailable").
type Problem struct {
	Reason string // "source does not load", "predicate cannot decide", "no result", "workers unavailable"
	Load   *dialect.LoadError
	At     *At
}

// At is the first call of a build whose predicate could not decide: the
// clause, the case, and the outcome of the scope that the call was about.
// Outcome is a value of the outcome scope for a value clause, and nil for
// an error clause, whose call p(x) is about no value.
type At struct {
	Clause  string
	Case    int
	Outcome *format.Outcome // nil when the call had no outcome
}

// Identity is what a build record says about the gate: version and
// revision.
type Identity struct{ Version, Revision string }

// maxValueDepth is the deepest value that a runner may give.
const maxValueDepth = 32

func noResult() *Problem { return &Problem{Reason: reasonNoResult} }

// checkCommon refuses inputs that no build can use, before any runner
// starts.
func checkCommon(start Start, p *profile.Profile, gate Identity) error {
	switch {
	case start == nil:
		return errors.New("tabulate: no way to start a runner")
	case p == nil:
		return errors.New("tabulate: no profile")
	case !utf8.ValidString(gate.Version) || !utf8.ValidString(gate.Revision):
		return errors.New("tabulate: the gate identity is not valid UTF-8")
	}
	return nil
}

// checkSource gives the problem of a source that the parent refuses itself,
// for its size or its text, before any runner starts.
func checkSource(p *profile.Profile, source []byte) *Problem {
	if len(source) > p.SourceBytes() {
		return &Problem{Reason: reasonDoesNotLoad, Load: &dialect.LoadError{Step: "size", Message: "the source has more bytes than the limit"}}
	}
	if !utf8.Valid(source) {
		return &Problem{Reason: reasonDoesNotLoad, Load: &dialect.LoadError{Step: "text", Message: "the source is not valid UTF-8"}}
	}
	return nil
}

// session is one runner that has loaded its source, inside the deadline of
// its build.
type session struct {
	ctx context.Context
	r   Runner
	p   *profile.Profile
}

// runOne starts one runner of the role, loads the source in it once, and
// gives the loaded runner to work. Everything runs under one deadline of
// limit. Every path stops the runner and waits for that.
func runOne(ctx context.Context, start Start, p *profile.Profile, role Role, limit time.Duration,
	source []byte, needs []dialect.Need, work func(*session) *Problem) *Problem {
	if prob := checkSource(p, source); prob != nil {
		return prob
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	r, err := start(ctx, role, p)
	if r != nil {
		defer r.Stop()
	}
	if err != nil || r == nil {
		return &Problem{Reason: reasonUnavailable}
	}
	if err := r.Load(ctx, source, needs); err != nil {
		var lerr *dialect.LoadError
		if errors.As(err, &lerr) && lerr != nil {
			return &Problem{Reason: reasonDoesNotLoad, Load: lerr}
		}
		return noResult()
	}
	if ctx.Err() != nil {
		return noResult()
	}
	return work(&session{ctx: ctx, r: r, p: p})
}

// call runs one call and gives its outcome. The second result is false when
// the call had no result: the runner failed, the deadline passed before the
// reply was taken, or the reply cannot be used.
func (s *session) call(name string, args ...format.Value) (format.Outcome, bool) {
	if s.ctx.Err() != nil {
		return format.Outcome{}, false
	}
	kind, value, err := s.r.Call(s.ctx, name, args...)
	// A reply counts only when it was taken before the deadline ended.
	if err != nil || s.ctx.Err() != nil {
		return format.Outcome{}, false
	}
	switch kind {
	case format.OutcomeValue:
		v, ok := readValue(value, s.p.ValueBytes())
		if !ok {
			return format.Outcome{}, false
		}
		return format.Outcome{Kind: kind, Value: v}, true
	case format.OutcomeError, format.OutcomeFault, format.OutcomeLimit:
		// These kinds carry nothing else.
		if len(value) != 0 {
			return format.Outcome{}, false
		}
		return format.Outcome{Kind: kind}, true
	}
	return format.Outcome{}, false
}

// readValue takes the bytes of a value from a runner only when they are the
// canonical text of the value that the strict decoder gives, within the
// value size limit and the depth of 32.
func readValue(text []byte, valueBytes int) (format.Value, bool) {
	if len(text) > valueBytes {
		return format.Value{}, false
	}
	// A value of n bytes holds at most n values, so the element limit never
	// refuses a value that fits the byte limit.
	v, err := format.Decode(text, format.Limits{MaxBytes: valueBytes, MaxDepth: maxValueDepth, MaxElements: valueBytes})
	if err != nil {
		return format.Value{}, false
	}
	if !bytes.Equal(format.Canonical(v), text) {
		return format.Value{}, false
	}
	return v, true
}

// buildRecord gives the build record of a build that succeeded.
func buildRecord(made, result, source, module string, p *profile.Profile, gate Identity) (format.Value, error) {
	version, err := format.String(gate.Version)
	if err != nil {
		return format.Value{}, fmt.Errorf("tabulate: the gate version: %w", err)
	}
	revision, err := format.String(gate.Revision)
	if err != nil {
		return format.Value{}, fmt.Errorf("tabulate: the gate revision: %w", err)
	}
	return format.Record([]format.Field{
		{Key: "format", Value: format.MustInt(1)},
		{Key: "type", Value: format.MustString("build")},
		{Key: "made", Value: format.MustString(made)},
		{Key: "result", Value: format.MustString(result)},
		{Key: "source", Value: format.MustString(source)},
		{Key: "module", Value: format.MustString(module)},
		{Key: "profile", Value: format.MustString(p.Hash())},
		{Key: "gate", Value: format.MustRecord(
			format.Field{Key: "version", Value: version},
			format.Field{Key: "revision", Value: revision},
		)},
	})
}
