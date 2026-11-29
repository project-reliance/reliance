package service

import (
	"fmt"

	"reliance/internal/agreement"
	"reliance/internal/format"
	"reliance/internal/scope"
	"reliance/internal/table"
)

// clauseText is one clause of an agreement with its statement.
type clauseText struct{ name, statement string }

// loggedDecision is one decision of the log of an agreement, with the
// account that relayed it first, or -1.
type loggedDecision struct {
	d         agreement.Decision
	relayedBy int64
}

// agreementDoc is an agreement document of section 14.
type agreementDoc struct {
	request, scope, tables, coverage string
	candidates                       []string
	clauses                          []clauseText
	decisions                        []loggedDecision
}

func field(key string, v format.Value) format.Field { return format.Field{Key: key, Value: v} }

func num(n int64) format.Value {
	v, err := format.Int(n)
	if err != nil {
		return format.Null()
	}
	return v
}

func str(s string) format.Value {
	v, err := format.String(s)
	if err != nil {
		return format.Null()
	}
	return v
}

var kindNames = map[agreement.Kind]string{agreement.Accept: "accept", agreement.Reject: "reject", agreement.Later: "later"}

// outcomeRef gives the outcome reference O of the terms of stage 3.
func outcomeRef(o agreement.Outcome) format.Value {
	if o.Error {
		return format.MustRecord(field("kind", str("error")))
	}
	return format.MustRecord(field("kind", str("value")), field("index", num(int64(o.Index))))
}

// document gives the agreement document.
func (a *agreementDoc) document() (format.Value, error) {
	cands := make([]format.Value, len(a.candidates))
	for i, h := range a.candidates {
		cands[i] = str(h)
	}
	clauses := make([]format.Value, len(a.clauses))
	for i, c := range a.clauses {
		clauses[i] = format.MustRecord(field("name", str(c.name)), field("statement", str(c.statement)))
	}
	decisions := make([]format.Value, len(a.decisions))
	for i, ld := range a.decisions {
		d := ld.d
		outcome, replaces, relayedBy := format.Null(), format.Null(), format.Null()
		if d.Kind != agreement.Later {
			outcome = outcomeRef(d.Outcome)
		}
		if d.Replaces >= 0 {
			replaces = num(int64(d.Replaces))
		}
		if ld.relayedBy >= 0 {
			relayedBy = num(ld.relayedBy)
		}
		decisions[i] = format.MustRecord(field("seq", num(int64(d.Seq))), field("kind", str(kindNames[d.Kind])),
			field("case", num(int64(d.Case))), field("outcome", outcome), field("replaces", replaces), field("relayed_by", relayedBy))
	}
	v := format.MustRecord(
		field("format", format.MustInt(1)), field("type", str("agreement")),
		field("request", str(a.request)), field("scope", str(a.scope)), field("tables", str(a.tables)),
		field("coverage", str(a.coverage)), field("candidates", format.List(cands)),
		field("clauses", format.List(clauses)), field("decisions", format.List(decisions)),
	)
	// The document is read back as any reader reads it, so a fault here
	// can never store an agreement that does not read.
	if _, err := parseAgreement(v); err != nil {
		return format.Value{}, err
	}
	return v, nil
}

// parseAgreement reads an agreement document by the rules of section 14
// that need no other document.
func parseAgreement(v format.Value) (*agreementDoc, error) {
	f, err := format.ReadDocument(v, "agreement", "request", "scope", "tables", "coverage", "candidates", "clauses", "decisions")
	if err != nil {
		return nil, err
	}
	a := &agreementDoc{}
	if a.request, err = f.String("request"); err != nil {
		return nil, err
	}
	for _, h := range []struct {
		name string
		to   *string
	}{{"scope", &a.scope}, {"tables", &a.tables}, {"coverage", &a.coverage}} {
		if *h.to, err = f.Hash(h.name); err != nil {
			return nil, err
		}
	}
	cands, err := f.List("candidates")
	if err != nil {
		return nil, err
	}
	for i, c := range cands {
		h, ok := c.AsString()
		if !ok || !format.IsHash(h) {
			return nil, fmt.Errorf("candidates[%d] is not a hash", i)
		}
		a.candidates = append(a.candidates, h)
	}
	clauses, err := f.List("clauses")
	if err != nil {
		return nil, err
	}
	for i, c := range clauses {
		cf, err := format.ReadRecord(c, fmt.Sprintf("clauses[%d]", i), "name", "statement")
		if err != nil {
			return nil, err
		}
		var ct clauseText
		if ct.name, err = cf.Name("name"); err != nil {
			return nil, err
		}
		if ct.statement, err = cf.String("statement"); err != nil {
			return nil, err
		}
		a.clauses = append(a.clauses, ct)
	}
	decisions, err := f.List("decisions")
	if err != nil {
		return nil, err
	}
	for i, d := range decisions {
		ld, err := parseDecision(d, fmt.Sprintf("decisions[%d]", i))
		if err != nil {
			return nil, err
		}
		if ld.d.Seq != i {
			return nil, fmt.Errorf("decisions[%d] has seq %d", i, ld.d.Seq)
		}
		a.decisions = append(a.decisions, ld)
	}
	return a, nil
}

func parseDecision(v format.Value, path string) (loggedDecision, error) {
	f, err := format.ReadRecord(v, path, "seq", "kind", "case", "outcome", "replaces", "relayed_by")
	if err != nil {
		return loggedDecision{}, err
	}
	ld := loggedDecision{d: agreement.Decision{Replaces: -1}, relayedBy: -1}
	if ld.d.Seq, err = f.Count("seq"); err != nil {
		return loggedDecision{}, err
	}
	kind, err := f.String("kind")
	if err != nil {
		return loggedDecision{}, err
	}
	for k, name := range kindNames {
		if name == kind {
			ld.d.Kind = k
		}
	}
	if ld.d.Kind == 0 {
		return loggedDecision{}, fmt.Errorf("%s.kind is not a kind of decision", path)
	}
	if ld.d.Case, err = f.Count("case"); err != nil {
		return loggedDecision{}, err
	}
	o := f.Value("outcome")
	if (ld.d.Kind == agreement.Later) != (o.Kind() == format.KindNull) {
		return loggedDecision{}, fmt.Errorf("%s.outcome is null exactly for later", path)
	}
	if o.Kind() != format.KindNull {
		if ld.d.Outcome, err = parseOutcomeRef(o, path+".outcome"); err != nil {
			return loggedDecision{}, err
		}
	}
	if f.Value("replaces").Kind() != format.KindNull {
		if ld.d.Replaces, err = f.Count("replaces"); err != nil {
			return loggedDecision{}, err
		}
	}
	if f.Value("relayed_by").Kind() != format.KindNull {
		n, err := f.Int("relayed_by")
		if err != nil {
			return loggedDecision{}, err
		}
		if n < 0 || n > 4294967295 {
			return loggedDecision{}, fmt.Errorf("%s.relayed_by is not a uid", path)
		}
		ld.relayedBy = n
	}
	return ld, nil
}

func parseOutcomeRef(v format.Value, path string) (agreement.Outcome, error) {
	if k, ok := v.Get("kind"); ok && format.Equal(k, str("error")) {
		if _, err := format.ReadRecord(v, path, "kind"); err != nil {
			return agreement.Outcome{}, err
		}
		return agreement.Outcome{Error: true}, nil
	}
	f, err := format.ReadRecord(v, path, "kind", "index")
	if err != nil {
		return agreement.Outcome{}, err
	}
	if !format.Equal(f.Value("kind"), str("value")) {
		return agreement.Outcome{}, fmt.Errorf("%s.kind is not value or error", path)
	}
	j, err := f.Count("index")
	return agreement.Outcome{Index: j}, err
}

// agreementDocs are the four documents of an adopted or frozen agreement,
// each read from the store and checked against the others.
type agreementDocs struct {
	hash                           string
	doc                            *agreementDoc
	text, tablesText, coverageText []byte
	tablesValue, coverageValue     format.Value
	tables                         *table.FunctionTables
	cov                            *table.Coverage
}

// loadAgreement reads the agreement with the hash h and its tables and
// coverage, over the scope of the task. Any document that is absent,
// unsafe or does not fit gives "evidence missing".
func (s *Service) loadAgreement(h string, sc *scope.Function) (*agreementDocs, error) {
	v, err := s.getDoc(h)
	if err != nil {
		return nil, err
	}
	doc, err := parseAgreement(v)
	if err != nil || doc.scope != sc.Hash() {
		return nil, refuse("evidence missing")
	}
	a := &agreementDocs{hash: h, doc: doc, text: format.Canonical(v)}
	if a.tablesValue, err = s.getDoc(doc.tables); err != nil {
		return nil, err
	}
	if a.tables, err = table.ParseFunctionTables(a.tablesValue, sc); err != nil {
		return nil, refuse("evidence missing")
	}
	if a.coverageValue, err = s.getDoc(doc.coverage); err != nil {
		return nil, err
	}
	if a.cov, err = table.ParseCoverage(a.coverageValue, doc.tables, sc.Cases()); err != nil {
		return nil, refuse("evidence missing")
	}
	names := a.tables.ClauseNames()
	if len(names) != len(doc.clauses) {
		return nil, refuse("evidence missing")
	}
	for i, n := range names {
		if doc.clauses[i].name != n {
			return nil, refuse("evidence missing")
		}
	}
	a.tablesText = format.Canonical(a.tablesValue)
	a.coverageText = format.Canonical(a.coverageValue)
	return a, nil
}
