package worker

import (
	"io"
	"strings"
	"syscall"
	"testing"
	"time"

	"reliance/internal/dialect"
	"reliance/internal/format"
)

// send writes one request to the process.
func (p *process) send(t *testing.T, request format.Value) {
	t.Helper()
	if _, err := p.stdin.Write(appendFrame(nil, format.Canonical(request))); err != nil {
		t.Fatalf("send a request: %v", err)
	}
}

// readyProcess starts a worker and reads its ready message.
func readyProcess(t *testing.T, program string, args ...string) *process {
	t.Helper()
	requireLandlock(t)
	p := spawn(t, program, args...)
	if body := p.readFrame(t, 10*time.Second); string(body) != `{"ready":"linux-amd64-1"}` {
		t.Fatalf("ready message %q", body)
	}
	return p
}

func TestChildLoadsAndCalls(t *testing.T) {
	progs := mustPrograms(t)
	p := readyProcess(t, progs.gate, defaultArgs(RoleScopeModule)...)
	p.send(t, loadRequest(1, []byte(distinctModule), []dialect.Need{{Name: "distinct", Params: 1}}))
	if body := p.readFrame(t, 5*time.Second); string(body) != `{"id":1,"loaded":true}` {
		t.Fatalf("load reply %s", body)
	}
	for i, tt := range []struct{ input, reply string }{
		{`["A","B"]`, `{"id":2,"kind":"value","value":"true"}`},
		{`["A","A"]`, `{"id":3,"kind":"value","value":"false"}`},
		{`1`, `{"id":4,"kind":"fault"}`},
	} {
		p.send(t, callRequest(int64(i+2), opCall, "distinct", []format.Value{mustDecode(t, tt.input)}))
		if body := p.readFrame(t, 5*time.Second); string(body) != tt.reply {
			t.Fatalf("%s: reply %s, want %s", tt.input, body, tt.reply)
		}
	}
	if status := p.end(t, 5*time.Second); status != 0 {
		t.Fatalf("exit status %d", status)
	}
}

func TestChildAnswersALoadThatFails(t *testing.T) {
	progs := mustPrograms(t)
	p := readyProcess(t, progs.gate, defaultArgs(RoleArtifact)...)
	p.send(t, loadRequest(1, []byte("def run(x):\n    print(x)\n    return x\n"), []dialect.Need{{Name: "run", Params: 1}}))
	if body := p.readFrame(t, 5*time.Second); string(body) != `{"column":5,"id":1,"line":2,"message":"undefined: print","step":"parse"}` {
		t.Fatalf("load reply %s", body)
	}
	// The worker has used its one load. A call has no source to run.
	p.send(t, callRequest(2, opCall, "run", []format.Value{format.Null()}))
	if status := p.wait(t, 5*time.Second); status != exitRefused {
		t.Fatalf("exit status %d", status)
	}
}

func TestChildRefusesASecondLoad(t *testing.T) {
	progs := mustPrograms(t)
	p := readyProcess(t, progs.gate, defaultArgs(RoleArtifact)...)
	need := []dialect.Need{{Name: "run", Params: 1}}
	p.send(t, loadRequest(1, []byte("def run(x):\n    return x\n"), need))
	p.readFrame(t, 5*time.Second)
	p.send(t, loadRequest(2, []byte("def run(x):\n    return 1\n"), need))
	if body := p.readFrame(t, 5*time.Second); string(body) != `{"id":2,"refused":"a worker loads one source"}` {
		t.Fatalf("reply %s", body)
	}
	if _, err := parseLoadReply([]byte(`{"id":2,"refused":"a worker loads one source"}`), 2); err == nil {
		t.Fatal("the parent takes the refusal")
	}
	if status := p.wait(t, 5*time.Second); status != exitRefused {
		t.Fatalf("exit status %d", status)
	}
}

// A request that the child cannot answer ends it with exit status 5 and
// no reply.
func TestChildEndsOnARequestItCannotAnswer(t *testing.T) {
	progs := mustPrograms(t)
	need := []dialect.Need{{Name: "run", Params: 1}}
	load := loadRequest(1, []byte("def run(x):\n    return x\ndef other(x):\n    return x\n"), need)
	tests := []struct {
		name    string
		program string
		frames  [][]byte
	}{
		{"a call before a load", progs.gate, [][]byte{frameOf(callRequest(1, opCall, "run", []format.Value{format.Null()}))}},
		{"a call of a function that was not needed", progs.gate, [][]byte{frameOf(load), frameOf(callRequest(2, opCall, "other", []format.Value{format.Null()}))}},
		{"a call with too few arguments", progs.gate, [][]byte{frameOf(load), frameOf(callRequest(2, opCall, "run", nil))}},
		{"a request that is not a record", progs.gate, [][]byte{appendFrame(nil, []byte(`[]`))}},
		{"a frame longer than any request", progs.gate, [][]byte{{0xff, 0xff, 0xff, 0xff}}},
		{"a test request to the program of the gate", progs.gate, [][]byte{frameOf(probeRequest(1))}},
	}
	for _, tt := range tests {
		p := readyProcess(t, tt.program, defaultArgs(RoleArtifact)...)
		for i, f := range tt.frames {
			if _, err := p.stdin.Write(f); err != nil {
				t.Fatalf("%s: write: %v", tt.name, err)
			}
			if i < len(tt.frames)-1 {
				p.readFrame(t, 5*time.Second)
			}
		}
		if status := p.wait(t, 5*time.Second); status != exitRefused {
			t.Errorf("%s: exit status %d", tt.name, status)
		}
		if out, _ := io.ReadAll(p.stdout); len(out) != 0 {
			t.Errorf("%s: a reply %q", tt.name, out)
		}
		if !strings.HasPrefix(p.stderr.String(), "reliance worker: ") {
			t.Errorf("%s: standard error %q", tt.name, p.stderr)
		}
	}
}

func frameOf(v format.Value) []byte {
	return appendFrame(nil, format.Canonical(v))
}

// The child reads its input all the time. When the input ends during a
// call, the child ends at once.
func TestChildEndsWhenItsInputEndsDuringACall(t *testing.T) {
	progs := mustPrograms(t)
	p := readyProcess(t, progs.gate, modeArgument, string(RoleArtifact), "9007199254740991", "65536", "536870912")
	p.send(t, loadRequest(1, []byte("def run(x):\n    for i in range(1 << 50):\n        pass\n"), []dialect.Need{{Name: "run", Params: 1}}))
	p.readFrame(t, 5*time.Second)
	p.send(t, callRequest(2, opCall, "run", []format.Value{format.Null()}))
	time.Sleep(200 * time.Millisecond)
	start := time.Now()
	if status := p.end(t, 2*time.Second); status != 0 {
		t.Fatalf("exit status %d", status)
	}
	t.Logf("ended %v after its input", time.Since(start))
}

// The probes of a test program, on this thread, on the two threads from
// before the restriction, and on new threads, are each refused with EPERM.
func TestProbesAreRefused(t *testing.T) {
	progs := mustPrograms(t)
	p := readyProcess(t, progs.test, defaultArgs(RolePredicates)...)
	p.send(t, probeRequest(1))
	results := parseProbeReply(t, p.readFrame(t, 10*time.Second), 1)
	checks := probeChecks(0)
	where := map[string]int{}
	for _, r := range results {
		where[r.thread]++
		if len(r.errnos) != len(checks) {
			t.Fatalf("%s: %d probes, want %d", r.thread, len(r.errnos), len(checks))
		}
		for i, e := range r.errnos {
			if e != syscall.EPERM {
				t.Errorf("%s: %s gave error number %d, want EPERM", r.thread, checks[i].name, int(e))
			}
		}
	}
	if where["this"] != 1 || where["before"] != 2 || where["new"] < 2 {
		t.Fatalf("probes on the threads %v", where)
	}
	t.Logf("probes on the threads %v", where)
}

type probeResult struct {
	thread string
	errnos []syscall.Errno
}

// parseProbeReply reads the reply to a test request.
func parseProbeReply(t *testing.T, body []byte, id int64) []probeResult {
	t.Helper()
	f, err := readReply(body, id, "id", "probes")
	if err != nil {
		t.Fatalf("probe reply %s: %v", body, err)
	}
	text, err := f.String("probes")
	if err != nil {
		t.Fatal(err)
	}
	items, ok := mustDecode(t, text).AsList()
	if !ok {
		t.Fatalf("probes %s", text)
	}
	var out []probeResult
	for _, item := range items {
		thread, _ := item.Get("thread")
		name, _ := thread.AsString()
		list, _ := item.Get("errors")
		numbers, _ := list.AsList()
		r := probeResult{thread: name}
		for _, n := range numbers {
			e, _ := n.AsInt()
			r.errnos = append(r.errnos, syscall.Errno(e))
		}
		out = append(out, r)
	}
	return out
}
