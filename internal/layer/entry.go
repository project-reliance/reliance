package layer

import (
	"fmt"

	"reliance/internal/agreement"
	"reliance/internal/format"
)

// maxText is the most bytes of a text (interface stage 3, terms). A text
// has no authority; it is only stored and shown.
const maxText = 4096

// The events of a task entry (section 20.2).
const (
	DraftOpened     = "draft-opened"
	CandidateAdded  = "candidate-added"
	AnswerRelayed   = "answer-relayed"
	Decided         = "decided"
	DraftFrozen     = "draft-frozen"
	DraftReopened   = "draft-reopened"
	RevisionAdopted = "revision-adopted"
)

// Entry is one entry of a task chain. One Go type holds every event of
// section 20.2; only the fields of its event are written.
type Entry struct {
	Project, Task string
	Seq           int
	Prev          string // "" for seq 0
	Account       uint32
	What          string               // "draft-opened", "candidate-added", "answer-relayed", "decided", "draft-frozen", "draft-reopened", "revision-adopted"
	Request       string               // draft-opened
	Scope         string               // draft-opened
	Source        string               // candidate-added
	Tables        string               // candidate-added
	BuildRecord   string               // candidate-added: the build record hash
	Case          int                  // answer-relayed
	Chosen        []agreement.Outcome  // answer-relayed; nil with Later
	Later         bool                 // answer-relayed
	Decisions     []agreement.Decision // decided
	Confirms      int                  // decided: -1 for none
	RelayedBy     uint32               // decided: the account of the relay that Confirms names; written only when Confirms is not -1
	Agreement     string               // draft-frozen, revision-adopted
	Revision      int                  // revision-adopted
	Frozen        string               // revision-adopted: the hash of the freeze entry
	Challenge     string               // revision-adopted
	Signature     string               // revision-adopted
}

// field builds one field of a record.
func field(key string, v format.Value) format.Field { return format.Field{Key: key, Value: v} }

// text gives a string value. A string that is not valid UTF-8 gives null,
// which every reader of this package refuses, so a broken value can never
// be written as a valid document.
func text(s string) format.Value {
	v, err := format.String(s)
	if err != nil {
		return format.Null()
	}
	return v
}

// number gives a whole number, or null when it is outside the format.
func number(n int64) format.Value {
	v, err := format.Int(n)
	if err != nil {
		return format.Null()
	}
	return v
}

// hashOrNull gives null for "" and the string otherwise.
func hashOrNull(h string) format.Value {
	if h == "" {
		return format.Null()
	}
	return text(h)
}

// countOrNull gives null for -1 and the number otherwise.
func countOrNull(n int) format.Value {
	if n == -1 {
		return format.Null()
	}
	return number(int64(n))
}

// document builds a document of the type with the fields. The keys are
// fixed in this package and never repeat.
func document(typ string, fields ...format.Field) format.Value {
	all := append([]format.Field{field("format", format.MustInt(1)), field("type", text(typ))}, fields...)
	return format.MustRecord(all...)
}

// outcomeRef gives the outcome reference O of an outcome.
func outcomeRef(o agreement.Outcome) format.Value {
	if o.Error {
		return format.MustRecord(field("kind", text("error")))
	}
	return format.MustRecord(field("kind", text("value")), field("index", number(int64(o.Index))))
}

// kindNames are the names of the kinds of decision.
var kindNames = map[agreement.Kind]string{agreement.Accept: "accept", agreement.Reject: "reject", agreement.Later: "later"}

// decisionRecord gives the record D of section 14.
func decisionRecord(d agreement.Decision, relayedBy format.Value) format.Value {
	kind := format.Null()
	if name, ok := kindNames[d.Kind]; ok {
		kind = text(name)
	}
	outcome := format.Null()
	if d.Kind != agreement.Later {
		outcome = outcomeRef(d.Outcome)
	}
	return format.MustRecord(
		field("seq", number(int64(d.Seq))),
		field("kind", kind),
		field("case", number(int64(d.Case))),
		field("outcome", outcome),
		field("replaces", countOrNull(d.Replaces)),
		field("relayed_by", relayedBy),
	)
}

// Document gives the entry document. It never fails: a field that cannot
// be written is written as null, and ParseEntry refuses the result.
func (e Entry) Document() format.Value {
	return document("task-entry",
		field("project", text(e.Project)),
		field("task", text(e.Task)),
		field("seq", number(int64(e.Seq))),
		field("prev", hashOrNull(e.Prev)),
		field("account", number(int64(e.Account))),
		field("event", e.event()),
	)
}

// event gives the record of the event with the fields of its kind.
func (e Entry) event() format.Value {
	fields := []format.Field{field("what", text(e.What))}
	switch e.What {
	case DraftOpened:
		fields = append(fields, field("request", text(e.Request)), field("scope", text(e.Scope)))
	case CandidateAdded:
		fields = append(fields, field("source", text(e.Source)), field("tables", text(e.Tables)), field("build", text(e.BuildRecord)))
	case AnswerRelayed:
		chosen := format.Null()
		if !e.Later {
			items := make([]format.Value, len(e.Chosen))
			for i, o := range e.Chosen {
				items[i] = outcomeRef(o)
			}
			chosen = format.List(items)
		}
		fields = append(fields, field("case", number(int64(e.Case))), field("chosen", chosen))
	case Decided:
		relayedBy := format.Null()
		if e.Confirms != -1 {
			relayedBy = number(int64(e.RelayedBy))
		}
		items := make([]format.Value, len(e.Decisions))
		for i, d := range e.Decisions {
			items[i] = decisionRecord(d, relayedBy)
		}
		fields = append(fields, field("decisions", format.List(items)), field("confirms", countOrNull(e.Confirms)))
	case DraftFrozen:
		fields = append(fields, field("agreement", text(e.Agreement)))
	case DraftReopened:
	case RevisionAdopted:
		fields = append(fields,
			field("revision", number(int64(e.Revision))),
			field("agreement", text(e.Agreement)),
			field("frozen", text(e.Frozen)),
			field("challenge", text(e.Challenge)),
			field("signature", text(e.Signature)),
		)
	}
	return format.MustRecord(fields...)
}

// badField gives the error of rule S6 for a field outside its range.
func badField(path, detail string) error {
	return &format.DocError{Rule: "S6", Path: path, Detail: detail}
}

// readText gives a field as a text: a string of at most 4,096 bytes.
func readText(f *format.Fields, name string) (string, error) {
	s, err := f.String(name)
	if err != nil {
		return "", err
	}
	if len(s) > maxText {
		return "", badField(f.Path(name), "a text has more than 4096 bytes")
	}
	return s, nil
}

// readAccount gives a field as a uid.
func readAccount(f *format.Fields, name string) (uint32, error) {
	n, err := f.Int(name)
	if err != nil {
		return 0, err
	}
	if n < 0 || n > 4294967295 {
		return 0, badField(f.Path(name), "a uid is from 0 to 4294967295")
	}
	return uint32(n), nil
}

// readLayerName gives a field as a project or task name.
func readLayerName(f *format.Fields, name string) (string, error) {
	s, err := f.String(name)
	if err != nil {
		return "", err
	}
	if !isLayerName(s) {
		return "", badField(f.Path(name), "not a project or task name")
	}
	return s, nil
}

// readHashOrNull gives "" for null and the hash otherwise.
func readHashOrNull(f *format.Fields, name string) (string, error) {
	if f.Value(name).Kind() == format.KindNull {
		return "", nil
	}
	return f.Hash(name)
}

// readCountOrNull gives -1 for null and the count otherwise.
func readCountOrNull(f *format.Fields, name string) (int, error) {
	if f.Value(name).Kind() == format.KindNull {
		return -1, nil
	}
	return f.Count(name)
}

// readOutcome reads an outcome reference O.
func readOutcome(v format.Value, path string) (agreement.Outcome, error) {
	if v.Kind() != format.KindRecord {
		return agreement.Outcome{}, &format.DocError{Rule: "S1", Path: path, Detail: "an outcome is a record"}
	}
	kind, ok := v.Get("kind")
	if !ok {
		return agreement.Outcome{}, &format.DocError{Rule: "S5", Path: path + ".kind", Detail: "the field \"kind\" is missing"}
	}
	switch s, _ := kind.AsString(); s {
	case "error":
		if _, err := format.ReadRecord(v, path, "kind"); err != nil {
			return agreement.Outcome{}, err
		}
		return agreement.Outcome{Error: true}, nil
	case "value":
		f, err := format.ReadRecord(v, path, "kind", "index")
		if err != nil {
			return agreement.Outcome{}, err
		}
		j, err := f.Count("index")
		if err != nil {
			return agreement.Outcome{}, err
		}
		return agreement.Outcome{Index: j}, nil
	}
	return agreement.Outcome{}, badField(path+".kind", "the kind of an outcome is \"value\" or \"error\"")
}

// readDecision reads a record D. It gives relayed_by too: -1 for null.
func readDecision(v format.Value, path string) (agreement.Decision, int64, error) {
	f, err := format.ReadRecord(v, path, "seq", "kind", "case", "outcome", "replaces", "relayed_by")
	if err != nil {
		return agreement.Decision{}, 0, err
	}
	var d agreement.Decision
	if d.Seq, err = f.Count("seq"); err != nil {
		return agreement.Decision{}, 0, err
	}
	kind, err := f.String("kind")
	if err != nil {
		return agreement.Decision{}, 0, err
	}
	for k, name := range kindNames {
		if name == kind {
			d.Kind = k
		}
	}
	if d.Kind == 0 {
		return agreement.Decision{}, 0, badField(f.Path("kind"), "the kind of a decision is accept, reject or later")
	}
	if d.Case, err = f.Count("case"); err != nil {
		return agreement.Decision{}, 0, err
	}
	isNull := f.Value("outcome").Kind() == format.KindNull
	switch {
	case d.Kind == agreement.Later && !isNull:
		return agreement.Decision{}, 0, badField(f.Path("outcome"), "a later decision has no outcome")
	case d.Kind != agreement.Later && isNull:
		return agreement.Decision{}, 0, badField(f.Path("outcome"), "an accept or a reject has an outcome")
	case !isNull:
		if d.Outcome, err = readOutcome(f.Value("outcome"), f.Path("outcome")); err != nil {
			return agreement.Decision{}, 0, err
		}
	}
	if d.Replaces, err = readCountOrNull(f, "replaces"); err != nil {
		return agreement.Decision{}, 0, err
	}
	relayedBy := int64(-1)
	if f.Value("relayed_by").Kind() != format.KindNull {
		uid, err := readAccount(f, "relayed_by")
		if err != nil {
			return agreement.Decision{}, 0, err
		}
		relayedBy = int64(uid)
	}
	return d, relayedBy, nil
}

// ParseEntry reads an entry document. It checks the form of every field;
// Replay checks the rules that join the entries of a chain.
func ParseEntry(v format.Value) (Entry, error) {
	f, err := format.ReadDocument(v, "task-entry", "project", "task", "seq", "prev", "account", "event")
	if err != nil {
		return Entry{}, err
	}
	e := Entry{Confirms: -1}
	if e.Project, err = readLayerName(f, "project"); err != nil {
		return Entry{}, err
	}
	if e.Task, err = readLayerName(f, "task"); err != nil {
		return Entry{}, err
	}
	if e.Seq, err = f.Count("seq"); err != nil {
		return Entry{}, err
	}
	if e.Prev, err = readHashOrNull(f, "prev"); err != nil {
		return Entry{}, err
	}
	if (e.Seq == 0) != (e.Prev == "") {
		return Entry{}, badField(f.Path("prev"), "prev is null exactly for seq 0")
	}
	if e.Account, err = readAccount(f, "account"); err != nil {
		return Entry{}, err
	}
	if err := e.readEvent(f.Value("event")); err != nil {
		return Entry{}, err
	}
	return e, nil
}

// eventFields are the fields of each event, apart from "what".
var eventFields = map[string][]string{
	DraftOpened:     {"request", "scope"},
	CandidateAdded:  {"source", "tables", "build"},
	AnswerRelayed:   {"case", "chosen"},
	Decided:         {"decisions", "confirms"},
	DraftFrozen:     {"agreement"},
	DraftReopened:   {},
	RevisionAdopted: {"revision", "agreement", "frozen", "challenge", "signature"},
}

// readEvent reads the event record into e.
func (e *Entry) readEvent(v format.Value) error {
	if v.Kind() != format.KindRecord {
		return &format.DocError{Rule: "S1", Path: "event", Detail: "an event is a record"}
	}
	what, ok := v.Get("what")
	if !ok {
		return &format.DocError{Rule: "S5", Path: "event.what", Detail: "the field \"what\" is missing"}
	}
	e.What, _ = what.AsString()
	names, known := eventFields[e.What]
	if !known {
		return badField("event.what", "not an event of section 20.2")
	}
	f, err := format.ReadRecord(v, "event", append([]string{"what"}, names...)...)
	if err != nil {
		return err
	}
	switch e.What {
	case DraftOpened:
		if e.Request, err = readText(f, "request"); err != nil {
			return err
		}
		e.Scope, err = f.Hash("scope")
	case CandidateAdded:
		if e.Source, err = f.Hash("source"); err != nil {
			return err
		}
		if e.Tables, err = f.Hash("tables"); err != nil {
			return err
		}
		e.BuildRecord, err = f.Hash("build")
	case AnswerRelayed:
		err = e.readRelay(f)
	case Decided:
		err = e.readDecided(f)
	case DraftFrozen:
		e.Agreement, err = f.Hash("agreement")
	case RevisionAdopted:
		err = e.readAdopted(f)
	}
	return err
}

func (e *Entry) readRelay(f *format.Fields) error {
	var err error
	if e.Case, err = f.Count("case"); err != nil {
		return err
	}
	if f.Value("chosen").Kind() == format.KindNull {
		e.Later = true
		return nil
	}
	items, err := f.List("chosen")
	if err != nil {
		return err
	}
	if len(items) == 0 {
		return badField(f.Path("chosen"), "an answer names at least one outcome")
	}
	e.Chosen = make([]agreement.Outcome, len(items))
	for i, item := range items {
		if e.Chosen[i], err = readOutcome(item, fmt.Sprintf("%s[%d]", f.Path("chosen"), i)); err != nil {
			return err
		}
	}
	return nil
}

func (e *Entry) readDecided(f *format.Fields) error {
	var err error
	if e.Confirms, err = readCountOrNull(f, "confirms"); err != nil {
		return err
	}
	items, err := f.List("decisions")
	if err != nil {
		return err
	}
	e.Decisions = make([]agreement.Decision, len(items))
	for i, item := range items {
		path := fmt.Sprintf("%s[%d]", f.Path("decisions"), i)
		d, relayedBy, err := readDecision(item, path)
		if err != nil {
			return err
		}
		switch {
		case e.Confirms == -1 && relayedBy != -1:
			return badField(path+".relayed_by", "relayed_by is null when confirms is null")
		case e.Confirms != -1 && relayedBy == -1:
			return badField(path+".relayed_by", "relayed_by names the relay that confirms names")
		case e.Confirms != -1 && i > 0 && uint32(relayedBy) != e.RelayedBy:
			return badField(path+".relayed_by", "the decisions of one entry have one relayed_by")
		}
		if relayedBy != -1 {
			e.RelayedBy = uint32(relayedBy)
		}
		e.Decisions[i] = d
	}
	return nil
}

func (e *Entry) readAdopted(f *format.Fields) error {
	revision, err := f.Count("revision")
	if err != nil {
		return err
	}
	if revision != 1 {
		return badField(f.Path("revision"), "this stage has one revision per task")
	}
	e.Revision = revision
	if e.Agreement, err = f.Hash("agreement"); err != nil {
		return err
	}
	if e.Frozen, err = f.Hash("frozen"); err != nil {
		return err
	}
	if e.Challenge, err = f.Hash("challenge"); err != nil {
		return err
	}
	if e.Signature, err = readText(f, "signature"); err != nil {
		return err
	}
	return nil
}
