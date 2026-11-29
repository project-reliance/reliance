package console

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"reliance/internal/format"
	"reliance/internal/proto"
	"reliance/internal/wire"
)

// step is one exchange of a script: the op the fake expects, a check of
// the decoded request, and the reply. A reply is a reply of package proto,
// a proto.Refusal, or a format.Value sent as it stands.
type step struct {
	op    string
	check func(t *testing.T, req any)
	reply any
}

// fake is a service that answers each request with the next step of its
// script and keeps every request it got.
type fake struct {
	t     *testing.T
	mu    sync.Mutex
	steps []step
	got   []format.Value
}

func (f *fake) Handle(peer uint32, request format.Value) format.Value {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.got = append(f.got, request)
	n := len(f.got) - 1
	if n >= len(f.steps) {
		f.t.Errorf("request %d is past the end of the script: %s", n, format.Canonical(request))
		return wire.Refusal("unknown operation", nil)
	}
	s := f.steps[n]
	op, req, err := proto.DecodeRequest(request, 65536)
	if err != nil || op != s.op {
		f.t.Errorf("request %d: %s (%v), want the op %s", n, format.Canonical(request), err, s.op)
		return wire.Refusal("request invalid", nil)
	}
	if s.check != nil {
		s.check(f.t, req)
	}
	if v, isValue := s.reply.(format.Value); isValue {
		return v
	}
	v, err := proto.EncodeReply(s.reply)
	if err != nil {
		f.t.Errorf("request %d: the reply of the script does not encode: %v", n, err)
		return wire.Refusal("machine failure", nil)
	}
	return v
}

// requests gives the number of requests the fake got.
func (f *fake) requests() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.got)
}

// listen starts the fake on a new socket with a short path, because a
// socket path has room for only 107 bytes, and gives the path.
func listen(t *testing.T, steps []step) (*fake, string) {
	t.Helper()
	dir, err := os.MkdirTemp("", "console")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	path := filepath.Join(dir, "s.sock")
	l, err := wire.Listen(path, os.Getgid())
	if err != nil {
		t.Fatal(err)
	}
	f := &fake{t: t, steps: steps}
	done := make(chan error, 1)
	go func() { done <- wire.Serve(l, f) }()
	t.Cleanup(func() {
		l.Close()
		<-done
	})
	return f, path
}

// clientFor gives a client of the socket that expects the server uid.
func clientFor(t *testing.T, path string, uid uint32) Client {
	return func(request format.Value, deadline time.Duration) (format.Value, error) {
		if deadline != 30*time.Second {
			t.Errorf("a deadline of %v, want 30s", deadline)
		}
		return wire.Call(path, uid, request, deadline)
	}
}

// serve starts the fake and gives a client of it.
func serve(t *testing.T, steps []step) (*fake, Client) {
	f, path := listen(t, steps)
	return f, clientFor(t, path, uint32(os.Getuid()))
}

const (
	keyPath       = "/home/maintainer/.ssh/id_ed25519"
	fakeSignature = "-----BEGIN SSH SIGNATURE-----\nU1NIU0lH\n-----END SSH SIGNATURE-----\n"
)

var (
	storeID       = strings.Repeat("5", 64)
	agreementHash = strings.Repeat("a", 64)
	scopeHash     = strings.Repeat("3", 64)
	challengeHex  = strings.Repeat("c", 64)
	outFalse      = format.Outcome{Kind: format.OutcomeValue, Value: format.Bool(false)}
	outTrue       = format.Outcome{Kind: format.OutcomeValue, Value: format.Bool(true)}
	outError      = format.Outcome{Kind: format.OutcomeError}
)

func head(n int) string { return fmt.Sprintf("%064x", n) }

func str(s string) format.Value { return format.MustString(s) }

func deployInput(day string, freeze bool, role, time string) format.Value {
	return format.MustRecord(
		format.Field{Key: "day", Value: str(day)},
		format.Field{Key: "freeze", Value: format.Bool(freeze)},
		format.Field{Key: "role", Value: str(role)},
		format.Field{Key: "time", Value: str(time)},
	)
}

const deployRequest = "Engineers can deploy from 9 to 5 on weekdays, unless there is a release freeze. Admins can deploy at any time."

// agreementSource gives a candidate's agreement source document.
func agreementSource(notes, statement string) format.Value {
	clause := format.MustRecord(
		format.Field{Key: "about", Value: str("value")},
		format.Field{Key: "name", Value: str("matches the reading")},
		format.Field{Key: "predicate", Value: str("matches_reading")},
		format.Field{Key: "statement", Value: str(statement)},
	)
	return format.MustRecord(
		format.Field{Key: "clauses", Value: format.List([]format.Value{clause})},
		format.Field{Key: "format", Value: format.MustInt(1)},
		format.Field{Key: "module", Value: str(strings.Repeat("b", 64))},
		format.Field{Key: "notes", Value: str(notes)},
		format.Field{Key: "request", Value: str(deployRequest)},
		format.Field{Key: "scope", Value: str(scopeHash)},
		format.Field{Key: "type", Value: str("agreement-source")},
	)
}

// candidates gives the four readings of the deploy window example; alive
// lists the numbers of the candidates still alive.
func candidates(alive ...int) []proto.ReviewCandidate {
	var cands []proto.ReviewCandidate
	for k := 1; k <= 4; k++ {
		isAlive := false
		for _, a := range alive {
			isAlive = isAlive || a == k
		}
		src := agreementSource(fmt.Sprintf("Reading %d of 4.", k), "Admins may deploy at any time.")
		cands = append(cands, proto.ReviewCandidate{Number: k, Source: src, Alive: isAlive})
	}
	return cands
}

func openReview(h int, relayed []proto.Relayed, q *proto.Question, alive ...int) proto.ReviewReply {
	if relayed == nil {
		relayed = []proto.Relayed{}
	}
	return proto.ReviewReply{Head: head(h), State: "open", Request: deployRequest, Candidates: candidates(alive...), Relayed: relayed, Question: q}
}

// question1 is case 82: an engineer on Monday, no freeze, at 17:00.
var question1 = &proto.Question{Case: 82, Input: deployInput("Mon", false, "engineer", "17:00"), Options: []proto.Option{
	{Outcomes: []format.Outcome{outFalse}, Candidates: []int{1, 2}},
	{Outcomes: []format.Outcome{outTrue}, Candidates: []int{3, 4}},
}}

// question2 is case 144: an admin on Monday, during a freeze, at 00:00.
var question2 = &proto.Question{Case: 144, Input: deployInput("Mon", true, "admin", "00:00"), Options: []proto.Option{
	{Outcomes: []format.Outcome{outTrue}, Candidates: []int{1}},
	{Outcomes: []format.Outcome{outFalse}, Candidates: []int{2}},
}}

const coverageLine = "2016 of 2016 cases can be called, 0 are open and will be refused"

func printout(freeze int, statement string) *proto.Printout {
	uid := uint32(2001)
	return &proto.Printout{
		Store: storeID, Agreement: agreementHash, FreezeEntry: head(freeze), Scope: scopeHash, ScopeCases: 2016,
		Coverage: coverageLine,
		Clauses: []proto.PrintClause{{Name: "matches the reading", Statement: statement, Rows: []proto.Row{
			{Case: 0, Input: deployInput("Mon", false, "admin", "00:00"), Allowed: []format.Outcome{outTrue}},
			{Case: 1, Input: deployInput("Mon", false, "admin", "00:30"), Allowed: []format.Outcome{outTrue}},
			{Case: 2, Input: deployInput("Mon", false, "admin", "01:00"), Allowed: []format.Outcome{outTrue}},
			{Case: 3, Input: deployInput("Mon", false, "admin", "01:30"), Allowed: []format.Outcome{outTrue}},
			{Case: 4, Input: deployInput("Mon", false, "admin", "02:00"), Allowed: []format.Outcome{outTrue}},
		}}},
		Decisions: []proto.PrintDecision{
			{Seq: 0, Kind: "accept", Case: 0, Outcome: &outTrue, RelayedBy: &uid},
			{Seq: 1, Kind: "accept", Case: 82, Outcome: &outFalse},
			{Seq: 2, Kind: "reject", Case: 82, Outcome: &outTrue},
			{Seq: 3, Kind: "accept", Case: 144, Outcome: &outFalse},
			{Seq: 4, Kind: "reject", Case: 144, Outcome: &outTrue},
		},
	}
}

func frozenReview(h int, statement string) proto.ReviewReply {
	return proto.ReviewReply{Head: head(h), State: "frozen", Request: deployRequest, Candidates: candidates(2), Relayed: []proto.Relayed{}, Printout: printout(h, statement)}
}

const reading2 = "A freeze stops admins too, and engineers may deploy Monday to Friday from 09:00 up to but not including 17:00."

// statementFields gives the fields of the adoption statement for the
// frozen draft whose freeze entry is head(h).
func statementFields(h int) map[string]format.Value {
	return map[string]format.Value{
		"format": str("reliance-adoption-1"), "store": str(storeID), "project": str("deploy"), "task": str("window"),
		"revision": format.MustInt(1), "agreement": str(agreementHash), "frozen": str(head(h)), "challenge": str(challengeHex),
	}
}

func statement(fields map[string]format.Value) []byte {
	var list []format.Field
	for k, v := range fields {
		list = append(list, format.Field{Key: k, Value: v})
	}
	return format.Canonical(format.MustRecord(list...))
}

// signer is a fake signer that keeps what it was asked to sign.
type signer struct {
	calls     int
	statement []byte
	key       string
}

func (s *signer) sign(statement []byte, key string) (string, error) {
	s.calls++
	s.statement, s.key = statement, key
	return fakeSignature, nil
}

func run(input string, call Client, sign Signer) (string, int) {
	var out bytes.Buffer
	status := Run("deploy", "window", keyPath, strings.NewReader(input), &out, call, sign)
	return out.String(), status
}

func checkReview(t *testing.T, req any) {
	r := req.(proto.Review)
	if r.Project != "deploy" || r.Task != "window" {
		t.Errorf("review %+v", r)
	}
}

func sameOutcomes(a, b []format.Outcome) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !format.Equal(a[i].Record(), b[i].Record()) {
			return false
		}
	}
	return true
}

// checkDecide gives a check that the request is decide with exactly these
// fields.
func checkDecide(expects string, c int, chosen []format.Outcome, later bool, confirms *int) func(*testing.T, any) {
	return func(t *testing.T, req any) {
		d := req.(proto.Decide)
		confirmsOK := (d.Confirms == nil) == (confirms == nil) && (confirms == nil || *d.Confirms == *confirms)
		if d.Project != "deploy" || d.Task != "window" || d.Expects != expects || d.Case != c ||
			d.Later != later || !sameOutcomes(d.Chosen, chosen) || !confirmsOK {
			t.Errorf("decide %+v, want expects %s, case %d, chosen %v, later %v, confirms %v", d, expects, c, chosen, later, confirms)
		}
	}
}

func intp(n int) *int { return &n }

// The deploy window story: confirm one relayed answer, answer question 1
// with option 1 and question 2 with option 2, freeze, and adopt.
func TestDeployWindowStory(t *testing.T) {
	relayed := []proto.Relayed{{Seq: 5, Account: 2001, Case: 0, Input: deployInput("Mon", false, "admin", "00:00"), Chosen: []format.Outcome{outTrue}}}
	steps := []step{
		{"review", checkReview, openReview(1, relayed, question1, 1, 2, 3, 4)},
		{"decide", checkDecide(head(1), 0, []format.Outcome{outTrue}, false, intp(5)), proto.HeadReply{Head: head(2)}},
		{"review", checkReview, openReview(2, nil, question1, 1, 2, 3, 4)},
		{"decide", checkDecide(head(2), 82, []format.Outcome{outFalse}, false, nil), proto.HeadReply{Head: head(3)}},
		{"review", checkReview, openReview(3, nil, question2, 1, 2)},
		{"decide", checkDecide(head(3), 144, []format.Outcome{outFalse}, false, nil), proto.HeadReply{Head: head(4)}},
		{"review", checkReview, openReview(4, nil, nil, 2)},
		{"freeze", func(t *testing.T, req any) {
			if r := req.(proto.Freeze); r.Project != "deploy" || r.Task != "window" || r.Expects != head(4) {
				t.Errorf("freeze %+v", r)
			}
		}, proto.HeadReply{Head: head(5)}},
		{"review", checkReview, frozenReview(5, reading2)},
		{"challenge", func(t *testing.T, req any) {
			if r := req.(proto.Challenge); r.Project != "deploy" || r.Task != "window" || r.Expects != head(5) || r.Agreement != agreementHash {
				t.Errorf("challenge %+v", r)
			}
		}, proto.ChallengeReply{Head: head(5), Statement: statement(statementFields(5))}},
		{"adopt", func(t *testing.T, req any) {
			r := req.(proto.Adopt)
			if r.Project != "deploy" || r.Task != "window" || r.Expects != head(5) || r.Challenge != challengeHex || r.Signature != fakeSignature {
				t.Errorf("adopt %+v", r)
			}
		}, proto.HeadReply{Head: head(6)}},
	}
	f, call := serve(t, steps)
	s := &signer{}
	out, status := run("confirm\n1\n2\nfreeze\nadopt\n", call, s.sign)
	if status != 0 {
		t.Fatalf("status %d, output:\n%s", status, out)
	}
	if f.requests() != len(steps) {
		t.Fatalf("%d requests, want %d; output:\n%s", f.requests(), len(steps), out)
	}
	if s.calls != 1 || !bytes.Equal(s.statement, statement(statementFields(5))) || s.key != keyPath {
		t.Fatalf("signer: %d calls, statement %s, key %q", s.calls, s.statement, s.key)
	}
	for _, want := range []string{
		"Relayed answer 5 from uid 2001: case 0",
		`  input: {"day":"Mon","freeze":false,"role":"admin","time":"00:00"}`,
		"  chosen: true",
		"Question: case 82",
		"  1: false (candidates 1, 2)",
		"  2: true (candidates 3, 4)",
		"Question: case 144",
		"No question is left.",
		"Store: " + storeID,
		"Agreement: " + agreementHash,
		"Freeze entry: " + head(5),
		"Scope: " + scopeHash + " with 2016 cases",
		"Coverage: " + coverageLine,
		"Clause 1: [model text] matches the reading",
		// Each text longer than one line goes on in lines of its own.
		"\n  Statement: [model text] A freeze stops admins too, and engineers may deploy \n" +
			"  [model text] Monday to Friday from 09:00 up to but not including 17:00.\n",
		`  case 4: input {"day":"Mon","freeze":false,"role":"admin","time":"02:00"} allows true`,
		"  0: accept true for case 0, relayed by uid 2001",
		"  4: reject true for case 144\n",
		"Adopted.",
		"\nRequest: [model text] Engineers can deploy from 9 to 5 on weekdays, unless the\n" +
			"[model text] re is a release freeze. Admins can deploy at any time.\n",
		"Candidate 2, alive: [model text] Reading 2 of 4.\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the output has no %q", want)
		}
	}
	if t.Failed() {
		t.Logf("output:\n%s", out)
	}
}

// A statement that differs from the printout in any field stops the
// console with status 1, before anything is signed.
func TestStatementMustMatchThePrintout(t *testing.T) {
	tests := []struct {
		name  string
		field string
		value format.Value
		want  string
	}{
		{"another agreement", "agreement", str(strings.Repeat("e", 64)), "agreement"},
		{"another store", "store", str(strings.Repeat("6", 64)), "store"},
		{"another project", "project", str("other"), "project"},
		{"another task", "task", str("other"), "task"},
		{"revision 2", "revision", format.MustInt(2), "revision"},
		{"another freeze entry", "frozen", str(head(9)), "frozen"},
		{"another format", "format", str("reliance-adoption-2"), "format"},
		{"a short challenge", "challenge", str("abc"), "challenge"},
		{"an extra field", "extra", str("x"), "extra"},
	}
	for _, tc := range tests {
		fields := statementFields(5)
		fields[tc.field] = tc.value
		steps := []step{
			{"review", checkReview, frozenReview(5, reading2)},
			{"challenge", nil, proto.ChallengeReply{Head: head(5), Statement: statement(fields)}},
		}
		f, call := serve(t, steps)
		s := &signer{}
		out, status := run("adopt\n", call, s.sign)
		if status != 1 || s.calls != 0 || f.requests() != 2 {
			t.Fatalf("%s: status %d, %d signatures, %d requests; output:\n%s", tc.name, status, s.calls, f.requests(), out)
		}
		if !strings.Contains(out, "The statement differs from the printout") || !strings.Contains(out, "  "+tc.want+":") || !strings.Contains(out, "Nothing was signed.") {
			t.Fatalf("%s: output:\n%s", tc.name, out)
		}
	}
}

func TestStatementNotCanonical(t *testing.T) {
	text := strings.Replace(string(statement(statementFields(5))), ",", ", ", 1)
	steps := []step{
		{"review", nil, frozenReview(5, reading2)},
		{"challenge", nil, proto.ChallengeReply{Head: head(5), Statement: []byte(text)}},
	}
	_, call := serve(t, steps)
	s := &signer{}
	out, status := run("adopt\n", call, s.sign)
	if status != 1 || s.calls != 0 || !strings.Contains(out, "not canonical") {
		t.Fatalf("status %d, %d signatures; output:\n%s", status, s.calls, out)
	}
}

// A refusal of stale state leads to a new review.
func TestStaleStateReviewsAgain(t *testing.T) {
	steps := []step{
		{"review", checkReview, openReview(2, nil, question1, 1, 2, 3, 4)},
		{"decide", checkDecide(head(2), 82, []format.Outcome{outFalse}, false, nil), proto.Refusal{Reason: "stale state"}},
		{"review", checkReview, openReview(3, nil, question2, 1, 2)},
		{"decide", checkDecide(head(3), 144, nil, true, nil), proto.HeadReply{Head: head(4)}},
		{"review", checkReview, openReview(4, nil, nil, 2)},
	}
	f, call := serve(t, steps)
	out, status := run("1\nlater\nquit\n", call, (&signer{}).sign)
	if status != 0 || f.requests() != len(steps) {
		t.Fatalf("status %d, %d requests; output:\n%s", status, f.requests(), out)
	}
	if !strings.Contains(out, "Refused: stale state. The draft changed; reviewing again.") {
		t.Fatalf("output:\n%s", out)
	}
}

// Other refusals are printed with their reason and detail, and the console
// reviews again.
func TestRefusalReviewsAgain(t *testing.T) {
	detail := "the challenge expired\x1b[2J"
	steps := []step{
		{"review", nil, frozenReview(5, reading2)},
		{"challenge", nil, proto.ChallengeReply{Head: head(5), Statement: statement(statementFields(5))}},
		{"adopt", nil, proto.Refusal{Reason: "challenge invalid", Detail: &detail}},
		{"review", nil, frozenReview(5, reading2)},
		{"reopen", func(t *testing.T, req any) {
			if r := req.(proto.Reopen); r.Expects != head(5) {
				t.Errorf("reopen %+v", r)
			}
		}, proto.HeadReply{Head: head(6)}},
		{"review", nil, openReview(6, nil, nil, 2)},
	}
	f, call := serve(t, steps)
	out, status := run("adopt\nreopen\nquit\n", call, (&signer{}).sign)
	if status != 0 || f.requests() != len(steps) {
		t.Fatalf("status %d, %d requests; output:\n%s", status, f.requests(), out)
	}
	if !strings.Contains(out, `Refused: challenge invalid (the challenge expired\x1b[2J)`) || strings.Contains(out, "\x1b") {
		t.Fatalf("output:\n%s", out)
	}
}

// The prompt and the sentence of an answer with more than one outcome.
const (
	questionPrompt = "Answer with one option number, or later, or quit: "
	oneOutcome     = "This stage allows one outcome per case. Choose one option with one outcome, or later."
)

// An answer names one option with one outcome, because a case with more
// than one allowed outcome cannot be adopted in this stage. An answer that
// names two options, or one option with two outcomes, is asked again and
// nothing is sent; one option with one outcome is sent. An answer that does
// not read is asked again, and a relayed answer can be skipped.
func TestOneOptionWithOneOutcome(t *testing.T) {
	q := &proto.Question{Case: 9, Input: format.MustInt(9), Options: []proto.Option{
		{Outcomes: []format.Outcome{outFalse}, Candidates: []int{1}},
		{Outcomes: []format.Outcome{outTrue}, Candidates: []int{2}},
		{Outcomes: []format.Outcome{outFalse, outError}, Candidates: []int{3}},
		{Outcomes: []format.Outcome{}, Candidates: []int{4}},
	}}
	relayed := []proto.Relayed{{Seq: 3, Account: 2002, Case: 9, Input: format.MustInt(9), Later: true}}
	steps := []step{
		{"review", nil, openReview(7, relayed, q, 1, 2, 3, 4)},
		{"decide", checkDecide(head(7), 9, []format.Outcome{outFalse}, false, nil), proto.HeadReply{Head: head(8)}},
		{"review", nil, openReview(8, relayed, q, 1, 2, 3, 4)},
		{"decide", checkDecide(head(8), 9, nil, true, intp(3)), proto.HeadReply{Head: head(9)}},
		{"review", nil, openReview(9, nil, nil, 1)},
	}
	f, call := serve(t, steps)
	out, status := run("skip\n7\n0\n1,x\n1,1\n\n1,2\n3\n4\n1\nconfirm\nquit\n", call, (&signer{}).sign)
	if status != 0 || f.requests() != len(steps) {
		t.Fatalf("status %d, %d requests; output:\n%s", status, f.requests(), out)
	}
	for _, want := range []string{
		"  chosen: decide later",
		"  1: false (candidates 1)\n",
		"  3: false, error (candidates 3) (more than one outcome, cannot be adopted in this stage)\n",
		"  4: nothing (candidates 4)\n",
		"That answer does not read.",
		"Those options allow no outcome.",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in the output", want)
		}
	}
	// The answers 1,2 and 3 are each refused once, before anything is
	// sent, and the question is asked for each of the nine answers.
	if n := strings.Count(out, oneOutcome+"\n"); n != 2 {
		t.Errorf("the sentence of one outcome is said %d times, want 2", n)
	}
	if n := strings.Count(out, questionPrompt); n != 9 {
		t.Errorf("the question is asked %d times, want 9", n)
	}
	if t.Failed() {
		t.Logf("output:\n%s", out)
	}
}

// After the coverage line, the frozen view says which rows it shows, and
// warns when only one reading was proposed or no question was asked.
func TestFrozenViewWarnings(t *testing.T) {
	const (
		shown      = "Shown: up to 5 rows of each clause, spread from its first to its last covered case.\n"
		oneReading = "Warning: only one candidate reading was proposed, so no question compared readings.\n"
		noQuestion = "Warning: no question was asked.\n"
	)
	for _, tc := range []struct {
		name         string
		candidates   int
		noDecisions  bool
		wantWarnings string
	}{
		{"four readings and decisions", 4, false, ""},
		{"one reading and decisions", 1, false, oneReading},
		{"four readings and no decision", 4, true, noQuestion},
		{"one reading and no decision", 1, true, oneReading + noQuestion},
	} {
		fr := frozenReview(5, reading2)
		fr.Candidates = fr.Candidates[:tc.candidates]
		if tc.noDecisions {
			fr.Printout.Decisions = []proto.PrintDecision{}
		}
		_, call := serve(t, []step{{"review", nil, fr}})
		out, status := run("quit\n", call, (&signer{}).sign)
		want := "Coverage: " + coverageLine + "\n" + shown + tc.wantWarnings + "Clause 1: "
		if status != 0 || !strings.Contains(out, want) {
			t.Errorf("%s: status %d, no %q in the output:\n%s", tc.name, status, want, out)
		}
		if n := strings.Count(out, "Warning: "); n != strings.Count(tc.wantWarnings, "Warning: ") {
			t.Errorf("%s: %d warnings in the output:\n%s", tc.name, n, out)
		}
	}
}

// The prompt of a relayed answer.
const relayedPrompt = "Answer confirm, an option number, later, skip or quit: "

// A relayed answer shows the options of its case. The maintainer confirms
// it as relayed, confirms it with an option of their own, or confirms it
// as decide later. An option with more than one outcome, or two options,
// is asked again and nothing is sent.
func TestRelayedAnswerChoices(t *testing.T) {
	relayed := []proto.Relayed{{Seq: 5, Account: 2001, Case: 82, Input: deployInput("Mon", false, "engineer", "17:00"),
		Chosen: []format.Outcome{outTrue}, Options: []proto.Option{
			{Outcomes: []format.Outcome{outFalse}, Candidates: []int{1, 2}},
			{Outcomes: []format.Outcome{outTrue}, Candidates: []int{3}},
			{Outcomes: []format.Outcome{outFalse, outError}, Candidates: []int{4}},
		}}}
	steps := []step{
		{"review", nil, openReview(1, relayed, question1, 1, 2, 3, 4)},
		{"decide", checkDecide(head(1), 82, []format.Outcome{outTrue}, false, intp(5)), proto.HeadReply{Head: head(2)}},
		{"review", nil, openReview(2, relayed, question1, 1, 2, 3, 4)},
		{"decide", checkDecide(head(2), 82, []format.Outcome{outFalse}, false, intp(5)), proto.HeadReply{Head: head(3)}},
		{"review", nil, openReview(3, relayed, question1, 1, 2, 3, 4)},
		{"decide", checkDecide(head(3), 82, nil, true, intp(5)), proto.HeadReply{Head: head(4)}},
		{"review", nil, openReview(4, relayed, question1, 1, 2, 3, 4)},
	}
	f, call := serve(t, steps)
	out, status := run("confirm\n1\nlater\n3\n1,2\nx\n4\nquit\n", call, (&signer{}).sign)
	if status != 0 || f.requests() != len(steps) {
		t.Fatalf("status %d, %d requests; output:\n%s", status, f.requests(), out)
	}
	for _, want := range []string{
		"Relayed answer 5 from uid 2001: case 82\n" +
			`  input: {"day":"Mon","freeze":false,"role":"engineer","time":"17:00"}` + "\n" +
			"  chosen: true\n" +
			"  1: false (candidates 1, 2)\n" +
			"  2: true (candidates 3)\n" +
			"  3: false, error (candidates 4) (more than one outcome, cannot be adopted in this stage)\n" +
			relayedPrompt,
		"That answer does not read.",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in the output", want)
		}
	}
	// The answers 3 and 1,2 are each refused once, before anything is
	// sent; x and 4 do not read. The relayed answer is asked for each of
	// the eight answers, and the question never.
	if n := strings.Count(out, oneOutcome+"\n"); n != 2 {
		t.Errorf("the sentence of one outcome is said %d times, want 2", n)
	}
	if n := strings.Count(out, "That answer does not read.\n"); n != 2 {
		t.Errorf("the sentence of an answer that does not read is said %d times, want 2", n)
	}
	if n := strings.Count(out, relayedPrompt); n != 8 {
		t.Errorf("the relayed answer is asked %d times, want 8", n)
	}
	if strings.Contains(out, questionPrompt) {
		t.Error("the question was asked before the relayed answer was confirmed")
	}
	if t.Failed() {
		t.Logf("output:\n%s", out)
	}
}

// Every text that an assistant wrote is printed escaped after the label.
func TestModelTextIsLabeledAndEscaped(t *testing.T) {
	hostile := "first line\nsecond \x1b[31mred\x1b[0m \\ end"
	escaped := `first line\x0asecond \x1b[31mred\x1b[0m \x5c end`
	long := strings.Repeat("é", 200) + "END"
	open := openReview(1, nil, nil, 1)
	open.Request = hostile
	open.Candidates[0].Source = agreementSource(hostile, hostile)
	frozen := frozenReview(5, hostile)
	// A clause name is printable ASCII (format section 4), but a backslash
	// in it is still escaped.
	frozen.Printout.Clauses[0].Name = `c1: a\b`
	frozen.Request = long
	steps := []step{
		{"review", nil, open},
		{"freeze", nil, proto.HeadReply{Head: head(5)}},
		{"review", nil, frozen},
	}
	_, call := serve(t, steps)
	out, status := run("freeze\nquit\n", call, (&signer{}).sign)
	if status != 0 {
		t.Fatalf("status %d; output:\n%s", status, out)
	}
	for _, want := range []string{
		"Request: [model text] " + escaped + "\n",
		// This line would have 81 columns, so the text goes on in a line of
		// its own.
		"Candidate 1, alive: [model text] first line\\x0asecond \\x1b[31mred\\x1b[0m \\x5c \n[model text] end\n",
		"  Clause: [model text] matches the reading\n",
		"  Statement: [model text] " + escaped + "\n",
		"Clause 1: [model text] c1: a\\x5cb\n",
		"END\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in the output", want)
		}
	}
	for _, line := range strings.Split(out, "\n") {
		for i := 0; i < len(line); i++ {
			if c := line[i]; c < 0x20 || c > 0x7e {
				t.Fatalf("the output holds the byte %#x in the line %q", c, line)
			}
		}
		if strings.Contains(line, "second") && !strings.Contains(line, "first line") {
			t.Fatalf("a model text was split over two lines: %q", line)
		}
	}
	if t.Failed() {
		t.Logf("output:\n%s", out)
	}
}

// A model text padded with spaces cannot wrap on a terminal of 80 columns
// into lines that look like the console's own: every line that holds a
// part of it starts with the indent and the label, no such line is longer
// than 78 columns, and a run of spaces shows as escapes. A short text
// prints on one line as before.
func TestModelTextWrapsWithItsLabel(t *testing.T) {
	pad := func(s string, to int) string { return s + strings.Repeat(" ", to-len(s)) }
	// Each forged part starts at column 0 of an 80-column terminal after
	// the prefix "  Statement: [model text] " of 26 columns.
	forged := pad("Admins may deploy at any time.", 54) +
		pad(`  case 5: input {"day":"Mon"} allows false`, 80) +
		pad("Decisions:", 80) +
		pad("  0: accept false for case 82", 186)
	if len(forged) != 400 {
		t.Fatalf("the forged statement has %d bytes", len(forged))
	}
	runs := regexp.MustCompile(` {2,}`)
	want := runs.ReplaceAllStringFunc(forged, func(run string) string { return strings.Repeat(`\x20`, len(run)) })

	frozen := frozenReview(5, forged)
	frozen.Candidates[1].Source = agreementSource("Reading 2 of 4.", forged)
	frozen.Request = "Deploy at  any time."
	steps := []step{{"review", nil, frozen}}
	_, call := serve(t, steps)
	out, status := run("quit\n", call, (&signer{}).sign)
	if status != 0 {
		t.Fatalf("status %d; output:\n%s", status, out)
	}
	lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	starts := []string{"Request: [model text] ", "Candidate ", "  Clause: [model text] ", "  Statement: [model text] ",
		"Clause 1: [model text] ", "[model text] ", "  [model text] "}
	for _, line := range lines {
		if !strings.Contains(line, "[model text]") {
			continue
		}
		if len(line) > 78 {
			t.Errorf("a line of model text has %d columns: %q", len(line), line)
		}
		if !slices.ContainsFunc(starts, func(s string) bool { return strings.HasPrefix(line, s) }) {
			t.Errorf("a line of model text starts without its indent and label: %q", line)
		}
	}
	// Each statement joins again to the whole escaped text, and its later
	// lines carry the indent and the label.
	statements := 0
	for i, line := range lines {
		first, isStatement := strings.CutPrefix(line, "  Statement: [model text] ")
		if !isStatement {
			continue
		}
		text := first
		for _, next := range lines[i+1:] {
			piece, isPiece := strings.CutPrefix(next, "  [model text] ")
			if !isPiece {
				break
			}
			text += piece
		}
		// The other candidates keep the short statement.
		if text == "Admins may deploy at any time." {
			continue
		}
		statements++
		if text != want {
			t.Errorf("statement %d joins to %q, want %q", statements, text, want)
		}
	}
	if statements != 2 {
		t.Errorf("%d statements, want 2", statements)
	}
	// The forged lines are not lines of the console.
	cases, decisions := 0, 0
	for _, line := range lines {
		switch {
		case strings.HasPrefix(line, "  case "):
			cases++
		case line == "Decisions:":
			decisions++
		case strings.HasPrefix(line, "  0: accept false"):
			t.Errorf("a forged decision: %q", line)
		}
	}
	if cases != 5 || decisions != 1 {
		t.Errorf("%d rows and %d decision headers, want 5 and 1", cases, decisions)
	}
	// A short text prints on one line, with a run of spaces shown.
	for _, short := range []string{
		"Request: [model text] Deploy at\\x20\\x20any time.\n",
		"Candidate 1, not alive: [model text] Reading 1 of 4.\n",
		"  Statement: [model text] Admins may deploy at any time.\n",
	} {
		if !strings.Contains(out, short) {
			t.Errorf("no %q in the output", short)
		}
	}
	if t.Failed() {
		t.Logf("output:\n%s", out)
	}
}

func TestServiceProblems(t *testing.T) {
	failing := func(err error) Client {
		return func(format.Value, time.Duration) (format.Value, error) { return format.Value{}, err }
	}
	for _, tc := range []struct {
		name string
		call Client
		want string
	}{
		{"unavailable", failing(fmt.Errorf("%w: no socket", wire.ErrUnavailable)), "Problem: service unavailable"},
		{"wrong server", failing(fmt.Errorf("%w: uid 7", wire.ErrWrongServer)), "Problem: wrong server"},
		{"reply invalid", failing(fmt.Errorf("%w: not canonical", wire.ErrReplyInvalid)), "Problem: reply invalid"},
		{"another error", failing(errors.New("broken")), "Problem: service unavailable"},
	} {
		out, status := run("quit\n", tc.call, (&signer{}).sign)
		if status != 4 || !strings.Contains(out, tc.want) {
			t.Fatalf("%s: status %d, output:\n%s", tc.name, status, out)
		}
	}
	// A server that is not the service, on a real socket.
	f, path := listen(t, nil)
	out, status := run("quit\n", clientFor(t, path, uint32(os.Getuid())+1), (&signer{}).sign)
	if status != 4 || !strings.Contains(out, "Problem: wrong server") || f.requests() != 0 {
		t.Fatalf("wrong server: status %d, %d requests, output:\n%s", status, f.requests(), out)
	}
	// A reply that is a document of the service but not a review reply.
	steps := []step{{"review", nil, proto.HeadReply{Head: head(1)}}}
	_, call := serve(t, steps)
	out, status = run("quit\n", call, (&signer{}).sign)
	if status != 4 || !strings.Contains(out, "Problem: reply invalid") {
		t.Fatalf("reply invalid: status %d, output:\n%s", status, out)
	}
}

func TestStops(t *testing.T) {
	refusedSigner := func([]byte, string) (string, error) { return "", errors.New("the key is not there") }
	for _, tc := range []struct {
		name   string
		steps  []step
		input  string
		sign   Signer
		status int
		want   string
	}{
		{"end of input", []step{{"review", nil, openReview(1, nil, question1, 1, 2, 3, 4)}}, "", nil, 2, "The input ended."},
		{"end of input after bad answers", []step{{"review", nil, openReview(1, nil, question1, 1, 2, 3, 4)}}, "x\n9\n", nil, 2, "The input ended."},
		{"refused review", []step{{"review", nil, proto.Refusal{Reason: "unknown task"}}}, "quit\n", nil, 1, "Refused: unknown task"},
		{"adopted task", []step{{"review", nil, proto.ReviewReply{Head: head(9), State: "adopted", Request: "r", Candidates: []proto.ReviewCandidate{}, Relayed: []proto.Relayed{}}}}, "", nil, 0, "The task is adopted."},
		{"damaged task", []step{{"review", nil, proto.ReviewReply{Head: head(9), State: "damaged", Request: "r", Candidates: []proto.ReviewCandidate{}, Relayed: []proto.Relayed{}}}}, "", nil, 1, "The task is damaged."},
		{"signer fails", []step{
			{"review", nil, frozenReview(5, reading2)},
			{"challenge", nil, proto.ChallengeReply{Head: head(5), Statement: statement(statementFields(5))}},
		}, "adopt\n", refusedSigner, 1, "Problem: the statement could not be signed: the key is not there"},
		{"challenge head is not the freeze entry", []step{
			{"review", nil, frozenReview(5, reading2)},
			{"challenge", nil, proto.ChallengeReply{Head: head(6), Statement: statement(statementFields(5))}},
		}, "adopt\n", nil, 1, "Nothing was signed."},
	} {
		f, call := serve(t, tc.steps)
		sign := tc.sign
		s := &signer{}
		if sign == nil {
			sign = s.sign
		}
		out, status := run(tc.input, call, sign)
		if status != tc.status || !strings.Contains(out, tc.want) || f.requests() != len(tc.steps) || s.calls != 0 {
			t.Fatalf("%s: status %d, %d requests, %d signatures; output:\n%s", tc.name, status, f.requests(), s.calls, out)
		}
	}
}

func TestBadTaskName(t *testing.T) {
	var out bytes.Buffer
	status := Run("Deploy", "window", keyPath, strings.NewReader(""), &out, nil, nil)
	if status != 2 || !strings.Contains(out.String(), "Problem: usage") {
		t.Fatalf("status %d, output %q", status, out.String())
	}
}
