package service

import (
	"context"
	"fmt"
	"slices"

	"reliance/internal/agreement"
	"reliance/internal/build"
	"reliance/internal/dialect"
	"reliance/internal/format"
	"reliance/internal/layer"
	"reliance/internal/proto"
	"reliance/internal/scope"
	"reliance/internal/table"
	"reliance/internal/tabulate"
)

// maxCandidates is the most candidates of one draft (section 20.2).
const maxCandidates = 64

// roleScopeModule is the role of the worker that decides the filter of a
// scope. The Start of the service starts it like the other two roles.
const roleScopeModule tabulate.Role = "scope-module"

// oneOutcomeDetail is the detail of the refusal of an answer that names
// more than one outcome.
const oneOutcomeDetail = "this stage allows one outcome per case, because a case with more than one allowed outcome cannot be adopted"

// mayChoose refuses an answer that names more than one outcome. Such an
// answer allows more than one outcome on its case, which adoption rule 3
// refuses (section 16), and a decision cannot be replaced in this stage, so
// the task could never be adopted.
func mayChoose(chosen []format.Outcome) error {
	if len(chosen) > 1 {
		return refuseWith("request invalid", oneOutcomeDetail)
	}
	return nil
}

func (c *call) propose(r proto.Propose) (any, error) {
	if r.Open != nil {
		return c.open(r)
	}
	st, err := c.loadTask(r.Project, r.Task)
	if err != nil {
		return nil, err
	}
	if err := st.mayAppend(r.Expects); err != nil {
		return nil, err
	}
	if r.Candidate != nil {
		return c.candidate(r, st)
	}
	return c.answer(r, st)
}

// mayAppend applies the rules that every append of a draft shares, in
// this order: an adopted task takes no entry, the head must be the one the
// caller saw, and a frozen draft takes no change.
func (st *taskState) mayAppend(expects string) error {
	switch {
	case st.draft.Adopted:
		return refuse("task adopted")
	case expects != st.head:
		return refuse("stale state")
	case st.draft.Frozen:
		return refuse("draft frozen")
	}
	return nil
}

// appendEntry appends one entry after the head that the state was read
// with, with the objects it names, in one transaction.
func (c *call) appendEntry(st *taskState, e layer.Entry, objects ...[]byte) (string, error) {
	t, err := c.s.begin()
	if err != nil {
		return "", err
	}
	defer t.abort()
	for _, o := range objects {
		if err := t.put(o); err != nil {
			return "", err
		}
	}
	e.Project, e.Task, e.Account = st.project, st.task, c.peer
	e.Seq, e.Prev = st.next()
	head, err := t.tx.Append(e)
	if err != nil {
		return "", appendErr(err)
	}
	if err := t.commit(); err != nil {
		return "", err
	}
	return head, nil
}

// open opens a task: it builds the scope source in a scope-module worker,
// with no lock held, and then stores the build and appends draft-opened.
func (c *call) open(r proto.Propose) (any, error) {
	if !c.acct.MayUse(r.Project) {
		return nil, refuse("unknown task")
	}
	reg, err := layer.ReadRegistry(c.s.cfg.Store)
	if err != nil {
		return nil, refuse("store not initialized")
	}
	if hasTask(reg, r.Project, r.Task) {
		return nil, refuse("task exists")
	}
	if r.Expects != "" {
		return nil, refuse("stale state")
	}
	if kind, ok := r.Open.ScopeSource.Get("kind"); ok {
		if name, ok := kind.AsString(); ok && name != "function" {
			return nil, refuse("kind not supported")
		}
	}
	src, err := build.ParseSource(r.Open.ScopeSource)
	if err != nil {
		return nil, refuseWith("request invalid", err.Error())
	}
	var module []byte
	if r.Open.ScopeModule != nil {
		module = []byte(*r.Open.ScopeModule)
	}
	if (module != nil) != (src.Filter() != "") {
		return nil, refuseWith("request invalid", "scope_module is given exactly when the scope source names a filter")
	}
	p := c.s.cfg.Profile
	start := func(cx context.Context) (build.Worker, error) {
		w, err := c.s.cfg.Start(cx, roleScopeModule, p)
		if err != nil {
			return nil, err
		}
		return w, nil
	}
	res, prob, err := c.s.buildScope(build.Inputs{Source: src, Module: module, Profile: p, Gate: c.s.buildGate(), Start: start})
	if err != nil {
		return nil, err
	}
	if prob != nil {
		return nil, refuseWith(prob.Problem, scopeProblemDetail(prob))
	}
	objects := [][]byte{res.Source}
	if module != nil {
		objects = append(objects, module)
	}
	objects = append(objects, res.Profile, res.Scope, res.Record)

	t, err := c.s.begin()
	if err != nil {
		return nil, err
	}
	defer t.abort()
	if _, ok := t.tx.Task(r.Project, r.Task); ok {
		return nil, refuse("task exists")
	}
	for _, o := range objects {
		if err := t.put(o); err != nil {
			return nil, err
		}
	}
	head, err := t.tx.Append(layer.Entry{Project: r.Project, Task: r.Task, Seq: 0, Account: c.peer, Confirms: -1,
		What: layer.DraftOpened, Request: r.Open.Request, Scope: res.ScopeHash})
	if err != nil {
		return nil, appendErr(err)
	}
	if err := t.commit(); err != nil {
		return nil, err
	}
	return proto.ProposeReply{Head: head, Ready: true}, nil
}

func hasTask(reg *layer.Registry, project, task string) bool {
	return slices.ContainsFunc(reg.Tasks, func(t layer.TaskRecord) bool { return t.Project == project && t.Task == task })
}

// scopeProblemDetail gives the fields of a problem of a scope build.
func scopeProblemDetail(prob *build.Problem) string {
	fields := []format.Field{}
	if prob.Reason != "" {
		fields = append(fields, field("reason", str(prob.Reason)))
	}
	if prob.At >= 0 {
		fields = append(fields, field("at", num(int64(prob.At))))
	}
	if prob.Load != nil {
		fields = append(fields, loadFields(prob.Load)...)
	}
	return string(format.Canonical(format.MustRecord(fields...)))
}

// loadFields gives the fields of a source that does not load.
func loadFields(l *dialect.LoadError) []format.Field {
	place := func(n int) format.Value {
		if l.Line <= 0 {
			return format.Null()
		}
		return num(int64(n))
	}
	return []format.Field{
		field("step", str(l.Step)), field("line", place(l.Line)), field("column", place(l.Column)),
		field("message", str(l.Message)),
	}
}

// tabulateProblemDetail gives the fields of a problem of a build of tables.
func tabulateProblemDetail(prob *tabulate.Problem) string {
	fields := []format.Field{}
	if prob.Load != nil {
		fields = append(fields, loadFields(prob.Load)...)
	}
	if prob.At != nil {
		outcome := format.Null()
		if prob.At.Outcome != nil {
			outcome = prob.At.Outcome.Record()
		}
		fields = append(fields, field("at", format.MustRecord(field("clause", str(prob.At.Clause)),
			field("case", num(int64(prob.At.Case))), field("outcome", outcome))))
	}
	return string(format.Canonical(format.MustRecord(fields...)))
}

// candidate adds a candidate: it fills scope and module, builds the tables
// in a predicates worker with no lock held, then stores them and appends
// candidate-added.
func (c *call) candidate(r proto.Propose, st *taskState) (any, error) {
	if len(st.draft.Candidates) >= maxCandidates {
		return nil, refuse("too many candidates")
	}
	fields, ok := r.Candidate.Source.AsRecord()
	if !ok {
		return nil, refuseWith("request invalid", "the source is not a record")
	}
	for _, f := range fields {
		if f.Key == "scope" || f.Key == "module" {
			return nil, refuseWith("request invalid", "the source has the field "+f.Key)
		}
	}
	module := []byte(r.Candidate.Module)
	fields = append(slices.Clone(fields), field("scope", str(st.draft.Scope)), field("module", str(format.HashBytes(module))))
	doc, err := format.Record(fields)
	if err != nil {
		return nil, refuseWith("request invalid", err.Error())
	}
	src, err := tabulate.ParseAgreementSource(doc)
	if err != nil {
		return nil, refuseWith("request invalid", err.Error())
	}
	srcHash := format.Hash(doc)
	tables, record, prob, err := c.s.buildTables(st.sc, src, srcHash, module)
	if err != nil {
		return nil, err
	}
	if prob != nil {
		return nil, refuseWith(prob.Reason, tabulateProblemDetail(prob))
	}
	t, err := parseTables(tables, st.sc)
	if err != nil {
		return nil, err
	}
	head, err := c.appendEntry(st, layer.Entry{What: layer.CandidateAdded, Confirms: -1,
		Source: srcHash, Tables: format.Hash(tables), BuildRecord: format.Hash(record)},
		format.Canonical(doc), module, format.Canonical(tables), format.Canonical(record))
	if err != nil {
		return nil, err
	}
	st.draft.Candidates = append(st.draft.Candidates, layer.Candidate{Source: srcHash, Tables: format.Hash(tables), BuildRecord: format.Hash(record)})
	st.cands = append(st.cands, agreement.Candidate{Doc: tables, Tables: t})
	st.head = head
	return st.proposeReply()
}

// answer relays an answer to the current question.
func (c *call) answer(r proto.Propose, st *taskState) (any, error) {
	q, ok, err := st.question()
	if err != nil {
		return nil, err
	}
	if !ok || q.Case != r.Answer.Case {
		return nil, refuse("not the question")
	}
	var chosen []agreement.Outcome
	if !r.Answer.Later {
		if err := mayChoose(r.Answer.Chosen); err != nil {
			return nil, err
		}
		if chosen, err = toOutcomes(st.sc, r.Answer.Chosen); err != nil {
			return nil, err
		}
		if _, err := agreement.Answer(q, chosen, 0); err != nil {
			return nil, refuseWith("request invalid", err.Error())
		}
	}
	seq, _ := st.next()
	head, err := c.appendEntry(st, layer.Entry{What: layer.AnswerRelayed, Confirms: -1, Case: q.Case, Chosen: chosen, Later: r.Answer.Later})
	if err != nil {
		return nil, err
	}
	st.draft.Relays = append(st.draft.Relays, layer.Relay{Seq: seq, Account: c.peer, Case: q.Case, Chosen: chosen, Later: r.Answer.Later})
	st.head = head
	return st.proposeReply()
}

// provisional gives the decisions in force plus the unconfirmed relays,
// and the candidates alive under them.
func (st *taskState) provisional() ([]agreement.Decision, []int, error) {
	ds, err := st.draft.Provisional(st.sc, st.cands)
	if err != nil {
		return nil, nil, err
	}
	return ds, agreement.Alive(st.cands, st.sc, ds), nil
}

// question gives the current question of the draft (section 15).
func (st *taskState) question() (agreement.Question, bool, error) {
	ds, alive, err := st.provisional()
	if err != nil {
		return agreement.Question{}, false, err
	}
	q, ok := agreement.NextQuestion(st.cands, st.sc, alive, ds)
	return q, ok, nil
}

func (st *taskState) proposeReply() (any, error) {
	_, alive, err := st.provisional()
	if err != nil {
		return nil, err
	}
	q, ok, err := st.question()
	if err != nil {
		return nil, err
	}
	reply := proto.ProposeReply{Head: st.head, Candidates: len(st.cands), Alive: len(alive), Ready: !ok}
	if ok {
		reply.Question = protoQuestion(st.sc, q)
	}
	return reply, nil
}

// protoQuestion gives the question as a message: candidates numbered from 1.
func protoQuestion(sc *scope.Function, q agreement.Question) *proto.Question {
	out := &proto.Question{Case: q.Case, Input: sc.Input(q.Case)}
	for _, o := range q.Options {
		numbers := make([]int, len(o.Candidates))
		for i, k := range o.Candidates {
			numbers[i] = k + 1
		}
		out.Options = append(out.Options, proto.Option{Outcomes: fromOutcomes(sc, o.Outcomes), Candidates: numbers})
	}
	return out
}

// decide records the maintainer's choice for one case (section 21.8).
func (c *call) decide(r proto.Decide) (any, error) {
	st, err := c.loadTask(r.Project, r.Task)
	if err != nil {
		return nil, err
	}
	if err := st.mayAppend(r.Expects); err != nil {
		return nil, err
	}
	if r.Case >= st.sc.Cases() {
		return nil, refuseWith("request invalid", "the case is not in the scope")
	}
	inForce, err := st.draft.InForce(st.sc)
	if err != nil {
		return nil, err
	}
	if slices.ContainsFunc(inForce, func(d agreement.Decision) bool { return d.Case == r.Case }) {
		return nil, refuse("already decided")
	}
	var relay *layer.Relay
	open := 0
	for _, x := range st.unconfirmed() {
		if x.Case != r.Case {
			continue
		}
		open++
		if r.Confirms != nil && x.Seq == *r.Confirms {
			relay = &x
		}
	}
	switch {
	case r.Confirms != nil && relay == nil:
		return nil, refuseWith("request invalid", "confirms names no unconfirmed relayed answer of this case")
	case r.Confirms == nil && open > 0:
		return nil, refuse("relayed answer unconfirmed")
	}
	q := agreement.QuestionAt(st.cands, st.sc, agreement.Alive(st.cands, st.sc, inForce), r.Case)
	next := len(st.draft.Decisions)
	var ds []agreement.Decision
	if r.Later {
		ds = []agreement.Decision{agreement.Defer(q, next)}
	} else {
		if err := mayChoose(r.Chosen); err != nil {
			return nil, err
		}
		chosen, err := toOutcomes(st.sc, r.Chosen)
		if err != nil {
			return nil, err
		}
		if ds, err = agreement.Answer(q, chosen, next); err != nil {
			return nil, refuseWith("request invalid", err.Error())
		}
	}
	e := layer.Entry{What: layer.Decided, Decisions: ds, Confirms: -1}
	if relay != nil {
		e.Confirms, e.RelayedBy = relay.Seq, relay.Account
	}
	head, err := c.appendEntry(st, e)
	if err != nil {
		return nil, err
	}
	return proto.HeadReply{Head: head}, nil
}

// freeze combines the candidates that agree with the decisions in force,
// stores the agreement with its tables and coverage, and appends
// draft-frozen.
func (c *call) freeze(r proto.Freeze) (any, error) {
	st, err := c.loadTask(r.Project, r.Task)
	if err != nil {
		return nil, err
	}
	if err := st.mayAppend(r.Expects); err != nil {
		return nil, err
	}
	if len(st.unconfirmed()) > 0 {
		return nil, refuse("relayed answer unconfirmed")
	}
	inForce, err := st.draft.InForce(st.sc)
	if err != nil {
		return nil, err
	}
	alive := agreement.Alive(st.cands, st.sc, inForce)
	if len(alive) == 0 {
		return nil, refuse("nothing to freeze")
	}
	// The candidates that agree are combined as a list of their own, so a
	// clause of the k-th of them is named "c<k>: <name>", with k counting
	// the candidates of the agreement from 1 (section 14).
	sub := make([]agreement.Candidate, len(alive))
	idx := make([]int, len(alive))
	doc := &agreementDoc{request: st.draft.Request, scope: st.draft.Scope}
	for i, k := range alive {
		sub[i], idx[i] = st.cands[k], i
		doc.candidates = append(doc.candidates, st.draft.Candidates[k].Source)
		srcValue, err := c.s.getDoc(st.draft.Candidates[k].Source)
		if err != nil {
			return nil, err
		}
		src, err := tabulate.ParseAgreementSource(srcValue)
		if err != nil {
			return nil, refuse("evidence missing")
		}
		for _, cl := range src.Clauses {
			name := cl.Name
			if len(alive) > 1 {
				name = fmt.Sprintf("c%d: %s", i+1, cl.Name)
			}
			doc.clauses = append(doc.clauses, clauseText{name: name, statement: cl.Statement})
		}
	}
	tables, coverage, err := agreement.Combine(sub, st.sc, idx, inForce)
	if err != nil {
		return nil, err
	}
	doc.tables, doc.coverage = format.Hash(tables), format.Hash(coverage)
	for i, d := range st.draft.Decisions {
		doc.decisions = append(doc.decisions, loggedDecision{d: d, relayedBy: st.relayedBy[i]})
	}
	v, err := doc.document()
	if err != nil {
		return nil, err
	}
	head, err := c.appendEntry(st, layer.Entry{What: layer.DraftFrozen, Confirms: -1, Agreement: format.Hash(v)},
		format.Canonical(tables), format.Canonical(coverage), format.Canonical(v))
	if err != nil {
		return nil, err
	}
	return proto.HeadReply{Head: head}, nil
}

// reopen takes a frozen draft back to an open one.
func (c *call) reopen(r proto.Reopen) (any, error) {
	st, err := c.loadTask(r.Project, r.Task)
	if err != nil {
		return nil, err
	}
	switch {
	case st.draft.Adopted:
		return nil, refuse("task adopted")
	case r.Expects != st.head:
		return nil, refuse("stale state")
	case !st.draft.Frozen:
		return nil, refuse("draft not frozen")
	}
	head, err := c.appendEntry(st, layer.Entry{What: layer.DraftReopened, Confirms: -1})
	if err != nil {
		return nil, err
	}
	return proto.HeadReply{Head: head}, nil
}

// review gives the maintainer the state of the draft.
func (c *call) review(r proto.Review) (any, error) {
	st, err := c.loadTask(r.Project, r.Task)
	if err != nil {
		return nil, err
	}
	reply := proto.ReviewReply{Head: st.head, State: "open", Request: st.draft.Request}
	switch {
	case st.draft.Adopted:
		reply.State = "adopted"
	case st.draft.Frozen:
		reply.State = "frozen"
	}
	_, alive, err := st.provisional()
	if err != nil {
		return nil, err
	}
	for k, cand := range st.draft.Candidates {
		src, err := c.s.getDoc(cand.Source)
		if err != nil {
			return nil, err
		}
		reply.Candidates = append(reply.Candidates, proto.ReviewCandidate{Number: k + 1, Source: src, Alive: slices.Contains(alive, k)})
	}
	// Each relayed answer has the options of its case, found as decide
	// finds them, so the maintainer can confirm it with another choice.
	inForce, err := st.draft.InForce(st.sc)
	if err != nil {
		return nil, err
	}
	agree := agreement.Alive(st.cands, st.sc, inForce)
	for _, x := range st.unconfirmed() {
		q := agreement.QuestionAt(st.cands, st.sc, agree, x.Case)
		reply.Relayed = append(reply.Relayed, proto.Relayed{Seq: x.Seq, Account: x.Account, Case: x.Case,
			Input: st.sc.Input(x.Case), Chosen: fromOutcomes(st.sc, x.Chosen), Later: x.Later,
			Options: protoQuestion(st.sc, q).Options})
	}
	if reply.State == "open" {
		q, ok, err := st.question()
		if err != nil {
			return nil, err
		}
		if ok {
			reply.Question = protoQuestion(st.sc, q)
		}
	}
	if reply.State == "frozen" {
		if reply.Printout, err = c.printout(st); err != nil {
			return nil, err
		}
	}
	return reply, nil
}

// printout gives what the console prints for a frozen draft (section 22.2).
func (c *call) printout(st *taskState) (*proto.Printout, error) {
	ag, err := c.s.loadAgreement(st.draft.Agreement, st.sc)
	if err != nil {
		return nil, err
	}
	p := &proto.Printout{Store: c.s.storeID, Agreement: ag.hash, FreezeEntry: st.draft.FreezeEntry,
		Scope: st.sc.Hash(), ScopeCases: st.sc.Cases(), Coverage: agreement.CoverageLine(ag.cov, st.sc)}
	// The rows of every clause are covered cases spread from the first to
	// the last, with the outcomes that the agreement allows there. Rows
	// from the whole table show more of it than its first cases do.
	var covered []int
	for i := 0; i < st.sc.Cases(); i++ {
		if !ag.cov.Open(i) {
			covered = append(covered, i)
		}
	}
	var rows []proto.Row
	for _, at := range spreadRows(len(covered)) {
		i := covered[at]
		rows = append(rows, proto.Row{Case: i, Input: st.sc.Input(i), Allowed: fromOutcomes(st.sc, agreement.Allowed(ag.tables, st.sc, i))})
	}
	for _, cl := range ag.doc.clauses {
		p.Clauses = append(p.Clauses, proto.PrintClause{Name: cl.name, Statement: cl.statement, Rows: rows})
	}
	for _, ld := range ag.doc.decisions {
		pd := proto.PrintDecision{Seq: ld.d.Seq, Kind: kindNames[ld.d.Kind], Case: ld.d.Case}
		if ld.d.Kind != agreement.Later {
			o := fromOutcome(st.sc, ld.d.Outcome)
			pd.Outcome = &o
		}
		if ld.relayedBy >= 0 {
			uid := uint32(ld.relayedBy)
			pd.RelayedBy = &uid
		}
		p.Decisions = append(p.Decisions, pd)
	}
	return p, nil
}

// spreadRows gives the positions of the rows that a printout shows among n
// covered cases, in ascending order. With k = min(PrintRows, n) they are
// round(i*(n-1)/(k-1)) for i from 0 to k-1, or just 0 when k is 1, so the
// first and the last covered case are always among them.
func spreadRows(n int) []int {
	k := min(proto.PrintRows, n)
	switch k {
	case 0:
		return []int{}
	case 1:
		return []int{0}
	}
	at := make([]int, k)
	for i := range at {
		// Rounding half up in whole numbers.
		at[i] = (2*i*(n-1) + (k - 1)) / (2 * (k - 1))
	}
	return at
}

// parseTables reads tables that a build gave, as any reader reads them.
func parseTables(v format.Value, sc *scope.Function) (*table.FunctionTables, error) {
	return table.ParseFunctionTables(v, sc)
}
