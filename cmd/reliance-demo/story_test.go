package main

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"reliance/internal/dialect"
	"reliance/internal/format"
	"reliance/internal/proto"
)

const (
	dataDir     = "../../demo/deploy-window"
	examplesDir = "../../examples/deploy-window"
	coverage    = "2016 of 2016 cases can be called, 0 are open and will be refused"
)

// storyRun is the result of one run of the driver.
type storyRun struct {
	status     int
	stdout     string
	stderr     string
	transcript string
	summary    format.Value // null when the driver wrote no summary
	out        string
}

// playStory runs the driver on the saved story against the world.
func playStory(t *testing.T, w *world) storyRun {
	t.Helper()
	out := t.TempDir()
	var stdout, stderr bytes.Buffer
	status := run([]string{"run", "--data", dataDir, "--examples", examplesDir, "--out", out, "--key", w.key.path}, &stdout, &stderr, w.host)
	r := storyRun{status: status, stdout: stdout.String(), stderr: stderr.String(), out: out}
	data, err := os.ReadFile(filepath.Join(out, "transcript.txt"))
	if err != nil {
		t.Fatalf("no transcript: %v\nstdout %s\nstderr %s", err, r.stdout, r.stderr)
	}
	r.transcript = string(data)
	if data, err := os.ReadFile(filepath.Join(out, "summary.json")); err == nil {
		v, err := format.Decode(data, format.DefaultLimits())
		if err != nil {
			t.Fatalf("the summary does not read: %v", err)
		}
		r.summary = v
	}
	return r
}

// get gives the value at a path of dot-separated keys and list indexes,
// and fails the test when there is none.
func get(t *testing.T, v format.Value, path string) format.Value {
	t.Helper()
	got, ok := lookup(v, path)
	if !ok {
		t.Fatalf("the summary has no %s: %s", path, format.Canonical(v))
	}
	return got
}

func getString(t *testing.T, v format.Value, path string) string {
	t.Helper()
	s, ok := get(t, v, path).AsString()
	if !ok {
		t.Fatalf("%s is not a string", path)
	}
	return s
}

func value(t *testing.T, text string) format.Value {
	t.Helper()
	v, err := format.Decode([]byte(text), format.DefaultLimits())
	if err != nil {
		t.Fatalf("%s: %v", text, err)
	}
	return v
}

func equalAt(t *testing.T, v format.Value, path, want string) {
	t.Helper()
	if got := get(t, v, path); !format.Equal(got, value(t, want)) {
		t.Errorf("%s is %s, want %s", path, format.Canonical(got), want)
	}
}

// The whole story in this process: the numbers of the story, and a
// transcript in which every step of an assistant is labeled.
func TestStoryInProcess(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "story", newTestKey(t), storyAccounts())
	r := playStory(t, w)
	if r.status != 0 || r.summary.Kind() != format.KindRecord {
		t.Fatalf("status %d\nstdout %s\nstderr %s\ntranscript\n%s", r.status, r.stdout, r.stderr, r.transcript)
	}
	s := r.summary

	// The console showed case 82, then case 144, then the coverage line,
	// and the maintainer adopted.
	at82 := strings.Index(r.transcript, "Question: case 82")
	at144 := strings.Index(r.transcript, "Question: case 144")
	atCoverage := strings.Index(r.transcript, "Coverage: "+coverage)
	atAdopted := strings.Index(r.transcript, "] console: Adopted.")
	if at82 < 0 || at144 < at82 || atCoverage < at144 || atAdopted < atCoverage {
		t.Fatalf("the console lines are not in the order of the story:\n%s", r.transcript)
	}
	equalAt(t, s, "coverage", `"`+coverage+`"`)
	equalAt(t, s, "task", `"ops/deploy-window@1"`)

	// The three submissions: a.star passes, b.star is refuted on 80 cases
	// from case 114, b-fixed.star passes.
	equalAt(t, s, "submissions.0.account", `"rltest-asst-a"`)
	equalAt(t, s, "submissions.0.source", `"a.star"`)
	equalAt(t, s, "submissions.0.verdict", `"accepted"`)
	equalAt(t, s, "submissions.1.account", `"rltest-asst-b"`)
	equalAt(t, s, "submissions.1.source", `"b.star"`)
	equalAt(t, s, "submissions.1.verdict", `"rejected"`)
	equalAt(t, s, "submissions.1.refuted", `[{"clause":"matches the reading","count":80,"first":114}]`)
	equalAt(t, s, "submissions.2.source", `"b-fixed.star"`)
	equalAt(t, s, "submissions.2.verdict", `"accepted"`)
	for i, name := range []string{"a.star", "b.star", "b-fixed.star"} {
		data, err := os.ReadFile(filepath.Join(examplesDir, name))
		if err != nil {
			t.Fatal(err)
		}
		if got := getString(t, s, "submissions."+string(rune('0'+i))+".source_hash"); got != format.HashBytes(data) {
			t.Errorf("the source hash of %s is %s", name, got)
		}
		if got := getString(t, s, "submissions."+string(rune('0'+i))+".receipt"); !format.IsHash(got) {
			t.Errorf("the receipt of %s is %q", name, got)
		}
	}

	// The build accepts the bytes of b-fixed.star, which B submitted.
	fixed, _ := os.ReadFile(filepath.Join(examplesDir, "b-fixed.star"))
	equalAt(t, s, "build.source", `"b-fixed.star"`)
	equalAt(t, s, "build.source_hash", `"`+format.HashBytes(fixed)+`"`)
	equalAt(t, s, "build.submitted_by", `"rltest-asst-b"`)
	equalAt(t, s, "build.receipt", `"`+getString(t, s, "submissions.2.receipt")+`"`)
	release := getString(t, s, "build.release")
	if format.Hash(get(t, s, "build.document")) != release {
		t.Fatal("the release is not the hash of its document")
	}

	// The three calls: true, false, out of scope.
	equalAt(t, s, "calls.0.status", `0`)
	equalAt(t, s, "calls.0.record.outcome", `{"kind":"value","value":true}`)
	equalAt(t, s, "calls.0.record.release", `"`+release+`"`)
	equalAt(t, s, "calls.1.status", `0`)
	equalAt(t, s, "calls.1.record.case", `114`)
	equalAt(t, s, "calls.1.record.outcome", `{"kind":"value","value":false}`)
	equalAt(t, s, "calls.2.status", `1`)
	equalAt(t, s, "calls.2.record", `{"problem":"refused","refusal":"out of scope"}`)
	if n := len(must(get(t, s, "limits").AsList())); n != 12 {
		t.Errorf("the summary states %d limits, want the 12 of the stage", n)
	}

	// Every step of an assistant is labeled as hand-written, and nothing
	// else is.
	labeled := 0
	for _, line := range strings.Split(strings.TrimSuffix(r.transcript, "\n"), "\n") {
		isAssistant := strings.Contains(line, " [rltest-asst-a] ") || strings.Contains(line, " [rltest-asst-b] ")
		isRequest := strings.Contains(line, "] request: ")
		hasLabel := strings.Contains(line, handWritten)
		if isRequest && isAssistant && !hasLabel {
			t.Errorf("an assistant step without the label: %s", line)
		}
		if hasLabel && !(isRequest && isAssistant) {
			t.Errorf("a line that is not an assistant step has the label: %s", line)
		}
		if hasLabel {
			labeled++
		}
		if !printable(line) {
			t.Errorf("a line of the transcript is not printable ASCII: %q", line)
		}
	}
	// A: initialize, initialized, tools/list, open, four candidates,
	// a.star. B: initialize, initialized, tools/list, two reads, two
	// submissions, receipts.
	if labeled != 17 {
		t.Errorf("%d labeled assistant requests, want 17", labeled)
	}

	// b.star is right on both question cases, so the questions alone do
	// not find its fault.
	source, _ := os.ReadFile(filepath.Join(examplesDir, "b.star"))
	m, lerr := dialect.Load(source, []dialect.Need{{Name: "run", Params: 1}}, dialect.Limits{Steps: 1 << 20, ValueBytes: 65536})
	if lerr != nil {
		t.Fatal(lerr)
	}
	for _, in := range []string{
		`{"day":"Mon","freeze":false,"role":"engineer","time":"17:00"}`,
		`{"day":"Mon","freeze":true,"role":"admin","time":"00:00"}`,
	} {
		if o := m.Call("run", value(t, in)); o.Kind != format.OutcomeValue || !format.Equal(o.Value, format.Bool(false)) {
			t.Errorf("b.star gives %+v for %s, want false", o, in)
		}
	}
	t.Logf("stdout:\n%s", r.stdout)
}

func printable(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] > 0x7e {
			return false
		}
	}
	return true
}

func must[T any](v T, ok bool) T {
	if !ok {
		panic("a value of the wrong kind")
	}
	return v
}

// When the service refuses a step that the story expects to pass, the
// driver stops there, says which step, and ends with a status other than
// 0. Here assistant B may not use the project ops, so its first read is
// refused.
func TestStoryStopsAtARefusal(t *testing.T) {
	t.Parallel()
	accounts := storyAccounts()
	accounts[2].projects = []string{"billing"}
	w := newWorld(t, "refusal", newTestKey(t), accounts)
	r := playStory(t, w)
	if r.status == 0 {
		t.Fatalf("status 0 after a refusal\nstdout %s", r.stdout)
	}
	for _, want := range []string{"rltest-asst-b", "read", `"unknown task"`, "stopped"} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("the message does not say %s:\n%s", want, r.stdout)
		}
	}
	if r.summary.Kind() != format.KindNull {
		t.Errorf("a summary was written after a refusal: %s", format.Canonical(r.summary))
	}
	if strings.Contains(r.transcript, "b-fixed.star") || strings.Contains(r.transcript, "[rltest-ci]") {
		t.Errorf("the driver went on after the refusal:\n%s", r.transcript)
	}
	if !strings.Contains(r.transcript, "stopped") {
		t.Errorf("the transcript does not say where the story stopped:\n%s", r.transcript)
	}
	// The assistant session that was refused was ended, not left running.
	if got := strings.Count(r.transcript, "[rltest-asst-b] exit status: 0"); got != 1 {
		t.Errorf("the session of B ended %d times with status 0:\n%s", got, r.transcript)
	}
	t.Logf("stdout:\n%s", r.stdout)
}

// The driver keeps a release only for the receipt that it saw accepted for
// the bytes of the build. Here the record of the accept is a valid release
// document that names the receipt of a.star, an accepted submission of
// other bytes, so the driver stops at the accept.
func TestStoryStopsAtAReleaseOfAnotherReceipt(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "other receipt", newTestKey(t), storyAccounts())
	named := make(chan string, 1)
	w.host.acceptRecord = func(record format.Value) format.Value {
		receipt, err := onlyReceiptOf(w, "rltest-asst-a")
		if err != nil {
			t.Error(err)
			return record
		}
		named <- receipt
		doc, _ := record.Get("document")
		fields, _ := doc.AsRecord()
		for i, f := range fields {
			if f.Key == "receipt" {
				fields[i].Value = format.MustString(receipt)
			}
		}
		other, err := format.Record(fields)
		if err != nil {
			t.Error(err)
			return record
		}
		return format.MustRecord(
			format.Field{Key: "document", Value: other},
			format.Field{Key: "release", Value: format.MustString(format.Hash(other))},
		)
	}
	r := playStory(t, w)
	if r.status != exitStopped {
		t.Fatalf("status %d, want %d\nstdout %s", r.status, exitStopped, r.stdout)
	}
	var receipt string
	select {
	case receipt = <-named:
	default:
		t.Fatalf("the accept record was not replaced\nstdout %s", r.stdout)
	}
	for _, want := range []string{"(rltest-ci, accept)", "b-fixed.star", receipt} {
		if !strings.Contains(r.stdout, want) {
			t.Errorf("the message does not say %s:\n%s", want, r.stdout)
		}
	}
	if r.summary.Kind() != format.KindNull {
		t.Errorf("a summary was written for a release of another receipt: %s", format.Canonical(r.summary))
	}
	if strings.Contains(r.transcript, "[rltest-ci] command: sudo -n -u rltest-ci "+relianceProgram+" call") {
		t.Errorf("the driver went on to a call:\n%s", r.transcript)
	}
}

// The story ends as told only when the build kept a release and ran every
// call step of its script.
func TestBuildDone(t *testing.T) {
	b := &buildScript{steps: []buildStep{{command: "accept"}, {command: "call"}, {command: "call"}}}
	d := &driver{p: &places{}}
	if err := d.buildDone(b); err == nil || !strings.Contains(err.Error(), "kept no release") {
		t.Fatalf("no release: %v", err)
	}
	d.p.release = strings.Repeat("a", 64)
	d.build = format.MustRecord()
	d.calls = []format.Value{format.MustRecord()}
	if err := d.buildDone(b); err == nil || !strings.Contains(err.Error(), "ran 1 of its 2 calls") {
		t.Fatalf("one call of two: %v", err)
	}
	d.calls = append(d.calls, format.MustRecord())
	if err := d.buildDone(b); err != nil {
		t.Fatalf("a release and both calls: %v", err)
	}
}

// onlyReceiptOf reads the receipts of an account from the service and
// gives the one it has.
func onlyReceiptOf(w *world, account string) (string, error) {
	page := 0
	req, err := proto.EncodeRequest(proto.Read{Project: "ops", Task: "deploy-window", Revision: 1, Receipts: &page})
	if err != nil {
		return "", err
	}
	reply, refusal, err := proto.DecodeReply("read", w.svc.Handle(storyUIDs[account], req))
	if err != nil || refusal != nil {
		return "", fmt.Errorf("read the receipts of %s: %v %+v", account, err, refusal)
	}
	receipts := reply.(proto.ReceiptsReply).Receipts
	if len(receipts) != 1 {
		return "", fmt.Errorf("%s has %d receipts, want 1", account, len(receipts))
	}
	return receipts[0], nil
}

// silentHost starts programs that read their input and never answer. Its
// processes end only when they are killed.
type silentHost struct {
	mu     sync.Mutex
	killed int
}

func (h *silentHost) Start(account, program string, args []string) (*Process, error) {
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	go io.Copy(io.Discard, inR)
	done := make(chan struct{})
	var once sync.Once
	kill := func() {
		once.Do(func() {
			h.mu.Lock()
			h.killed++
			h.mu.Unlock()
			inR.Close()
			outW.Close()
			close(done)
		})
	}
	wait := func() (int, string) {
		<-done
		return -1, ""
	}
	return &Process{Stdin: inW, Stdout: outR, Wait: wait, Kill: kill}, nil
}

// A program that never answers is killed at the deadline, and the story
// stops there instead of waiting.
func TestStoryDoesNotWaitForever(t *testing.T) {
	short := 200 * time.Millisecond
	saved := []*time.Duration{&toolShortTime, &toolLongTime, &promptTime, &commandTime, &writeTime, &endTime}
	old := make([]time.Duration, len(saved))
	for i, d := range saved {
		old[i], *d = *d, short
	}
	defer func() {
		for i, d := range saved {
			*d = old[i]
		}
	}()
	h := &silentHost{}
	var stdout, stderr bytes.Buffer
	begin := time.Now()
	status := run([]string{"run", "--data", dataDir, "--examples", examplesDir, "--out", t.TempDir(), "--key", "/nonexistent"}, &stdout, &stderr, h)
	if status != exitStopped || !strings.Contains(stdout.String(), "no response") {
		t.Fatalf("status %d\n%s", status, stdout.String())
	}
	if h.killed == 0 {
		t.Fatal("the silent program was not killed")
	}
	if took := time.Since(begin); took > 10*time.Second {
		t.Fatalf("the driver took %v to give up", took)
	}
}

// Row 18: the adopted agreement covers the 2,016 distinct inputs of the
// scope with no open case, and each row holds what reading 2 gives,
// computed here in Go.
func TestAgreementRows(t *testing.T) {
	t.Parallel()
	w := newWorld(t, "rows", newTestKey(t), storyAccounts())
	if r := playStory(t, w); r.status != 0 {
		t.Fatalf("status %d\n%s", r.status, r.stdout)
	}

	type expected struct {
		allowed     bool
		role        string
		freeze      bool
		seen        bool
		weekdayHour bool
	}
	want := map[string]*expected{}
	days := []string{"Mon", "Tue", "Wed", "Thu", "Fri", "Sat", "Sun"}
	for _, day := range days {
		for _, freeze := range []bool{false, true} {
			for _, role := range []string{"admin", "engineer", "contractor"} {
				for minutes := 0; minutes < 24*60; minutes += 30 {
					clock := string([]byte{byte('0' + minutes/600), byte('0' + minutes/60%10), ':', byte('0' + minutes%60/10), '0'})
					weekday := slices.Contains(days[:5], day)
					inHours := clock >= "09:00" && clock < "17:00"
					allowed := (role == "admin" && !freeze) || (role == "engineer" && weekday && !freeze && inHours)
					in := format.MustRecord(
						format.Field{Key: "day", Value: format.MustString(day)},
						format.Field{Key: "freeze", Value: format.Bool(freeze)},
						format.Field{Key: "role", Value: format.MustString(role)},
						format.Field{Key: "time", Value: format.MustString(clock)},
					)
					want[string(format.Canonical(in))] = &expected{allowed: allowed, role: role, freeze: freeze, weekdayHour: weekday && inHours}
				}
			}
		}
	}
	if len(want) != 2016 {
		t.Fatalf("the test enumerates %d inputs, want 2016", len(want))
	}

	allowed, refused, admins, engineers := 0, 0, 0, 0
	for from := 0; from < 2016; from += proto.MaxRowCount {
		req, err := proto.EncodeRequest(proto.Read{Project: "ops", Task: "deploy-window", Revision: 1, Rows: &proto.Rows{From: from, Count: proto.MaxRowCount}})
		if err != nil {
			t.Fatal(err)
		}
		reply, refusal, err := proto.DecodeReply("read", w.svc.Handle(storyUIDs["rltest-asst-b"], req))
		if err != nil || refusal != nil {
			t.Fatalf("read rows from %d: %v %+v", from, err, refusal)
		}
		for _, row := range reply.(proto.RowsReply).Rows {
			key := string(format.Canonical(row.Input))
			e, ok := want[key]
			switch {
			case !ok:
				t.Fatalf("case %d has the input %s, which is not in the scope", row.Case, key)
			case e.seen:
				t.Fatalf("the input %s is in two rows", key)
			case row.Open:
				t.Fatalf("case %d is open", row.Case)
			}
			e.seen = true
			wantAllowed := []format.Outcome{{Kind: format.OutcomeValue, Value: format.Bool(e.allowed)}}
			if len(row.Allowed) != 1 || !format.Equal(row.Allowed[0].Record(), wantAllowed[0].Record()) {
				t.Fatalf("case %d (%s) allows %+v, reading 2 gives %v", row.Case, key, row.Allowed, e.allowed)
			}
			if !e.allowed {
				refused++
				continue
			}
			allowed++
			switch {
			case e.role == "admin" && !e.freeze:
				admins++
			case e.role == "engineer" && !e.freeze && e.weekdayHour:
				engineers++
			}
		}
	}
	for key, e := range want {
		if !e.seen {
			t.Fatalf("no row holds the input %s", key)
		}
	}
	if allowed != 416 || admins != 336 || engineers != 80 || refused != 1600 {
		t.Fatalf("%d allowed (%d admin, %d engineer) and %d refused, want 416 (336, 80) and 1600", allowed, admins, engineers, refused)
	}
}

// Row 23: the story run twice on two clean stores gives the same agreement
// hash, the same receipt hashes and the same release hash. A receipt names
// the adoption entry, which holds the challenge and the signature over the
// store identity, so both runs take the same random bytes and the same
// maintainer key.
func TestStoryRepeats(t *testing.T) {
	t.Parallel()
	key := newTestKey(t)
	var summaries []format.Value
	for range 2 {
		w := newWorld(t, "repeat", key, storyAccounts())
		r := playStory(t, w)
		if r.status != 0 {
			t.Fatalf("status %d\n%s", r.status, r.stdout)
		}
		summaries = append(summaries, r.summary)
	}
	for _, path := range []string{"agreement", "submissions.0.receipt", "submissions.1.receipt", "submissions.2.receipt", "build.release"} {
		a, b := getString(t, summaries[0], path), getString(t, summaries[1], path)
		if a != b || !format.IsHash(a) {
			t.Errorf("%s: %s and %s", path, a, b)
		}
	}
}
