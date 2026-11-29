package service

import (
	"context"
	"crypto/rand"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"reliance/internal/format"
	"reliance/internal/layer"
	"reliance/internal/profile"
	"reliance/internal/proto"
	"reliance/internal/tabulate"
)

// workerCount wraps a start and counts the runners that exist at one time:
// started and not yet stopped.
type workerCount struct {
	start tabulate.Start
	mu    sync.Mutex
	live  int
	peak  int
}

func (w *workerCount) counted(ctx context.Context, role tabulate.Role, p *profile.Profile) (tabulate.Runner, error) {
	r, err := w.start(ctx, role, p)
	if err != nil || r == nil {
		return r, err
	}
	w.mu.Lock()
	w.live++
	w.peak = max(w.peak, w.live)
	w.mu.Unlock()
	return &countedRunner{Runner: r, w: w}, nil
}

// highest gives the most runners that existed at one time so far.
func (w *workerCount) highest() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.peak
}

// countedRunner is a runner that its workerCount no longer counts once it
// is stopped.
type countedRunner struct {
	tabulate.Runner
	w    *workerCount
	once sync.Once
}

func (c *countedRunner) Stop() {
	c.once.Do(func() {
		c.w.mu.Lock()
		c.w.live--
		c.w.mu.Unlock()
	})
	c.Runner.Stop()
}

// countWorkers makes the service of the fixture again, with a start that
// counts the runners that exist at one time. It is called before the
// story starts, because the challenges belong to one service.
func (f *fixture) countWorkers() *workerCount {
	f.t.Helper()
	w := &workerCount{start: f.runner.start}
	svc, err := New(Config{
		Store: f.st, TrustPath: f.trustPath, Binary: testBinary,
		Profile: profile.Default(profile.ThisGate()), Gate: testGate,
		Start: w.counted, Random: rand.Reader, Now: f.clock.Now,
	})
	if err != nil {
		f.t.Fatal(err)
	}
	f.svc = svc
	return w
}

// holder makes every artifact runner wait before its load until free is
// called, and runs requests in their own goroutines.
type holder struct {
	f       *fixture
	entered chan struct{}
	release chan struct{}
	once    sync.Once
	wg      sync.WaitGroup
}

// holdArtifacts starts holding the artifact runners. When the test ends in
// any way, the runners are freed and every request has ended before the
// store closes.
func (f *fixture) holdArtifacts() *holder {
	h := &holder{f: f, entered: make(chan struct{}, 64), release: make(chan struct{})}
	f.t.Cleanup(func() {
		h.free()
		h.wg.Wait()
	})
	f.runner.mu.Lock()
	f.runner.gate = func(role tabulate.Role) {
		if role == tabulate.RoleArtifact {
			h.entered <- struct{}{}
			<-h.release
		}
	}
	f.runner.mu.Unlock()
	return h
}

func (h *holder) free() { h.once.Do(func() { close(h.release) }) }

// send runs one request and gives the channel of its reply.
func (h *holder) send(peer uint32, req format.Value) <-chan format.Value {
	reply := make(chan format.Value, 1)
	h.wg.Add(1)
	go func() {
		defer h.wg.Done()
		reply <- h.f.svc.Handle(peer, req)
	}()
	return reply
}

// waitEntered waits until one runner is held, or fails the test.
func (h *holder) waitEntered(t *testing.T) {
	t.Helper()
	select {
	case <-h.entered:
	case <-time.After(30 * time.Second):
		t.Fatal("no submit reached its worker in 30 seconds")
	}
}

// receive gives the reply on the channel, or fails the test after wait.
func receive(t *testing.T, reply <-chan format.Value, wait time.Duration, what string) format.Value {
	t.Helper()
	select {
	case v := <-reply:
		return v
	case <-time.After(wait):
		t.Fatalf("%s was not answered in %v", what, wait)
	}
	return format.Value{}
}

// submitCopy gives a submit of a.star with a comment that makes its source
// differ from every other copy, so each copy is its own tabulation.
func submitCopy(t *testing.T, n int) format.Value {
	t.Helper()
	source := string(readExample(t, "a.star")) + fmt.Sprintf("\n# copy %d\n", n)
	return encode(t, proto.Submit{Project: project, Task: taskName, Revision: 1, Source: source})
}

// expectAccepted checks that a reply to submit is the verdict accepted.
func expectAccepted(t *testing.T, reply format.Value) {
	t.Helper()
	got, ref, err := proto.DecodeReply("submit", reply)
	if err != nil || ref != nil {
		t.Fatalf("the submit: %v, %+v", err, ref)
	}
	if v := got.(proto.SubmitReply).Verdict; v != "accepted" {
		t.Fatalf("the submit gives the verdict %q, want accepted", v)
	}
}

// More concurrent submits than totals.workers allows never have more than
// totals.workers workers at one time, and each still gets its verdict.
func TestWorkerLimitAcrossRequests(t *testing.T) {
	f := newFixture(t, true)
	w := f.countWorkers()
	f.adopted()
	limit := f.svc.cfg.Profile.Workers()
	h := f.holdArtifacts()

	n := limit + 3
	replies := make([]<-chan format.Value, n)
	for i := range n {
		replies[i] = h.send(assistant1, submitCopy(t, i))
	}
	h.waitEntered(t)
	// Every request has a second to reach a worker that it must not have.
	held := 1
	wait := time.After(time.Second)
gather:
	for {
		select {
		case <-h.entered:
			held++
		case <-wait:
			break gather
		}
	}
	if peak := w.highest(); peak > limit || held > limit {
		t.Errorf("while the runners were held, %d workers existed and %d were held; the limit is %d", peak, held, limit)
	}

	h.free()
	for i, reply := range replies {
		expectAccepted(t, receive(t, reply, 120*time.Second, fmt.Sprintf("submit %d", i)))
	}
	if peak := w.highest(); peak > limit {
		t.Fatalf("%d workers existed at one time; the limit is %d", peak, limit)
	}
}

// A submit that cannot get its workers within the wait is refused with
// service busy, and the registry does not change.
func TestWorkerWaitRefused(t *testing.T) {
	f := newFixture(t, true)
	f.adopted()
	f.svc.workerWait = 200 * time.Millisecond
	h := f.holdArtifacts()

	first := h.send(assistant1, submitCopy(t, 0))
	h.waitEntered(t)

	before, err := layer.ReadRegistry(f.st)
	if err != nil {
		t.Fatal(err)
	}
	begin := time.Now()
	other := encode(t, proto.Submit{Project: project, Task: taskName, Revision: 1, Source: string(readExample(t, "b.star"))})
	reply := receive(t, h.send(assistant2, other), 30*time.Second, "the second submit")
	took := time.Since(begin)
	_, ref, err := proto.DecodeReply("submit", reply)
	if err != nil || ref == nil || ref.Reason != "service busy" {
		t.Fatalf("the second submit: %v, %s; want the refusal service busy", err, format.Canonical(reply))
	}
	const detail = "the workers of the service are in use; try again later"
	if ref.Detail == nil || *ref.Detail != detail {
		t.Fatalf("the detail is %v, want %q", ref.Detail, detail)
	}
	if took < 200*time.Millisecond {
		t.Fatalf("the refusal came after %v, before the wait of 200ms ended", took)
	}
	after, err := layer.ReadRegistry(f.st)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(before.Tasks, after.Tasks) || !slices.Equal(before.Receipts, after.Receipts) {
		t.Fatalf("the refused submit changed the registry: %+v, then %+v", before, after)
	}

	h.free()
	expectAccepted(t, receive(t, first, 60*time.Second, "the held submit"))
}

// A decide, which needs no worker, is answered at once while a submit
// holds the workers of the service.
func TestDecideWhileWorkersHeld(t *testing.T) {
	f := newFixture(t, true)
	f.adopted()
	const second = "deploy-window-2"
	open := f.ok(assistant1, proto.Propose{Project: project, Task: second,
		Open: &proto.Open{Request: deployRequest, ScopeSource: decodeExample(t, "scope.json")}}).(proto.ProposeReply)
	h := f.holdArtifacts()

	first := h.send(assistant1, submitCopy(t, 0))
	h.waitEntered(t)

	decide := encode(t, proto.Decide{Project: project, Task: second, Expects: open.Head, Case: 144,
		Chosen: []format.Outcome{valueFalse}})
	reply := receive(t, h.send(maintainerUID, decide), time.Second, "the decide while the workers are held")
	if _, ref, err := proto.DecodeReply("decide", reply); err != nil || ref != nil {
		t.Fatalf("the decide while the workers are held: %v, %+v", err, ref)
	}

	h.free()
	expectAccepted(t, receive(t, first, 60*time.Second, "the held submit"))
}
