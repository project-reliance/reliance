package service

import (
	"reflect"
	"slices"
	"testing"
	"time"

	"reliance/internal/format"
	"reliance/internal/proto"
	"reliance/internal/tabulate"
)

// The story of the deploy window, end to end, through Handle alone, with
// the files of examples/deploy-window: two assistants, the maintainer and
// the build account, from the first request to a call on the release.
func TestDeployWindowStory(t *testing.T) {
	f := newFixture(t, true)
	begin := time.Now()

	// Assistant 1 opens the task and adds the four readings.
	last := f.openDraft()
	if last.Candidates != 4 || last.Alive != 4 || last.Ready || last.Question == nil || last.Question.Case != 82 {
		t.Fatalf("after r4: %+v, want 4 candidates alive and the question on case 82", last)
	}
	if want := deployInput("Mon", false, "engineer", "17:00"); !format.Equal(last.Question.Input, want) {
		t.Fatalf("case 82 is %s", format.Canonical(last.Question.Input))
	}
	wantOptions := []proto.Option{
		{Outcomes: []format.Outcome{valueFalse}, Candidates: []int{1, 2}},
		{Outcomes: []format.Outcome{valueTrue}, Candidates: []int{3, 4}},
	}
	if !reflect.DeepEqual(last.Question.Options, wantOptions) {
		t.Fatalf("the options of case 82 are %+v", last.Question.Options)
	}
	built := time.Since(begin)

	// Assistant 1 relays "refused". The relay narrows the next question
	// before the maintainer confirms it.
	relay := f.ok(assistant1, proto.Propose{Project: project, Task: taskName, Expects: last.Head,
		Answer: &proto.Answer{Case: 82, Chosen: []format.Outcome{valueFalse}}}).(proto.ProposeReply)
	if relay.Alive != 2 || relay.Question == nil || relay.Question.Case != 144 {
		t.Fatalf("after the relay: %+v, want 2 alive and the question on case 144", relay)
	}
	rv := f.ok(maintainerUID, proto.Review{Project: project, Task: taskName}).(proto.ReviewReply)
	if rv.State != "open" || len(rv.Relayed) != 1 || rv.Relayed[0].Seq != 5 || rv.Relayed[0].Account != assistant1 || rv.Relayed[0].Case != 82 {
		t.Fatalf("the review shows %+v", rv.Relayed)
	}

	// The maintainer confirms it, then decides case 144 on the console.
	confirms := 5
	d := f.ok(maintainerUID, proto.Decide{Project: project, Task: taskName, Expects: relay.Head, Case: 82,
		Chosen: []format.Outcome{valueFalse}, Confirms: &confirms}).(proto.HeadReply)
	rv = f.ok(maintainerUID, proto.Review{Project: project, Task: taskName}).(proto.ReviewReply)
	if len(rv.Relayed) != 0 || rv.Question == nil || rv.Question.Case != 144 {
		t.Fatalf("after the confirmation the review shows %d relays and the question %+v", len(rv.Relayed), rv.Question)
	}
	alive := []bool{}
	for _, c := range rv.Candidates {
		alive = append(alive, c.Alive)
	}
	if !slices.Equal(alive, []bool{true, true, false, false}) {
		t.Fatalf("alive flags %v, want r1 and r2", alive)
	}
	d = f.ok(maintainerUID, proto.Decide{Project: project, Task: taskName, Expects: d.Head, Case: 144,
		Chosen: []format.Outcome{valueFalse}}).(proto.HeadReply)

	// Freeze, and the printout of the console.
	fr := f.ok(maintainerUID, proto.Freeze{Project: project, Task: taskName, Expects: d.Head}).(proto.HeadReply)
	rv = f.ok(maintainerUID, proto.Review{Project: project, Task: taskName}).(proto.ReviewReply)
	p := rv.Printout
	if rv.State != "frozen" || p == nil || p.FreezeEntry != fr.Head || p.Store != f.storeID {
		t.Fatalf("the review of the frozen draft: %+v", rv)
	}
	if p.Coverage != "2016 of 2016 cases can be called, 0 are open and will be refused" {
		t.Fatalf("the coverage line is %q", p.Coverage)
	}
	if p.Scope != "3d4783dc1c1b3087b40b62fb6215a411476d3e69d983047d1b45cc4fabd3d1c3" || p.ScopeCases != 2016 {
		t.Fatalf("the printout names the scope %s with %d cases", p.Scope, p.ScopeCases)
	}
	if len(p.Clauses) != 1 || p.Clauses[0].Name != "matches the reading" || len(p.Clauses[0].Rows) != 5 {
		t.Fatalf("the clauses of the printout: %+v", p.Clauses)
	}
	// Each answer accepted false and rejected true; the first came from a
	// relay of assistant 1.
	if len(p.Decisions) != 4 || p.Decisions[0].RelayedBy == nil || *p.Decisions[0].RelayedBy != assistant1 ||
		p.Decisions[2].RelayedBy != nil || p.Decisions[0].Kind != "accept" || p.Decisions[1].Kind != "reject" || p.Decisions[2].Case != 144 {
		t.Fatalf("the decisions of the printout: %+v", p.Decisions)
	}

	// Challenge, sign with ssh-keygen, adopt.
	dr := f.challenged(draft{head: fr.Head, agreement: p.Agreement})
	adopted := f.ok(maintainerUID, proto.Adopt{Project: project, Task: taskName, Expects: fr.Head, Challenge: dr.challenge,
		Signature: f.signer.sign(dr.statement)}).(proto.HeadReply)

	// The summary of the revision in force names the four documents, and
	// the chunks of each join to its hash.
	sum := f.ok(assistant1, proto.Read{Project: project, Task: taskName, Revision: 1, Summary: true}).(proto.SummaryReply)
	if sum.State != "in force" || sum.Adoption != adopted.Head || sum.Agreement != p.Agreement || sum.Decisions != 4 || sum.Clauses != 1 ||
		sum.Coverage != p.Coverage || len(sum.Documents) != 4 {
		t.Fatalf("the summary: %+v", sum)
	}
	for _, doc := range sum.Documents {
		var all []byte
		for offset := 0; ; {
			ch := f.ok(assistant1, proto.Read{Project: project, Task: taskName, Revision: 1, Chunk: &proto.Chunk{Hash: doc.Hash, Offset: offset}}).(proto.ChunkReply)
			all = append(all, ch.Data...)
			offset += ch.Length
			if ch.End {
				break
			}
		}
		if len(all) != doc.Length || format.HashBytes(all) != doc.Hash {
			t.Fatalf("the chunks of %s give %d bytes with another hash", doc.Name, len(all))
		}
	}
	rows := f.ok(assistant2, proto.Read{Project: project, Task: taskName, Revision: 1, Rows: &proto.Rows{From: 82, Count: 1}}).(proto.RowsReply)
	if len(rows.Rows) != 1 || rows.Rows[0].Open || !reflect.DeepEqual(rows.Rows[0].Allowed, []format.Outcome{valueFalse}) {
		t.Fatalf("the row of case 82: %+v", rows.Rows)
	}
	adoptedAt := time.Since(begin)

	// Assistant 1 submits a.star: accepted.
	a := f.submit(assistant1, "a.star")
	if a.Verdict != "accepted" || a.Receipt == "" || len(a.Refuted) != 0 || a.Source != format.HashBytes(readExample(t, "a.star")) {
		t.Fatalf("a.star: %+v", a)
	}
	// Assistant 2 submits b.star: rejected on the contractor cases in
	// working hours, from case 114.
	b := f.submit(assistant2, "b.star")
	if b.Verdict != "rejected" || b.Receipt == "" || len(b.Refuted) != 1 {
		t.Fatalf("b.star: %+v", b)
	}
	r := b.Refuted[0]
	if r.Clause != "matches the reading" || r.First != 114 || r.Count != 80 ||
		!format.Equal(r.Input, deployInput("Mon", false, "contractor", "09:00")) ||
		!format.Equal(r.Outcome.Record(), valueTrue.Record()) || !reflect.DeepEqual(r.Allowed, []format.Outcome{valueFalse}) {
		t.Fatalf("the refuted clause of b.star: %+v", r)
	}
	// Each assistant reads its own receipt and no other.
	mine := f.ok(assistant2, proto.Read{Project: project, Task: taskName, Revision: 1, Receipts: new(int)}).(proto.ReceiptsReply)
	if !slices.Equal(mine.Receipts, []string{b.Receipt}) || mine.Next != nil {
		t.Fatalf("the receipts of assistant 2: %+v", mine)
	}

	// The build accepts a.star's hash and gets a release.
	acc := f.ok(buildUID, f.acceptRequest("a.star")).(proto.AcceptReply)
	if format.Hash(acc.Document) != acc.Release {
		t.Fatal("the release hash is not the hash of the document")
	}
	again := f.ok(buildUID, f.acceptRequest("a.star")).(proto.AcceptReply)
	if again.Release != acc.Release {
		t.Fatal("a second acceptance of the same bytes gives another release")
	}
	// A call for case 114 gives false, which a.star gives there.
	call := f.ok(buildUID, proto.Call{Release: acc.Release, Input: deployInput("Mon", false, "contractor", "09:00")}).(proto.CallReply)
	if call.Case != 114 || call.Revision != 1 || !format.Equal(call.Outcome.Record(), valueFalse.Record()) ||
		call.InputHash != format.Hash(deployInput("Mon", false, "contractor", "09:00")) || call.OutcomeHash != format.Hash(valueFalse.Record()) {
		t.Fatalf("the call on case 114: %+v", call)
	}
	// 09:15 is not a time of the scope.
	f.refused(buildUID, proto.Call{Release: acc.Release, Input: deployInput("Mon", false, "engineer", "09:15")}, "out of scope")

	// Only the two kinds of runner ran generated code, never the scope
	// module, since the scope has no filter.
	predicates, artifacts := 0, 0
	for _, role := range f.runner.roles {
		switch role {
		case tabulate.RolePredicates:
			predicates++
		case tabulate.RoleArtifact:
			artifacts++
		default:
			t.Fatalf("a runner of the role %s ran", role)
		}
	}
	if predicates != 4 || artifacts != 2 {
		t.Fatalf("%d predicate runners and %d artifact runners, want 4 and 2", predicates, artifacts)
	}
	t.Logf("story: 4 candidates built in %v, adopted after %v, whole story %v", built, adoptedAt, time.Since(begin))
}
