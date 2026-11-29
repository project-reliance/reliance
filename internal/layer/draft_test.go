package layer

import (
	"errors"
	"slices"
	"testing"

	"reliance/internal/agreement"
	"reliance/internal/format"
	"reliance/internal/scope"
	"reliance/internal/table"
)

// chain numbers the entries of one task, links them by prev and gives
// their hashes.
func chain(es ...Entry) ([]Entry, []string) {
	out := make([]Entry, len(es))
	hashes := make([]string, len(es))
	for i, e := range es {
		e.Project, e.Task, e.Seq = "billing", "limits", i
		if e.Confirms == 0 && e.What != Decided {
			e.Confirms = -1
		}
		if i > 0 {
			e.Prev = hashes[i-1]
		}
		out[i] = e
		hashes[i] = format.Hash(e.Document())
	}
	return out, hashes
}

// The entries of a draft, without their place in the chain.
func evOpened() Entry { return Entry{Account: 1001, What: DraftOpened, Request: "r", Scope: hashA} }
func evCandidate(source string) Entry {
	return Entry{Account: 1001, What: CandidateAdded, Source: source, Tables: hashB, BuildRecord: hashC}
}
func evRelay(c int, chosen ...agreement.Outcome) Entry {
	return Entry{Account: 1001, What: AnswerRelayed, Case: c, Chosen: chosen}
}
func evRelayLater(c int) Entry {
	return Entry{Account: 1001, What: AnswerRelayed, Case: c, Later: true}
}
func evDecided(confirms int, ds ...agreement.Decision) Entry {
	e := Entry{Account: 1000, What: Decided, Decisions: ds, Confirms: confirms}
	if confirms != -1 {
		e.RelayedBy = 1001
	}
	return e
}
func evFrozen(agreementHash string) Entry {
	return Entry{Account: 1000, What: DraftFrozen, Agreement: agreementHash}
}
func evReopened() Entry { return Entry{Account: 1000, What: DraftReopened} }

// evAdopted gives an adoption of the freeze entry frozen.
func evAdopted(agreementHash, frozen string) Entry {
	return Entry{Account: 1000, What: RevisionAdopted, Revision: 1, Agreement: agreementHash, Frozen: frozen, Challenge: hashD, Signature: "sig"}
}

var (
	isFalse = agreement.Outcome{Index: 0}
	isTrue  = agreement.Outcome{Index: 1}
	isError = agreement.Outcome{Error: true}
)

func accept(seq, c int, o agreement.Outcome) agreement.Decision {
	return agreement.Decision{Seq: seq, Kind: agreement.Accept, Case: c, Outcome: o, Replaces: -1}
}

func reject(seq, c int, o agreement.Outcome) agreement.Decision {
	return agreement.Decision{Seq: seq, Kind: agreement.Reject, Case: c, Outcome: o, Replaces: -1}
}

func later(seq, c int) agreement.Decision {
	return agreement.Decision{Seq: seq, Kind: agreement.Later, Case: c, Replaces: -1}
}

func replay(t *testing.T, es ...Entry) *Draft {
	t.Helper()
	entries, hashes := chain(es...)
	d, err := Replay(entries, hashes)
	if err != nil {
		t.Fatalf("Replay: %v", err)
	}
	return d
}

func TestReplayState(t *testing.T) {
	d := replay(t, evOpened(), evCandidate(hashA), evCandidate(hashB))
	if d.Request != "r" || d.Scope != hashA || len(d.Candidates) != 2 || d.Frozen || d.Adopted {
		t.Fatalf("Replay = %+v", d)
	}
	if d.Candidates[1] != (Candidate{Source: hashB, Tables: hashB, BuildRecord: hashC}) {
		t.Errorf("Candidates[1] = %+v", d.Candidates[1])
	}

	es, hashes := chain(evOpened(), evCandidate(hashA), evFrozen(hashC))
	d, err := Replay(es, hashes)
	if err != nil {
		t.Fatal(err)
	}
	if !d.Frozen || d.FreezeEntry != hashes[2] || d.Agreement != hashC || d.Adopted {
		t.Errorf("frozen draft = %+v", d)
	}

	es, hashes = chain(evOpened(), evCandidate(hashA), evFrozen(hashC), evReopened())
	d, err = Replay(es, hashes)
	if err != nil {
		t.Fatal(err)
	}
	if d.Frozen || d.FreezeEntry != "" || d.Agreement != "" {
		t.Errorf("reopened draft = %+v", d)
	}

	// Freeze, reopen, freeze again, adopt the last freeze.
	base := []Entry{evOpened(), evCandidate(hashA), evFrozen(hashC), evReopened(), evFrozen(hashD)}
	_, hashes = chain(base...)
	es, hashes = chain(append(base, evAdopted(hashD, hashes[4]))...)
	d, err = Replay(es, hashes)
	if err != nil {
		t.Fatal(err)
	}
	if !d.Adopted || d.AdoptionEntry != hashes[5] || d.Agreement != hashD || d.Frozen || d.FreezeEntry != hashes[4] {
		t.Errorf("adopted draft = %+v", d)
	}
}

// Every rule of Replay, each broken once.
func TestReplayRules(t *testing.T) {
	frozenAt := func(prefix ...Entry) []Entry {
		_, hashes := chain(prefix...)
		return append(prefix, evAdopted(hashC, hashes[len(hashes)-1]))
	}
	adopted := frozenAt(evOpened(), evCandidate(hashA), evFrozen(hashC))
	many := []Entry{evOpened()}
	for range 65 {
		many = append(many, evCandidate(hashA))
	}
	tests := []struct {
		name    string
		entries []Entry
	}{
		{"seq 0 is not draft-opened", []Entry{evCandidate(hashA)}},
		{"draft-opened after seq 0", []Entry{evOpened(), evOpened()}},
		{"a frozen draft takes a candidate", []Entry{evOpened(), evCandidate(hashA), evFrozen(hashC), evCandidate(hashB)}},
		{"a frozen draft takes a relay", []Entry{evOpened(), evCandidate(hashA), evFrozen(hashC), evRelay(0, isTrue)}},
		{"a frozen draft takes a decision", []Entry{evOpened(), evCandidate(hashA), evFrozen(hashC), evDecided(-1, accept(0, 0, isTrue))}},
		{"a frozen draft is frozen again", []Entry{evOpened(), evCandidate(hashA), evFrozen(hashC), evFrozen(hashC)}},
		{"adoption of an open draft", frozenAt(evOpened(), evCandidate(hashA))},
		{"adoption without a freeze", []Entry{evOpened(), evCandidate(hashA), evAdopted(hashC, hashD)}},
		{"adoption of another freeze entry", []Entry{evOpened(), evCandidate(hashA), evFrozen(hashC), evAdopted(hashC, hashD)}},
		{"adoption of another agreement", func() []Entry {
			es := frozenAt(evOpened(), evCandidate(hashA), evFrozen(hashC))
			es[3].Agreement = hashB
			return es
		}()},
		{"an entry after adoption", append(slices.Clone(adopted), evReopened())},
		{"a decision after adoption", append(slices.Clone(adopted), evDecided(-1, accept(0, 0, isTrue)))},
		{"more than 64 candidates", many},
		{"confirms names no entry", []Entry{evOpened(), evDecided(5, accept(0, 0, isTrue))}},
		{"confirms names an entry that is not a relay", []Entry{evOpened(), evCandidate(hashA), evDecided(1, accept(0, 0, isTrue))}},
		{"confirms names a relay for another case", []Entry{evOpened(), evRelay(1, isTrue), evDecided(1, accept(0, 0, isTrue))}},
		{"confirms names a relay confirmed before", []Entry{evOpened(), evRelay(1, isTrue), evDecided(1, accept(0, 1, isTrue)), evDecided(1, accept(1, 1, isFalse))}},
		{"confirms names a later entry", []Entry{evOpened(), evDecided(2, accept(0, 1, isTrue)), evRelay(1, isTrue)}},
		{"relayed_by is not the relay's account", func() []Entry {
			d := evDecided(1, accept(0, 1, isTrue))
			d.RelayedBy = 1005
			return []Entry{evOpened(), evRelay(1, isTrue), d}
		}()},
		{"already decided", []Entry{evOpened(), evDecided(-1, accept(0, 0, isTrue)), evDecided(-1, reject(1, 0, isFalse))}},
		{"already decided later", []Entry{evOpened(), evDecided(-1, later(0, 0)), evDecided(-1, accept(1, 0, isFalse))}},
		{"a decided entry without decisions", []Entry{evOpened(), evDecided(-1)}},
		{"a decided entry for two cases", []Entry{evOpened(), evDecided(-1, accept(0, 0, isTrue), reject(1, 1, isFalse))}},
		{"a decision seq that skips", []Entry{evOpened(), evDecided(-1, accept(1, 0, isTrue))}},
		{"a decision seq that repeats", []Entry{evOpened(), evDecided(-1, accept(0, 0, isTrue)), evDecided(-1, accept(0, 1, isTrue))}},
		{"a decision that replaces", []Entry{evOpened(), evDecided(-1, agreement.Decision{Seq: 0, Kind: agreement.Accept, Case: 0, Outcome: isTrue, Replaces: 0})}},
		{"a later decision with others", []Entry{evOpened(), evDecided(-1, later(0, 0), reject(1, 0, isFalse))}},
		{"an answer with no accept", []Entry{evOpened(), evDecided(-1, reject(0, 0, isFalse))}},
		{"an outcome decided twice in one entry", []Entry{evOpened(), evDecided(-1, accept(0, 0, isTrue), reject(1, 0, isTrue))}},
		{"a relay that names an outcome twice", []Entry{evOpened(), evRelay(0, isTrue, isTrue)}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			entries, hashes := chain(tc.entries...)
			if _, err := Replay(entries, hashes); !errors.Is(err, ErrDamaged) {
				t.Fatalf("Replay = %v; want ErrDamaged", err)
			}
		})
	}
}

func TestReplayRefusesABrokenChain(t *testing.T) {
	entries, hashes := chain(evOpened(), evCandidate(hashA), evCandidate(hashB))
	tests := []struct {
		name    string
		entries []Entry
		hashes  []string
	}{
		{"no entries", nil, nil},
		{"fewer hashes", entries, hashes[:2]},
		{"a wrong hash", entries, []string{hashes[0], hashD, hashes[2]}},
		{"a wrong seq", func() []Entry { es := slices.Clone(entries); es[2].Seq = 5; return es }(), hashes},
		{"another task", func() []Entry { es := slices.Clone(entries); es[1].Task = "other"; return es }(), hashes},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := Replay(tc.entries, tc.hashes); err == nil {
				t.Fatal("Replay accepted a broken chain")
			}
		})
	}
}

func TestReplayConfirmsARelay(t *testing.T) {
	d := replay(t,
		evOpened(), evCandidate(hashA),
		evRelay(1, isTrue),
		evRelayLater(3),
		evDecided(2, accept(0, 1, isFalse), reject(1, 1, isTrue)), // confirmed with another outcome
	)
	if len(d.Relays) != 2 {
		t.Fatalf("Relays = %+v", d.Relays)
	}
	want := []Relay{
		{Seq: 2, Account: 1001, Case: 1, Chosen: []agreement.Outcome{isTrue}, Confirmed: true},
		{Seq: 3, Account: 1001, Case: 3, Later: true},
	}
	for i, r := range d.Relays {
		w := want[i]
		if r.Seq != w.Seq || r.Account != w.Account || r.Case != w.Case || !slices.Equal(r.Chosen, w.Chosen) || r.Later != w.Later || r.Confirmed != w.Confirmed {
			t.Errorf("Relays[%d] = %+v; want %+v", i, r, w)
		}
	}
	if !slices.Equal(d.Decisions, []agreement.Decision{accept(0, 1, isFalse), reject(1, 1, isTrue)}) {
		t.Errorf("Decisions = %+v", d.Decisions)
	}
}

// smallScope gives the scope of the hand-made tests: the inputs are the
// whole numbers 0 to 4 and the outcome scope is bool. So N is 5 and M is 2,
// and in a row the first bit is false and the second is true.
func smallScope(t *testing.T) *scope.Function {
	t.Helper()
	str := format.MustString
	doc := format.MustRecord(
		field("format", format.MustInt(1)),
		field("type", str("scope")),
		field("kind", str("function")),
		field("inputs", format.MustRecord(field("form", str("int")), field("min", format.MustInt(0)), field("max", format.MustInt(4)))),
		field("filter", format.Null()),
		field("outcomes", format.MustRecord(field("form", str("bool")))),
	)
	sc, err := scope.ParseFunction(doc, scope.DefaultSizes())
	if err != nil {
		t.Fatalf("small scope: %v", err)
	}
	return sc
}

// rowsCandidate gives a candidate with one value clause; each row gives
// the allowed values of one case.
func rowsCandidate(t *testing.T, sc *scope.Function, rows ...string) agreement.Candidate {
	t.Helper()
	str := format.MustString
	items := make([]format.Value, len(rows))
	for i, r := range rows {
		items[i] = str(r)
	}
	clause := format.MustRecord(field("name", str("rule")), field("about", str("value")), field("rows", format.List(items)))
	doc := format.MustRecord(
		field("format", format.MustInt(1)),
		field("type", str("function-tables")),
		field("scope", str(sc.Hash())),
		field("clauses", format.List([]format.Value{clause})),
	)
	tables, err := table.ParseFunctionTables(doc, sc)
	if err != nil {
		t.Fatalf("tables: %v", err)
	}
	return agreement.Candidate{Doc: doc, Tables: tables}
}

// Three candidates that differ on case 1 and case 3. A and B allow true on
// case 1, C allows false; A allows true on case 3, B allows false, C both.
func threeCandidates(t *testing.T, sc *scope.Function) []agreement.Candidate {
	return []agreement.Candidate{
		rowsCandidate(t, sc, "01", "01", "10", "01", "10"),
		rowsCandidate(t, sc, "01", "01", "10", "10", "10"),
		rowsCandidate(t, sc, "01", "10", "10", "11", "10"),
	}
}

func TestRelayNarrowsProvisionalOnly(t *testing.T) {
	sc := smallScope(t)
	cands := threeCandidates(t, sc)
	open := []Entry{evOpened(), evCandidate(hashA), evCandidate(hashB), evCandidate(hashC)}

	d := replay(t, open...)
	prov, err := d.Provisional(sc, cands)
	if err != nil {
		t.Fatal(err)
	}
	if len(prov) != 0 {
		t.Fatalf("Provisional of a draft with no answers = %+v", prov)
	}
	q, ok := agreement.NextQuestion(cands, sc, agreement.Alive(cands, sc, prov), prov)
	if !ok || q.Case != 1 {
		t.Fatalf("first question = %+v, %v", q, ok)
	}

	// The assistant relays "true" for case 1. It rejects "false", which
	// the option of C shows, so C is no longer alive, but only provisionally.
	d = replay(t, append(slices.Clone(open), evRelay(1, isTrue))...)
	inForce, err := d.InForce(sc)
	if err != nil {
		t.Fatal(err)
	}
	if len(inForce) != 0 {
		t.Errorf("InForce holds an unconfirmed relay: %+v", inForce)
	}
	prov, err = d.Provisional(sc, cands)
	if err != nil {
		t.Fatal(err)
	}
	wantProv := []agreement.Decision{accept(0, 1, isTrue), reject(1, 1, isFalse)}
	if !slices.Equal(prov, wantProv) {
		t.Fatalf("Provisional = %+v; want %+v", prov, wantProv)
	}
	if alive := agreement.Alive(cands, sc, prov); !slices.Equal(alive, []int{0, 1}) {
		t.Errorf("alive after the relay = %v; want [0 1]", alive)
	}
	if alive := agreement.Alive(cands, sc, inForce); !slices.Equal(alive, []int{0, 1, 2}) {
		t.Errorf("alive in force = %v; want all three", alive)
	}
	q, ok = agreement.NextQuestion(cands, sc, agreement.Alive(cands, sc, prov), prov)
	if !ok || q.Case != 3 {
		t.Fatalf("next question = %+v, %v; want case 3", q, ok)
	}

	// A second relay on case 3 builds on the first: only A and B are
	// alive, so only their outcomes are shown and rejected.
	d = replay(t, append(slices.Clone(open), evRelay(1, isTrue), evRelay(3, isFalse))...)
	prov, err = d.Provisional(sc, cands)
	if err != nil {
		t.Fatal(err)
	}
	wantProv = []agreement.Decision{accept(0, 1, isTrue), reject(1, 1, isFalse), accept(2, 3, isFalse), reject(3, 3, isTrue)}
	if !slices.Equal(prov, wantProv) {
		t.Fatalf("Provisional = %+v; want %+v", prov, wantProv)
	}
	if alive := agreement.Alive(cands, sc, prov); !slices.Equal(alive, []int{1}) {
		t.Errorf("alive after two relays = %v; want [1]", alive)
	}

	// The maintainer confirms the first relay. It is in force now, and
	// Provisional still holds the second, unconfirmed one after it.
	d = replay(t, append(slices.Clone(open), evRelay(1, isTrue), evRelay(3, isFalse),
		evDecided(4, accept(0, 1, isTrue), reject(1, 1, isFalse)))...)
	inForce, err = d.InForce(sc)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(inForce, []agreement.Decision{accept(0, 1, isTrue), reject(1, 1, isFalse)}) {
		t.Errorf("InForce after the confirmation = %+v", inForce)
	}
	prov, err = d.Provisional(sc, cands)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(prov, wantProv) {
		t.Errorf("Provisional after the confirmation = %+v; want %+v", prov, wantProv)
	}

	// A relay of "decide later" stands on its case as one later decision.
	d = replay(t, append(slices.Clone(open), evRelayLater(1))...)
	prov, err = d.Provisional(sc, cands)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(prov, []agreement.Decision{later(0, 1)}) {
		t.Errorf("Provisional of a later relay = %+v", prov)
	}
}

// The maintainer's own decision is in force at once, and a relay on a case
// that is decided since adds nothing.
func TestProvisionalSkipsADecidedCase(t *testing.T) {
	sc := smallScope(t)
	cands := threeCandidates(t, sc)
	d := replay(t, evOpened(), evCandidate(hashA), evCandidate(hashB), evCandidate(hashC),
		evRelay(1, isFalse), evDecided(-1, accept(0, 1, isTrue), reject(1, 1, isFalse)))
	prov, err := d.Provisional(sc, cands)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(prov, []agreement.Decision{accept(0, 1, isTrue), reject(1, 1, isFalse)}) {
		t.Errorf("Provisional = %+v", prov)
	}
}

func TestProvisionalRefusesOutOfScope(t *testing.T) {
	sc := smallScope(t)
	cands := threeCandidates(t, sc)
	for _, es := range [][]Entry{
		{evOpened(), evRelay(5, isTrue)},
		{evOpened(), evRelay(1, agreement.Outcome{Index: 2})},
		{evOpened(), evDecided(-1, accept(0, 7, isTrue))},
	} {
		d := replay(t, es...)
		if _, err := d.Provisional(sc, cands); err == nil {
			t.Errorf("Provisional accepted %+v", es[1])
		}
	}
	d := replay(t, evOpened(), evDecided(-1, accept(0, 7, isTrue)))
	if _, err := d.InForce(sc); err == nil {
		t.Error("InForce accepted a case out of the scope")
	}
}
