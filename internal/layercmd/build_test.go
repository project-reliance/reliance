package layercmd

import (
	"crypto/sha256"
	"encoding/hex"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"reliance/internal/format"
	"reliance/internal/layer"
	"reliance/internal/proto"
	"reliance/internal/wire"
)

// fakeService answers every request with reply and keeps what it got.
type fakeService struct {
	mu       sync.Mutex
	requests []format.Value
	reply    func(request format.Value) format.Value
}

func (s *fakeService) Handle(peer uint32, request format.Value) format.Value {
	s.mu.Lock()
	s.requests = append(s.requests, request)
	s.mu.Unlock()
	return s.reply(request)
}

func (s *fakeService) got() []format.Value {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]format.Value(nil), s.requests...)
}

// shortDir makes a directory with a short path, because the address of a
// local socket holds at most 107 bytes.
func shortDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "lc")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}

// serve runs the fake service on a new socket in dir. stop closes it and
// returns only when every connection has ended, so the requests that the
// service got are then final.
func serve(t *testing.T, dir string, s *fakeService) (socket string, stop func()) {
	t.Helper()
	socket = filepath.Join(dir, "s.sock")
	l, err := wire.Listen(socket, os.Getgid())
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- wire.Serve(l, s) }()
	var once sync.Once
	stop = func() {
		once.Do(func() {
			l.Close()
			<-done
		})
	}
	t.Cleanup(stop)
	return socket, stop
}

// writeTrust writes a trust file that names the socket and the service
// uid.
func writeTrust(t *testing.T, dir, socket string, service int) string {
	t.Helper()
	doc := `{"format":1,"type":"trust","store":"` + strings.Repeat("5", 64) + `","service":` + strconv.Itoa(service) +
		`,"group":` + strconv.Itoa(os.Getgid()) + `,"socket":"` + socket + `",
		"key":"ssh-ed25519 AAAA","namespace":"reliance-adopt-1","accounts":[]}`
	return writeFile(t, dir, "trust.json", doc)
}

func writeFile(t *testing.T, dir, name, content string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func mustReply(t *testing.T, reply any) format.Value {
	t.Helper()
	v, err := proto.EncodeReply(reply)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// expectResult checks the record byte for byte and the exit status.
func expectResult(t *testing.T, name string, got Result, record string, status int) {
	t.Helper()
	text := string(format.Canonical(got.Record))
	if text != record || got.Status != status {
		t.Fatalf("%s: status %d, record %s, want status %d, record %s; note %q", name, got.Status, text, status, record, got.Note)
	}
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

var (
	hashA = strings.Repeat("a", 64)
	hashB = strings.Repeat("b", 64)
	hashC = strings.Repeat("c", 64)
	hashD = strings.Repeat("d", 64)
	hashE = strings.Repeat("e", 64)
)

// release is the release of deploy/window@1 that the fake service gives.
var release = layer.Release{Project: "deploy", Task: "window", Revision: 1,
	Adoption: hashA, Receipt: hashB, Check: hashC, ArtifactTable: hashD}

const releaseText = `{"adoption":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",` +
	`"artifact_table":"dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd",` +
	`"check":"cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc","format":1,"project":"deploy",` +
	`"receipt":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","revision":1,"task":"window","type":"release"}`

const source = "def run(x):\n    return x\n"

// The accept request holds the SHA-256 of the file's bytes and nothing of
// the bytes themselves. The success record is the release hash and the
// release document.
func TestAcceptSendsTheHashAndPrintsTheRelease(t *testing.T) {
	dir := shortDir(t)
	doc := release.Document()
	if string(format.Canonical(doc)) != releaseText {
		t.Fatalf("the release of the test is %s", format.Canonical(doc))
	}
	relHash := sha256Hex(releaseText)
	s := &fakeService{reply: func(format.Value) format.Value {
		return mustReply(t, proto.AcceptReply{Release: relHash, Document: doc})
	}}
	socket, stop := serve(t, dir, s)
	trust := writeTrust(t, dir, socket, os.Getuid())
	src := writeFile(t, dir, "run.star", source)

	got := Accept(trust, "deploy", "window", 1, src)
	expectResult(t, "accept", got, `{"document":`+releaseText+`,"release":"`+relHash+`"}`, StatusDone)

	stop()
	requests := s.got()
	if len(requests) != 1 {
		t.Fatalf("the service got %d requests", len(requests))
	}
	want := `{"format":1,"op":"accept","project":"deploy","revision":1,"source":"` + sha256Hex(source) + `","task":"window","type":"request"}`
	if text := string(format.Canonical(requests[0])); text != want {
		t.Fatalf("request %s, want %s", text, want)
	}
	f, err := format.ReadDocument(requests[0], "request", "op", "project", "task", "revision", "source")
	if err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]string{"op": "accept", "project": "deploy", "task": "window", "source": sha256Hex(source)} {
		if got, err := f.String(key); err != nil || got != want {
			t.Fatalf("field %s: %q, %v", key, got, err)
		}
	}
	if n, err := f.Int("revision"); err != nil || n != 1 {
		t.Fatalf("field revision: %d, %v", n, err)
	}
}

// The call request holds the release and the value of the file in
// canonical form. Every outcome is a success, the value false too.
func TestCallSendsTheInputAndPrintsTheOutcome(t *testing.T) {
	const inputText = `{"a":true,"b":[1,"x"]}`
	inputHash := sha256Hex(inputText)
	tests := []struct {
		name    string
		outcome format.Outcome
		text    string
	}{
		{"the value false", format.Outcome{Kind: format.OutcomeValue, Value: format.Bool(false)}, `{"kind":"value","value":false}`},
		{"a number", format.Outcome{Kind: format.OutcomeValue, Value: format.MustInt(7)}, `{"kind":"value","value":7}`},
		{"an error", format.Outcome{Kind: format.OutcomeError}, `{"kind":"error"}`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir := shortDir(t)
			s := &fakeService{reply: func(format.Value) format.Value {
				return mustReply(t, proto.CallReply{Outcome: tc.outcome, Case: 3, Revision: 1,
					InputHash: inputHash, OutcomeHash: sha256Hex(tc.text)})
			}}
			socket, stop := serve(t, dir, s)
			trust := writeTrust(t, dir, socket, os.Getuid())
			input := writeFile(t, dir, "input.json", " {\"b\": [1, \"x\"],\n \"a\": true} \n")

			got := Call(trust, hashE, input)
			want := `{"case":3,"input_hash":"` + inputHash + `","outcome":` + tc.text + `,"outcome_hash":"` + sha256Hex(tc.text) +
				`","release":"` + hashE + `","revision":1}`
			expectResult(t, "call", got, want, StatusDone)

			stop()
			requests := s.got()
			if len(requests) != 1 {
				t.Fatalf("the service got %d requests", len(requests))
			}
			wantRequest := `{"format":1,"input":` + inputText + `,"op":"call","release":"` + hashE + `","type":"request"}`
			if text := string(format.Canonical(requests[0])); text != wantRequest {
				t.Fatalf("request %s, want %s", text, wantRequest)
			}
		})
	}
}

// A refusal of the service is the record "refused" with its reason and
// exit status 1. The detail stays on standard error.
func TestRefusalGivesStatus1(t *testing.T) {
	dir := shortDir(t)
	detail := "the bytes have no receipt"
	s := &fakeService{reply: func(format.Value) format.Value {
		return mustReply(t, proto.Refusal{Reason: "no receipt for these bytes", Detail: &detail})
	}}
	socket, _ := serve(t, dir, s)
	trust := writeTrust(t, dir, socket, os.Getuid())
	src := writeFile(t, dir, "run.star", source)
	input := writeFile(t, dir, "input.json", `1`)

	expectResult(t, "accept", Accept(trust, "deploy", "window", 1, src),
		`{"problem":"refused","refusal":"no receipt for these bytes"}`, StatusRefused)
	expectResult(t, "call", Call(trust, hashE, input),
		`{"problem":"refused","refusal":"no receipt for these bytes"}`, StatusRefused)
}

// A socket held by another account than the trust file's service gives
// "wrong server", and the client sends nothing.
func TestWrongServerSendsNothing(t *testing.T) {
	dir := shortDir(t)
	s := &fakeService{reply: func(format.Value) format.Value {
		return mustReply(t, proto.Refusal{Reason: "unknown caller"})
	}}
	socket, stop := serve(t, dir, s)
	other := os.Getuid() + 1
	trust := writeTrust(t, dir, socket, other)
	src := writeFile(t, dir, "run.star", source)
	input := writeFile(t, dir, "input.json", `1`)

	expectResult(t, "accept", Accept(trust, "deploy", "window", 1, src), `{"problem":"wrong server"}`, StatusMachine)
	expectResult(t, "call", Call(trust, hashE, input), `{"problem":"wrong server"}`, StatusMachine)
	stop()
	if n := len(s.got()); n != 0 {
		t.Fatalf("the service got %d requests", n)
	}
}

// setExchangeTime makes the deadline of an exchange shorter for one test.
func setExchangeTime(t *testing.T, d time.Duration) {
	t.Helper()
	old := exchangeTime
	exchangeTime = d
	t.Cleanup(func() { exchangeTime = old })
}

// A server that starts a reply and never ends it gives "service
// unavailable" when the deadline passes, not later.
func TestUnfinishedReplyIsUnavailableAtTheDeadline(t *testing.T) {
	const deadline = 300 * time.Millisecond
	setExchangeTime(t, deadline)
	dir := shortDir(t)
	socket := filepath.Join(dir, "s.sock")
	l, err := wire.Listen(socket, os.Getgid())
	if err != nil {
		t.Fatal(err)
	}
	release := make(chan struct{})
	var wg sync.WaitGroup
	t.Cleanup(func() {
		close(release)
		l.Close()
		wg.Wait()
	})
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			wg.Add(1)
			go func(c net.Conn) {
				defer wg.Done()
				defer c.Close()
				c.Write([]byte(`{"format":1,"ok":true,`))
				<-release
			}(c)
		}
	}()
	trust := writeTrust(t, dir, socket, os.Getuid())
	src := writeFile(t, dir, "run.star", source)
	input := writeFile(t, dir, "input.json", `1`)

	for name, run := range map[string]func() Result{
		"accept": func() Result { return Accept(trust, "deploy", "window", 1, src) },
		"call":   func() Result { return Call(trust, hashE, input) },
	} {
		start := time.Now()
		got := run()
		took := time.Since(start)
		expectResult(t, name, got, `{"problem":"service unavailable"}`, StatusMachine)
		if took < deadline || took > deadline+5*time.Second {
			t.Fatalf("%s: the client gave up after %v, the deadline is %v", name, took, deadline)
		}
	}
}

// No socket at the path of the trust file is "service unavailable".
func TestNoServiceIsUnavailable(t *testing.T) {
	dir := shortDir(t)
	trust := writeTrust(t, dir, filepath.Join(dir, "none.sock"), os.Getuid())
	src := writeFile(t, dir, "run.star", source)
	input := writeFile(t, dir, "input.json", `1`)
	expectResult(t, "accept", Accept(trust, "deploy", "window", 1, src), `{"problem":"service unavailable"}`, StatusMachine)
	expectResult(t, "call", Call(trust, hashE, input), `{"problem":"service unavailable"}`, StatusMachine)
}

// A reply that is not a reply document of the op, or that answers another
// question than the one asked, is "reply invalid". It is never printed as
// a success.
func TestReplyThatDoesNotReadIsInvalid(t *testing.T) {
	doc := release.Document()
	relHash := format.Hash(doc)
	other := release
	other.Task = "other"
	otherDoc := other.Document()
	second := release
	second.Revision = 2
	secondDoc := second.Document()
	f := func(key string, v format.Value) format.Field { return format.Field{Key: key, Value: v} }
	okReply := func(fields ...format.Field) format.Value {
		return format.MustRecord(append(fields, f("format", format.MustInt(1)), f("type", format.MustString("reply")), f("ok", format.Bool(true)))...)
	}
	input := format.MustInt(1)
	outcome := format.Outcome{Kind: format.OutcomeValue, Value: format.Bool(true)}
	callReply := func(inputHash, outcomeHash string) format.Value {
		return okReply(f("outcome", outcome.Record()), f("case", format.MustInt(0)), f("revision", format.MustInt(1)),
			f("input_hash", format.MustString(inputHash)), f("outcome_hash", format.MustString(outcomeHash)))
	}
	tests := []struct {
		name  string
		op    string
		reply format.Value
	}{
		{"a request document", "accept", format.MustRecord(f("format", format.MustInt(1)), f("type", format.MustString("request")), f("op", format.MustString("accept")))},
		{"a reply without ok", "accept", format.MustRecord(f("format", format.MustInt(1)), f("type", format.MustString("reply")))},
		{"an accept reply without the document", "accept", okReply(f("release", format.MustString(relHash)))},
		{"an accept reply with an extra field", "accept", okReply(f("release", format.MustString(relHash)), f("document", doc), f("head", format.MustString(hashA)))},
		{"a release that is not the hash of the document", "accept", okReply(f("release", format.MustString(hashA)), f("document", doc))},
		{"the release of another task", "accept", okReply(f("release", format.MustString(format.Hash(otherDoc))), f("document", otherDoc))},
		{"the release of another revision", "accept", okReply(f("release", format.MustString(format.Hash(secondDoc))), f("document", secondDoc))},
		{"a call reply for an accept", "accept", callReply(format.Hash(input), format.Hash(outcome.Record()))},
		{"an accept reply for a call", "call", okReply(f("release", format.MustString(relHash)), f("document", doc))},
		{"an outcome hash that does not match", "call", callReply(format.Hash(input), hashA)},
		{"the hash of another input", "call", callReply(hashA, format.Hash(outcome.Record()))},
		{"a refusal without a reason", "call", format.MustRecord(f("format", format.MustInt(1)), f("type", format.MustString("reply")), f("ok", format.Bool(false)), f("refusal", format.MustString("")), f("detail", format.Null()))},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir := shortDir(t)
			s := &fakeService{reply: func(format.Value) format.Value { return tc.reply }}
			socket, _ := serve(t, dir, s)
			trust := writeTrust(t, dir, socket, os.Getuid())
			var got Result
			if tc.op == "accept" {
				got = Accept(trust, "deploy", "window", 1, writeFile(t, dir, "run.star", source))
			} else {
				got = Call(trust, hashE, writeFile(t, dir, "input.json", "1"))
			}
			expectResult(t, tc.op, got, `{"problem":"reply invalid"}`, StatusMachine)
		})
	}
}

// A trust file that does not read stops the command before it connects.
func TestTrustFileThatDoesNotRead(t *testing.T) {
	dir := shortDir(t)
	s := &fakeService{reply: func(format.Value) format.Value { return mustReply(t, proto.Refusal{Reason: "x"}) }}
	socket, stop := serve(t, dir, s)
	good := readText(t, writeTrust(t, dir, socket, os.Getuid()))
	src := writeFile(t, dir, "run.star", source)
	input := writeFile(t, dir, "input.json", `1`)
	for name, content := range map[string]string{
		"not a document":     "trust",
		"another type":       strings.Replace(good, `"type":"trust"`, `"type":"profile"`, 1),
		"an extra field":     strings.Replace(good, `"type":"trust"`, `"type":"trust","extra":1`, 1),
		"a relative socket":  strings.Replace(good, `"socket":"`+socket+`"`, `"socket":"s.sock"`, 1),
		"a negative service": strings.Replace(good, `"service":`+strconv.Itoa(os.Getuid()), `"service":-1`, 1),
	} {
		path := writeFile(t, dir, "bad.json", content)
		expectResult(t, name, Accept(path, "deploy", "window", 1, src), `{"problem":"trust file invalid"}`, StatusMachine)
		expectResult(t, name, Call(path, hashE, input), `{"problem":"trust file invalid"}`, StatusMachine)
	}
	missing := filepath.Join(dir, "missing.json")
	expectResult(t, "missing", Accept(missing, "deploy", "window", 1, src), `{"problem":"trust file invalid"}`, StatusMachine)
	stop()
	if n := len(s.got()); n != 0 {
		t.Fatalf("the service got %d requests", n)
	}
}

// An input file that cannot be used, or a value file that does not read,
// stops the command before it connects (docs/interface.md section 9.2).
func TestInputFiles(t *testing.T) {
	dir := shortDir(t)
	s := &fakeService{reply: func(format.Value) format.Value { return mustReply(t, proto.Refusal{Reason: "x"}) }}
	socket, stop := serve(t, dir, s)
	trust := writeTrust(t, dir, socket, os.Getuid())
	cannot := func(option string) string {
		return `{"option":"` + option + `","problem":"input file cannot be used"}`
	}
	expectResult(t, "accept missing", Accept(trust, "deploy", "window", 1, filepath.Join(dir, "none")), cannot("--source"), StatusInput)
	expectResult(t, "accept directory", Accept(trust, "deploy", "window", 1, dir), cannot("--source"), StatusInput)
	expectResult(t, "call missing", Call(trust, hashE, filepath.Join(dir, "none")), cannot("--input"), StatusInput)
	expectResult(t, "call directory", Call(trust, hashE, dir), cannot("--input"), StatusInput)
	big := writeFile(t, dir, "big.json", `"`+strings.Repeat("x", wire.MaxRequest)+`"`)
	expectResult(t, "call too large", Call(trust, hashE, big), cannot("--input"), StatusInput)
	invalid := `{"option":"--input","problem":"document is not valid"}`
	for _, content := range []string{"", "1 2", "{\"a\":1,\"a\":2}", "\xff", "nul"} {
		expectResult(t, "call "+strconv.Quote(content), Call(trust, hashE, writeFile(t, dir, "bad.json", content)), invalid, StatusInput)
	}
	stop()
	if n := len(s.got()); n != 0 {
		t.Fatalf("the service got %d requests", n)
	}
}

func readText(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}
