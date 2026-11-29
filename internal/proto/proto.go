// Package proto defines the messages of the socket between the service and
// its clients (stage 3, section 21): one Go type for every request and
// every successful reply, an encoder to the document, and a strict decoder
// back. The service and every client use this package, so each message has
// one definition. This comment is the contract for the shapes that section
// 21 leaves open.
//
// # Rules for every field
//
//   - A document is {"format":1,"type":"request","op":OP,...} or
//     {"format":1,"type":"reply","ok":true,...}. A refusal is
//     {"format":1,"type":"reply","ok":false,"refusal":R,"detail":TEXT or null}.
//   - A field is present exactly when the shape below names it. A missing
//     field (rule S5), an unknown field (S4), a field of the wrong kind or
//     a field that breaks its rule (S6) is an error that names the path of
//     the field, such as "answer.chosen[0]".
//   - P and T are project and task names: 1 to 64 characters from a-z, 0-9
//     and "-", the first a letter.
//   - H is a hash: 64 lowercase hex digits. A challenge has the same form.
//   - I is a case and S a seq: whole numbers from 0. N is a count from 0. A
//     revision is a whole number from 1; the service refuses one other than
//     1 where section 21 says so.
//   - UID is an account: a whole number from 0 to 4294967295.
//   - TEXT is a string of at most 4,096 bytes. SOURCE is a string of at
//     most the limit the decoder is given (the service passes the profile's
//     source_bytes).
//   - O is an outcome as the record of format section 6:
//     {"kind":"value","value":V}, {"kind":"error"}, {"kind":"fault"} or
//     {"kind":"limit"}, with V of at most 65,536 bytes. An outcome that a
//     table can allow, choose or decide (in chosen, options, allowed and
//     decisions) is of the kind value or error only. A value of the outcome
//     scope has exactly one index (format section 5), so the service turns
//     an O of the kind value into its index and back without loss. A list
//     of such outcomes names no outcome twice.
//   - V is any value. DOC is a record.
//
// # Requests
//
//	propose:   "project":P,"task":T,"expects":H or null, and exactly one of
//	           "open":{"request":TEXT,"scope_source":DOC,"scope_module":SOURCE or null}
//	           "candidate":{"source":DOC,"module":SOURCE}
//	           "answer":{"case":I,"chosen":[O, ...] or null}
//	read:      "project":P,"task":T,"revision":N,"part":PART, where PART is
//	           "summary", {"chunk":H,"offset":N}, {"rows":I,"count":C} with C
//	           from 1 to 256, or {"receipts":PAGE} with PAGE from 0
//	submit:    "project":P,"task":T,"revision":N,"source":SOURCE
//	accept:    "project":P,"task":T,"revision":N,"source":H
//	call:      "release":H,"input":V
//	review:    "project":P,"task":T
//	decide:    "project":P,"task":T,"expects":H,"case":I,
//	           "chosen":[O, ...] or null,"confirms":S or null
//	freeze:    "project":P,"task":T,"expects":H
//	reopen:    "project":P,"task":T,"expects":H
//	challenge: "project":P,"task":T,"expects":H,"agreement":H
//	adopt:     "project":P,"task":T,"expects":H,"challenge":H,"signature":TEXT
//
// The scope source of open is a document of the type "scope-source", and
// the source of a candidate is a document of the type "agreement-source"
// without the fields "scope" and "module". Only these marks are checked
// here; the service reads the documents by their own rules. A chosen list
// has at least one outcome; null is "decide later".
//
// # Replies
//
// The fields after "format", "type" and "ok":true. Every reply about a
// task has "head":H; accept and call do not.
//
//	propose:   "head":H,"candidates":N,"alive":N,"question":Q or null,"ready":B
//	           ready is true exactly when question is null; alive is at most
//	           candidates
//	read:      "head":H,"part":PART, and for the part
//	  summary  "state":"in force" or "damaged","adoption":H,
//	           "key_fingerprint":FP,"agreement":H,"documents":[DOCS],
//	           "coverage":TEXT,"decisions":N,"clauses":N
//	  chunk    "data":BASE64,"offset":N,"length":N,"total":N,"end":B
//	  rows     "rows":[ROW, ...]
//	  receipts "receipts":[H, ...],"next":PAGE or null
//	submit:    "head":H,"receipt":H or null,"source":H,"verdict":VERDICT,
//	           "refuted":[REFUTED, ...],"problem":DOC or null
//	accept:    "release":H,"document":RELEASE
//	call:      "outcome":O,"case":I,"revision":N,"input_hash":H,"outcome_hash":H
//	review:    "head":H,"state":STATE,"request":TEXT,"candidates":[CAND, ...],
//	           "relayed":[RELAYED, ...],"question":Q or null,"printout":P or null
//	decide, freeze, reopen, adopt: "head":H
//	challenge: "head":H,"statement":TEXT, the canonical text of the
//	           statement of section 20.4 as a string
//
// with
//
//	Q        {"case":I,"input":V,"options":[OPT, ...]}
//	OPT      {"outcomes":[O, ...],"candidates":[K, ...]}
//	DOCS     {"name":NAME,"hash":H,"length":N} four times, with the names
//	         "agreement", "scope", "tables" and "coverage" in this order;
//	         the hash of the first is the field "agreement"
//	ROW      {"case":I,"input":V,"open":B,"allowed":[O, ...]}
//	REFUTED  {"clause":NAME,"count":N,"first":I,"input":V,"outcome":O,"allowed":[O, ...]}
//	CAND     {"number":K,"source":DOC,"alive":B}
//	RELAYED  {"seq":S,"account":UID,"case":I,"input":V,"chosen":[O, ...] or null,
//	          "options":[OPT, ...]}
//	P        {"store":H,"agreement":H,"freeze_entry":H,"scope":H,"scope_cases":N,
//	          "coverage":TEXT,"clauses":[{"name":NAME,"statement":TEXT,"rows":[ROW, ...]}, ...],
//	          "decisions":[{"seq":S,"kind":KIND,"case":I,"outcome":O or null,"relayed_by":UID or null}, ...]}
//
// and these rules:
//
//   - The field "part" of a read reply names its shape, so a client reads
//     the reply with the op alone.
//   - A question has at least one option. An option allows 0 or more
//     outcomes and has 1 or more candidates K: numbers from 1 up to the
//     number of candidates of the draft, in ascending order.
//   - The options of a relayed answer are those of its case among the
//     candidates that agree with the decisions in force, as the service
//     finds them for decide. They are read as the options of a question,
//     but the list may be empty, because no candidate may agree.
//   - FP, the fingerprint of the maintainer's key, is 1 to 128 printable
//     ASCII characters, such as "SHA256:" and the base64 of the digest.
//   - BASE64 is standard base64 with padding, exactly the encoding of the
//     bytes; length is the number of those bytes, at most 262,144;
//     offset + length is at most total, and end is true exactly when they
//     are equal. A chunk may end inside a character.
//   - The rows of a read are of consecutive cases, at most 256. An open
//     row allows no outcome.
//   - A page has at most 64 receipts.
//   - VERDICT is "accepted", "rejected", "nothing-covered" or "structural".
//     The receipt is null exactly for "structural", and then problem is the
//     load problem record (a record with a string "problem"); problem is
//     null otherwise. Refuted is not empty exactly for "rejected". A
//     refuted clause has count 1 or more, and its outcome is the
//     artifact's outcome of any of the four kinds. Its NAME is a name of
//     format section 4, such as "gives an outcome".
//   - RELEASE is the release document of section 18, and release is its
//     hash. outcome_hash is the hash of the canonical text of the outcome
//     record.
//   - STATE is "open", "frozen", "adopted" or "damaged". The candidates are
//     numbered from 1 in the order of the task, and each source is the
//     agreement source document. Relayed holds only answers not yet
//     confirmed. Only an open draft has a question. The printout is given
//     exactly for a frozen draft, and its freeze_entry is the head.
//   - In a printout, scope is the hash of the scope and scope_cases its
//     number of cases. A clause shows at most five rows, of covered cases.
//     The decisions are the whole log in order, so seq counts from 0. KIND
//     is "accept", "reject" or "later"; the outcome is null exactly for
//     "later"; relayed_by is the account that relayed the answer first.
//   - A refusal has a reason R of 1 to 4,096 bytes and no other field than
//     "detail".
package proto

import (
	"fmt"

	"reliance/internal/format"
)

// The bounds of the fields.
const (
	// MaxText is the most bytes of a TEXT.
	MaxText = 4096
	// MaxValueBytes is the value size limit of format section 6, which no
	// profile of this stage changes.
	MaxValueBytes = 65536
	// MaxRowCount is the most rows of one read.
	MaxRowCount = 256
	maxUID      = 1<<32 - 1
)

// field builds one field of a record.
func field(key string, v format.Value) format.Field { return format.Field{Key: key, Value: v} }

// badField gives the error of rule S6 for the field at path.
func badField(path, detail string) error {
	return &format.DocError{Rule: "S6", Path: path, Detail: detail}
}

// itemPath gives the path of item i of the list at path.
func itemPath(path string, i int) string { return fmt.Sprintf("%s[%d]", path, i) }

// isName reports whether s is a project or task name.
func isName(s string) bool {
	if len(s) < 1 || len(s) > 64 || s[0] < 'a' || s[0] > 'z' {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' {
			return false
		}
	}
	return true
}

func readName(f *format.Fields, key string) (string, error) {
	s, err := f.String(key)
	if err != nil {
		return "", err
	}
	if !isName(s) {
		return "", badField(f.Path(key), "not a project or task name")
	}
	return s, nil
}

func readText(f *format.Fields, key string) (string, error) {
	s, err := f.String(key)
	if err != nil {
		return "", err
	}
	if len(s) > MaxText {
		return "", badField(f.Path(key), "a text has more than 4096 bytes")
	}
	return s, nil
}

func readSource(f *format.Fields, key string, limit int) (string, error) {
	s, err := f.String(key)
	if err != nil {
		return "", err
	}
	if len(s) > limit {
		return "", badField(f.Path(key), fmt.Sprintf("a source has more than %d bytes", limit))
	}
	return s, nil
}

func isNull(f *format.Fields, key string) bool { return f.Value(key).Kind() == format.KindNull }

// readHashOrNull gives "" for null.
func readHashOrNull(f *format.Fields, key string) (string, error) {
	if isNull(f, key) {
		return "", nil
	}
	return f.Hash(key)
}

// readCountOrNull gives nil for null.
func readCountOrNull(f *format.Fields, key string) (*int, error) {
	if isNull(f, key) {
		return nil, nil
	}
	n, err := f.Count(key)
	if err != nil {
		return nil, err
	}
	return &n, nil
}

func readRevision(f *format.Fields, key string) (int, error) {
	n, err := f.Count(key)
	if err != nil {
		return 0, err
	}
	if n < 1 {
		return 0, badField(f.Path(key), "a revision is a whole number of 1 or more")
	}
	return n, nil
}

func readUID(f *format.Fields, key string) (uint32, error) {
	n, err := f.Int(key)
	if err != nil {
		return 0, err
	}
	if n < 0 || n > maxUID {
		return 0, badField(f.Path(key), "a uid is from 0 to 4294967295")
	}
	return uint32(n), nil
}

func readBool(f *format.Fields, key string) (bool, error) {
	b, ok := f.Value(key).AsBool()
	if !ok {
		return false, badField(f.Path(key), "not true or false")
	}
	return b, nil
}

// readDoc checks that the field is a document of the type want, by the
// rules S1 to S3, with the path of the field in the error.
func readDoc(f *format.Fields, key, want string) (format.Value, error) {
	v := f.Value(key)
	if err := format.CheckDocumentType(v, want); err != nil {
		return format.Value{}, under(f.Path(key), err)
	}
	return v, nil
}

// readOutcome reads an outcome record of format section 6.
func readOutcome(v format.Value, path string) (format.Outcome, error) {
	return format.ParseOutcome(v, path, MaxValueBytes)
}

// readAllowedOutcome reads an outcome that a table can allow: a value or
// an error.
func readAllowedOutcome(v format.Value, path string) (format.Outcome, error) {
	o, err := readOutcome(v, path)
	if err != nil {
		return format.Outcome{}, err
	}
	if o.Kind != format.OutcomeValue && o.Kind != format.OutcomeError {
		return format.Outcome{}, badField(path, "a table allows only a value or an error")
	}
	return o, nil
}

// readOutcomeList reads a list of outcomes that a table can allow, with at
// least min items and none twice.
func readOutcomeList(v format.Value, path string, min int) ([]format.Outcome, error) {
	items, ok := v.AsList()
	if !ok {
		return nil, badField(path, "a list of outcomes is expected")
	}
	if len(items) < min {
		return nil, badField(path, fmt.Sprintf("the list has fewer than %d outcomes", min))
	}
	out := make([]format.Outcome, len(items))
	for i, item := range items {
		o, err := readAllowedOutcome(item, itemPath(path, i))
		if err != nil {
			return nil, err
		}
		for _, earlier := range out[:i] {
			if format.Equal(earlier.Record(), o.Record()) {
				return nil, badField(itemPath(path, i), "the outcome is named twice")
			}
		}
		out[i] = o
	}
	return out, nil
}

// readChosen reads [O, ...] or null. Null is "decide later".
func readChosen(f *format.Fields, key string) (chosen []format.Outcome, later bool, err error) {
	if isNull(f, key) {
		return nil, true, nil
	}
	chosen, err = readOutcomeList(f.Value(key), f.Path(key), 1)
	return chosen, false, err
}

// encoder builds a document and keeps the first value that cannot be
// written, so an encoder never panics on a Go value outside the format.
type encoder struct{ err error }

func (e *encoder) fail(err error) {
	if e.err == nil {
		e.err = err
	}
}

func (e *encoder) str(s string) format.Value {
	v, err := format.String(s)
	if err != nil {
		e.fail(err)
	}
	return v
}

func (e *encoder) num(n int) format.Value {
	v, err := format.Int(int64(n))
	if err != nil {
		e.fail(err)
	}
	return v
}

func (e *encoder) uid(n uint32) format.Value { return e.num(int(n)) }

// hashOrNull gives null for "".
func (e *encoder) hashOrNull(h string) format.Value {
	if h == "" {
		return format.Null()
	}
	return e.str(h)
}

// countOrNull gives null for nil.
func (e *encoder) countOrNull(n *int) format.Value {
	if n == nil {
		return format.Null()
	}
	return e.num(*n)
}

func (e *encoder) record(fields ...format.Field) format.Value {
	v, err := format.Record(fields)
	if err != nil {
		e.fail(err)
	}
	return v
}

// document builds {"format":1,"type":typ,...fields}.
func (e *encoder) document(typ string, fields ...format.Field) format.Value {
	all := append([]format.Field{field("format", format.MustInt(1)), field("type", format.MustString(typ))}, fields...)
	return e.record(all...)
}

// outcomes gives the list of outcome records.
func outcomes(list []format.Outcome) format.Value {
	items := make([]format.Value, len(list))
	for i, o := range list {
		items[i] = o.Record()
	}
	return format.List(items)
}

// chosen gives [O, ...], or null for "decide later". A later choice with
// outcomes cannot be written.
func (e *encoder) chosen(list []format.Outcome, later bool) format.Value {
	if later {
		if list != nil {
			e.fail(fmt.Errorf("a choice for later names no outcomes"))
		}
		return format.Null()
	}
	return outcomes(list)
}
