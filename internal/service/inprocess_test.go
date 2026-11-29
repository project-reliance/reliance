package service

import (
	"context"
	"errors"
	"sync"

	"reliance/internal/dialect"
	"reliance/internal/format"
	"reliance/internal/profile"
	"reliance/internal/tabulate"
)

// inProcess is the runner of the tests. It runs a source in this process
// through the dialect, under the step limit and the value size limit of the
// profile, and gives a value as its canonical text, as a worker does. It
// has none of the restrictions of a worker, so it exists only in a test
// file: generated code never runs unrestricted outside the tests.
type inProcess struct {
	lim     dialect.Limits
	role    tabulate.Role
	module  *dialect.Module
	params  map[string]int
	loads   int
	stopped bool
}

// inProcessStarter starts in-process runners and counts them by role.
type inProcessStarter struct {
	mu    sync.Mutex
	roles []tabulate.Role
	// gate, when set, is waited on before each load, so a test can hold a
	// runner inside its work.
	gate func(role tabulate.Role)
}

func (s *inProcessStarter) start(ctx context.Context, role tabulate.Role, p *profile.Profile) (tabulate.Runner, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	s.roles = append(s.roles, role)
	gate := s.gate
	s.mu.Unlock()
	r := &inProcess{lim: dialect.Limits{Steps: p.Steps(), ValueBytes: p.ValueBytes()}, role: role}
	if gate != nil {
		return &gatedRunner{inProcess: r, wait: func() { gate(role) }}, nil
	}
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
	return format.OutcomeValue, format.Canonical(o.Value), nil
}

func (r *inProcess) Stop() { r.stopped = true }

// gatedRunner waits before its load, so a test can hold it inside a
// request.
type gatedRunner struct {
	*inProcess
	wait func()
}

func (g *gatedRunner) Load(ctx context.Context, source []byte, needs []dialect.Need) error {
	g.wait()
	return g.inProcess.Load(ctx, source, needs)
}
