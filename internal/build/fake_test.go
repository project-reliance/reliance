package build

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"

	"reliance/internal/dialect"
	"reliance/internal/format"
)

// reply is what a fake worker gives for one call.
type reply struct {
	kind format.OutcomeKind
	text string
	err  error
}

func value(text string) reply { return reply{kind: format.OutcomeValue, text: text} }

var (
	replyTrue   = value("true")
	replyFalse  = value("false")
	replyError  = reply{kind: format.OutcomeError}
	replyLost   = reply{err: errors.New("the worker ended")}
	errRefused  = errors.New("the worker cannot be started")
	errNotReady = errors.New("the worker was not ready in time")
)

// farm starts fake workers and keeps account of them. Its fields are set
// before the build and read after it.
type farm struct {
	// answer gives the reply for the base input at its index in listing
	// order, and how long the worker takes before it gives it.
	answer func(index int) (reply, time.Duration)
	// index gives the index of an input in listing order.
	index func(x format.Value) int
	// load is the error of every load, nil for a source that loads.
	load func(worker int) error
	// loadDelay is how long a load takes.
	loadDelay time.Duration
	// refuse makes the start with this number refuse, counting from 1.
	refuse int
	// startDelay is how long a start takes. A start that is still waiting
	// when the context ends gives the error of the context.
	startDelay time.Duration

	mu      sync.Mutex
	started []*fakeWorker
	starts  atomic.Int32
	loads   atomic.Int32
	calls   atomic.Int32
	inCall  atomic.Int32
	inputs  []int // the index of every input that was called, in order
	sources [][]byte
	needs   [][]dialect.Need
}

// start is the Start of the farm.
func (f *farm) start(ctx context.Context) (Worker, error) {
	n := int(f.starts.Add(1))
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("%w: %w", errNotReady, err)
	}
	if f.startDelay > 0 {
		select {
		case <-time.After(f.startDelay):
		case <-ctx.Done():
			return nil, fmt.Errorf("%w: %w", errNotReady, ctx.Err())
		}
	}
	if n == f.refuse {
		return nil, errRefused
	}
	w := &fakeWorker{farm: f, number: n, stopped: make(chan struct{})}
	f.mu.Lock()
	f.started = append(f.started, w)
	f.mu.Unlock()
	return w, nil
}

// allStopped tells whether every worker that was started is stopped, and
// no call is running.
func (f *farm) allStopped() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, w := range f.started {
		if !w.isStopped() {
			return false
		}
	}
	return f.inCall.Load() == 0
}

type fakeWorker struct {
	farm     *farm
	number   int
	stopOnce sync.Once
	stopped  chan struct{}
}

func (w *fakeWorker) isStopped() bool {
	select {
	case <-w.stopped:
		return true
	default:
		return false
	}
}

// wait waits for d, or until the context ends or the worker is stopped.
// It gives the error of the context in the second case, like a worker that
// gave up its wait when the time of the command ended.
func (w *fakeWorker) wait(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("the time limit of the command was reached: %w", ctx.Err())
	case <-w.stopped:
		return errors.New("the worker was stopped")
	}
}

func (w *fakeWorker) Load(ctx context.Context, source []byte, needs []dialect.Need) error {
	f := w.farm
	f.loads.Add(1)
	f.mu.Lock()
	f.sources = append(f.sources, source)
	f.needs = append(f.needs, needs)
	f.mu.Unlock()
	if err := w.wait(ctx, f.loadDelay); err != nil {
		return err
	}
	if f.load != nil {
		return f.load(w.number)
	}
	return nil
}

func (w *fakeWorker) Call(ctx context.Context, name string, args ...format.Value) (format.OutcomeKind, []byte, error) {
	f := w.farm
	f.calls.Add(1)
	f.inCall.Add(1)
	defer f.inCall.Add(-1)
	if len(args) != 1 {
		return format.OutcomeFault, nil, fmt.Errorf("the call has %d arguments", len(args))
	}
	i := f.index(args[0])
	f.mu.Lock()
	f.inputs = append(f.inputs, i)
	f.mu.Unlock()
	r, delay := f.answer(i)
	if err := w.wait(ctx, delay); err != nil {
		return format.OutcomeFault, nil, err
	}
	if r.err != nil {
		return format.OutcomeFault, nil, r.err
	}
	return r.kind, []byte(r.text), nil
}

func (w *fakeWorker) Stop() {
	w.stopOnce.Do(func() { close(w.stopped) })
}
