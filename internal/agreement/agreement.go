// Package agreement works on candidate agreements of one function, each
// already built into tables over one shared scope (section 7.2 of the data
// format). It finds where the candidates differ, turns answers into
// decisions, keeps the candidates that agree with the decisions, combines
// what is left into one agreement with its coverage, and checks the
// adoption rules. It runs no program, writes no file and keeps no state.
//
// This package knows no permissions yet, so a covered case with more than
// one allowed outcome always blocks adoption.
package agreement

import (
	"fmt"

	"reliance/internal/format"
	"reliance/internal/scope"
	"reliance/internal/table"
)

// Outcome is one outcome: the error, or the value with index Index in the
// outcome scope.
type Outcome struct {
	Error bool
	Index int // 0 to M-1; 0 when Error is true
}

// Candidate is one candidate agreement: its tables document as it was
// stored, and the same document parsed.
type Candidate struct {
	Doc    format.Value
	Tables *table.FunctionTables
}

// Allowed gives the allowed set of case i: the values by ascending index,
// then the error if it is allowed. A case outside the scope allows nothing.
func Allowed(t *table.FunctionTables, sc *scope.Function, i int) []Outcome {
	if i < 0 || i >= sc.Cases() {
		return nil
	}
	n := t.AllowedCount(i)
	if n == 0 {
		return nil
	}
	out := make([]Outcome, 0, n)
	for j := range sc.Outcomes() {
		if t.AllowsValue(i, j) {
			out = append(out, Outcome{Index: j})
		}
	}
	if t.AllowsError(i) {
		out = append(out, Outcome{Error: true})
	}
	return out
}

// allows tells whether the tables allow the outcome o for case i.
func allows(t *table.FunctionTables, i int, o Outcome) bool {
	if o.Error {
		return t.AllowsError(i)
	}
	return t.AllowsValue(i, o.Index)
}

// Kind is the kind of a decision.
type Kind uint8

const (
	Accept Kind = iota + 1 // this outcome is allowed for this case
	Reject                 // this outcome is not allowed for this case
	Later                  // decide later: the case is open
)

// Decision is one entry of the decision log.
type Decision struct {
	Seq      int // its place in the log, 0, 1, 2, ...
	Kind     Kind
	Case     int
	Outcome  Outcome // not used by Later
	Replaces int     // -1, or the Seq of the earlier decision it replaces
}

// LogError says which rule of InForce a log breaks. Seq is the place in the
// log of the first decision that breaks a rule. It is the place and not the
// Seq field, because the Seq field can be the thing that is wrong.
type LogError struct {
	Seq    int
	Reason string // one of the reasons listed under InForce
}

func (e *LogError) Error() string {
	return fmt.Sprintf("decision %d: %s", e.Seq, e.Reason)
}

// InForce checks a log and gives the decisions in force, in log order: every
// decision that no later decision replaces. Reasons, checked per decision in
// log order: "seq out of order" (Seq is not its position), "case out of
// range", "outcome out of range", "replaces nothing" (Replaces names no
// earlier decision), "replaces another case", "already replaced" (the named
// decision was replaced before), "unknown kind". For one decision the
// reasons are tested in that order, and the first that applies is given.
func InForce(log []Decision, sc *scope.Function) ([]Decision, error) {
	replaced := make([]bool, len(log))
	for pos, d := range log {
		if reason := brokenLogRule(log, replaced, pos, sc); reason != "" {
			return nil, &LogError{Seq: pos, Reason: reason}
		}
		if d.Replaces != -1 {
			replaced[d.Replaces] = true
		}
	}
	var inForce []Decision
	for pos, d := range log {
		if !replaced[pos] {
			inForce = append(inForce, d)
		}
	}
	return inForce, nil
}

// brokenLogRule gives the reason why the decision at pos breaks the log, or
// the empty string. Replaced holds the decisions before pos that a decision
// before pos replaces.
func brokenLogRule(log []Decision, replaced []bool, pos int, sc *scope.Function) string {
	d := log[pos]
	switch {
	case d.Seq != pos:
		return "seq out of order"
	case d.Case < 0 || d.Case >= sc.Cases():
		return "case out of range"
	case d.Kind != Later && !outcomeInRange(d.Outcome, sc):
		return "outcome out of range"
	}
	if d.Replaces != -1 {
		switch {
		case d.Replaces < 0 || d.Replaces >= pos:
			return "replaces nothing"
		case log[d.Replaces].Case != d.Case:
			return "replaces another case"
		case replaced[d.Replaces]:
			return "already replaced"
		}
	}
	if d.Kind < Accept || d.Kind > Later {
		return "unknown kind"
	}
	return ""
}

// outcomeInRange tells whether o names an outcome of the scope. The error
// has index 0, so that one outcome has one form.
func outcomeInRange(o Outcome, sc *scope.Function) bool {
	if o.Error {
		return o.Index == 0
	}
	return o.Index >= 0 && o.Index < sc.Outcomes()
}

// Agrees tells whether tables agree with one decision. Accept: the outcome
// is allowed for the case. Reject: it is not. Later: always true. A
// decision of any other kind agrees with no tables.
func Agrees(t *table.FunctionTables, sc *scope.Function, d Decision) bool {
	switch d.Kind {
	case Accept:
		return allows(t, d.Case, d.Outcome)
	case Reject:
		return !allows(t, d.Case, d.Outcome)
	case Later:
		return true
	}
	return false
}

// Alive gives, in ascending order, the indexes of the candidates that agree
// with every decision in ds.
func Alive(cands []Candidate, sc *scope.Function, ds []Decision) []int {
	var alive []int
	for k, c := range cands {
		if agreesWithAll(c.Tables, sc, ds) {
			alive = append(alive, k)
		}
	}
	return alive
}

func agreesWithAll(t *table.FunctionTables, sc *scope.Function, ds []Decision) bool {
	for _, d := range ds {
		if !Agrees(t, sc, d) {
			return false
		}
	}
	return true
}
