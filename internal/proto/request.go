package proto

import (
	"errors"
	"fmt"
	"slices"

	"reliance/internal/format"
	"reliance/internal/wire"
)

// Propose opens a task, adds a candidate to it, or answers its question.
// Expects is "" for null. Exactly one of Open, Candidate and Answer is set.
type Propose struct {
	Project, Task, Expects string
	Open                   *Open
	Candidate              *Candidate
	Answer                 *Answer
}

// Open is the part of propose that opens a task.
type Open struct {
	Request     string
	ScopeSource format.Value // the scope source document, as given
	ScopeModule *string      // SOURCE or nil
}

// Candidate is the part of propose that adds a candidate agreement.
type Candidate struct {
	Source format.Value // an agreement source without "scope" and "module"
	Module string       // SOURCE
}

// Answer is the part of propose that relays an answer to the question.
type Answer struct {
	Case   int
	Chosen []format.Outcome // nil with Later
	Later  bool
}

// Read reads a revision in force. Exactly one part is set.
type Read struct {
	Project, Task string
	Revision      int
	Summary       bool
	Chunk         *Chunk
	Rows          *Rows
	Receipts      *int // page number from 0
}

// Chunk names bytes of one document of the agreement from Offset.
type Chunk struct {
	Hash   string
	Offset int
}

// Rows names the cases From to From + Count - 1.
type Rows struct{ From, Count int }

// Submit gives an artifact source to check.
type Submit struct {
	Project, Task string
	Revision      int
	Source        string // SOURCE
}

// Accept asks for a release of checked bytes.
type Accept struct {
	Project, Task string
	Revision      int
	Source        string // the SHA-256 of the bytes
}

// Call asks a release for the outcome of an input.
type Call struct {
	Release string
	Input   format.Value
}

// Review asks for the state of a draft.
type Review struct{ Project, Task string }

// Decide records the maintainer's choice for one case.
type Decide struct {
	Project, Task, Expects string
	Case                   int
	Chosen                 []format.Outcome // nil with Later
	Later                  bool
	Confirms               *int
}

// Freeze freezes a draft.
type Freeze struct{ Project, Task, Expects string }

// Reopen reopens a frozen draft.
type Reopen struct{ Project, Task, Expects string }

// Challenge asks for the statement to sign.
type Challenge struct{ Project, Task, Expects, Agreement string }

// Adopt adopts a frozen draft with the signature over the statement.
type Adopt struct{ Project, Task, Expects, Challenge, Signature string }

// ErrUnknownOp is the error for an op that section 21 does not name. The
// service refuses it with "unknown operation".
var ErrUnknownOp = errors.New("unknown operation")

// ops are the operations of section 21.2.
var ops = []string{"propose", "read", "submit", "accept", "call", "review", "decide", "freeze", "reopen", "challenge", "adopt"}

// Ops gives the operations of section 21.2.
func Ops() []string { return slices.Clone(ops) }

// RequestOp reads the op of a request document, and nothing else. The
// service refuses "not allowed" by the role of the caller before it reads
// the fields of the op.
func RequestOp(v format.Value) (string, error) {
	if err := format.CheckDocumentType(v, "request"); err != nil {
		return "", err
	}
	opValue, ok := v.Get("op")
	if !ok {
		return "", &format.DocError{Rule: "S5", Path: "op", Detail: "the field \"op\" is missing"}
	}
	op, ok := opValue.AsString()
	if !ok || !slices.Contains(ops, op) {
		return "", fmt.Errorf("%w: the op is not one of section 21", ErrUnknownOp)
	}
	return op, nil
}

// DecodeRequest reads a request document by the rules of its op. A SOURCE
// may have at most sourceLimit bytes. The request is one of the value
// types of this package, such as Propose or Read.
func DecodeRequest(v format.Value, sourceLimit int) (op string, req any, err error) {
	op, err = RequestOp(v)
	if err != nil {
		return "", nil, err
	}
	switch op {
	case "propose":
		req, err = decodePropose(v, sourceLimit)
	case "read":
		req, err = decodeRead(v)
	case "submit":
		req, err = decodeSubmit(v, sourceLimit)
	case "accept":
		req, err = decodeAccept(v)
	case "call":
		req, err = decodeCall(v)
	case "review":
		req, err = decodeReview(v)
	case "decide":
		req, err = decodeDecide(v)
	case "freeze":
		var r Freeze
		r.Project, r.Task, r.Expects, err = decodeExpects(v)
		req = r
	case "reopen":
		var r Reopen
		r.Project, r.Task, r.Expects, err = decodeExpects(v)
		req = r
	case "challenge":
		req, err = decodeChallenge(v)
	case "adopt":
		req, err = decodeAdopt(v)
	}
	if err != nil {
		return "", nil, err
	}
	return op, req, nil
}

// readRequest checks the fields of a request: "format", "type" and "op",
// then exactly names.
func readRequest(v format.Value, names ...string) (*format.Fields, error) {
	return format.ReadDocument(v, "request", append([]string{"op"}, names...)...)
}

// readTask reads the fields "project" and "task".
func readTask(f *format.Fields) (project, task string, err error) {
	if project, err = readName(f, "project"); err != nil {
		return "", "", err
	}
	if task, err = readName(f, "task"); err != nil {
		return "", "", err
	}
	return project, task, nil
}

// proposeParts are the three parts of propose, in the order that decides
// which one an error names.
var proposeParts = []string{"open", "candidate", "answer"}

func decodePropose(v format.Value, sourceLimit int) (Propose, error) {
	var part string
	for _, name := range proposeParts {
		if _, present := v.Get(name); !present {
			continue
		}
		if part != "" {
			return Propose{}, &format.DocError{Rule: "S4", Path: name, Detail: fmt.Sprintf("the field %q is not allowed with %q", name, part)}
		}
		part = name
	}
	if part == "" {
		return Propose{}, &format.DocError{Rule: "S5", Path: "open", Detail: "one of open, candidate and answer is needed"}
	}
	f, err := readRequest(v, "project", "task", "expects", part)
	if err != nil {
		return Propose{}, err
	}
	var p Propose
	if p.Project, p.Task, err = readTask(f); err != nil {
		return Propose{}, err
	}
	if p.Expects, err = readHashOrNull(f, "expects"); err != nil {
		return Propose{}, err
	}
	switch part {
	case "open":
		p.Open, err = decodeOpen(f.Value("open"), sourceLimit)
	case "candidate":
		p.Candidate, err = decodeCandidate(f.Value("candidate"), sourceLimit)
	case "answer":
		p.Answer, err = decodeAnswer(f.Value("answer"))
	}
	if err != nil {
		return Propose{}, err
	}
	return p, nil
}

func decodeOpen(v format.Value, sourceLimit int) (*Open, error) {
	f, err := format.ReadRecord(v, "open", "request", "scope_source", "scope_module")
	if err != nil {
		return nil, err
	}
	var o Open
	if o.Request, err = readText(f, "request"); err != nil {
		return nil, err
	}
	if o.ScopeSource, err = readDoc(f, "scope_source", "scope-source"); err != nil {
		return nil, err
	}
	if !isNull(f, "scope_module") {
		module, err := readSource(f, "scope_module", sourceLimit)
		if err != nil {
			return nil, err
		}
		o.ScopeModule = &module
	}
	return &o, nil
}

func decodeCandidate(v format.Value, sourceLimit int) (*Candidate, error) {
	f, err := format.ReadRecord(v, "candidate", "source", "module")
	if err != nil {
		return nil, err
	}
	var c Candidate
	if c.Source, err = readDoc(f, "source", "agreement-source"); err != nil {
		return nil, err
	}
	for _, filled := range []string{"module", "scope"} {
		if _, present := c.Source.Get(filled); present {
			return nil, &format.DocError{Rule: "S4", Path: f.Path("source") + "." + filled, Detail: fmt.Sprintf("the service fills the field %q", filled)}
		}
	}
	if c.Module, err = readSource(f, "module", sourceLimit); err != nil {
		return nil, err
	}
	return &c, nil
}

func decodeAnswer(v format.Value) (*Answer, error) {
	f, err := format.ReadRecord(v, "answer", "case", "chosen")
	if err != nil {
		return nil, err
	}
	var a Answer
	if a.Case, err = f.Count("case"); err != nil {
		return nil, err
	}
	if a.Chosen, a.Later, err = readChosen(f, "chosen"); err != nil {
		return nil, err
	}
	return &a, nil
}

// readParts are the parts of read given as a record, each with the other
// fields of its record.
var readParts = []struct{ lead, other string }{{"chunk", "offset"}, {"rows", "count"}, {"receipts", ""}}

func decodeRead(v format.Value) (Read, error) {
	f, err := readRequest(v, "project", "task", "revision", "part")
	if err != nil {
		return Read{}, err
	}
	var r Read
	if r.Project, r.Task, err = readTask(f); err != nil {
		return Read{}, err
	}
	if r.Revision, err = readRevision(f, "revision"); err != nil {
		return Read{}, err
	}
	part := f.Value("part")
	if s, isString := part.AsString(); isString {
		if s != "summary" {
			return Read{}, badField("part", `the part is "summary" or a record`)
		}
		r.Summary = true
		return r, nil
	}
	if part.Kind() != format.KindRecord {
		return Read{}, badField("part", `the part is "summary" or a record`)
	}
	lead, other := "", ""
	for _, p := range readParts {
		if _, present := part.Get(p.lead); !present {
			continue
		}
		if lead != "" {
			return Read{}, &format.DocError{Rule: "S4", Path: "part", Detail: "a read names exactly one part"}
		}
		lead, other = p.lead, p.other
	}
	if lead == "" {
		return Read{}, badField("part", "the part names none of chunk, rows and receipts")
	}
	names := []string{lead}
	if other != "" {
		names = append(names, other)
	}
	pf, err := format.ReadRecord(part, "part", names...)
	if err != nil {
		return Read{}, err
	}
	switch lead {
	case "chunk":
		var c Chunk
		if c.Hash, err = pf.Hash("chunk"); err != nil {
			return Read{}, err
		}
		if c.Offset, err = pf.Count("offset"); err != nil {
			return Read{}, err
		}
		r.Chunk = &c
	case "rows":
		var rows Rows
		if rows.From, err = pf.Count("rows"); err != nil {
			return Read{}, err
		}
		if rows.Count, err = pf.Count("count"); err != nil {
			return Read{}, err
		}
		if rows.Count < 1 || rows.Count > MaxRowCount {
			return Read{}, badField(pf.Path("count"), "a read gives 1 to 256 rows")
		}
		r.Rows = &rows
	case "receipts":
		page, err := pf.Count("receipts")
		if err != nil {
			return Read{}, err
		}
		r.Receipts = &page
	}
	return r, nil
}

func decodeSubmit(v format.Value, sourceLimit int) (Submit, error) {
	f, err := readRequest(v, "project", "task", "revision", "source")
	if err != nil {
		return Submit{}, err
	}
	var s Submit
	if s.Project, s.Task, err = readTask(f); err != nil {
		return Submit{}, err
	}
	if s.Revision, err = readRevision(f, "revision"); err != nil {
		return Submit{}, err
	}
	if s.Source, err = readSource(f, "source", sourceLimit); err != nil {
		return Submit{}, err
	}
	return s, nil
}

func decodeAccept(v format.Value) (Accept, error) {
	f, err := readRequest(v, "project", "task", "revision", "source")
	if err != nil {
		return Accept{}, err
	}
	var a Accept
	if a.Project, a.Task, err = readTask(f); err != nil {
		return Accept{}, err
	}
	if a.Revision, err = readRevision(f, "revision"); err != nil {
		return Accept{}, err
	}
	if a.Source, err = f.Hash("source"); err != nil {
		return Accept{}, err
	}
	return a, nil
}

func decodeCall(v format.Value) (Call, error) {
	f, err := readRequest(v, "release", "input")
	if err != nil {
		return Call{}, err
	}
	var c Call
	if c.Release, err = f.Hash("release"); err != nil {
		return Call{}, err
	}
	c.Input = f.Value("input")
	return c, nil
}

func decodeReview(v format.Value) (Review, error) {
	f, err := readRequest(v, "project", "task")
	if err != nil {
		return Review{}, err
	}
	var r Review
	r.Project, r.Task, err = readTask(f)
	return r, err
}

func decodeDecide(v format.Value) (Decide, error) {
	f, err := readRequest(v, "project", "task", "expects", "case", "chosen", "confirms")
	if err != nil {
		return Decide{}, err
	}
	var d Decide
	if d.Project, d.Task, err = readTask(f); err != nil {
		return Decide{}, err
	}
	if d.Expects, err = f.Hash("expects"); err != nil {
		return Decide{}, err
	}
	if d.Case, err = f.Count("case"); err != nil {
		return Decide{}, err
	}
	if d.Chosen, d.Later, err = readChosen(f, "chosen"); err != nil {
		return Decide{}, err
	}
	if d.Confirms, err = readCountOrNull(f, "confirms"); err != nil {
		return Decide{}, err
	}
	return d, nil
}

// decodeExpects reads the requests whose fields are project, task and
// expects.
func decodeExpects(v format.Value) (project, task, expects string, err error) {
	f, err := readRequest(v, "project", "task", "expects")
	if err != nil {
		return "", "", "", err
	}
	if project, task, err = readTask(f); err != nil {
		return "", "", "", err
	}
	if expects, err = f.Hash("expects"); err != nil {
		return "", "", "", err
	}
	return project, task, expects, nil
}

func decodeChallenge(v format.Value) (Challenge, error) {
	f, err := readRequest(v, "project", "task", "expects", "agreement")
	if err != nil {
		return Challenge{}, err
	}
	var c Challenge
	if c.Project, c.Task, err = readTask(f); err != nil {
		return Challenge{}, err
	}
	if c.Expects, err = f.Hash("expects"); err != nil {
		return Challenge{}, err
	}
	if c.Agreement, err = f.Hash("agreement"); err != nil {
		return Challenge{}, err
	}
	return c, nil
}

func decodeAdopt(v format.Value) (Adopt, error) {
	f, err := readRequest(v, "project", "task", "expects", "challenge", "signature")
	if err != nil {
		return Adopt{}, err
	}
	var a Adopt
	if a.Project, a.Task, err = readTask(f); err != nil {
		return Adopt{}, err
	}
	if a.Expects, err = f.Hash("expects"); err != nil {
		return Adopt{}, err
	}
	if a.Challenge, err = f.Hash("challenge"); err != nil {
		return Adopt{}, err
	}
	if a.Signature, err = readText(f, "signature"); err != nil {
		return Adopt{}, err
	}
	return a, nil
}

// EncodeRequest gives the request document of a value of one of the
// request types (not a pointer). The document is read back by
// DecodeRequest before it is returned, so the encoder and the decoder keep
// the same rules. A SOURCE is bounded only by the frame here; the service
// applies its own limit.
func EncodeRequest(req any) (format.Value, error) {
	e := &encoder{}
	var v format.Value
	task := func(project, task string) []format.Field {
		return []format.Field{field("project", e.str(project)), field("task", e.str(task))}
	}
	request := func(op string, fields ...format.Field) format.Value {
		return e.document("request", append(fields, field("op", format.MustString(op)))...)
	}
	switch r := req.(type) {
	case Propose:
		fields := append(task(r.Project, r.Task), field("expects", e.hashOrNull(r.Expects)))
		if r.Open != nil {
			module := format.Null()
			if r.Open.ScopeModule != nil {
				module = e.str(*r.Open.ScopeModule)
			}
			fields = append(fields, field("open", e.record(
				field("request", e.str(r.Open.Request)),
				field("scope_source", r.Open.ScopeSource),
				field("scope_module", module),
			)))
		}
		if r.Candidate != nil {
			fields = append(fields, field("candidate", e.record(
				field("source", r.Candidate.Source),
				field("module", e.str(r.Candidate.Module)),
			)))
		}
		if r.Answer != nil {
			fields = append(fields, field("answer", e.record(
				field("case", e.num(r.Answer.Case)),
				field("chosen", e.chosen(r.Answer.Chosen, r.Answer.Later)),
			)))
		}
		v = request("propose", fields...)
	case Read:
		parts := []format.Value{}
		if r.Summary {
			parts = append(parts, format.MustString("summary"))
		}
		if r.Chunk != nil {
			parts = append(parts, e.record(field("chunk", e.str(r.Chunk.Hash)), field("offset", e.num(r.Chunk.Offset))))
		}
		if r.Rows != nil {
			parts = append(parts, e.record(field("rows", e.num(r.Rows.From)), field("count", e.num(r.Rows.Count))))
		}
		if r.Receipts != nil {
			parts = append(parts, e.record(field("receipts", e.num(*r.Receipts))))
		}
		if len(parts) != 1 {
			return format.Value{}, fmt.Errorf("a read names exactly one part, not %d", len(parts))
		}
		v = request("read", append(task(r.Project, r.Task), field("revision", e.num(r.Revision)), field("part", parts[0]))...)
	case Submit:
		v = request("submit", append(task(r.Project, r.Task), field("revision", e.num(r.Revision)), field("source", e.str(r.Source)))...)
	case Accept:
		v = request("accept", append(task(r.Project, r.Task), field("revision", e.num(r.Revision)), field("source", e.str(r.Source)))...)
	case Call:
		v = request("call", field("release", e.str(r.Release)), field("input", r.Input))
	case Review:
		v = request("review", task(r.Project, r.Task)...)
	case Decide:
		v = request("decide", append(task(r.Project, r.Task),
			field("expects", e.str(r.Expects)),
			field("case", e.num(r.Case)),
			field("chosen", e.chosen(r.Chosen, r.Later)),
			field("confirms", e.countOrNull(r.Confirms)),
		)...)
	case Freeze:
		v = request("freeze", append(task(r.Project, r.Task), field("expects", e.str(r.Expects)))...)
	case Reopen:
		v = request("reopen", append(task(r.Project, r.Task), field("expects", e.str(r.Expects)))...)
	case Challenge:
		v = request("challenge", append(task(r.Project, r.Task), field("expects", e.str(r.Expects)), field("agreement", e.str(r.Agreement)))...)
	case Adopt:
		v = request("adopt", append(task(r.Project, r.Task),
			field("expects", e.str(r.Expects)),
			field("challenge", e.str(r.Challenge)),
			field("signature", e.str(r.Signature)),
		)...)
	default:
		return format.Value{}, fmt.Errorf("%T is not a request of this package", req)
	}
	if e.err != nil {
		return format.Value{}, e.err
	}
	if n := len(format.Canonical(v)) + 1; n > wire.MaxRequest {
		return format.Value{}, fmt.Errorf("the request has %d bytes, more than a frame of %d", n, wire.MaxRequest)
	}
	if _, _, err := DecodeRequest(v, wire.MaxRequest); err != nil {
		return format.Value{}, err
	}
	return v, nil
}
