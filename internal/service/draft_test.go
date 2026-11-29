package service

import (
	"slices"
	"testing"

	"reliance/internal/format"
	"reliance/internal/proto"
)

// sameOptions reports whether two lists of options are equal.
func sameOptions(a, b []proto.Option) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if len(a[i].Outcomes) != len(b[i].Outcomes) || len(a[i].Candidates) != len(b[i].Candidates) {
			return false
		}
		for j := range a[i].Outcomes {
			if !format.Equal(a[i].Outcomes[j].Record(), b[i].Outcomes[j].Record()) {
				return false
			}
		}
		for j := range a[i].Candidates {
			if a[i].Candidates[j] != b[i].Candidates[j] {
				return false
			}
		}
	}
	return true
}

// The rows of a printout are spread over the covered cases: with n covered
// cases and k = min(5, n), the positions round(i*(n-1)/(k-1)) for i from
// 0 to k-1, so the first and the last covered case are always shown.
func TestSpreadRows(t *testing.T) {
	for _, tc := range []struct {
		n    int
		want []int
	}{
		{0, []int{}},
		{1, []int{0}},
		{2, []int{0, 1}},
		{5, []int{0, 1, 2, 3, 4}},
		{6, []int{0, 1, 3, 4, 5}},
		{100, []int{0, 25, 50, 74, 99}},
	} {
		if got := spreadRows(tc.n); !slices.Equal(got, tc.want) {
			t.Errorf("n = %d: the positions %v, want %v", tc.n, got, tc.want)
		}
	}
}

// The printout of the story shows the rows of the cases 0, 504, 1008,
// 1511 and 2015 of its 2016 covered cases, in the order of cases.
func TestPrintoutRowsAreSpread(t *testing.T) {
	f := newFixture(t, false)
	f.frozenDraft()
	rv := f.ok(maintainerUID, proto.Review{Project: project, Task: taskName}).(proto.ReviewReply)
	want := []int{0, 504, 1008, 1511, 2015}
	for _, cl := range rv.Printout.Clauses {
		var cases []int
		for _, row := range cl.Rows {
			cases = append(cases, row.Case)
		}
		if !slices.Equal(cases, want) {
			t.Errorf("the clause %q shows the cases %v, want %v", cl.Name, cases, want)
		}
	}
	last := rv.Printout.Clauses[0].Rows[4]
	if !format.Equal(last.Input, deployInput("Sun", true, "contractor", "23:30")) {
		t.Errorf("the input of case 2015 is %s", format.Canonical(last.Input))
	}
}

// A relayed answer comes to the maintainer with the options of its case,
// and the maintainer may confirm it with another outcome or as decide
// later.
func TestRelayedAnswerOptions(t *testing.T) {
	f := newFixture(t, false)
	last := f.openDraft()
	review := func() proto.ReviewReply {
		return f.ok(maintainerUID, proto.Review{Project: project, Task: taskName}).(proto.ReviewReply)
	}

	// The assistant relays true on case 82, where readings 1 and 2 say
	// false and readings 3 and 4 say true.
	relay := f.ok(assistant1, proto.Propose{Project: project, Task: taskName, Expects: last.Head,
		Answer: &proto.Answer{Case: 82, Chosen: []format.Outcome{valueTrue}}}).(proto.ProposeReply)
	rv := review()
	if len(rv.Relayed) != 1 || rv.Relayed[0].Case != 82 || rv.Relayed[0].Seq != 5 {
		t.Fatalf("the relayed answers: %+v", rv.Relayed)
	}
	want := []proto.Option{
		{Outcomes: []format.Outcome{valueFalse}, Candidates: []int{1, 2}},
		{Outcomes: []format.Outcome{valueTrue}, Candidates: []int{3, 4}},
	}
	if !sameOptions(rv.Relayed[0].Options, want) || !sameOptions(rv.Relayed[0].Options, last.Question.Options) {
		t.Fatalf("the options of the relayed answer are %+v, want %+v", rv.Relayed[0].Options, want)
	}

	// The maintainer confirms it with false. Readings 1 and 2 stay, so the
	// next question is case 144 between them.
	confirms := 5
	d := f.ok(maintainerUID, proto.Decide{Project: project, Task: taskName, Expects: relay.Head, Case: 82,
		Chosen: []format.Outcome{valueFalse}, Confirms: &confirms}).(proto.HeadReply)
	rv = review()
	if len(rv.Relayed) != 0 || rv.Question == nil || rv.Question.Case != 144 || !rv.Candidates[0].Alive || rv.Candidates[2].Alive {
		t.Fatalf("after the confirmation with false: %+v", rv)
	}

	// A relay on case 144 has the options of readings 1 and 2 only, and
	// the maintainer confirms it as decide later.
	relay = f.ok(assistant1, proto.Propose{Project: project, Task: taskName, Expects: d.Head,
		Answer: &proto.Answer{Case: 144, Chosen: []format.Outcome{valueTrue}}}).(proto.ProposeReply)
	rv = review()
	want = []proto.Option{
		{Outcomes: []format.Outcome{valueTrue}, Candidates: []int{1}},
		{Outcomes: []format.Outcome{valueFalse}, Candidates: []int{2}},
	}
	if len(rv.Relayed) != 1 || !sameOptions(rv.Relayed[0].Options, want) {
		t.Fatalf("the relayed answers: %+v, want the options %+v", rv.Relayed, want)
	}
	confirms = 7
	f.ok(maintainerUID, proto.Decide{Project: project, Task: taskName, Expects: relay.Head, Case: 144,
		Later: true, Confirms: &confirms})
	if rv = review(); len(rv.Relayed) != 0 {
		t.Fatalf("the relay is not confirmed: %+v", rv.Relayed)
	}
}
