package service

import (
	"errors"
	"slices"

	"reliance/internal/agreement"
	"reliance/internal/format"
	"reliance/internal/layer"
	"reliance/internal/proto"
	"reliance/internal/scope"
	"reliance/internal/table"
	"reliance/internal/tabulate"
)

// revisionInForce loads a task whose revision must be in force: adopted,
// and named as revision 1.
func (c *call) revisionInForce(project, task string, revision int) (*taskState, error) {
	st, err := c.loadTask(project, task)
	if err != nil {
		return nil, err
	}
	if !st.draft.Adopted {
		return nil, refuse("no revision in force")
	}
	if revision != 1 {
		return nil, refuse("revision replaced")
	}
	return st, nil
}

func (c *call) read(r proto.Read) (any, error) {
	st, err := c.revisionInForce(r.Project, r.Task, r.Revision)
	if err != nil {
		return nil, err
	}
	ag, err := c.s.loadAgreement(st.draft.Agreement, st.sc)
	if err != nil {
		return nil, err
	}
	docs := []struct {
		name, hash string
		text       []byte
	}{
		{"agreement", ag.hash, ag.text},
		{"scope", st.sc.Hash(), st.scopeText},
		{"tables", ag.doc.tables, ag.tablesText},
		{"coverage", ag.doc.coverage, ag.coverageText},
	}
	switch {
	case r.Summary:
		reply := proto.SummaryReply{Head: st.head, State: "in force", Adoption: st.draft.AdoptionEntry,
			KeyFingerprint: fingerprint(c.trust), Agreement: ag.hash, Coverage: agreement.CoverageLine(ag.cov, st.sc),
			Decisions: len(ag.doc.decisions), Clauses: len(ag.doc.clauses)}
		for _, d := range docs {
			reply.Documents = append(reply.Documents, proto.Document{Name: d.name, Hash: d.hash, Length: len(d.text)})
		}
		return reply, nil
	case r.Chunk != nil:
		for _, d := range docs {
			if d.hash != r.Chunk.Hash {
				continue
			}
			if r.Chunk.Offset > len(d.text) {
				return nil, refuseWith("request invalid", "the offset is past the end of the document")
			}
			end := min(r.Chunk.Offset+proto.MaxChunk, len(d.text))
			data := d.text[r.Chunk.Offset:end]
			return proto.ChunkReply{Head: st.head, Data: data, Offset: r.Chunk.Offset, Length: len(data), Total: len(d.text), End: end == len(d.text)}, nil
		}
		return nil, refuseWith("request invalid", "the hash names no document of the agreement")
	case r.Rows != nil:
		n := st.sc.Cases()
		if r.Rows.From >= n {
			return nil, refuseWith("request invalid", "the first case is not in the scope")
		}
		reply := proto.RowsReply{Head: st.head, Rows: []proto.Row{}}
		for i := r.Rows.From; i < min(r.Rows.From+r.Rows.Count, n); i++ {
			row := proto.Row{Case: i, Input: st.sc.Input(i), Open: ag.cov.Open(i), Allowed: []format.Outcome{}}
			if !row.Open {
				row.Allowed = fromOutcomes(st.sc, agreement.Allowed(ag.tables, st.sc, i))
			}
			reply.Rows = append(reply.Rows, row)
		}
		return reply, nil
	case r.Receipts != nil:
		return c.receipts(st, *r.Receipts)
	}
	return nil, errors.New("service: a read without a part")
}

// receipts gives one page of the caller's own receipts for the revision.
func (c *call) receipts(st *taskState, page int) (any, error) {
	reg, err := layer.ReadRegistry(c.s.cfg.Store)
	if err != nil {
		return nil, refuse("store not initialized")
	}
	var mine []string
	for _, h := range reg.Receipts {
		v, err := c.s.getDoc(h)
		if err != nil {
			return nil, err
		}
		rc, err := layer.ParseReceipt(v)
		if err != nil {
			return nil, refuse("evidence missing")
		}
		if rc.Project == st.project && rc.Task == st.task && rc.Adoption == st.draft.AdoptionEntry && rc.Account == c.peer {
			mine = append(mine, h)
		}
	}
	reply := proto.ReceiptsReply{Head: st.head, Receipts: []string{}}
	from := page * proto.ReceiptsPerPage
	if from < len(mine) {
		end := min(from+proto.ReceiptsPerPage, len(mine))
		reply.Receipts = mine[from:end]
		if end < len(mine) {
			next := page + 1
			reply.Next = &next
		}
	}
	return reply, nil
}

// submit tabulates an artifact source with no lock held, checks it against
// the agreement in force, and then writes the check record and the receipt
// in one transaction that first checks that the revision is still in force.
func (c *call) submit(r proto.Submit) (any, error) {
	st, err := c.revisionInForce(r.Project, r.Task, r.Revision)
	if err != nil {
		return nil, err
	}
	ag, err := c.s.loadAgreement(st.draft.Agreement, st.sc)
	if err != nil {
		return nil, err
	}
	source := []byte(r.Source)
	srcHash := format.HashBytes(source)
	at, record, prob, err := tabulate.Tabulate(ctx(), c.s.cfg.Start, c.s.cfg.Profile, c.s.cfg.Gate, st.sc, source)
	if err != nil {
		return nil, err
	}
	if prob != nil {
		if prob.Load != nil {
			fields := append([]format.Field{field("problem", str(prob.Reason))}, loadFields(prob.Load)...)
			return proto.SubmitReply{Head: st.head, Source: srcHash, Verdict: "structural", Refuted: []proto.Refuted{},
				Problem: format.MustRecord(fields...)}, nil
		}
		return nil, refuse(prob.Reason)
	}
	verdict, err := tabulate.Verdict(st.sc, ag.tablesValue, ag.coverageValue, at)
	if err != nil {
		return nil, err
	}
	kind, _ := verdict.Get("verdict")
	name, _ := kind.AsString()
	if name != "accepted" && name != "rejected" {
		return nil, errors.New("service: an adopted agreement gave a verdict other than accepted or rejected")
	}
	artifact, err := table.ParseFunctionArtifact(at, st.sc, artifactSizes(c.s.cfg.Profile.ValueBytes()))
	if err != nil {
		return nil, err
	}
	check := layer.Check{Agreement: ag.hash, Source: srcHash, ArtifactTable: format.Hash(at), Profile: c.s.profileHash,
		Version: c.s.cfg.Gate.Version, Revision: c.s.cfg.Gate.Revision, Binary: c.s.cfg.Binary, Verdict: verdict}
	checkDoc := check.Document()
	if _, err := layer.ParseCheck(checkDoc); err != nil {
		return nil, err
	}
	receipt := layer.Receipt{Project: st.project, Task: st.task, Revision: 1, Adoption: st.draft.AdoptionEntry,
		Source: srcHash, ArtifactTable: check.ArtifactTable, Check: format.Hash(checkDoc), Binary: c.s.cfg.Binary,
		Profile: c.s.profileHash, Account: c.peer, Verdict: name}
	receiptDoc := receipt.Document()
	if _, err := layer.ParseReceipt(receiptDoc); err != nil {
		return nil, err
	}
	receiptHash := format.Hash(receiptDoc)

	t, err := c.s.begin()
	if err != nil {
		return nil, err
	}
	defer t.abort()
	if err := t.stillInForce(st); err != nil {
		return nil, err
	}
	for _, o := range [][]byte{source, format.Canonical(at), format.Canonical(record), format.Canonical(checkDoc), format.Canonical(receiptDoc)} {
		if err := t.put(o); err != nil {
			return nil, err
		}
	}
	t.tx.AddReceipt(receiptHash)
	if err := t.commit(); err != nil {
		return nil, err
	}

	reply := proto.SubmitReply{Head: st.head, Receipt: receiptHash, Source: srcHash, Verdict: name, Refuted: []proto.Refuted{}, Problem: format.Null()}
	clauses, _ := verdict.Get("clauses")
	items, _ := clauses.AsList()
	for _, cl := range items {
		status, _ := cl.Get("status")
		if !format.Equal(status, str("refuted")) {
			continue
		}
		f, err := format.ReadRecord(cl, "clause", "count", "first", "name", "status")
		if err != nil {
			return nil, err
		}
		x := proto.Refuted{}
		if x.Clause, err = f.Name("name"); err != nil {
			return nil, err
		}
		if x.Count, err = f.Count("count"); err != nil {
			return nil, err
		}
		if x.First, err = f.Count("first"); err != nil {
			return nil, err
		}
		x.Input = st.sc.Input(x.First)
		x.Outcome = artifact.Outcome(x.First)
		x.Allowed = fromOutcomes(st.sc, agreement.Allowed(ag.tables, st.sc, x.First))
		reply.Refuted = append(reply.Refuted, x)
	}
	return reply, nil
}

// stillInForce checks, inside the transaction, that the task is still
// there, not damaged, and at the head with which it was read. An adopted
// task takes no entry, so its head never moves.
func (t *txn) stillInForce(st *taskState) error {
	rec, ok := t.tx.Task(st.project, st.task)
	switch {
	case !ok:
		return errors.New("service: the task left the registry")
	case rec.Damaged:
		return refuse("task damaged")
	case rec.Head != st.head:
		return refuse("stale state")
	}
	return nil
}

// artifactSizes are the sizes against which an artifact table is read.
func artifactSizes(valueBytes int) scope.Sizes {
	sz := scope.DefaultSizes()
	sz.MaxValueBytes = valueBytes
	return sz
}

// evidence is what a receipt names, each read from the store and checked
// against the others.
type evidence struct {
	ag       *agreementDocs
	check    layer.Check
	artifact *table.FunctionArtifact
}

// readEvidence reads the check record, the artifact table and the
// agreement documents that a receipt names, and checks that they name the
// same agreement, source, artifact table, binary and profile. The verdict
// is computed again from the documents and must be the one of the check
// record. Any failure gives "evidence missing". Nothing is cached.
func (c *call) readEvidence(st *taskState, rc layer.Receipt) (*evidence, error) {
	missing := refuse("evidence missing")
	if rc.Project != st.project || rc.Task != st.task || rc.Revision != 1 || rc.Adoption != st.draft.AdoptionEntry {
		return nil, missing
	}
	cv, err := c.s.getDoc(rc.Check)
	if err != nil {
		return nil, err
	}
	check, err := layer.ParseCheck(cv)
	if err != nil {
		return nil, missing
	}
	if check.Agreement != st.draft.Agreement || check.Source != rc.Source || check.ArtifactTable != rc.ArtifactTable ||
		check.Binary != rc.Binary || check.Profile != rc.Profile {
		return nil, missing
	}
	ag, err := c.s.loadAgreement(st.draft.Agreement, st.sc)
	if err != nil {
		return nil, err
	}
	atv, err := c.s.getDoc(rc.ArtifactTable)
	if err != nil {
		return nil, err
	}
	artifact, err := table.ParseFunctionArtifact(atv, st.sc, artifactSizes(c.s.cfg.Profile.ValueBytes()))
	if err != nil {
		return nil, missing
	}
	verdict, err := tabulate.Verdict(st.sc, ag.tablesValue, ag.coverageValue, atv)
	if err != nil || !format.Equal(verdict, check.Verdict) {
		return nil, missing
	}
	return &evidence{ag: ag, check: check, artifact: artifact}, nil
}

// verdictName gives the name of the verdict of a check record.
func verdictName(v format.Value) string {
	kind, _ := v.Get("verdict")
	name, _ := kind.AsString()
	return name
}

// accept writes a release for checked bytes (section 21.6), under the
// store lock as one step.
func (c *call) accept(r proto.Accept) (any, error) {
	st, err := c.revisionInForce(r.Project, r.Task, r.Revision)
	if err != nil {
		return nil, err
	}
	t, err := c.s.begin()
	if err != nil {
		return nil, err
	}
	defer t.abort()
	if err := t.stillInForce(st); err != nil {
		return nil, err
	}
	var rc layer.Receipt
	receiptHash := ""
	for _, h := range t.tx.Registry().Receipts {
		v, err := c.s.getDoc(h)
		if err != nil {
			return nil, err
		}
		x, err := layer.ParseReceipt(v)
		if err != nil {
			return nil, refuse("evidence missing")
		}
		if x.Project == st.project && x.Task == st.task && x.Adoption == st.draft.AdoptionEntry && x.Source == r.Source &&
			x.Binary == c.s.cfg.Binary && x.Profile == c.s.profileHash {
			rc, receiptHash = x, h
			break
		}
	}
	if receiptHash == "" {
		return nil, refuse("no receipt for these bytes")
	}
	ev, err := c.readEvidence(st, rc)
	if err != nil {
		return nil, err
	}
	if rc.Verdict != "accepted" || verdictName(ev.check.Verdict) != "accepted" {
		return nil, refuse("check refuted")
	}
	rel := layer.Release{Project: st.project, Task: st.task, Revision: 1, Adoption: st.draft.AdoptionEntry,
		Receipt: receiptHash, Check: rc.Check, ArtifactTable: rc.ArtifactTable}
	doc := rel.Document()
	hash, err := t.tx.Put(doc)
	if err != nil {
		return nil, err
	}
	t.tx.AddRelease(hash)
	if err := t.commit(); err != nil {
		return nil, err
	}
	return proto.AcceptReply{Release: hash, Document: doc}, nil
}

// callRelease answers a call on a release (sections 18 and 21.7). Every
// document is read from the store on every call.
func (c *call) callRelease(r proto.Call) (any, error) {
	reg, err := layer.ReadRegistry(c.s.cfg.Store)
	if err != nil {
		return nil, refuse("store not initialized")
	}
	if !slices.Contains(reg.Releases, r.Release) {
		return nil, refuse("unknown release")
	}
	rv, err := c.s.getDoc(r.Release)
	if err != nil {
		return nil, err
	}
	rel, err := layer.ParseRelease(rv)
	if err != nil {
		return nil, refuse("evidence missing")
	}
	if !c.acct.MayUse(rel.Project) {
		return nil, refuse("unknown release")
	}
	st, err := c.loadTask(rel.Project, rel.Task)
	var rf *refusal
	if errors.As(err, &rf) && rf.reason == "unknown task" {
		return nil, refuse("evidence missing")
	}
	if err != nil {
		return nil, err
	}
	if !st.draft.Adopted || st.draft.AdoptionEntry != rel.Adoption || rel.Revision != 1 {
		return nil, refuse("evidence missing")
	}
	rcv, err := c.s.getDoc(rel.Receipt)
	if err != nil {
		return nil, err
	}
	rc, err := layer.ParseReceipt(rcv)
	if err != nil || rc.Check != rel.Check || rc.ArtifactTable != rel.ArtifactTable || rc.Verdict != "accepted" {
		return nil, refuse("evidence missing")
	}
	ev, err := c.readEvidence(st, rc)
	if err != nil {
		return nil, err
	}
	if verdictName(ev.check.Verdict) != "accepted" {
		return nil, refuse("evidence missing")
	}
	if !format.IsTaskValue(r.Input) {
		return nil, refuse("out of scope")
	}
	i, ok := st.sc.CaseOf(r.Input)
	if !ok {
		return nil, refuse("out of scope")
	}
	if ev.ag.cov.Open(i) {
		return nil, refuse("case open")
	}
	o := ev.artifact.Outcome(i)
	return proto.CallReply{Outcome: o, Case: i, Revision: 1, InputHash: format.Hash(r.Input), OutcomeHash: format.Hash(o.Record())}, nil
}
