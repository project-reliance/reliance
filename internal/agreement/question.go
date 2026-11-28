package agreement

import (
	"errors"
	"fmt"
	"slices"

	"reliance/internal/scope"
	"reliance/internal/table"
)

// members gives the candidate indexes of alive in ascending order, each
// once. An index that names no candidate is left out, so that no index
// from outside can make the program fail.
func members(cands []Candidate, alive []int) []int {
	out := make([]int, 0, len(alive))
	for _, k := range alive {
		if k >= 0 && k < len(cands) {
			out = append(out, k)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// allSame tells whether the candidates ks all have the same allowed set
// for case i.
func allSame(cands []Candidate, ks []int, i int) bool {
	if len(ks) < 2 {
		return true
	}
	first := cands[ks[0]].Tables
	for _, k := range ks[1:] {
		if !table.SameAllowed(first, cands[k].Tables, i) {
			return false
		}
	}
	return true
}

// Disagreements gives the number of cases on which the candidates in alive
// do not all have the same allowed set.
func Disagreements(cands []Candidate, sc *scope.Function, alive []int) int {
	ks := members(cands, alive)
	if len(ks) < 2 {
		return 0
	}
	n := 0
	for i := range sc.Cases() {
		if !allSame(cands, ks, i) {
			n++
		}
	}
	return n
}

// Option is one allowed set that some of the candidates have for a case.
type Option struct {
	Outcomes   []Outcome // as Allowed gives them
	Candidates []int     // ascending
}

// Question is the next case to ask about.
type Question struct {
	Case    int
	Options []Option // ordered by their smallest candidate index
}

// NextQuestion gives the first case in listing order on which the candidates
// in alive do not all have the same allowed set, and on which no decision in
// ds stands (a decision of any kind on that case). ok is false when no such
// case exists.
func NextQuestion(cands []Candidate, sc *scope.Function, alive []int, ds []Decision) (q Question, ok bool) {
	ks := members(cands, alive)
	if len(ks) < 2 {
		return Question{}, false
	}
	decided := make(map[int]bool, len(ds))
	for _, d := range ds {
		decided[d.Case] = true
	}
	for i := range sc.Cases() {
		if decided[i] || allSame(cands, ks, i) {
			continue
		}
		return Question{Case: i, Options: options(cands, sc, ks, i)}, true
	}
	return Question{}, false
}

// QuestionAt gives the question on case i among the candidates in alive,
// with its options built as NextQuestion builds them. It asks about any
// case, also one on which the candidates agree or a decision stands, so
// the maintainer can decide any case. A case outside the scope has no
// options.
func QuestionAt(cands []Candidate, sc *scope.Function, alive []int, i int) Question {
	if i < 0 || i >= sc.Cases() {
		return Question{Case: i}
	}
	return Question{Case: i, Options: options(cands, sc, members(cands, alive), i)}
}

// options groups the candidates ks by their allowed set for case i. The
// candidates come in ascending order, so each option is made by its
// smallest candidate, and the options come in the order of that candidate.
func options(cands []Candidate, sc *scope.Function, ks []int, i int) []Option {
	var opts []Option
	var firsts []*table.FunctionTables // the tables of the first candidate of each option
	for _, k := range ks {
		t := cands[k].Tables
		o := slices.IndexFunc(firsts, func(f *table.FunctionTables) bool { return table.SameAllowed(f, t, i) })
		if o < 0 {
			o = len(opts)
			firsts = append(firsts, t)
			opts = append(opts, Option{Outcomes: Allowed(t, sc, i)})
		}
		opts[o].Candidates = append(opts[o].Candidates, k)
	}
	return opts
}

// Answer turns a choice into decisions, numbered from nextSeq. The chosen
// outcomes are accepted, and every other outcome that appears in any option
// of the question is rejected. A chosen outcome that no option shows is
// allowed: that is the answer "none of these, this one". The decisions come
// in this order: accepts by the order of chosen, then rejects by the order
// in which the outcomes first appear in the options. An empty choice is an
// error, and so is a choice that names one outcome twice, because the log
// would then hold the same decision twice.
func Answer(q Question, chosen []Outcome, nextSeq int) ([]Decision, error) {
	if len(chosen) == 0 {
		return nil, errors.New("an answer must choose at least one outcome")
	}
	done := make(map[Outcome]bool, len(chosen))
	for _, o := range chosen {
		if done[o] {
			return nil, fmt.Errorf("the outcome %s is chosen twice", outcomeText(o))
		}
		done[o] = true
	}
	ds := make([]Decision, 0, len(chosen))
	add := func(kind Kind, o Outcome) {
		ds = append(ds, Decision{Seq: nextSeq + len(ds), Kind: kind, Case: q.Case, Outcome: o, Replaces: -1})
	}
	for _, o := range chosen {
		add(Accept, o)
	}
	for _, opt := range q.Options {
		for _, o := range opt.Outcomes {
			if !done[o] {
				done[o] = true
				add(Reject, o)
			}
		}
	}
	return ds, nil
}

// outcomeText names an outcome in an error message.
func outcomeText(o Outcome) string {
	if o.Error {
		return "error"
	}
	return fmt.Sprintf("value %d", o.Index)
}

// Defer gives the one decision "decide later" for the question's case.
func Defer(q Question, nextSeq int) Decision {
	return Decision{Seq: nextSeq, Kind: Later, Case: q.Case, Replaces: -1}
}
