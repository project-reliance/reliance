package service

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"reliance/internal/format"
	"reliance/internal/layer"
	"reliance/internal/proto"
)

// entries gives the number of entries that the registry holds for the
// task of the story.
func (f *fixture) entries() int {
	f.t.Helper()
	reg, err := layer.ReadRegistry(f.st)
	if err != nil {
		f.t.Fatal(err)
	}
	for _, rec := range reg.Tasks {
		if rec.Project == project && rec.Task == taskName {
			return rec.Entries
		}
	}
	f.t.Fatal("the task is not in the registry")
	return 0
}

func TestDrafts(t *testing.T) {
	f := newFixture(t, true)
	last := f.openDraft()
	answer := func(expects string, c int) proto.Propose {
		return proto.Propose{Project: project, Task: taskName, Expects: expects,
			Answer: &proto.Answer{Case: c, Chosen: []format.Outcome{valueFalse}}}
	}
	decide := func(expects string, c int, confirms *int) proto.Decide {
		return proto.Decide{Project: project, Task: taskName, Expects: expects, Case: c, Chosen: []format.Outcome{valueFalse}, Confirms: confirms}
	}
	seq := func(n int) *int { return &n }

	// The question is case 82; an answer on another case is refused.
	f.refused(assistant1, answer(last.Head, 83), "not the question")
	relay := f.ok(assistant1, answer(last.Head, 82)).(proto.ProposeReply)

	// An old expects is stale, and nothing is appended.
	n := f.entries()
	f.refused(assistant1, answer(last.Head, 144), "stale state")
	f.refused(maintainerUID, decide(last.Head, 82, seq(5)), "stale state")
	f.refused(maintainerUID, proto.Freeze{Project: project, Task: taskName, Expects: last.Head}, "stale state")
	if got := f.entries(); got != n {
		t.Fatalf("%d entries after stale requests, want %d", got, n)
	}

	// The relay on case 82 must be confirmed: freeze waits for it, and a
	// decision on its case must name it.
	f.refused(maintainerUID, proto.Freeze{Project: project, Task: taskName, Expects: relay.Head}, "relayed answer unconfirmed")
	f.refused(maintainerUID, decide(relay.Head, 82, nil), "relayed answer unconfirmed")
	f.refused(maintainerUID, decide(relay.Head, 82, seq(4)), "request invalid")
	// A decision on another case needs no confirmation, and names no relay.
	f.refused(maintainerUID, decide(relay.Head, 144, seq(5)), "request invalid")
	d := f.ok(maintainerUID, decide(relay.Head, 82, seq(5))).(proto.HeadReply)
	f.refused(maintainerUID, decide(d.Head, 82, nil), "already decided")
	d = f.ok(maintainerUID, decide(d.Head, 144, nil)).(proto.HeadReply)
	decided := d.Head
	fr := f.ok(maintainerUID, proto.Freeze{Project: project, Task: taskName, Expects: d.Head}).(proto.HeadReply)
	f.refused(assistant1, answer(fr.Head, 82), "draft frozen")
	rv := f.ok(maintainerUID, proto.Review{Project: project, Task: taskName}).(proto.ReviewReply)
	dr := f.challenged(draft{head: fr.Head, agreement: rv.Printout.Agreement})
	adopt := func(challenge, signature string) proto.Adopt {
		return proto.Adopt{Project: project, Task: taskName, Expects: fr.Head, Challenge: challenge, Signature: signature}
	}

	// A signature over another statement does not verify.
	other := layer.Statement(f.storeID, project, taskName, 1, dr.agreement, dr.head, strings.Repeat("0", 64))
	ref := f.refused(maintainerUID, adopt(dr.challenge, f.signer.sign(other)), "signature invalid")
	if ref.Detail == nil || *ref.Detail != "signature invalid" {
		t.Fatalf("the detail of the refusal is %v", ref.Detail)
	}
	// A challenge that is not the open one, and one that expired.
	good := f.signer.sign(dr.statement)
	f.refused(maintainerUID, adopt(strings.Repeat("1", 64), good), "challenge invalid")
	f.clock.add(601 * time.Second)
	f.refused(maintainerUID, adopt(dr.challenge, good), "challenge invalid")

	// A new challenge, then the adoption, once.
	dr = f.challenged(draft{head: fr.Head, agreement: dr.agreement})
	signed := f.signer.sign(dr.statement)
	f.ok(maintainerUID, adopt(dr.challenge, signed))
	f.refused(maintainerUID, adopt(dr.challenge, signed), "task adopted")
	f.refused(maintainerUID, proto.Challenge{Project: project, Task: taskName, Expects: fr.Head, Agreement: dr.agreement}, "task adopted")
	f.refused(maintainerUID, proto.Reopen{Project: project, Task: taskName, Expects: fr.Head}, "task adopted")
	f.ok(assistant1, proto.Read{Project: project, Task: taskName, Revision: 1, Summary: true})

	// An entry object removed from the store damages the chain. The task
	// stays damaged when the object comes back.
	data := f.takeObject(decided)
	f.refused(assistant1, proto.Read{Project: project, Task: taskName, Revision: 1, Summary: true}, "task damaged")
	f.restoreObject(decided, data)
	f.refused(assistant1, proto.Read{Project: project, Task: taskName, Revision: 1, Summary: true}, "task damaged")
	f.refused(maintainerUID, proto.Review{Project: project, Task: taskName}, "task damaged")
	f.refused(assistant2, proto.Submit{Project: project, Task: taskName, Revision: 1, Source: string(readExample(t, "a.star"))}, "task damaged")
	reg, err := layer.ReadRegistry(f.st)
	if err != nil || len(reg.Tasks) != 1 || !reg.Tasks[0].Damaged {
		t.Fatalf("the registry: %+v, %v", reg, err)
	}
	// Its name can never be opened again.
	f.refused(assistant1, proto.Propose{Project: project, Task: taskName,
		Open: &proto.Open{Request: deployRequest, ScopeSource: decodeExample(t, "scope.json")}}, "task exists")
}

// wantOneOutcome is the detail of the refusal of an answer that names more
// than one outcome.
const wantOneOutcome = "this stage allows one outcome per case, because a case with more than one allowed outcome cannot be adopted"

// registry gives the registry of the store.
func (f *fixture) registry() *layer.Registry {
	f.t.Helper()
	reg, err := layer.ReadRegistry(f.st)
	if err != nil {
		f.t.Fatal(err)
	}
	return reg
}

// An answer that names more than one outcome is refused, from the
// maintainer and from an assistant, because a case with more than one
// allowed outcome can never be adopted in this stage. An answer with one
// outcome works as before.
func TestOneOutcomePerAnswer(t *testing.T) {
	f := newFixture(t, false)
	last := f.openDraft()
	both := []format.Outcome{valueFalse, valueTrue}
	before := f.registry()
	for _, tc := range []struct {
		name string
		peer uint32
		req  any
	}{
		{"decide", maintainerUID, proto.Decide{Project: project, Task: taskName, Expects: last.Head, Case: 82, Chosen: both}},
		{"relayed answer", assistant1, proto.Propose{Project: project, Task: taskName, Expects: last.Head,
			Answer: &proto.Answer{Case: 82, Chosen: both}}},
	} {
		ref := f.refused(tc.peer, tc.req, "request invalid")
		if ref.Detail == nil || *ref.Detail != wantOneOutcome {
			t.Fatalf("%s: the detail is %v", tc.name, ref.Detail)
		}
		rv := f.ok(maintainerUID, proto.Review{Project: project, Task: taskName}).(proto.ReviewReply)
		if rv.Head != last.Head || len(rv.Relayed) != 0 {
			t.Fatalf("%s: the head is %s with %d relays, want %s with none", tc.name, rv.Head, len(rv.Relayed), last.Head)
		}
		if after := f.registry(); !reflect.DeepEqual(after, before) {
			t.Fatalf("%s: the registry changed from %+v to %+v", tc.name, before, after)
		}
	}

	// A decision with one outcome, then a relayed answer with one outcome
	// and the maintainer's confirmation of it.
	d := f.ok(maintainerUID, proto.Decide{Project: project, Task: taskName, Expects: last.Head, Case: 82,
		Chosen: []format.Outcome{valueFalse}}).(proto.HeadReply)
	relay := f.ok(assistant1, proto.Propose{Project: project, Task: taskName, Expects: d.Head,
		Answer: &proto.Answer{Case: 144, Chosen: []format.Outcome{valueFalse}}}).(proto.ProposeReply)
	confirms := 6
	d = f.ok(maintainerUID, proto.Decide{Project: project, Task: taskName, Expects: relay.Head, Case: 144,
		Chosen: []format.Outcome{valueFalse}, Confirms: &confirms}).(proto.HeadReply)
	f.ok(maintainerUID, proto.Freeze{Project: project, Task: taskName, Expects: d.Head})
}

// A draft with more readings than it may have, and a scope source that is
// not of the kind function.
func TestDraftLimits(t *testing.T) {
	f := newFixture(t, false)
	other := decodeExample(t, "scope.json")
	fields, _ := other.AsRecord()
	for i := range fields {
		if fields[i].Key == "kind" {
			fields[i].Value = format.MustString("handler")
		}
	}
	f.refused(assistant1, proto.Propose{Project: project, Task: taskName,
		Open: &proto.Open{Request: deployRequest, ScopeSource: format.MustRecord(fields...)}}, "kind not supported")
	if reg, err := layer.ReadRegistry(f.st); err != nil || len(reg.Tasks) != 0 {
		t.Fatalf("a refused open left %+v, %v", reg, err)
	}
	open := f.ok(assistant1, proto.Propose{Project: project, Task: taskName,
		Open: &proto.Open{Request: deployRequest, ScopeSource: decodeExample(t, "scope.json")}}).(proto.ProposeReply)
	f.refused(assistant1, proto.Propose{Project: project, Task: taskName,
		Open: &proto.Open{Request: deployRequest, ScopeSource: decodeExample(t, "scope.json")}}, "task exists")

	// A reading that does not load is refused with the problem.
	ref := f.refused(assistant1, proto.Propose{Project: project, Task: taskName, Expects: open.Head,
		Candidate: &proto.Candidate{Source: candidateSource(t, "r1"), Module: "def matches_reading(x, y):\n    return (\n"}}, "source does not load")
	if ref.Detail == nil || !strings.Contains(*ref.Detail, `"step":"parse"`) {
		t.Fatalf("the detail is %v", ref.Detail)
	}
	// A predicate that gives no bool cannot decide.
	ref = f.refused(assistant1, proto.Propose{Project: project, Task: taskName, Expects: open.Head,
		Candidate: &proto.Candidate{Source: candidateSource(t, "r1"), Module: "def matches_reading(x, y):\n    return 1\n"}}, "predicate cannot decide")
	if ref.Detail == nil || !strings.Contains(*ref.Detail, `"case":0`) {
		t.Fatalf("the detail is %v", ref.Detail)
	}
	if f.entries() != 1 {
		t.Fatal("a refused candidate was appended")
	}
}
