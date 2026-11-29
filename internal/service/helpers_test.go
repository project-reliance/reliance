package service

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"reliance/internal/format"
	"reliance/internal/layer"
	"reliance/internal/profile"
	"reliance/internal/proto"
	"reliance/internal/store"
	"reliance/internal/tabulate"
)

// The accounts of the tests. No real account is needed: Handle takes the
// uid as the kernel would give it.
const (
	serviceUID    = 900
	clientGroup   = 901
	maintainerUID = 1000
	assistant1    = 1001
	assistant2    = 1002
	buildUID      = 1003
	strangerUID   = 4242
)

const (
	exampleDir    = "../../examples/deploy-window"
	deployRequest = "Engineers can deploy from 9 to 5 on weekdays, unless there is a release freeze. Admins can deploy at any time."
	project       = "ops"
	taskName      = "deploy-window"
	keygenPath    = "/usr/bin/ssh-keygen"
)

var testGate = tabulate.Identity{Version: "0.3.0-dev", Revision: "unknown"}

// testBinary stands for the SHA-256 of the running executable.
var testBinary = strings.Repeat("ab", 32)

// clock is a time that a test can move.
type clock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *clock) add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// fixture is a service over a new store, with its trust file.
type fixture struct {
	t         *testing.T
	dir       string
	st        *store.Store
	trustPath string
	storeID   string
	keyLine   string
	svc       *Service
	runner    *inProcessStarter
	clock     *clock
	signer    *signer // nil when no key was made by ssh-keygen
}

// account is one entry of the trust file.
type account struct {
	uid      uint32
	role     string
	projects []string
}

// defaultAccounts are a maintainer, two assistants and a build account.
func defaultAccounts() []account {
	return []account{
		{maintainerUID, "maintainer", nil},
		{assistant1, "assistant", []string{project}},
		{assistant2, "assistant", []string{"billing", project}},
		{buildUID, "build", []string{project}},
	}
}

// newFixture makes a store with its layer, a trust file and a service with
// the in-process runner. With withKey it makes an ed25519 key with
// ssh-keygen and skips the test when ssh-keygen is missing; otherwise the
// trust file names a fixed key that no test signs with.
func newFixture(t *testing.T, withKey bool) *fixture {
	t.Helper()
	f := &fixture{t: t, dir: t.TempDir(), runner: &inProcessStarter{}, clock: &clock{now: time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)}}
	if withKey {
		f.signer = newSigner(t)
		f.keyLine = f.signer.keyLine
	} else {
		f.keyLine = keyLine(ed25519.NewKeyFromSeed(make([]byte, ed25519.SeedSize)).Public().(ed25519.PublicKey))
	}
	dir := filepath.Join(f.dir, "store")
	if err := store.Init(dir, store.Operator, f.clock.Now()); err != nil {
		t.Fatal(err)
	}
	s, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	f.st = s
	if f.storeID, err = layer.InitLayer(s, rand.Reader); err != nil {
		t.Fatal(err)
	}
	f.trustPath = filepath.Join(f.dir, "trust.json")
	f.writeTrust(defaultAccounts())
	f.svc, err = New(Config{
		Store: s, TrustPath: f.trustPath, Binary: testBinary,
		Profile: profile.Default(profile.ThisGate()), Gate: testGate,
		Start: f.runner.start, Random: rand.Reader, Now: f.clock.Now,
	})
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// writeTrust writes the trust file with these accounts.
func (f *fixture) writeTrust(accounts []account) {
	f.t.Helper()
	items := make([]string, len(accounts))
	for i, a := range accounts {
		projects := make([]string, len(a.projects))
		for j, p := range a.projects {
			projects[j] = `"` + p + `"`
		}
		items[i] = fmt.Sprintf(`{"uid":%d,"role":"%s","projects":[%s]}`, a.uid, a.role, strings.Join(projects, ","))
	}
	text := fmt.Sprintf(`{"format":1,"type":"trust","store":"%s","service":%d,"group":%d,`+
		`"socket":"/var/lib/reliance/sock/service.sock","key":"%s","namespace":"reliance-adopt-1","accounts":[%s]}`,
		f.storeID, serviceUID, clientGroup, f.keyLine, strings.Join(items, ","))
	if err := os.WriteFile(f.trustPath, []byte(text), 0o644); err != nil {
		f.t.Fatal(err)
	}
}

// keyLine gives the public key line of an ed25519 key, without a comment.
func keyLine(pub ed25519.PublicKey) string {
	sshString := func(b []byte) []byte { return append(binary.BigEndian.AppendUint32(nil, uint32(len(b))), b...) }
	blob := append(sshString([]byte("ssh-ed25519")), sshString(pub)...)
	return "ssh-ed25519 " + base64.StdEncoding.EncodeToString(blob)
}

// send gives the reply to a request, read back by the decoder of the
// clients. A reply that does not read fails the test.
func (f *fixture) send(peer uint32, req any) (any, *proto.Refusal) {
	f.t.Helper()
	v, err := proto.EncodeRequest(req)
	if err != nil {
		f.t.Fatalf("EncodeRequest %T: %v", req, err)
	}
	op, err := proto.RequestOp(v)
	if err != nil {
		f.t.Fatal(err)
	}
	reply := f.svc.Handle(peer, v)
	got, ref, err := proto.DecodeReply(op, reply)
	if err != nil {
		f.t.Fatalf("the reply to %s does not read: %v\n%s", op, err, format.Canonical(reply))
	}
	return got, ref
}

// ok sends a request that must succeed.
func (f *fixture) ok(peer uint32, req any) any {
	f.t.Helper()
	got, ref := f.send(peer, req)
	if ref != nil {
		detail := ""
		if ref.Detail != nil {
			detail = *ref.Detail
		}
		f.t.Fatalf("%T is refused: %s (%s)", req, ref.Reason, detail)
	}
	return got
}

// refused sends a request that must be refused with reason.
func (f *fixture) refused(peer uint32, req any, reason string) *proto.Refusal {
	f.t.Helper()
	got, ref := f.send(peer, req)
	if ref == nil {
		f.t.Fatalf("%T gives %+v, want the refusal %q", req, got, reason)
	}
	if ref.Reason != reason {
		detail := ""
		if ref.Detail != nil {
			detail = *ref.Detail
		}
		f.t.Fatalf("%T is refused with %q (%s), want %q", req, ref.Reason, detail, reason)
	}
	return ref
}

func readExample(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(exampleDir, name))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func decodeExample(t *testing.T, name string) format.Value {
	t.Helper()
	v, err := format.Decode(readExample(t, name), format.DefaultLimits())
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return v
}

// candidateSource gives rN.json without the fields scope and module, as an
// assistant sends it.
func candidateSource(t *testing.T, name string) format.Value {
	t.Helper()
	fields, _ := decodeExample(t, name+".json").AsRecord()
	var kept []format.Field
	for _, fl := range fields {
		if fl.Key != "scope" && fl.Key != "module" {
			kept = append(kept, fl)
		}
	}
	return format.MustRecord(kept...)
}

var (
	valueFalse = format.Outcome{Kind: format.OutcomeValue, Value: format.Bool(false)}
	valueTrue  = format.Outcome{Kind: format.OutcomeValue, Value: format.Bool(true)}
)

// signer signs statements with a key that ssh-keygen made in a temporary
// directory, with no agent and no home of the user.
type signer struct {
	t       *testing.T
	dir     string
	keyLine string
	n       int
}

func newSigner(t *testing.T) *signer {
	t.Helper()
	if _, err := os.Stat(keygenPath); err != nil {
		t.Skip("ssh-keygen is missing")
	}
	s := &signer{t: t, dir: t.TempDir()}
	s.run("-q", "-t", "ed25519", "-N", "", "-C", "", "-f", filepath.Join(s.dir, "maintainer"))
	pub, err := os.ReadFile(filepath.Join(s.dir, "maintainer.pub"))
	if err != nil {
		t.Fatal(err)
	}
	s.keyLine = string(bytes.TrimRight(pub, " \n"))
	return s
}

func (s *signer) run(args ...string) {
	s.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, keygenPath, args...)
	cmd.Dir = s.dir
	cmd.Env = []string{"HOME=" + s.dir, "PATH=/usr/bin:/bin"}
	if out, err := cmd.CombinedOutput(); err != nil {
		s.t.Fatalf("ssh-keygen %v: %v\n%s", args, err, out)
	}
}

// sign gives the armored signature over the statement in the namespace of
// adoption.
func (s *signer) sign(statement []byte) string {
	s.t.Helper()
	s.n++
	path := filepath.Join(s.dir, fmt.Sprintf("statement-%d", s.n))
	if err := os.WriteFile(path, statement, 0o600); err != nil {
		s.t.Fatal(err)
	}
	s.run("-Y", "sign", "-f", filepath.Join(s.dir, "maintainer"), "-n", layer.AdoptNamespace, path)
	sig, err := os.ReadFile(path + ".sig")
	if err != nil {
		s.t.Fatal(err)
	}
	return string(sig)
}

// removeObject removes an object from the store, as a fault of the disk
// or a person would.
func (f *fixture) removeObject(hash string) {
	f.t.Helper()
	if err := os.Remove(filepath.Join(f.dir, "store", "objects", hash[:2], hash[2:])); err != nil {
		f.t.Fatal(err)
	}
}

// draft is the state of the story at one point: the heads the console and
// the assistants saw.
type draft struct {
	head      string
	agreement string
	statement []byte
	challenge string
}

// openDraft opens ops/deploy-window and adds r1 to r4, and gives the reply
// to the last candidate.
func (f *fixture) openDraft() proto.ProposeReply {
	f.t.Helper()
	open := f.ok(assistant1, proto.Propose{Project: project, Task: taskName,
		Open: &proto.Open{Request: deployRequest, ScopeSource: decodeExample(f.t, "scope.json")}}).(proto.ProposeReply)
	head := open.Head
	var last proto.ProposeReply
	for _, name := range []string{"r1", "r2", "r3", "r4"} {
		last = f.ok(assistant1, proto.Propose{Project: project, Task: taskName, Expects: head,
			Candidate: &proto.Candidate{Source: candidateSource(f.t, name), Module: string(readExample(f.t, name+".star"))}}).(proto.ProposeReply)
		head = last.Head
	}
	return last
}

// frozenDraft runs the story up to the freeze: the relay on case 82 and
// its confirmation, the decision on case 144, and the freeze.
func (f *fixture) frozenDraft() draft {
	f.t.Helper()
	last := f.openDraft()
	relay := f.ok(assistant1, proto.Propose{Project: project, Task: taskName, Expects: last.Head,
		Answer: &proto.Answer{Case: 82, Chosen: []format.Outcome{valueFalse}}}).(proto.ProposeReply)
	confirms := 5
	d := f.ok(maintainerUID, proto.Decide{Project: project, Task: taskName, Expects: relay.Head, Case: 82,
		Chosen: []format.Outcome{valueFalse}, Confirms: &confirms}).(proto.HeadReply)
	d = f.ok(maintainerUID, proto.Decide{Project: project, Task: taskName, Expects: d.Head, Case: 144,
		Chosen: []format.Outcome{valueFalse}}).(proto.HeadReply)
	fr := f.ok(maintainerUID, proto.Freeze{Project: project, Task: taskName, Expects: d.Head}).(proto.HeadReply)
	rv := f.ok(maintainerUID, proto.Review{Project: project, Task: taskName}).(proto.ReviewReply)
	return draft{head: fr.Head, agreement: rv.Printout.Agreement}
}

// challenged asks for the challenge of the frozen draft.
func (f *fixture) challenged(d draft) draft {
	f.t.Helper()
	ch := f.ok(maintainerUID, proto.Challenge{Project: project, Task: taskName, Expects: d.head, Agreement: d.agreement}).(proto.ChallengeReply)
	d.statement = ch.Statement
	v, err := format.Decode(ch.Statement, format.DefaultLimits())
	if err != nil {
		f.t.Fatal(err)
	}
	c, _ := v.Get("challenge")
	d.challenge, _ = c.AsString()
	return d
}

// adopted runs the story up to the adoption and gives the head.
func (f *fixture) adopted() string {
	f.t.Helper()
	d := f.challenged(f.frozenDraft())
	a := f.ok(maintainerUID, proto.Adopt{Project: project, Task: taskName, Expects: d.head, Challenge: d.challenge,
		Signature: f.signer.sign(d.statement)}).(proto.HeadReply)
	return a.Head
}

// submit sends an example artifact source.
func (f *fixture) submit(peer uint32, name string) proto.SubmitReply {
	f.t.Helper()
	return f.ok(peer, proto.Submit{Project: project, Task: taskName, Revision: 1, Source: string(readExample(f.t, name))}).(proto.SubmitReply)
}

// accept asks for a release of the bytes of an example file.
func (f *fixture) acceptRequest(name string) proto.Accept {
	return proto.Accept{Project: project, Task: taskName, Revision: 1, Source: format.HashBytes(readExample(f.t, name))}
}

// deployInput gives the input of the deploy window for a day, a freeze, a
// role and a time.
func deployInput(day string, freeze bool, role, clock string) format.Value {
	return format.MustRecord(
		format.Field{Key: "day", Value: format.MustString(day)},
		format.Field{Key: "freeze", Value: format.Bool(freeze)},
		format.Field{Key: "role", Value: format.MustString(role)},
		format.Field{Key: "time", Value: format.MustString(clock)},
	)
}
