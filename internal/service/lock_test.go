package service

import (
	"sync"
	"testing"
	"time"

	"reliance/internal/format"
	"reliance/internal/proto"
	"reliance/internal/tabulate"
)

// encode gives the request document of a request value.
func encode(t *testing.T, req any) format.Value {
	t.Helper()
	v, err := proto.EncodeRequest(req)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// While a worker of submit is held inside its work, the store lock is
// free: a read of the same task is answered within a second.
func TestNoLockWhileAWorkerRuns(t *testing.T) {
	f := newFixture(t, true)
	f.adopted()

	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	var once sync.Once
	free := func() { once.Do(func() { close(release) }) }
	// The runner is released when the test ends in any way, so no
	// goroutine stays blocked.
	t.Cleanup(free)
	f.runner.mu.Lock()
	f.runner.gate = func(role tabulate.Role) {
		if role == tabulate.RoleArtifact {
			entered <- struct{}{}
			<-release
		}
	}
	f.runner.mu.Unlock()

	submitted := make(chan format.Value, 1)
	submit := encode(t, proto.Submit{Project: project, Task: taskName, Revision: 1, Source: string(readExample(t, "a.star"))})
	go func() { submitted <- f.svc.Handle(assistant1, submit) }()
	select {
	case <-entered:
	case <-time.After(30 * time.Second):
		t.Fatal("the submit did not reach its worker in 30 seconds")
	}

	read := encode(t, proto.Read{Project: project, Task: taskName, Revision: 1, Summary: true})
	answered := make(chan format.Value, 1)
	begin := time.Now()
	go func() { answered <- f.svc.Handle(assistant2, read) }()
	select {
	case reply := <-answered:
		if _, ref, err := proto.DecodeReply("read", reply); err != nil || ref != nil {
			t.Fatalf("the read while the worker runs: %v, %+v", err, ref)
		}
		t.Logf("the read was answered in %v while the worker was held", time.Since(begin))
	case <-time.After(time.Second):
		t.Fatal("the read was not answered within one second while a worker ran")
	}

	free()
	select {
	case reply := <-submitted:
		got, ref, err := proto.DecodeReply("submit", reply)
		if err != nil || ref != nil {
			t.Fatalf("the submit: %v, %+v", err, ref)
		}
		if got.(proto.SubmitReply).Verdict != "accepted" {
			t.Fatalf("the submit gives %+v", got)
		}
	case <-time.After(60 * time.Second):
		t.Fatal("the submit did not end in 60 seconds after its worker was released")
	}
}
