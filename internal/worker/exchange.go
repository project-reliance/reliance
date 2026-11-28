package worker

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"

	"reliance/internal/dialect"
	"reliance/internal/format"
)

// A message between the parent and a child is a frame: its length as four
// bytes in big-endian order, then that many bytes of body. So the reader
// knows where a message ends before it reads the body. Every body is the
// canonical text of a record.
//
// A value travels as a string field that holds its canonical text. The
// parent decodes that text, writes the canonical text of the decoded value
// and compares the bytes. It takes only equal bytes, and it keeps the
// bytes that it received.
const frameHeader = 4

// appendFrame appends the frame of a body to dst.
func appendFrame(dst, body []byte) []byte {
	dst = binary.BigEndian.AppendUint32(dst, uint32(len(body)))
	return append(dst, body...)
}

// errCutShort says that a frame ended before its length said.
var errCutShort = errors.New("the message is cut short")

// readFrame reads one frame whose body has at most max bytes. A length
// above max is refused before any byte of the body is read. It gives
// io.EOF when the input ends before the first byte of a frame, and an
// error that wraps errCutShort when it ends inside a frame. Any other
// error of the reader, such as a passed deadline, is given as it is.
func readFrame(r io.Reader, max int) ([]byte, error) {
	var header [frameHeader]byte
	if n, err := io.ReadFull(r, header[:]); err != nil {
		if n == 0 && err == io.EOF {
			return nil, io.EOF
		}
		return nil, cutShort(err)
	}
	n := binary.BigEndian.Uint32(header[:])
	if uint64(n) > uint64(max) {
		return nil, fmt.Errorf("a message of %d bytes is longer than %d", n, max)
	}
	body := make([]byte, n)
	if _, err := io.ReadFull(r, body); err != nil {
		return nil, cutShort(err)
	}
	return body, nil
}

func cutShort(err error) error {
	if err == io.EOF || err == io.ErrUnexpectedEOF {
		return fmt.Errorf("%w: %v", errCutShort, err)
	}
	return err
}

// readyBody is the body of the message that says that a child is ready.
// It names the policy that the child applied.
func readyBody() []byte {
	return format.Canonical(format.MustRecord(format.Field{Key: "ready", Value: format.MustString(policyName)}))
}

// readyFrame is the message that says that a child is ready.
func readyFrame() []byte {
	return appendFrame(nil, readyBody())
}

// maxReplyBytes is the largest body of a reply: twice the value size limit
// and 4,096 bytes more (interface section 7.5).
func maxReplyBytes(valueBytes int) int {
	return 2*valueBytes + 4096
}

// maxRequestBytes is the largest body of a request. It holds a source of
// the largest source size limit, 1,048,576 bytes, even when every byte
// takes the six bytes of an escape, with room for the rest.
const maxRequestBytes = 6*1048576 + 65536

// The operations of a request.
const (
	opLoad  = "load"
	opCall  = "call"
	opPair  = "pair"
	opProbe = "probe"
)

func field(key string, v format.Value) format.Field { return format.Field{Key: key, Value: v} }

func number(n int64) format.Value { return format.MustInt(n) }

// valueText gives the string that holds the canonical text of a value.
func valueText(v format.Value) format.Value {
	return format.MustString(string(format.Canonical(v)))
}

// loadRequest asks a child to load its one source.
func loadRequest(id int64, source []byte, needs []dialect.Need) format.Value {
	items := make([]format.Value, len(needs))
	for i, n := range needs {
		items[i] = format.MustRecord(field("name", format.MustString(n.Name)), field("params", number(int64(n.Params))))
	}
	return format.MustRecord(
		field("id", number(id)),
		field("needs", format.List(items)),
		field("op", format.MustString(opLoad)),
		field("source", format.MustString(string(source))),
	)
}

// callRequest asks a child to run one function, as a call or as a call
// that gives a pair.
func callRequest(id int64, op, name string, args []format.Value) format.Value {
	texts := make([]format.Value, len(args))
	for i, a := range args {
		texts[i] = valueText(a)
	}
	return format.MustRecord(
		field("args", format.List(texts)),
		field("id", number(id)),
		field("name", format.MustString(name)),
		field("op", format.MustString(op)),
	)
}

// probeRequest is the request that only the child of a test program
// answers.
func probeRequest(id int64) format.Value {
	return format.MustRecord(field("id", number(id)), field("op", format.MustString(opProbe)))
}

// request is a request as the child reads it.
type request struct {
	id     int64
	op     string
	source []byte
	needs  []dialect.Need
	name   string
	args   []format.Value
}

// The limits under which a child reads a request, and the canonical text
// of an argument.
var (
	requestLimits  = format.Limits{MaxBytes: maxRequestBytes, MaxDepth: 3, MaxElements: 1 << 16}
	argumentLimits = format.Limits{MaxBytes: maxRequestBytes, MaxDepth: format.DefaultLimits().MaxDepth, MaxElements: 1 << 20}
)

// parseRequest reads a request with the strict decoder. A request has
// exactly the fields of its operation.
func parseRequest(body []byte) (request, error) {
	v, err := format.Decode(body, requestLimits)
	if err != nil {
		return request{}, err
	}
	opValue, _ := v.Get("op")
	op, _ := opValue.AsString()
	var names []string
	switch op {
	case opLoad:
		names = []string{"id", "needs", "op", "source"}
	case opCall, opPair:
		names = []string{"args", "id", "name", "op"}
	case opProbe:
		names = []string{"id", "op"}
	default:
		return request{}, errors.New("the request has no known operation")
	}
	f, err := format.ReadRecord(v, "", names...)
	if err != nil {
		return request{}, err
	}
	req := request{op: op}
	if req.id, err = f.Int("id"); err != nil {
		return request{}, err
	}
	if req.id < 1 {
		return request{}, errors.New("the number of the request is below 1")
	}
	switch op {
	case opLoad:
		source, err := f.String("source")
		if err != nil {
			return request{}, err
		}
		req.source = []byte(source)
		items, err := f.List("needs")
		if err != nil {
			return request{}, err
		}
		for i, item := range items {
			nf, err := format.ReadRecord(item, fmt.Sprintf("needs[%d]", i), "name", "params")
			if err != nil {
				return request{}, err
			}
			name, err := nf.String("name")
			if err != nil {
				return request{}, err
			}
			params, err := nf.Count("params")
			if err != nil {
				return request{}, err
			}
			if !dialect.IsFunctionName(name) {
				return request{}, fmt.Errorf("%q is not a function name", name)
			}
			req.needs = append(req.needs, dialect.Need{Name: name, Params: params})
		}
	case opCall, opPair:
		if req.name, err = f.String("name"); err != nil {
			return request{}, err
		}
		if !dialect.IsFunctionName(req.name) {
			return request{}, fmt.Errorf("%q is not a function name", req.name)
		}
		items, err := f.List("args")
		if err != nil {
			return request{}, err
		}
		for _, item := range items {
			text, ok := item.AsString()
			if !ok {
				return request{}, errors.New("an argument is not the text of a value")
			}
			arg, err := format.Decode([]byte(text), argumentLimits)
			if err != nil {
				return request{}, fmt.Errorf("an argument: %w", err)
			}
			req.args = append(req.args, arg)
		}
	}
	return req, nil
}

// The names of the kinds of outcome in a reply.
var kindNames = map[format.OutcomeKind]string{
	format.OutcomeValue: "value",
	format.OutcomeError: "error",
	format.OutcomeFault: "fault",
	format.OutcomeLimit: "limit",
}

// placeValue gives a line or a column, or null for 0, which means that the
// interpreter gave no place.
func placeValue(n int) format.Value {
	if n < 1 {
		return format.Null()
	}
	return number(int64(n))
}

// loadReply answers a load: success, or the fields of interface section
// 9.1 when the source does not load.
func loadReply(id int64, lerr *dialect.LoadError) format.Value {
	if lerr == nil {
		return format.MustRecord(field("id", number(id)), field("loaded", format.Bool(true)))
	}
	return format.MustRecord(
		field("column", placeValue(lerr.Column)),
		field("id", number(id)),
		field("line", placeValue(lerr.Line)),
		field("message", format.MustString(lerr.Message)),
		field("step", format.MustString(lerr.Step)),
	)
}

// callReply answers a call with its outcome. The kinds error, fault and
// limit carry nothing else.
func callReply(id int64, o format.Outcome) format.Value {
	fields := []format.Field{field("id", number(id)), field("kind", format.MustString(kindNames[o.Kind]))}
	if o.Kind == format.OutcomeValue {
		fields = append(fields, field("value", valueText(o.Value)))
	}
	return format.MustRecord(fields...)
}

// pairReply answers a call that gives a pair: two values, or one kind that
// is not value.
func pairReply(id int64, kind format.OutcomeKind, first, second format.Value) format.Value {
	fields := []format.Field{field("id", number(id)), field("kind", format.MustString(kindNames[kind]))}
	if kind == format.OutcomeValue {
		fields = append(fields, field("first", valueText(first)), field("second", valueText(second)))
	}
	return format.MustRecord(fields...)
}

// refusalReply answers a second load. No request allows its shape, so the
// parent cannot use it.
func refusalReply(id int64) format.Value {
	return format.MustRecord(field("id", number(id)), field("refused", format.MustString("a worker loads one source")))
}

// errUnusable says that a reply cannot be used (interface section 7.5).
var errUnusable = errors.New("the reply cannot be used")

func unusable(msg string, args ...any) error {
	return fmt.Errorf("%w: %s", errUnusable, fmt.Sprintf(msg, args...))
}

// decodeReply reads a reply with the strict decoder. Every reply is a flat
// record in canonical text, so anything else, such as white space or keys
// out of order, cannot be used.
func decodeReply(body []byte) (format.Value, error) {
	v, err := format.Decode(body, format.Limits{MaxBytes: max(len(body), 1), MaxDepth: 1, MaxElements: 8})
	if err != nil {
		return format.Value{}, unusable("%v", err)
	}
	if !bytes.Equal(format.Canonical(v), body) {
		return format.Value{}, unusable("the reply is not canonical text")
	}
	return v, nil
}

// readReply reads a reply with exactly the named fields and the number of
// its request.
func readReply(body []byte, id int64, names ...string) (*format.Fields, error) {
	v, err := decodeReply(body)
	if err != nil {
		return nil, err
	}
	return replyFields(v, id, names...)
}

func replyFields(v format.Value, id int64, names ...string) (*format.Fields, error) {
	f, err := format.ReadRecord(v, "", names...)
	if err != nil {
		return nil, unusable("%v", err)
	}
	got, err := f.Int("id")
	if err != nil {
		return nil, unusable("%v", err)
	}
	if got != id {
		return nil, unusable("the reply has the number %d, not %d", got, id)
	}
	return f, nil
}

// takeValue tests the text of a value as interface section 7.5 says: the
// strict decoder reads it, it is the canonical text of the value it gives,
// it has at most valueBytes bytes, and it is at most 32 deep. It gives the
// bytes that were received.
func takeValue(f *format.Fields, name string, valueBytes int) ([]byte, error) {
	text, err := f.String(name)
	if err != nil {
		return nil, unusable("%v", err)
	}
	if len(text) > valueBytes {
		return nil, unusable("a value of %d bytes is larger than the limit of %d", len(text), valueBytes)
	}
	received := []byte(text)
	v, err := format.Decode(received, format.Limits{MaxBytes: valueBytes, MaxDepth: 32, MaxElements: valueBytes})
	if err != nil {
		return nil, unusable("a value: %v", err)
	}
	if !bytes.Equal(format.Canonical(v), received) {
		return nil, unusable("a value is not canonical text")
	}
	return received, nil
}

// replyKind reads the kind of a reply to a call.
func replyKind(v format.Value) (format.OutcomeKind, error) {
	kv, _ := v.Get("kind")
	s, _ := kv.AsString()
	for kind, name := range kindNames {
		if name == s {
			return kind, nil
		}
	}
	return 0, unusable("the reply has no kind of outcome")
}

// parseCallReply reads the reply to a call: an outcome.
func parseCallReply(body []byte, id int64, valueBytes int) (format.OutcomeKind, []byte, error) {
	v, err := decodeReply(body)
	if err != nil {
		return 0, nil, err
	}
	kind, err := replyKind(v)
	if err != nil {
		return 0, nil, err
	}
	if kind != format.OutcomeValue {
		_, err := replyFields(v, id, "id", "kind")
		return kind, nil, err
	}
	f, err := replyFields(v, id, "id", "kind", "value")
	if err != nil {
		return 0, nil, err
	}
	value, err := takeValue(f, "value", valueBytes)
	return kind, value, err
}

// parsePairReply reads the reply to a call that gives a pair: two values,
// or one kind that is not value.
func parsePairReply(body []byte, id int64, valueBytes int) (kind format.OutcomeKind, first, second []byte, err error) {
	v, err := decodeReply(body)
	if err != nil {
		return 0, nil, nil, err
	}
	if kind, err = replyKind(v); err != nil {
		return 0, nil, nil, err
	}
	if kind != format.OutcomeValue {
		_, err := replyFields(v, id, "id", "kind")
		return kind, nil, nil, err
	}
	f, err := replyFields(v, id, "first", "id", "kind", "second")
	if err != nil {
		return 0, nil, nil, err
	}
	if first, err = takeValue(f, "first", valueBytes); err != nil {
		return 0, nil, nil, err
	}
	if second, err = takeValue(f, "second", valueBytes); err != nil {
		return 0, nil, nil, err
	}
	return kind, first, second, nil
}

// The steps of a load that a child reports. The steps size and text are
// tested by the parent and never come from a child.
var childSteps = map[string]bool{"parse": true, "run": true, "functions": true}

// parseLoadReply reads the reply to a load. It gives nil when the source
// loaded, and the fields of interface section 9.1 when it did not.
func parseLoadReply(body []byte, id int64) (*dialect.LoadError, error) {
	v, err := decodeReply(body)
	if err != nil {
		return nil, err
	}
	if _, ok := v.Get("loaded"); ok {
		f, err := replyFields(v, id, "id", "loaded")
		if err != nil {
			return nil, err
		}
		if loaded, ok := f.Value("loaded").AsBool(); !ok || !loaded {
			return nil, unusable("the field loaded is not true")
		}
		return nil, nil
	}
	f, err := replyFields(v, id, "column", "id", "line", "message", "step")
	if err != nil {
		return nil, err
	}
	step, _ := f.Value("step").AsString()
	if !childSteps[step] {
		return nil, unusable("the step %q does not come from a worker", step)
	}
	message, ok := f.Value("message").AsString()
	if !ok || len(message) > 256 || !format.IsPrintableASCII(message) {
		return nil, unusable("the message is not printable ASCII of at most 256 bytes")
	}
	line, lineOK := placeOf(f.Value("line"))
	column, columnOK := placeOf(f.Value("column"))
	if !lineOK || !columnOK || (line == 0) != (column == 0) || (step == "functions" && line != 0) {
		return nil, unusable("the place is not a line and a column, or null for both")
	}
	return &dialect.LoadError{Step: step, Line: line, Column: column, Message: message}, nil
}

// placeOf reads a line or a column: null, which gives 0, or a whole number
// of 1 or more.
func placeOf(v format.Value) (int, bool) {
	if v.Kind() == format.KindNull {
		return 0, true
	}
	n, ok := v.AsInt()
	if !ok || n < 1 {
		return 0, false
	}
	return int(n), true
}
