package tabulate

import (
	"context"
	"errors"

	"reliance/internal/dialect"
	"reliance/internal/format"
	"reliance/internal/profile"
)

// inProcess is the runner of the tests. It runs a source in this process
// through the dialect, under the step limit and the value size limit of the
// profile, and gives a value as its canonical text, as a worker does. It
// has none of the restrictions of a worker, so it exists only in a test
// file: generated code never runs unrestricted outside the tests.
type inProcess struct {
	lim     dialect.Limits
	role    Role
	module  *dialect.Module
	params  map[string]int
	loads   int
	stopped bool
	// replies holds the bytes of every value it gave, in call order.
	replies [][]byte
}

// inProcessStarter starts in-process runners and keeps them, so a test can
// see that each was loaded once and stopped.
type inProcessStarter struct {
	runners []*inProcess
}

func (s *inProcessStarter) start(ctx context.Context, role Role, p *profile.Profile) (Runner, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	r := &inProcess{lim: dialect.Limits{Steps: p.Steps(), ValueBytes: p.ValueBytes()}, role: role}
	s.runners = append(s.runners, r)
	return r, nil
}

func (r *inProcess) Load(ctx context.Context, source []byte, needs []dialect.Need) error {
	r.loads++
	switch {
	case r.stopped:
		return errors.New("in-process runner: load after stop")
	case r.loads > 1:
		return errors.New("in-process runner: a runner loads one source once")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	m, lerr := dialect.Load(source, needs, r.lim)
	if lerr != nil {
		return lerr
	}
	r.module = m
	r.params = make(map[string]int, len(needs))
	for _, n := range needs {
		r.params[n.Name] = n.Params
	}
	return nil
}

func (r *inProcess) Call(ctx context.Context, name string, args ...format.Value) (format.OutcomeKind, []byte, error) {
	switch {
	case r.stopped:
		return 0, nil, errors.New("in-process runner: call after stop")
	case r.module == nil:
		return 0, nil, errors.New("in-process runner: call before a load")
	}
	if err := ctx.Err(); err != nil {
		return 0, nil, err
	}
	// The dialect panics on a call that is not one of the needs; a worker
	// would refuse it, so this runner refuses it too.
	if n, ok := r.params[name]; !ok || n != len(args) {
		return 0, nil, errors.New("in-process runner: a call of a function that was not needed")
	}
	o := r.module.Call(name, args...)
	if o.Kind != format.OutcomeValue {
		return o.Kind, nil, nil
	}
	text := format.Canonical(o.Value)
	r.replies = append(r.replies, text)
	return format.OutcomeValue, text, nil
}

func (r *inProcess) Stop() { r.stopped = true }
