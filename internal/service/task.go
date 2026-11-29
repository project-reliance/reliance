package service

import (
	"bytes"
	"errors"

	"reliance/internal/agreement"
	"reliance/internal/format"
	"reliance/internal/layer"
	"reliance/internal/scope"
	"reliance/internal/store"
	"reliance/internal/table"
)

// taskState is a task as one request sees it: its checked chain, the
// state replayed from it, its scope and its candidates with their tables.
type taskState struct {
	project, task string
	head          string
	entries       []layer.Entry
	draft         *layer.Draft
	sc            *scope.Function
	scopeText     []byte // the canonical text of the scope document
	cands         []agreement.Candidate
	// relayedBy gives, for each decision of draft.Decisions, the account
	// of the relay that its entry confirms, or -1.
	relayedBy []int64
}

// loadTask reads a task for the account of the call. A project the
// account may not use and a task that does not exist give the same
// refusal. The chain is checked under the store lock, so a task that
// fails is marked damaged at once; an adopted task has the signature of
// its adoption entry checked again. Nothing is held while the documents
// are read.
func (c *call) loadTask(project, task string) (*taskState, error) {
	if !c.acct.MayUse(project) {
		return nil, refuse("unknown task")
	}
	t, err := c.s.begin()
	if err != nil {
		return nil, err
	}
	defer t.abort()
	rec, ok := t.tx.Task(project, task)
	if !ok {
		return nil, refuse("unknown task")
	}
	if rec.Damaged {
		return nil, refuse("task damaged")
	}
	entries, err := t.tx.Entries(project, task)
	if errors.Is(err, layer.ErrDamaged) {
		return nil, t.damaged(project, task)
	}
	if err != nil {
		return nil, err
	}
	hashes := make([]string, len(entries))
	for i, e := range entries {
		hashes[i] = format.Hash(e.Document())
	}
	draft, err := layer.Replay(entries, hashes)
	if err != nil {
		return nil, t.damaged(project, task)
	}
	if draft.Adopted {
		a := entries[len(entries)-1]
		statement := layer.Statement(c.s.storeID, project, task, 1, a.Agreement, a.Frozen, a.Challenge)
		if layer.VerifyAdoption(statement, []byte(a.Signature), c.trust) != nil {
			return nil, t.damaged(project, task)
		}
	}
	t.abort()

	st := &taskState{project: project, task: task, head: rec.Head, entries: entries, draft: draft}
	for _, e := range entries {
		if e.What != layer.Decided {
			continue
		}
		for range e.Decisions {
			if e.Confirms == -1 {
				st.relayedBy = append(st.relayedBy, -1)
			} else {
				st.relayedBy = append(st.relayedBy, int64(e.RelayedBy))
			}
		}
	}
	sv, err := c.s.getDoc(draft.Scope)
	if err != nil {
		return nil, err
	}
	if st.sc, err = scope.ParseFunction(sv, scope.DefaultSizes()); err != nil {
		return nil, refuse("evidence missing")
	}
	st.scopeText = format.Canonical(sv)
	for _, cand := range draft.Candidates {
		tv, err := c.s.getDoc(cand.Tables)
		if err != nil {
			return nil, err
		}
		t, err := table.ParseFunctionTables(tv, st.sc)
		if err != nil {
			return nil, refuse("evidence missing")
		}
		st.cands = append(st.cands, agreement.Candidate{Doc: tv, Tables: t})
	}
	return st, nil
}

// getDoc reads a document from the store by the steps of section 2.3. An
// object that is absent, unsafe, does not match its name or is not the
// canonical text of a document gives "evidence missing".
func (s *Service) getDoc(hash string) (format.Value, error) {
	data, err := s.cfg.Store.Get(hash)
	if errors.Is(err, store.ErrEvidenceMissing) {
		return format.Value{}, refuse("evidence missing")
	}
	if err != nil {
		return format.Value{}, err
	}
	v, err := format.Decode(data, format.DefaultLimits())
	if err != nil || !bytes.Equal(format.Canonical(v), data) {
		return format.Value{}, refuse("evidence missing")
	}
	return v, nil
}

// unconfirmed gives the relays that no decided entry has confirmed.
func (st *taskState) unconfirmed() []layer.Relay {
	var out []layer.Relay
	for _, r := range st.draft.Relays {
		if !r.Confirmed {
			out = append(out, r)
		}
	}
	return out
}

// next gives the seq and prev of the entry that would follow the head.
func (st *taskState) next() (int, string) { return len(st.entries), st.head }

// toOutcome turns an outcome of a message into an outcome of the scope:
// a value by its index in the outcome scope, or the error.
func toOutcome(sc *scope.Function, o format.Outcome) (agreement.Outcome, bool) {
	switch o.Kind {
	case format.OutcomeError:
		return agreement.Outcome{Error: true}, true
	case format.OutcomeValue:
		j, ok := sc.OutcomeScope().Index(o.Value)
		if !ok {
			return agreement.Outcome{}, false
		}
		return agreement.Outcome{Index: int(j)}, true
	}
	return agreement.Outcome{}, false
}

// toOutcomes turns a list of outcomes of a message into outcomes of the
// scope. An outcome outside the scope is refused.
func toOutcomes(sc *scope.Function, list []format.Outcome) ([]agreement.Outcome, error) {
	out := make([]agreement.Outcome, len(list))
	for i, o := range list {
		a, ok := toOutcome(sc, o)
		if !ok {
			return nil, refuseWith("request invalid", "an outcome is not in the outcome scope")
		}
		out[i] = a
	}
	return out, nil
}

// fromOutcome gives the outcome record of an outcome of the scope.
func fromOutcome(sc *scope.Function, o agreement.Outcome) format.Outcome {
	if o.Error {
		return format.Outcome{Kind: format.OutcomeError}
	}
	return format.Outcome{Kind: format.OutcomeValue, Value: sc.OutcomeScope().At(uint64(o.Index))}
}

func fromOutcomes(sc *scope.Function, list []agreement.Outcome) []format.Outcome {
	out := make([]format.Outcome, len(list))
	for i, o := range list {
		out[i] = fromOutcome(sc, o)
	}
	return out
}
