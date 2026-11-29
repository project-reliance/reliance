package build

import (
	"bytes"
	"context"
	"errors"
	"sync"
	"time"

	"reliance/internal/dialect"
	"reliance/internal/format"
	"reliance/internal/scope"
)

// filterWork is the filter of one build: the module, the name of its
// function, the base inputs, and how the workers run.
type filterWork struct {
	start      Start
	workers    int           // how many workers to start, at least 1
	limit      time.Duration // the time of the build, totals.build_ms
	module     []byte
	name       string
	inputs     *scope.Desc
	base       int // the number of base inputs, at least 1
	valueBytes int
}

// verdict is what the filter gave for one base input.
type verdict uint8

const (
	pending   verdict = iota // no result is known yet
	keep                     // the value true
	drop                     // the value false
	undecided                // the filter could not decide
	lost                     // the call had no result
)

// event is one report of a worker to the goroutine that decides.
type event struct {
	load  bool  // the report of a load, with err
	err   error // nil when the source loaded
	index int   // the base input of a call
	v     verdict
	cut   bool // the call ended because the context ended: not a result
}

// runFilter decides the filter for every base input in listing order, with
// up to w.workers workers that each load the module (interface section 9.3,
// step 6). It gives one bit for each base input, or the problem that
// decided the build.
//
// The record does not depend on the order in which the workers answer. The
// first failed input in listing order decides as soon as every input before
// it has succeeded, and success is decided when every input has succeeded.
//
// The time of the work is one context with the deadline w.limit, made when
// the first worker is started. A result that was decided before the
// deadline stands. Every path stops all workers and waits for them.
func runFilter(parent context.Context, w filterWork) ([]bool, *Problem, error) {
	ctx, cancel := context.WithTimeout(parent, w.limit)
	defer cancel()

	workers, prob := startWorkers(ctx, cancel, w.start, w.workers)
	if prob != nil {
		return nil, prob, nil
	}

	// The goroutines of the workers take the inputs in listing order. None
	// takes an input after one that failed, because such an input cannot
	// change the record.
	var mu sync.Mutex
	next, failAt := 0, w.base // guarded by mu
	take := func() (int, bool) {
		mu.Lock()
		defer mu.Unlock()
		if next >= failAt {
			return 0, false
		}
		next++
		return next - 1, true
	}
	failed := func(i int) {
		mu.Lock()
		failAt = min(failAt, i)
		mu.Unlock()
	}
	finish := func() {
		mu.Lock()
		failAt = -1
		mu.Unlock()
	}

	// Each worker sends one load event and at most one event for each
	// input, so no send waits.
	events := make(chan event, len(workers)+w.base)
	needs := []dialect.Need{{Name: w.name, Params: 1}}
	var wg sync.WaitGroup
	for _, wk := range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := wk.Load(ctx, w.module, needs)
			events <- event{load: true, err: err}
			if err != nil {
				return
			}
			for {
				i, ok := take()
				if !ok {
					return
				}
				v, cut := ask(ctx, wk, w.name, w.inputs.At(uint64(i)), w.valueBytes)
				if !cut && (v == undecided || v == lost) {
					failed(i)
				}
				events <- event{index: i, v: v, cut: cut}
				// A worker whose call had no result is not used again, and
				// nor is one whose call the end of the context cut.
				if cut || v == lost {
					return
				}
			}
		}()
	}
	allEnded := make(chan struct{})
	go func() {
		wg.Wait()
		close(allEnded)
	}()

	d := decider{verdicts: make([]verdict, w.base)}
wait:
	for !d.decided {
		select {
		case e := <-events:
			d.apply(e)
		case <-ctx.Done():
			break wait
		case <-allEnded:
			break wait
		}
	}

	// Stop the work: no input is taken any more, the calls that run end at
	// once, and every worker ends. A reply that was complete before the
	// deadline counts also when it is read here, after the deadline.
	finish()
	cancel()
	wg.Wait()
	for _, wk := range workers {
		wk.Stop()
	}
	close(events)
	for e := range events {
		d.apply(e)
	}

	switch {
	case d.decided && d.prob != nil:
		return nil, d.prob, nil
	case d.decided:
		kept := make([]bool, w.base)
		for i, v := range d.verdicts {
			kept[i] = v == keep
		}
		return kept, nil, nil
	case ctx.Err() != nil && errors.Is(context.Cause(ctx), context.DeadlineExceeded):
		return nil, &Problem{Problem: TimeUp, At: -1}, nil
	case parent.Err() != nil:
		return nil, &Problem{Problem: TimeUp, At: -1}, nil
	}
	return nil, nil, errors.New("build: every worker ended before the filter was decided")
}

// startWorkers starts the first workers, all at once, and waits until each
// is ready or has failed (interface section 7.3). No source is sent before
// every one of them is ready. When one fails, the others stop waiting, and
// every worker that started is stopped.
func startWorkers(ctx context.Context, cancel context.CancelFunc, start Start, n int) ([]Worker, *Problem) {
	workers := make([]Worker, n)
	var (
		wg    sync.WaitGroup
		once  sync.Once
		first error
	)
	for i := range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			wk, err := start(ctx)
			if err == nil && wk == nil {
				err = errors.New("the start gave no worker")
			}
			if err != nil {
				once.Do(func() {
					first = err
					cancel()
				})
				return
			}
			workers[i] = wk
		}()
	}
	wg.Wait()
	if first == nil {
		return workers, nil
	}
	for _, wk := range workers {
		if wk != nil {
			wk.Stop()
		}
	}
	// A start that the time of the build ended is the time limit. The time
	// covers the starting of workers (interface section 7.4).
	if ended(first) {
		return nil, &Problem{Problem: TimeUp, At: -1}
	}
	return nil, &Problem{Problem: Unavailable, At: -1}
}

// ended tells whether an error came from the end of the context.
func ended(err error) bool {
	return errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled)
}

// ask calls the filter on one input. The second result is true when the
// end of the context cut the call, so that it gave no result of its own.
func ask(ctx context.Context, wk Worker, name string, x format.Value, valueBytes int) (verdict, bool) {
	kind, text, err := wk.Call(ctx, name, x)
	if err != nil {
		if ended(err) {
			return pending, true
		}
		return lost, false
	}
	return readVerdict(kind, text, valueBytes), false
}

// readVerdict is the test of the reply of a filter. The filter decides only
// with the value true or the value false. Their bytes are compared as they
// came, so no value is written again from a decoded form (interface section
// 7.5). Any other value could not decide (section 5.5), and so could the
// kinds error, fault and limit, which carry nothing else. A reply that fails
// the test of a value had no result.
func readVerdict(kind format.OutcomeKind, text []byte, valueBytes int) verdict {
	switch kind {
	case format.OutcomeValue:
		switch string(text) {
		case "true":
			return keep
		case "false":
			return drop
		}
		if isValueText(text, valueBytes) {
			return undecided
		}
	case format.OutcomeError, format.OutcomeFault, format.OutcomeLimit:
		if len(text) == 0 {
			return undecided
		}
	}
	return lost
}

// isValueText tells whether text is the canonical text of a value within the
// value size limit and the depth of 32.
func isValueText(text []byte, valueBytes int) bool {
	if len(text) > valueBytes {
		return false
	}
	// A value of n bytes holds at most n values, so the element limit never
	// refuses a value that fits the byte limit.
	v, err := format.Decode(text, format.Limits{MaxBytes: max(valueBytes, 1), MaxDepth: maxValueDepth, MaxElements: max(valueBytes, 1)})
	return err == nil && bytes.Equal(format.Canonical(v), text)
}

// decider puts the results of the workers together by the rule of
// interface section 9.3.
type decider struct {
	verdicts []verdict
	frontier int // every input before it has succeeded
	decided  bool
	prob     *Problem // nil when the filter succeeded
}

// apply takes one event. After the build is decided, events change nothing.
func (d *decider) apply(e event) {
	if d.decided {
		return
	}
	if e.load {
		var lerr *dialect.LoadError
		switch {
		case e.err == nil, ended(e.err):
		case errors.As(e.err, &lerr) && lerr != nil:
			// Every worker loads the same bytes, so one that refuses them
			// decides.
			d.decided, d.prob = true, &Problem{Problem: DoesNotLoad, At: -1, Load: lerr}
		default:
			// The loading comes before every input.
			d.decided, d.prob = true, &Problem{Problem: NoResult, At: -1}
		}
		return
	}
	if e.cut {
		return
	}
	d.verdicts[e.index] = e.v
	for d.frontier < len(d.verdicts) && (d.verdicts[d.frontier] == keep || d.verdicts[d.frontier] == drop) {
		d.frontier++
	}
	if d.frontier == len(d.verdicts) {
		d.decided = true
		return
	}
	switch d.verdicts[d.frontier] {
	case undecided:
		d.decided, d.prob = true, cannotBuild(FilterCouldNotDecide, d.frontier)
	case lost:
		d.decided, d.prob = true, &Problem{Problem: NoResult, At: d.frontier}
	}
}
