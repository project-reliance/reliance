package service

import (
	"bytes"
	"testing"

	"reliance/internal/format"
	"reliance/internal/proto"
)

// rawRequest gives a request document with only the op, so a test can see
// that the role is checked before any field is read.
func rawRequest(op string) format.Value {
	return format.MustRecord(
		format.Field{Key: "format", Value: format.MustInt(1)},
		format.Field{Key: "type", Value: format.MustString("request")},
		format.Field{Key: "op", Value: format.MustString(op)},
	)
}

// refusalOf reads a reply that must be a refusal and gives its reason.
func refusalOf(t *testing.T, op string, reply format.Value) string {
	t.Helper()
	_, ref, err := proto.DecodeReply(op, reply)
	if err != nil {
		t.Fatalf("the reply does not read: %v", err)
	}
	if ref == nil {
		t.Fatalf("the reply to %s is not a refusal: %s", op, format.Canonical(reply))
	}
	return ref.Reason
}

func TestRoles(t *testing.T) {
	f := newFixture(t, false)
	open := f.ok(assistant1, proto.Propose{Project: project, Task: taskName,
		Open: &proto.Open{Request: deployRequest, ScopeSource: decodeExample(t, "scope.json")}}).(proto.ProposeReply)
	h := open.Head

	tests := []struct {
		name string
		peer uint32
		ops  []string
	}{
		{"an assistant", assistant1, []string{"decide", "freeze", "reopen", "review", "challenge", "adopt", "accept", "call"}},
		{"the build", buildUID, []string{"propose", "submit", "decide", "read", "review", "freeze", "challenge", "adopt"}},
		{"the maintainer", maintainerUID, []string{"propose", "submit", "accept", "call"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			for _, op := range tc.ops {
				if got := refusalOf(t, op, f.svc.Handle(tc.peer, rawRequest(op))); got != "not allowed" {
					t.Errorf("%s without fields: %q, want not allowed", op, got)
				}
			}
		})
	}
	// Whole requests of the wrong role are refused the same way.
	f.refused(assistant1, proto.Decide{Project: project, Task: taskName, Expects: h, Case: 0, Later: true}, "not allowed")
	f.refused(assistant1, proto.Freeze{Project: project, Task: taskName, Expects: h}, "not allowed")
	f.refused(assistant1, proto.Challenge{Project: project, Task: taskName, Expects: h, Agreement: h}, "not allowed")
	f.refused(assistant1, proto.Adopt{Project: project, Task: taskName, Expects: h, Challenge: h, Signature: "x"}, "not allowed")
	f.refused(assistant1, proto.Accept{Project: project, Task: taskName, Revision: 1, Source: h}, "not allowed")
	f.refused(assistant1, proto.Call{Release: h, Input: format.Null()}, "not allowed")
	f.refused(buildUID, proto.Propose{Project: project, Task: taskName, Expects: h, Answer: &proto.Answer{Case: 0, Later: true}}, "not allowed")
	f.refused(buildUID, proto.Submit{Project: project, Task: taskName, Revision: 1, Source: "def run(x):\n    return x\n"}, "not allowed")
	f.refused(buildUID, proto.Decide{Project: project, Task: taskName, Expects: h, Case: 0, Later: true}, "not allowed")

	// An account that is not enrolled, and an op that section 21 does not
	// name.
	f.refused(strangerUID, proto.Review{Project: project, Task: taskName}, "unknown caller")
	f.refused(serviceUID, proto.Review{Project: project, Task: taskName}, "unknown caller")
	if got := refusalOf(t, "review", f.svc.Handle(maintainerUID, rawRequest("delete"))); got != "unknown operation" {
		t.Errorf("an unknown op gives %q", got)
	}

	// Assistant 2 loses the project ops. Its requests on the task that
	// exists get exactly the reply of a task that does not exist, with no
	// head and no field of the task.
	accounts := defaultAccounts()
	accounts[2].projects = []string{"billing"}
	f.writeTrust(accounts)
	read := func(p, task string) proto.Read {
		return proto.Read{Project: p, Task: task, Revision: 1, Summary: true}
	}
	replies := map[string]format.Value{}
	for name, req := range map[string]any{
		"read of the task":            read(project, taskName),
		"read of no task":             read(project, "no-such-task"),
		"read in its own project":     read("billing", taskName),
		"candidate on the task":       proto.Propose{Project: project, Task: taskName, Expects: h, Candidate: &proto.Candidate{Source: candidateSource(t, "r1"), Module: "x"}},
		"candidate on no task":        proto.Propose{Project: "billing", Task: "no-such-task", Expects: h, Candidate: &proto.Candidate{Source: candidateSource(t, "r1"), Module: "x"}},
		"submit on the task":          proto.Submit{Project: project, Task: taskName, Revision: 1, Source: "x"},
		"open in a project it cannot": proto.Propose{Project: project, Task: "other", Open: &proto.Open{Request: "r", ScopeSource: decodeExample(t, "scope.json")}},
	} {
		v, err := proto.EncodeRequest(req)
		if err != nil {
			t.Fatal(err)
		}
		op, _ := proto.RequestOp(v)
		reply := f.svc.Handle(assistant2, v)
		if got := refusalOf(t, op, reply); got != "unknown task" {
			t.Errorf("%s: %q, want unknown task", name, got)
		}
		replies[name] = reply
	}
	want := format.Canonical(replies["read of no task"])
	for name, reply := range replies {
		if !bytes.Equal(format.Canonical(reply), want) {
			t.Errorf("%s gives %s, not the reply for no task %s", name, format.Canonical(reply), want)
		}
	}
	if fields, _ := replies["read of the task"].AsRecord(); len(fields) != 5 {
		t.Errorf("the refusal has the fields %v", fields)
	}
	// Assistant 1 still reads the task: it is open, so no revision is in
	// force.
	f.refused(assistant1, read(project, taskName), "no revision in force")

	// A trust file that does not read stops every request.
	accounts[0].role = "owner"
	f.writeTrust(accounts)
	f.refused(maintainerUID, proto.Review{Project: project, Task: taskName}, "trust file invalid")
}
