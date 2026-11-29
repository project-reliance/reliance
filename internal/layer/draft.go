package layer

import (
	"fmt"
	"slices"

	"reliance/internal/agreement"
	"reliance/internal/format"
	"reliance/internal/scope"
)

// maxCandidates is the most candidates of one draft (section 20.2).
const maxCandidates = 64

// Candidate is one candidate agreement of a draft, by the hashes that its
// candidate-added entry names.
type Candidate struct{ Source, Tables, BuildRecord string }

// Relay is an answer that an assistant relayed. It is never in an
// agreement; it narrows the candidates for the next question until the
// maintainer confirms it with a decided entry.
type Relay struct {
	Seq       int // the seq of its answer-relayed entry
	Account   uint32
	Case      int
	Chosen    []agreement.Outcome
	Later     bool
	Confirmed bool
}

// Draft is the state of a task, replayed from its chain.
type Draft struct {
	Request, Scope string
	Candidates     []Candidate
	Relays         []Relay
	Decisions      []agreement.Decision // the whole log, in order
	Frozen         bool
	FreezeEntry    string // hash of the last draft-frozen entry while frozen; kept after adoption
	Agreement      string // while frozen or adopted
	Adopted        bool
	AdoptionEntry  string
}

// Replay rebuilds the state from a checked chain and applies the rules of
// section 20.2: seq 0 is draft-opened and nothing else is; a frozen draft
// takes only revision-adopted or draft-reopened; nothing follows
// revision-adopted; a decided entry's Confirms names an unconfirmed relay
// for the same case; a case that already has a decision in force is not
// decided again. A chain that breaks a rule is damaged.
//
// hashes[i] is the hash of entries[i]. Replay checks that the entries
// link up as a chain of one task. It also checks the form of the decisions
// of each decided entry: one case, seqs that continue the log, no
// replacement (this stage has none), a later decision alone, and an answer
// with at least one accepted outcome and no outcome twice. A relay names no
// outcome twice. The ranges of cases and outcomes need the scope; InForce
// and Provisional check them.
func Replay(entries []Entry, hashes []string) (*Draft, error) {
	if len(entries) == 0 || len(entries) != len(hashes) {
		return nil, fmt.Errorf("%d entries and %d hashes", len(entries), len(hashes))
	}
	r := replayer{d: &Draft{}, relayAt: map[int]int{}, decided: map[int]bool{}}
	for i, e := range entries {
		if why := chainFault(entries, hashes, i); why != "" {
			return nil, fmt.Errorf("%w: seq %d: %s", ErrDamaged, i, why)
		}
		if why := r.apply(e, hashes[i]); why != "" {
			return nil, fmt.Errorf("%w: %s/%s at seq %d: %s", ErrDamaged, e.Project, e.Task, i, why)
		}
	}
	return r.d, nil
}

// chainFault tells why entry i does not belong at its place in the chain,
// or gives "".
func chainFault(entries []Entry, hashes []string, i int) string {
	e := entries[i]
	doc := e.Document()
	switch {
	case e.Seq != i:
		return fmt.Sprintf("the entry has seq %d", e.Seq)
	case e.Project != entries[0].Project || e.Task != entries[0].Task:
		return "the entry belongs to another task"
	case format.Hash(doc) != hashes[i]:
		return "the hash does not match the entry"
	case i > 0 && e.Prev != hashes[i-1]:
		return "prev is not the hash of the entry before"
	}
	if _, err := ParseEntry(doc); err != nil {
		return err.Error()
	}
	return ""
}

// replayer applies entries to a draft one at a time.
type replayer struct {
	d       *Draft
	relayAt map[int]int  // the seq of an answer-relayed entry, to its place in Relays
	decided map[int]bool // the cases on which a decision stands
}

// apply applies the entry with the hash h, or tells which rule it breaks.
func (r *replayer) apply(e Entry, h string) string {
	d := r.d
	switch {
	case d.Adopted:
		return "nothing follows revision-adopted"
	case (e.Seq == 0) != (e.What == DraftOpened):
		return "seq 0 is draft-opened, and nothing else is"
	case d.Frozen && e.What != RevisionAdopted && e.What != DraftReopened:
		return "a frozen draft takes only revision-adopted or draft-reopened"
	}
	switch e.What {
	case DraftOpened:
		d.Request, d.Scope = e.Request, e.Scope
	case CandidateAdded:
		if len(d.Candidates) == maxCandidates {
			return "a draft has at most 64 candidates"
		}
		d.Candidates = append(d.Candidates, Candidate{Source: e.Source, Tables: e.Tables, BuildRecord: e.BuildRecord})
	case AnswerRelayed:
		if repeats(e.Chosen) {
			return "a relayed answer names an outcome twice"
		}
		r.relayAt[e.Seq] = len(d.Relays)
		d.Relays = append(d.Relays, Relay{Seq: e.Seq, Account: e.Account, Case: e.Case, Chosen: e.Chosen, Later: e.Later})
	case Decided:
		return r.decide(e)
	case DraftFrozen:
		d.Frozen, d.FreezeEntry, d.Agreement = true, h, e.Agreement
	case DraftReopened:
		d.Frozen, d.FreezeEntry, d.Agreement = false, "", ""
	case RevisionAdopted:
		switch {
		case !d.Frozen:
			return "only a frozen draft is adopted"
		case e.Frozen != d.FreezeEntry:
			return "the adoption names another freeze entry"
		case e.Agreement != d.Agreement:
			return "the adoption names another agreement"
		}
		d.Frozen, d.Adopted, d.AdoptionEntry = false, true, h
	default:
		return "unknown event"
	}
	return ""
}

// decide applies a decided entry.
func (r *replayer) decide(e Entry) string {
	d := r.d
	if len(e.Decisions) == 0 {
		return "a decided entry holds at least one decision"
	}
	c := e.Decisions[0].Case
	accepts := 0
	var outcomes []agreement.Outcome
	for k, dd := range e.Decisions {
		switch {
		case dd.Case != c:
			return "the decisions of one entry are for one case"
		case dd.Seq != len(d.Decisions)+k:
			return "the seq of a decision does not continue the log"
		case dd.Replaces != -1:
			return "a decision cannot be replaced in this stage"
		case dd.Kind == agreement.Later && len(e.Decisions) != 1:
			return "a later decision stands alone"
		}
		if dd.Kind == agreement.Accept {
			accepts++
		}
		if dd.Kind != agreement.Later {
			outcomes = append(outcomes, dd.Outcome)
		}
	}
	if e.Decisions[0].Kind != agreement.Later && accepts == 0 {
		return "an answer accepts at least one outcome"
	}
	if repeats(outcomes) {
		return "an outcome is decided twice in one entry"
	}
	if r.decided[c] {
		return "already decided"
	}
	if e.Confirms != -1 {
		k, ok := r.relayAt[e.Confirms]
		if !ok {
			return "confirms names no relayed answer before it"
		}
		relay := &d.Relays[k]
		switch {
		case relay.Confirmed:
			return "the relayed answer is confirmed already"
		case relay.Case != c:
			return "the relayed answer is for another case"
		case relay.Account != e.RelayedBy:
			return "relayed_by is not the account of the relayed answer"
		}
		relay.Confirmed = true
	}
	d.Decisions = append(d.Decisions, e.Decisions...)
	r.decided[c] = true
	return ""
}

// repeats tells whether an outcome is in the list twice.
func repeats(os []agreement.Outcome) bool {
	for i := range os {
		if slices.Contains(os[:i], os[i]) {
			return true
		}
	}
	return false
}

// InForce gives the decisions in force. It checks the log against the
// scope first.
func (d *Draft) InForce(sc *scope.Function) ([]agreement.Decision, error) {
	return agreement.InForce(d.Decisions, sc)
}

// Provisional gives the decisions in force plus the unconfirmed relays, as
// section 15 says. Each unconfirmed relay, in the order of its entries,
// becomes the decisions that its answer gives for the question on its
// case: the candidates that agree with every decision so far, relays
// before it included, grouped by their allowed set on that case. A relay
// on a case on which a decision stands already adds nothing. Use the
// result only to pick the next question and to count the candidates that
// are alive; it is never an agreement.
//
// cands are the candidates of the draft, with their tables, in the order
// of d.Candidates. A relay with a case or an outcome outside the scope is
// an error.
func (d *Draft) Provisional(sc *scope.Function, cands []agreement.Candidate) ([]agreement.Decision, error) {
	inForce, err := d.InForce(sc)
	if err != nil {
		return nil, err
	}
	out := slices.Clone(inForce)
	seq := len(d.Decisions)
	for _, relay := range d.Relays {
		if relay.Confirmed {
			continue
		}
		if err := relayInScope(relay, sc); err != nil {
			return nil, err
		}
		if slices.ContainsFunc(out, func(x agreement.Decision) bool { return x.Case == relay.Case }) {
			continue
		}
		q := questionAt(cands, sc, agreement.Alive(cands, sc, out), relay.Case)
		if relay.Later {
			out = append(out, agreement.Defer(q, seq))
			seq++
			continue
		}
		more, err := agreement.Answer(q, relay.Chosen, seq)
		if err != nil {
			return nil, fmt.Errorf("the relay at seq %d: %w", relay.Seq, err)
		}
		out = append(out, more...)
		seq += len(more)
	}
	return out, nil
}

// relayInScope checks the case and the outcomes of a relay against sc.
func relayInScope(relay Relay, sc *scope.Function) error {
	if relay.Case < 0 || relay.Case >= sc.Cases() {
		return fmt.Errorf("the relay at seq %d: case %d is outside the scope", relay.Seq, relay.Case)
	}
	for _, o := range relay.Chosen {
		if o.Error && o.Index != 0 || !o.Error && (o.Index < 0 || o.Index >= sc.Outcomes()) {
			return fmt.Errorf("the relay at seq %d names an outcome outside the scope", relay.Seq)
		}
	}
	return nil
}

// questionAt gives the question on case c among the candidates alive:
// their different allowed sets, each with its candidates, ordered by the
// earliest candidate (section 15).
func questionAt(cands []agreement.Candidate, sc *scope.Function, alive []int, c int) agreement.Question {
	q := agreement.Question{Case: c}
	for _, k := range alive {
		set := agreement.Allowed(cands[k].Tables, sc, c)
		o := slices.IndexFunc(q.Options, func(opt agreement.Option) bool { return slices.Equal(opt.Outcomes, set) })
		if o < 0 {
			q.Options = append(q.Options, agreement.Option{Outcomes: set})
			o = len(q.Options) - 1
		}
		q.Options[o].Candidates = append(q.Options[o].Candidates, k)
	}
	return q
}
