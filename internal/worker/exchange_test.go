package worker

import (
	"bytes"
	"encoding/binary"
	"errors"
	"strings"
	"testing"

	"reliance/internal/dialect"
	"reliance/internal/format"
)

// The module of interface section 10.6.
const distinctModule = "def distinct(x):\n    seen = {}\n    for item in x:\n        if item in seen:\n            return False\n        seen[item] = True\n    return True\n"

func mustDecode(t *testing.T, text string) format.Value {
	t.Helper()
	v, err := format.Decode([]byte(text), format.DefaultLimits())
	if err != nil {
		t.Fatalf("%q: %v", text, err)
	}
	return v
}

func TestRequests(t *testing.T) {
	load := format.Canonical(loadRequest(1, []byte(distinctModule), []dialect.Need{{Name: "distinct", Params: 1}}))
	want := `{"id":1,"needs":[{"name":"distinct","params":1}],"op":"load","source":"def distinct(x):\n    seen = {}\n    for item in x:\n        if item in seen:\n            return False\n        seen[item] = True\n    return True\n"}`
	if string(load) != want {
		t.Fatalf("load request\n%s\nwant\n%s", load, want)
	}
	req, err := parseRequest(load)
	if err != nil || req.id != 1 || req.op != opLoad || string(req.source) != distinctModule || len(req.needs) != 1 || req.needs[0] != (dialect.Need{Name: "distinct", Params: 1}) {
		t.Fatalf("parsed %+v, %v", req, err)
	}

	call := format.Canonical(callRequest(2, opCall, "distinct", []format.Value{mustDecode(t, `["A","B"]`)}))
	if want := `{"args":["[\"A\",\"B\"]"],"id":2,"name":"distinct","op":"call"}`; string(call) != want {
		t.Fatalf("call request %s, want %s", call, want)
	}
	req, err = parseRequest(call)
	if err != nil || req.id != 2 || req.op != opCall || req.name != "distinct" || len(req.args) != 1 || string(format.Canonical(req.args[0])) != `["A","B"]` {
		t.Fatalf("parsed %+v, %v", req, err)
	}

	pair := format.Canonical(callRequest(3, opPair, "step", []format.Value{format.MustInt(1), format.Null()}))
	if want := `{"args":["1","null"],"id":3,"name":"step","op":"pair"}`; string(pair) != want {
		t.Fatalf("pair request %s, want %s", pair, want)
	}
	if req, err = parseRequest(pair); err != nil || req.op != opPair || len(req.args) != 2 {
		t.Fatalf("parsed %+v, %v", req, err)
	}

	for _, body := range []string{
		``,
		`[]`,
		`{"id":1,"op":"load","source":"","needs":[]}  x`,
		`{"id":1,"needs":[],"op":"load"}`,
		`{"extra":1,"id":1,"needs":[],"op":"load","source":""}`,
		`{"id":0,"needs":[],"op":"load","source":""}`,
		`{"id":"1","needs":[],"op":"load","source":""}`,
		`{"id":1,"needs":[{"name":"1a","params":1}],"op":"load","source":""}`,
		`{"id":1,"needs":[{"name":"p","params":-1}],"op":"load","source":""}`,
		`{"id":1,"needs":[{"name":"p","params":1,"x":1}],"op":"load","source":""}`,
		`{"id":1,"needs":{},"op":"load","source":""}`,
		`{"args":[1],"id":2,"name":"p","op":"call"}`,
		`{"args":["[1,"],"id":2,"name":"p","op":"call"}`,
		`{"args":[],"id":2,"name":"","op":"call"}`,
		`{"id":2,"op":"run"}`,
		`{"id":2,"op":"probe","x":1}`,
	} {
		if _, err := parseRequest([]byte(body)); err == nil {
			t.Errorf("%s: taken", body)
		}
	}
}

func TestReplies(t *testing.T) {
	tests := []struct {
		reply format.Value
		want  string
	}{
		{loadReply(1, nil), `{"id":1,"loaded":true}`},
		{loadReply(1, &dialect.LoadError{Step: "parse", Line: 1, Column: 11, Message: "got ':', want ')'"}), `{"column":11,"id":1,"line":1,"message":"got ':', want ')'","step":"parse"}`},
		{loadReply(1, &dialect.LoadError{Step: "functions", Message: "the function run is missing"}), `{"column":null,"id":1,"line":null,"message":"the function run is missing","step":"functions"}`},
		{callReply(2, format.Outcome{Kind: format.OutcomeValue, Value: mustDecode(t, `["B","A"]`)}), `{"id":2,"kind":"value","value":"[\"B\",\"A\"]"}`},
		{callReply(2, format.Outcome{Kind: format.OutcomeError}), `{"id":2,"kind":"error"}`},
		{callReply(2, format.Outcome{Kind: format.OutcomeFault}), `{"id":2,"kind":"fault"}`},
		{callReply(2, format.Outcome{Kind: format.OutcomeLimit}), `{"id":2,"kind":"limit"}`},
		{pairReply(3, format.OutcomeValue, format.MustInt(2), format.MustString("on")), `{"first":"2","id":3,"kind":"value","second":"\"on\""}`},
		{pairReply(3, format.OutcomeLimit, format.Null(), format.Null()), `{"id":3,"kind":"limit"}`},
	}
	for _, tt := range tests {
		if got := string(format.Canonical(tt.reply)); got != tt.want {
			t.Errorf("reply %s, want %s", got, tt.want)
		}
	}
}

func TestLoadReplies(t *testing.T) {
	if lerr, err := parseLoadReply([]byte(`{"id":1,"loaded":true}`), 1); lerr != nil || err != nil {
		t.Fatalf("loaded: %v, %v", lerr, err)
	}
	lerr, err := parseLoadReply([]byte(`{"column":11,"id":1,"line":1,"message":"got ':', want ')'","step":"parse"}`), 1)
	if err != nil || lerr == nil || *lerr != (dialect.LoadError{Step: "parse", Line: 1, Column: 11, Message: "got ':', want ')'"}) {
		t.Fatalf("parse: %+v, %v", lerr, err)
	}
	lerr, err = parseLoadReply([]byte(`{"column":null,"id":1,"line":null,"message":"the function run is missing","step":"functions"}`), 1)
	if err != nil || lerr == nil || *lerr != (dialect.LoadError{Step: "functions", Message: "the function run is missing"}) {
		t.Fatalf("functions: %+v, %v", lerr, err)
	}
	long := strings.Repeat("m", 256)
	if _, err := parseLoadReply([]byte(`{"column":null,"id":1,"line":null,"message":"`+long+`","step":"run"}`), 1); err != nil {
		t.Fatalf("a message of 256 bytes: %v", err)
	}
	for _, body := range []string{
		`{"id":2,"loaded":true}`,
		`{"id":1,"loaded":false}`,
		`{"id":1,"loaded":true,"x":1}`,
		`{"id":1, "loaded":true}`,
		`{"column":1,"id":1,"line":1,"message":"m","step":"size"}`,
		`{"column":1,"id":1,"line":1,"message":"m","step":"text"}`,
		`{"column":1,"id":1,"line":1,"message":"m","step":"functions"}`,
		`{"column":null,"id":1,"line":1,"message":"m","step":"parse"}`,
		`{"column":0,"id":1,"line":0,"message":"m","step":"parse"}`,
		`{"column":1,"id":1,"line":1,"message":"\u00e9","step":"parse"}`,
		`{"column":1,"id":1,"line":1,"message":"a\nb","step":"parse"}`,
		`{"column":null,"id":1,"line":null,"message":"` + long + `m","step":"run"}`,
		`{"column":1,"id":1,"line":1,"step":"parse"}`,
		`{"id":1,"refused":"a worker loads one source"}`,
	} {
		if _, err := parseLoadReply([]byte(body), 1); err == nil {
			t.Errorf("%s: taken", body)
		}
	}
}

// pairOfSize gives a pair reply of exactly n bytes, for n from 42 bytes of
// frame and two empty strings up to 135,168: the second value is a string
// of 65,534 times a, and the first a string of a and backslashes.
func pairOfSize(t *testing.T, n int) (body, first, second string) {
	t.Helper()
	second = `"` + strings.Repeat("a", 65534) + `"`
	// The reply around the two fields has 42 bytes. The second field holds
	// 65,540 bytes. A first value of k letters and b backslashes has the
	// text 2 + k + 2b bytes and takes 6 + k + 4b bytes in its field.
	room := n - 42 - 65540
	b := (room - 65540) / 2
	k := 65534 - 2*b
	first = `"` + strings.Repeat("a", k) + strings.Repeat(`\\`, b) + `"`
	reply := pairReply(1, format.OutcomeValue, mustDecode(t, first), mustDecode(t, second))
	body = string(format.Canonical(reply))
	if len(body) != n || len(first) != 65536 {
		t.Fatalf("a pair reply of %d bytes with a first value of %d bytes, want %d and 65536", len(body), len(first), n)
	}
	return body, first, second
}

func TestCallReplies(t *testing.T) {
	const limit = 65536
	value65536 := `"` + strings.Repeat("a", 65534) + `"`
	deep32 := strings.Repeat("[", 32) + strings.Repeat("]", 32)
	taken := []struct {
		body, value string
		kind        format.OutcomeKind
	}{
		{`{"id":7,"kind":"value","value":"[\"B\",\"A\"]"}`, `["B","A"]`, format.OutcomeValue},
		{`{"id":7,"kind":"value","value":"null"}`, `null`, format.OutcomeValue},
		{string(format.Canonical(callReply(7, format.Outcome{Kind: format.OutcomeValue, Value: mustDecode(t, value65536)}))), value65536, format.OutcomeValue},
		{`{"id":7,"kind":"value","value":"` + deep32 + `"}`, deep32, format.OutcomeValue},
		{`{"id":7,"kind":"error"}`, "", format.OutcomeError},
		{`{"id":7,"kind":"fault"}`, "", format.OutcomeFault},
		{`{"id":7,"kind":"limit"}`, "", format.OutcomeLimit},
	}
	for _, tt := range taken {
		kind, value, err := parseCallReply([]byte(tt.body), 7, limit)
		if err != nil || kind != tt.kind || string(value) != tt.value {
			t.Errorf("%.80s: %v, %.40q, %v", tt.body, kind, value, err)
		}
	}
	value65537 := `"` + strings.Repeat("a", 65535) + `"`
	for _, body := range []string{
		`{"id":8,"kind":"value","value":"1"}`,
		`{"extra":1,"id":7,"kind":"value","value":"1"}`,
		`{"id":7,"id":7,"kind":"error"}`,
		`{"id":7,"kind":"value","value":"[1, 2]"}`,
		`{"id":7,"kind":"value","value":"[1,2] "}`,
		`{"id":7,"kind":"value","value":"{\"b\":1,\"a\":2}"}`,
		`{"id":7,"kind":"value","value":"1.0"}`,
		`{"id":7,"kind":"value","value":"` + strings.ReplaceAll(value65537, `"`, `\"`) + `"}`,
		`{"id":7,"kind":"value","value":"` + strings.Repeat("[", 33) + strings.Repeat("]", 33) + `"}`,
		`{"id":7,"kind":"error","value":"1"}`,
		`{"id":7,"kind":"value"}`,
		`{"id":7,"kind":"value","value":1}`,
		`{"id":7,"kind":"other"}`,
		`{"id":7, "kind":"error"}`,
		`{"kind":"error","id":7}`,
		`{"id":7,"kind":"error"}` + "\n",
		`{"first":"1","id":7,"kind":"value","second":"2"}`,
		``,
	} {
		if _, _, err := parseCallReply([]byte(body), 7, limit); err == nil {
			t.Errorf("%.80s: taken", body)
		}
	}
	// The limit of the value comes from the worker's limits.
	if _, _, err := parseCallReply([]byte(`{"id":7,"kind":"value","value":"123"}`), 7, 2); err == nil {
		t.Error("a value of 3 bytes taken under a limit of 2")
	}
}

func TestPairReplies(t *testing.T) {
	body, first, second := pairOfSize(t, 135168)
	kind, a, b, err := parsePairReply([]byte(body), 1, 65536)
	if err != nil || kind != format.OutcomeValue || string(a) != first || string(b) != second {
		t.Fatalf("a pair reply of 135,168 bytes: %v, %v", kind, err)
	}
	if kind, a, b, err := parsePairReply([]byte(`{"id":1,"kind":"fault"}`), 1, 65536); err != nil || kind != format.OutcomeFault || a != nil || b != nil {
		t.Fatalf("fault: %v, %q, %q, %v", kind, a, b, err)
	}
	for _, body := range []string{
		`{"first":"1","id":1,"kind":"value"}`,
		`{"first":"1","id":1,"kind":"error","second":"2"}`,
		`{"first":"1","id":1,"kind":"value","second":"[2, 3]"}`,
		`{"id":1,"kind":"value","value":"1"}`,
	} {
		if _, _, _, err := parsePairReply([]byte(body), 1, 65536); err == nil {
			t.Errorf("%s: taken", body)
		}
	}
}

func TestReplyFrames(t *testing.T) {
	frame := func(n uint32, body string) []byte {
		return append(binary.BigEndian.AppendUint32(nil, n), body...)
	}
	// A length above the largest reply is refused before the body is read.
	r := bytes.NewReader(frame(135169, strings.Repeat("x", 135169)))
	if _, err := readFrame(r, maxReplyBytes(65536)); err == nil {
		t.Fatal("a length of 135,169 taken")
	}
	if left := r.Len(); left != 135169 {
		t.Fatalf("%d bytes of the body were read", 135169-left)
	}
	body := strings.Repeat("x", 135168)
	got, err := readFrame(bytes.NewReader(frame(135168, body)), maxReplyBytes(65536))
	if err != nil || string(got) != body {
		t.Fatalf("a length of 135,168: %v", err)
	}
	if _, err := readFrame(bytes.NewReader(frame(10, "short")), 100); !errors.Is(err, errCutShort) {
		t.Fatalf("a body cut short: %v", err)
	}
	if _, err := readFrame(bytes.NewReader([]byte{0, 0}), 100); !errors.Is(err, errCutShort) {
		t.Fatalf("a length cut short: %v", err)
	}
	if maxReplyBytes(65536) != 135168 {
		t.Fatalf("the largest reply is %d bytes", maxReplyBytes(65536))
	}
}
