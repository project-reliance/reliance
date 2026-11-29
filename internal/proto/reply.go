package proto

import (
	"encoding/base64"
	"errors"
	"fmt"
	"slices"
	"unicode/utf8"

	"reliance/internal/format"
	"reliance/internal/wire"
)

// The bounds of the replies.
const (
	// MaxChunk is the most bytes of one chunk of a document.
	MaxChunk = 262144
	// ReceiptsPerPage is the most receipts of one page.
	ReceiptsPerPage = 64
	// PrintRows is the most rows of one clause in a printout.
	PrintRows = 5
	// maxFingerprint is the most bytes of a key fingerprint.
	maxFingerprint = 128
)

// Question is the next question of a draft (section 15).
type Question struct {
	Case    int
	Input   format.Value
	Options []Option
}

// Option is one allowed set of a question, with the candidates that have
// it.
type Option struct {
	Outcomes   []format.Outcome
	Candidates []int // candidate numbers from 1, in the order of the task
}

// ProposeReply answers propose. Question is nil exactly when Ready.
type ProposeReply struct {
	Head       string
	Candidates int
	Alive      int
	Question   *Question
	Ready      bool
}

// Document names one document of an agreement.
type Document struct {
	Name   string // "agreement", "scope", "tables" or "coverage"
	Hash   string
	Length int
}

// documentNames are the documents of a summary, in their order.
var documentNames = []string{"agreement", "scope", "tables", "coverage"}

// SummaryReply answers a read of the part "summary".
type SummaryReply struct {
	Head, State                         string // State: "in force" or "damaged"
	Adoption, KeyFingerprint, Agreement string
	Documents                           []Document
	Coverage                            string // the coverage line
	Decisions, Clauses                  int
}

// ChunkReply answers a read of a chunk. Length is len(Data).
type ChunkReply struct {
	Head                  string
	Data                  []byte // standard base64 in the document
	Offset, Length, Total int
	End                   bool
}

// Row is one case of a table: its input, whether it is open, and the
// outcomes allowed (none for an open case).
type Row struct {
	Case    int
	Input   format.Value
	Open    bool
	Allowed []format.Outcome
}

// RowsReply answers a read of rows.
type RowsReply struct {
	Head string
	Rows []Row
}

// ReceiptsReply answers a read of receipts. Next is the next page, or nil.
type ReceiptsReply struct {
	Head     string
	Receipts []string
	Next     *int
}

// Refuted is one refuted clause of a rejected verdict.
type Refuted struct {
	Clause  string
	Count   int
	First   int
	Input   format.Value
	Outcome format.Outcome // the artifact's outcome for the first case
	Allowed []format.Outcome
}

// SubmitReply answers submit. Receipt is "" exactly for "structural".
type SubmitReply struct {
	Head, Receipt, Source string
	Verdict               string // "accepted", "rejected", "nothing-covered" or "structural"
	Refuted               []Refuted
	Problem               format.Value // for "structural": the load problem record; null otherwise
}

// verdicts are the verdicts of submit.
var verdicts = []string{"accepted", "rejected", "nothing-covered", "structural"}

// AcceptReply answers accept. Release is the hash of Document.
type AcceptReply struct {
	Release  string
	Document format.Value
}

// CallReply answers call. OutcomeHash is the hash of the outcome record.
type CallReply struct {
	Outcome                format.Outcome
	Case, Revision         int
	InputHash, OutcomeHash string
}

// ReviewCandidate is one candidate of a draft.
type ReviewCandidate struct {
	Number int
	Source format.Value // the agreement source document
	Alive  bool
}

// Relayed is an answer that an assistant relayed and the maintainer has
// not confirmed. Options are the options of its case, so the maintainer
// can confirm it with another choice than the one relayed.
type Relayed struct {
	Seq     int
	Account uint32
	Case    int
	Input   format.Value
	Chosen  []format.Outcome // nil with Later
	Later   bool
	Options []Option
}

// PrintClause is one clause of a printout with rows of its covered cases.
type PrintClause struct {
	Name, Statement string
	Rows            []Row // at most five rows of covered cases, spread from the first to the last
}

// PrintDecision is one decision of the log.
type PrintDecision struct {
	Seq       int
	Kind      string // "accept", "reject" or "later"
	Case      int
	Outcome   *format.Outcome // nil exactly for "later"
	RelayedBy *uint32         // the account that relayed it first, or nil
}

// decisionKinds are the kinds of decision.
var decisionKinds = []string{"accept", "reject", "later"}

// Printout is what the console prints for a frozen draft (section 22.2).
type Printout struct {
	Store, Agreement, FreezeEntry, Scope string
	ScopeCases                           int
	Coverage                             string
	Clauses                              []PrintClause
	Decisions                            []PrintDecision
}

// ReviewReply answers review. Printout is set exactly when State is
// "frozen", and Question only when State is "open".
type ReviewReply struct {
	Head       string
	State      string // "open", "frozen", "adopted" or "damaged"
	Request    string
	Candidates []ReviewCandidate
	Relayed    []Relayed // unconfirmed only
	Question   *Question // nil when none
	Printout   *Printout
}

// reviewStates are the states of a draft.
var reviewStates = []string{"open", "frozen", "adopted", "damaged"}

// HeadReply answers decide, freeze, reopen and adopt.
type HeadReply struct{ Head string }

// ChallengeReply answers challenge with the statement to sign.
type ChallengeReply struct {
	Head      string
	Statement []byte // the canonical text of the statement, as a string field
}

// Refusal is a reply with ok false.
type Refusal struct {
	Reason string
	Detail *string
}

// under gives err with prefix in front of the path of a *format.DocError.
func under(prefix string, err error) error {
	var de *format.DocError
	if !errors.As(err, &de) {
		return err
	}
	path := prefix
	if de.Path != "" {
		path += "." + de.Path
	}
	return &format.DocError{Rule: de.Rule, Path: path, Detail: de.Detail}
}

// readReply checks the fields of a successful reply: "format", "type" and
// "ok", then exactly names.
func readReply(v format.Value, names ...string) (*format.Fields, error) {
	return format.ReadDocument(v, "reply", append([]string{"ok"}, names...)...)
}

// readOneOf gives the field as one of the strings of choices.
func readOneOf(f *format.Fields, key string, choices []string) (string, error) {
	s, err := f.String(key)
	if err != nil {
		return "", err
	}
	if !slices.Contains(choices, s) {
		return "", badField(f.Path(key), fmt.Sprintf("not one of %q", choices))
	}
	return s, nil
}

// DecodeReply reads the reply to op. A refusal gives *Refusal and no
// reply. A reply of read is one of SummaryReply, ChunkReply, RowsReply and
// ReceiptsReply, by its field "part".
func DecodeReply(op string, v format.Value) (reply any, refusal *Refusal, err error) {
	if !slices.Contains(ops, op) {
		return nil, nil, fmt.Errorf("%w: %q", ErrUnknownOp, op)
	}
	if err := format.CheckDocumentType(v, "reply"); err != nil {
		return nil, nil, err
	}
	okValue, present := v.Get("ok")
	if !present {
		return nil, nil, &format.DocError{Rule: "S5", Path: "ok", Detail: "the field \"ok\" is missing"}
	}
	ok, isBool := okValue.AsBool()
	if !isBool {
		return nil, nil, badField("ok", "not true or false")
	}
	if !ok {
		r, err := decodeRefusal(v)
		if err != nil {
			return nil, nil, err
		}
		return nil, &r, nil
	}
	switch op {
	case "propose":
		reply, err = decodeProposeReply(v)
	case "read":
		reply, err = decodeReadReply(v)
	case "submit":
		reply, err = decodeSubmitReply(v)
	case "accept":
		reply, err = decodeAcceptReply(v)
	case "call":
		reply, err = decodeCallReply(v)
	case "review":
		reply, err = decodeReviewReply(v)
	case "challenge":
		reply, err = decodeChallengeReply(v)
	default: // decide, freeze, reopen, adopt
		reply, err = decodeHeadReply(v)
	}
	if err != nil {
		return nil, nil, err
	}
	return reply, nil, nil
}

func decodeRefusal(v format.Value) (Refusal, error) {
	f, err := format.ReadDocument(v, "reply", "ok", "refusal", "detail")
	if err != nil {
		return Refusal{}, err
	}
	var r Refusal
	if r.Reason, err = readText(f, "refusal"); err != nil {
		return Refusal{}, err
	}
	if r.Reason == "" {
		return Refusal{}, badField("refusal", "a refusal names its reason")
	}
	if !isNull(f, "detail") {
		detail, err := readText(f, "detail")
		if err != nil {
			return Refusal{}, err
		}
		r.Detail = &detail
	}
	return r, nil
}

// decodeQuestion reads a question of a draft with candidates candidates.
func decodeQuestion(v format.Value, path string, candidates int) (*Question, error) {
	f, err := format.ReadRecord(v, path, "case", "input", "options")
	if err != nil {
		return nil, err
	}
	var q Question
	if q.Case, err = f.Count("case"); err != nil {
		return nil, err
	}
	q.Input = f.Value("input")
	if q.Options, err = readOptions(f, "options", candidates); err != nil {
		return nil, err
	}
	if len(q.Options) == 0 {
		return nil, badField(f.Path("options"), "a question has at least one option")
	}
	return &q, nil
}

// readOptions reads the options of a case in a draft with candidates
// candidates. A question and a relayed answer read them the same way.
func readOptions(f *format.Fields, key string, candidates int) ([]Option, error) {
	items, err := f.List(key)
	if err != nil {
		return nil, err
	}
	options := make([]Option, 0, len(items))
	for i, item := range items {
		of, err := format.ReadRecord(item, itemPath(f.Path(key), i), "outcomes", "candidates")
		if err != nil {
			return nil, err
		}
		var o Option
		if o.Outcomes, err = readOutcomeList(of.Value("outcomes"), of.Path("outcomes"), 0); err != nil {
			return nil, err
		}
		if o.Candidates, err = readCandidateNumbers(of, "candidates", candidates); err != nil {
			return nil, err
		}
		options = append(options, o)
	}
	return options, nil
}

// readCandidateNumbers reads one or more candidate numbers from 1 to most,
// in ascending order.
func readCandidateNumbers(f *format.Fields, key string, most int) ([]int, error) {
	items, err := f.List(key)
	if err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return nil, badField(f.Path(key), "an option has at least one candidate")
	}
	numbers := make([]int, len(items))
	for i, item := range items {
		n, ok := item.AsInt()
		path := itemPath(f.Path(key), i)
		switch {
		case !ok || n < 1 || n > int64(most):
			return nil, badField(path, fmt.Sprintf("a candidate number is from 1 to %d", most))
		case i > 0 && int(n) <= numbers[i-1]:
			return nil, badField(path, "the candidate numbers are in ascending order")
		}
		numbers[i] = int(n)
	}
	return numbers, nil
}

func decodeProposeReply(v format.Value) (ProposeReply, error) {
	f, err := readReply(v, "head", "candidates", "alive", "question", "ready")
	if err != nil {
		return ProposeReply{}, err
	}
	var r ProposeReply
	if r.Head, err = f.Hash("head"); err != nil {
		return ProposeReply{}, err
	}
	if r.Candidates, err = f.Count("candidates"); err != nil {
		return ProposeReply{}, err
	}
	if r.Alive, err = f.Count("alive"); err != nil {
		return ProposeReply{}, err
	}
	if r.Alive > r.Candidates {
		return ProposeReply{}, badField("alive", "more candidates alive than the draft has")
	}
	if r.Ready, err = readBool(f, "ready"); err != nil {
		return ProposeReply{}, err
	}
	if r.Ready != isNull(f, "question") {
		return ProposeReply{}, badField("ready", "ready is true exactly when there is no question")
	}
	if !r.Ready {
		if r.Question, err = decodeQuestion(f.Value("question"), "question", r.Candidates); err != nil {
			return ProposeReply{}, err
		}
	}
	return r, nil
}

func decodeReadReply(v format.Value) (any, error) {
	partValue, _ := v.Get("part")
	part, _ := partValue.AsString()
	switch part {
	case "summary":
		return decodeSummary(v)
	case "chunk":
		return decodeChunk(v)
	case "rows":
		return decodeRows(v)
	case "receipts":
		return decodeReceipts(v)
	}
	if _, present := v.Get("part"); !present {
		return nil, &format.DocError{Rule: "S5", Path: "part", Detail: "the field \"part\" is missing"}
	}
	return nil, badField("part", "the part is summary, chunk, rows or receipts")
}

func decodeSummary(v format.Value) (SummaryReply, error) {
	f, err := readReply(v, "head", "part", "state", "adoption", "key_fingerprint", "agreement", "documents", "coverage", "decisions", "clauses")
	if err != nil {
		return SummaryReply{}, err
	}
	var r SummaryReply
	if r.Head, err = f.Hash("head"); err != nil {
		return SummaryReply{}, err
	}
	if r.State, err = readOneOf(f, "state", []string{"in force", "damaged"}); err != nil {
		return SummaryReply{}, err
	}
	if r.Adoption, err = f.Hash("adoption"); err != nil {
		return SummaryReply{}, err
	}
	if r.KeyFingerprint, err = f.String("key_fingerprint"); err != nil {
		return SummaryReply{}, err
	}
	if n := len(r.KeyFingerprint); n < 1 || n > maxFingerprint || !format.IsPrintableASCII(r.KeyFingerprint) {
		return SummaryReply{}, badField("key_fingerprint", "a fingerprint is 1 to 128 printable ASCII characters")
	}
	if r.Agreement, err = f.Hash("agreement"); err != nil {
		return SummaryReply{}, err
	}
	items, err := f.List("documents")
	if err != nil {
		return SummaryReply{}, err
	}
	if len(items) != len(documentNames) {
		return SummaryReply{}, badField("documents", "a summary names the four documents of the agreement")
	}
	for i, item := range items {
		df, err := format.ReadRecord(item, itemPath("documents", i), "name", "hash", "length")
		if err != nil {
			return SummaryReply{}, err
		}
		var d Document
		if d.Name, err = readOneOf(df, "name", documentNames[i:i+1]); err != nil {
			return SummaryReply{}, err
		}
		if d.Hash, err = df.Hash("hash"); err != nil {
			return SummaryReply{}, err
		}
		if i == 0 && d.Hash != r.Agreement {
			return SummaryReply{}, badField(df.Path("hash"), "the first document is the agreement")
		}
		if d.Length, err = df.Count("length"); err != nil {
			return SummaryReply{}, err
		}
		r.Documents = append(r.Documents, d)
	}
	if r.Coverage, err = readText(f, "coverage"); err != nil {
		return SummaryReply{}, err
	}
	if r.Decisions, err = f.Count("decisions"); err != nil {
		return SummaryReply{}, err
	}
	if r.Clauses, err = f.Count("clauses"); err != nil {
		return SummaryReply{}, err
	}
	return r, nil
}

func decodeChunk(v format.Value) (ChunkReply, error) {
	f, err := readReply(v, "head", "part", "data", "offset", "length", "total", "end")
	if err != nil {
		return ChunkReply{}, err
	}
	var r ChunkReply
	if r.Head, err = f.Hash("head"); err != nil {
		return ChunkReply{}, err
	}
	data, err := f.String("data")
	if err != nil {
		return ChunkReply{}, err
	}
	// The strict decoder of base64 still skips line breaks, so the text is
	// also compared with the encoding of the bytes: one chunk, one text.
	r.Data, err = base64.StdEncoding.Strict().DecodeString(data)
	if err != nil || base64.StdEncoding.EncodeToString(r.Data) != data {
		return ChunkReply{}, badField("data", "the data is not standard base64")
	}
	if len(r.Data) > MaxChunk {
		return ChunkReply{}, badField("data", "a chunk has more than 262144 bytes")
	}
	if r.Offset, err = f.Count("offset"); err != nil {
		return ChunkReply{}, err
	}
	if r.Length, err = f.Count("length"); err != nil {
		return ChunkReply{}, err
	}
	if r.Length != len(r.Data) {
		return ChunkReply{}, badField("length", "the length is not the number of bytes of the data")
	}
	if r.Total, err = f.Count("total"); err != nil {
		return ChunkReply{}, err
	}
	if r.Offset+r.Length > r.Total {
		return ChunkReply{}, badField("total", "the chunk ends after the document")
	}
	if r.End, err = readBool(f, "end"); err != nil {
		return ChunkReply{}, err
	}
	if r.End != (r.Offset+r.Length == r.Total) {
		return ChunkReply{}, badField("end", "end is true exactly when the chunk ends the document")
	}
	return r, nil
}

// readRow reads one row. A row of a printout is of a covered case.
func readRow(v format.Value, path string, covered bool) (Row, error) {
	f, err := format.ReadRecord(v, path, "case", "input", "open", "allowed")
	if err != nil {
		return Row{}, err
	}
	var r Row
	if r.Case, err = f.Count("case"); err != nil {
		return Row{}, err
	}
	r.Input = f.Value("input")
	if r.Open, err = readBool(f, "open"); err != nil {
		return Row{}, err
	}
	if covered && r.Open {
		return Row{}, badField(f.Path("open"), "a printout shows covered cases")
	}
	if r.Allowed, err = readOutcomeList(f.Value("allowed"), f.Path("allowed"), 0); err != nil {
		return Row{}, err
	}
	if r.Open && len(r.Allowed) > 0 {
		return Row{}, badField(f.Path("allowed"), "an open case allows no outcome")
	}
	return r, nil
}

func decodeRows(v format.Value) (RowsReply, error) {
	f, err := readReply(v, "head", "part", "rows")
	if err != nil {
		return RowsReply{}, err
	}
	var r RowsReply
	if r.Head, err = f.Hash("head"); err != nil {
		return RowsReply{}, err
	}
	items, err := f.List("rows")
	if err != nil {
		return RowsReply{}, err
	}
	if len(items) > MaxRowCount {
		return RowsReply{}, badField("rows", "a read gives at most 256 rows")
	}
	r.Rows = make([]Row, len(items))
	for i, item := range items {
		if r.Rows[i], err = readRow(item, itemPath("rows", i), false); err != nil {
			return RowsReply{}, err
		}
		if r.Rows[i].Case != r.Rows[0].Case+i {
			return RowsReply{}, badField(itemPath("rows", i)+".case", "the rows are of consecutive cases")
		}
	}
	return r, nil
}

func decodeReceipts(v format.Value) (ReceiptsReply, error) {
	f, err := readReply(v, "head", "part", "receipts", "next")
	if err != nil {
		return ReceiptsReply{}, err
	}
	var r ReceiptsReply
	if r.Head, err = f.Hash("head"); err != nil {
		return ReceiptsReply{}, err
	}
	items, err := f.List("receipts")
	if err != nil {
		return ReceiptsReply{}, err
	}
	if len(items) > ReceiptsPerPage {
		return ReceiptsReply{}, badField("receipts", "a page has at most 64 receipts")
	}
	r.Receipts = make([]string, len(items))
	for i, item := range items {
		h, ok := item.AsString()
		if !ok || !format.IsHash(h) {
			return ReceiptsReply{}, badField(itemPath("receipts", i), "a receipt is a hash")
		}
		r.Receipts[i] = h
	}
	if r.Next, err = readCountOrNull(f, "next"); err != nil {
		return ReceiptsReply{}, err
	}
	return r, nil
}

func decodeSubmitReply(v format.Value) (SubmitReply, error) {
	f, err := readReply(v, "head", "receipt", "source", "verdict", "refuted", "problem")
	if err != nil {
		return SubmitReply{}, err
	}
	var r SubmitReply
	if r.Head, err = f.Hash("head"); err != nil {
		return SubmitReply{}, err
	}
	if r.Verdict, err = readOneOf(f, "verdict", verdicts); err != nil {
		return SubmitReply{}, err
	}
	structural := r.Verdict == "structural"
	if structural != isNull(f, "receipt") {
		return SubmitReply{}, badField("receipt", "the receipt is null exactly for a source that does not load")
	}
	if r.Receipt, err = readHashOrNull(f, "receipt"); err != nil {
		return SubmitReply{}, err
	}
	if r.Source, err = f.Hash("source"); err != nil {
		return SubmitReply{}, err
	}
	items, err := f.List("refuted")
	if err != nil {
		return SubmitReply{}, err
	}
	if (r.Verdict == "rejected") != (len(items) > 0) {
		return SubmitReply{}, badField("refuted", "refuted clauses are given exactly for a rejected verdict")
	}
	r.Refuted = make([]Refuted, len(items))
	for i, item := range items {
		if r.Refuted[i], err = readRefuted(item, itemPath("refuted", i)); err != nil {
			return SubmitReply{}, err
		}
	}
	r.Problem = f.Value("problem")
	if structural {
		message, _ := r.Problem.Get("problem")
		if _, isString := message.AsString(); r.Problem.Kind() != format.KindRecord || !isString {
			return SubmitReply{}, badField("problem", "a source that does not load gives its problem record")
		}
	} else if r.Problem.Kind() != format.KindNull {
		return SubmitReply{}, badField("problem", "the problem is null unless the source does not load")
	}
	return r, nil
}

func readRefuted(v format.Value, path string) (Refuted, error) {
	f, err := format.ReadRecord(v, path, "clause", "count", "first", "input", "outcome", "allowed")
	if err != nil {
		return Refuted{}, err
	}
	var r Refuted
	if r.Clause, err = f.Name("clause"); err != nil {
		return Refuted{}, err
	}
	if r.Count, err = f.Count("count"); err != nil {
		return Refuted{}, err
	}
	if r.Count < 1 {
		return Refuted{}, badField(f.Path("count"), "a refuted clause is broken by at least one case")
	}
	if r.First, err = f.Count("first"); err != nil {
		return Refuted{}, err
	}
	r.Input = f.Value("input")
	if r.Outcome, err = readOutcome(f.Value("outcome"), f.Path("outcome")); err != nil {
		return Refuted{}, err
	}
	if r.Allowed, err = readOutcomeList(f.Value("allowed"), f.Path("allowed"), 0); err != nil {
		return Refuted{}, err
	}
	return r, nil
}

func decodeAcceptReply(v format.Value) (AcceptReply, error) {
	f, err := readReply(v, "release", "document")
	if err != nil {
		return AcceptReply{}, err
	}
	var r AcceptReply
	if r.Release, err = f.Hash("release"); err != nil {
		return AcceptReply{}, err
	}
	r.Document = f.Value("document")
	df, err := format.ReadDocument(r.Document, "release", "project", "task", "revision", "adoption", "receipt", "check", "artifact_table")
	if err != nil {
		return AcceptReply{}, under("document", err)
	}
	if _, _, err := readTask(df); err != nil {
		return AcceptReply{}, under("document", err)
	}
	if _, err := readRevision(df, "revision"); err != nil {
		return AcceptReply{}, under("document", err)
	}
	for _, key := range []string{"adoption", "receipt", "check", "artifact_table"} {
		if _, err := df.Hash(key); err != nil {
			return AcceptReply{}, under("document", err)
		}
	}
	if format.Hash(r.Document) != r.Release {
		return AcceptReply{}, badField("release", "the release is not the hash of the document")
	}
	return r, nil
}

func decodeCallReply(v format.Value) (CallReply, error) {
	f, err := readReply(v, "outcome", "case", "revision", "input_hash", "outcome_hash")
	if err != nil {
		return CallReply{}, err
	}
	var r CallReply
	if r.Outcome, err = readOutcome(f.Value("outcome"), "outcome"); err != nil {
		return CallReply{}, err
	}
	if r.Case, err = f.Count("case"); err != nil {
		return CallReply{}, err
	}
	if r.Revision, err = readRevision(f, "revision"); err != nil {
		return CallReply{}, err
	}
	if r.InputHash, err = f.Hash("input_hash"); err != nil {
		return CallReply{}, err
	}
	if r.OutcomeHash, err = f.Hash("outcome_hash"); err != nil {
		return CallReply{}, err
	}
	if format.Hash(r.Outcome.Record()) != r.OutcomeHash {
		return CallReply{}, badField("outcome_hash", "the hash is not the hash of the outcome")
	}
	return r, nil
}

func decodeReviewReply(v format.Value) (ReviewReply, error) {
	f, err := readReply(v, "head", "state", "request", "candidates", "relayed", "question", "printout")
	if err != nil {
		return ReviewReply{}, err
	}
	var r ReviewReply
	if r.Head, err = f.Hash("head"); err != nil {
		return ReviewReply{}, err
	}
	if r.State, err = readOneOf(f, "state", reviewStates); err != nil {
		return ReviewReply{}, err
	}
	if r.Request, err = readText(f, "request"); err != nil {
		return ReviewReply{}, err
	}
	items, err := f.List("candidates")
	if err != nil {
		return ReviewReply{}, err
	}
	r.Candidates = make([]ReviewCandidate, len(items))
	for i, item := range items {
		cf, err := format.ReadRecord(item, itemPath("candidates", i), "number", "source", "alive")
		if err != nil {
			return ReviewReply{}, err
		}
		c := &r.Candidates[i]
		if c.Number, err = cf.Count("number"); err != nil {
			return ReviewReply{}, err
		}
		if c.Number != i+1 {
			return ReviewReply{}, badField(cf.Path("number"), "the candidates are numbered from 1 in order")
		}
		if c.Source, err = readDoc(cf, "source", "agreement-source"); err != nil {
			return ReviewReply{}, err
		}
		if c.Alive, err = readBool(cf, "alive"); err != nil {
			return ReviewReply{}, err
		}
	}
	if items, err = f.List("relayed"); err != nil {
		return ReviewReply{}, err
	}
	r.Relayed = make([]Relayed, len(items))
	for i, item := range items {
		rf, err := format.ReadRecord(item, itemPath("relayed", i), "seq", "account", "case", "input", "chosen", "options")
		if err != nil {
			return ReviewReply{}, err
		}
		x := &r.Relayed[i]
		if x.Seq, err = rf.Count("seq"); err != nil {
			return ReviewReply{}, err
		}
		if x.Account, err = readUID(rf, "account"); err != nil {
			return ReviewReply{}, err
		}
		if x.Case, err = rf.Count("case"); err != nil {
			return ReviewReply{}, err
		}
		x.Input = rf.Value("input")
		if x.Chosen, x.Later, err = readChosen(rf, "chosen"); err != nil {
			return ReviewReply{}, err
		}
		// The list may be empty: when no candidate agrees with the
		// decisions in force, the case has no option.
		if x.Options, err = readOptions(rf, "options", len(r.Candidates)); err != nil {
			return ReviewReply{}, err
		}
	}
	if !isNull(f, "question") {
		if r.State != "open" {
			return ReviewReply{}, badField("question", "only an open draft has a question")
		}
		if r.Question, err = decodeQuestion(f.Value("question"), "question", len(r.Candidates)); err != nil {
			return ReviewReply{}, err
		}
	}
	if (r.State == "frozen") == isNull(f, "printout") {
		return ReviewReply{}, badField("printout", "a printout is given exactly for a frozen draft")
	}
	if r.State == "frozen" {
		if r.Printout, err = decodePrintout(f.Value("printout")); err != nil {
			return ReviewReply{}, err
		}
		if r.Printout.FreezeEntry != r.Head {
			return ReviewReply{}, badField("printout.freeze_entry", "the freeze entry of a frozen draft is its head")
		}
	}
	return r, nil
}

func decodePrintout(v format.Value) (*Printout, error) {
	f, err := format.ReadRecord(v, "printout", "store", "agreement", "freeze_entry", "scope", "scope_cases", "coverage", "clauses", "decisions")
	if err != nil {
		return nil, err
	}
	var p Printout
	for _, h := range []struct {
		key string
		to  *string
	}{{"store", &p.Store}, {"agreement", &p.Agreement}, {"freeze_entry", &p.FreezeEntry}, {"scope", &p.Scope}} {
		if *h.to, err = f.Hash(h.key); err != nil {
			return nil, err
		}
	}
	if p.ScopeCases, err = f.Count("scope_cases"); err != nil {
		return nil, err
	}
	if p.Coverage, err = readText(f, "coverage"); err != nil {
		return nil, err
	}
	items, err := f.List("clauses")
	if err != nil {
		return nil, err
	}
	p.Clauses = make([]PrintClause, len(items))
	for i, item := range items {
		cf, err := format.ReadRecord(item, itemPath(f.Path("clauses"), i), "name", "statement", "rows")
		if err != nil {
			return nil, err
		}
		c := &p.Clauses[i]
		if c.Name, err = cf.Name("name"); err != nil {
			return nil, err
		}
		if c.Statement, err = readText(cf, "statement"); err != nil {
			return nil, err
		}
		rows, err := cf.List("rows")
		if err != nil {
			return nil, err
		}
		if len(rows) > PrintRows {
			return nil, badField(cf.Path("rows"), "a printout shows at most five rows of a clause")
		}
		c.Rows = make([]Row, len(rows))
		for j, row := range rows {
			if c.Rows[j], err = readRow(row, itemPath(cf.Path("rows"), j), true); err != nil {
				return nil, err
			}
		}
	}
	if items, err = f.List("decisions"); err != nil {
		return nil, err
	}
	p.Decisions = make([]PrintDecision, len(items))
	for i, item := range items {
		df, err := format.ReadRecord(item, itemPath(f.Path("decisions"), i), "seq", "kind", "case", "outcome", "relayed_by")
		if err != nil {
			return nil, err
		}
		d := &p.Decisions[i]
		if d.Seq, err = df.Count("seq"); err != nil {
			return nil, err
		}
		if d.Seq != i {
			return nil, badField(df.Path("seq"), "the decisions are in the order of the log, from seq 0")
		}
		if d.Kind, err = readOneOf(df, "kind", decisionKinds); err != nil {
			return nil, err
		}
		if d.Case, err = df.Count("case"); err != nil {
			return nil, err
		}
		if (d.Kind == "later") != isNull(df, "outcome") {
			return nil, badField(df.Path("outcome"), "the outcome is null exactly for a later decision")
		}
		if d.Kind != "later" {
			o, err := readAllowedOutcome(df.Value("outcome"), df.Path("outcome"))
			if err != nil {
				return nil, err
			}
			d.Outcome = &o
		}
		if !isNull(df, "relayed_by") {
			uid, err := readUID(df, "relayed_by")
			if err != nil {
				return nil, err
			}
			d.RelayedBy = &uid
		}
	}
	return &p, nil
}

func decodeHeadReply(v format.Value) (HeadReply, error) {
	f, err := readReply(v, "head")
	if err != nil {
		return HeadReply{}, err
	}
	head, err := f.Hash("head")
	return HeadReply{Head: head}, err
}

func decodeChallengeReply(v format.Value) (ChallengeReply, error) {
	f, err := readReply(v, "head", "statement")
	if err != nil {
		return ChallengeReply{}, err
	}
	var r ChallengeReply
	if r.Head, err = f.Hash("head"); err != nil {
		return ChallengeReply{}, err
	}
	statement, err := readText(f, "statement")
	if err != nil {
		return ChallengeReply{}, err
	}
	r.Statement = []byte(statement)
	return r, nil
}

// EncodeReply gives the reply document of a value of one of the reply
// types (not a pointer), or of a Refusal. The document is read back by
// DecodeReply before it is returned.
func EncodeReply(reply any) (format.Value, error) {
	e := &encoder{}
	ok := func(fields ...format.Field) format.Value {
		return e.document("reply", append(fields, field("ok", format.Bool(true)))...)
	}
	var v format.Value
	var op string
	switch r := reply.(type) {
	case ProposeReply:
		op = "propose"
		v = ok(field("head", e.str(r.Head)), field("candidates", e.num(r.Candidates)), field("alive", e.num(r.Alive)),
			field("question", e.question(r.Question)), field("ready", format.Bool(r.Ready)))
	case SummaryReply:
		op = "read"
		docs := make([]format.Value, len(r.Documents))
		for i, d := range r.Documents {
			docs[i] = e.record(field("name", e.str(d.Name)), field("hash", e.str(d.Hash)), field("length", e.num(d.Length)))
		}
		v = ok(field("head", e.str(r.Head)), field("part", format.MustString("summary")), field("state", e.str(r.State)),
			field("adoption", e.str(r.Adoption)), field("key_fingerprint", e.str(r.KeyFingerprint)), field("agreement", e.str(r.Agreement)),
			field("documents", format.List(docs)), field("coverage", e.str(r.Coverage)),
			field("decisions", e.num(r.Decisions)), field("clauses", e.num(r.Clauses)))
	case ChunkReply:
		op = "read"
		v = ok(field("head", e.str(r.Head)), field("part", format.MustString("chunk")),
			field("data", format.MustString(base64.StdEncoding.EncodeToString(r.Data))),
			field("offset", e.num(r.Offset)), field("length", e.num(r.Length)), field("total", e.num(r.Total)), field("end", format.Bool(r.End)))
	case RowsReply:
		op = "read"
		v = ok(field("head", e.str(r.Head)), field("part", format.MustString("rows")), field("rows", e.rows(r.Rows)))
	case ReceiptsReply:
		op = "read"
		receipts := make([]format.Value, len(r.Receipts))
		for i, h := range r.Receipts {
			receipts[i] = e.str(h)
		}
		v = ok(field("head", e.str(r.Head)), field("part", format.MustString("receipts")),
			field("receipts", format.List(receipts)), field("next", e.countOrNull(r.Next)))
	case SubmitReply:
		op = "submit"
		refuted := make([]format.Value, len(r.Refuted))
		for i, x := range r.Refuted {
			refuted[i] = e.record(field("clause", e.str(x.Clause)), field("count", e.num(x.Count)), field("first", e.num(x.First)),
				field("input", x.Input), field("outcome", x.Outcome.Record()), field("allowed", outcomes(x.Allowed)))
		}
		v = ok(field("head", e.str(r.Head)), field("receipt", e.hashOrNull(r.Receipt)), field("source", e.str(r.Source)),
			field("verdict", e.str(r.Verdict)), field("refuted", format.List(refuted)), field("problem", r.Problem))
	case AcceptReply:
		op = "accept"
		v = ok(field("release", e.str(r.Release)), field("document", r.Document))
	case CallReply:
		op = "call"
		v = ok(field("outcome", r.Outcome.Record()), field("case", e.num(r.Case)), field("revision", e.num(r.Revision)),
			field("input_hash", e.str(r.InputHash)), field("outcome_hash", e.str(r.OutcomeHash)))
	case ReviewReply:
		op = "review"
		v = ok(field("head", e.str(r.Head)), field("state", e.str(r.State)), field("request", e.str(r.Request)),
			field("candidates", e.candidates(r.Candidates)), field("relayed", e.relayed(r.Relayed)),
			field("question", e.question(r.Question)), field("printout", e.printout(r.Printout)))
	case HeadReply:
		op = "decide"
		v = ok(field("head", e.str(r.Head)))
	case ChallengeReply:
		op = "challenge"
		v = ok(field("head", e.str(r.Head)), field("statement", e.str(string(r.Statement))))
	case Refusal:
		op = "review"
		valid := utf8.ValidString(r.Reason) && (r.Detail == nil || utf8.ValidString(*r.Detail))
		if !valid {
			return format.Value{}, errors.New("a refusal is not valid UTF-8")
		}
		v = wire.Refusal(r.Reason, r.Detail)
	default:
		return format.Value{}, fmt.Errorf("%T is not a reply of this package", reply)
	}
	if e.err != nil {
		return format.Value{}, e.err
	}
	if n := len(format.Canonical(v)) + 1; n > wire.MaxReply {
		return format.Value{}, fmt.Errorf("the reply has %d bytes, more than a frame of %d", n, wire.MaxReply)
	}
	if _, _, err := DecodeReply(op, v); err != nil {
		return format.Value{}, err
	}
	return v, nil
}

func (e *encoder) question(q *Question) format.Value {
	if q == nil {
		return format.Null()
	}
	return e.record(field("case", e.num(q.Case)), field("input", q.Input), field("options", e.options(q.Options)))
}

func (e *encoder) options(opts []Option) format.Value {
	items := make([]format.Value, len(opts))
	for i, o := range opts {
		numbers := make([]format.Value, len(o.Candidates))
		for j, k := range o.Candidates {
			numbers[j] = e.num(k)
		}
		items[i] = e.record(field("outcomes", outcomes(o.Outcomes)), field("candidates", format.List(numbers)))
	}
	return format.List(items)
}

func (e *encoder) rows(rows []Row) format.Value {
	items := make([]format.Value, len(rows))
	for i, r := range rows {
		items[i] = e.record(field("case", e.num(r.Case)), field("input", r.Input), field("open", format.Bool(r.Open)), field("allowed", outcomes(r.Allowed)))
	}
	return format.List(items)
}

func (e *encoder) candidates(cands []ReviewCandidate) format.Value {
	items := make([]format.Value, len(cands))
	for i, c := range cands {
		items[i] = e.record(field("number", e.num(c.Number)), field("source", c.Source), field("alive", format.Bool(c.Alive)))
	}
	return format.List(items)
}

func (e *encoder) relayed(relayed []Relayed) format.Value {
	items := make([]format.Value, len(relayed))
	for i, r := range relayed {
		items[i] = e.record(field("seq", e.num(r.Seq)), field("account", e.uid(r.Account)), field("case", e.num(r.Case)),
			field("input", r.Input), field("chosen", e.chosen(r.Chosen, r.Later)), field("options", e.options(r.Options)))
	}
	return format.List(items)
}

func (e *encoder) printout(p *Printout) format.Value {
	if p == nil {
		return format.Null()
	}
	clauses := make([]format.Value, len(p.Clauses))
	for i, c := range p.Clauses {
		clauses[i] = e.record(field("name", e.str(c.Name)), field("statement", e.str(c.Statement)), field("rows", e.rows(c.Rows)))
	}
	decisions := make([]format.Value, len(p.Decisions))
	for i, d := range p.Decisions {
		outcome, relayedBy := format.Null(), format.Null()
		if d.Outcome != nil {
			outcome = d.Outcome.Record()
		}
		if d.RelayedBy != nil {
			relayedBy = e.uid(*d.RelayedBy)
		}
		decisions[i] = e.record(field("seq", e.num(d.Seq)), field("kind", e.str(d.Kind)), field("case", e.num(d.Case)),
			field("outcome", outcome), field("relayed_by", relayedBy))
	}
	return e.record(field("store", e.str(p.Store)), field("agreement", e.str(p.Agreement)), field("freeze_entry", e.str(p.FreezeEntry)),
		field("scope", e.str(p.Scope)), field("scope_cases", e.num(p.ScopeCases)), field("coverage", e.str(p.Coverage)),
		field("clauses", format.List(clauses)), field("decisions", format.List(decisions)))
}
