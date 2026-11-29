package layer

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"reliance/internal/format"
	"reliance/internal/sshsig"
)

func TestStatementBytes(t *testing.T) {
	got := Statement(testStoreID, "billing", "limits", 1, hashA, hashB, hashC)
	want := `{"agreement":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",` +
		`"challenge":"cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc",` +
		`"format":"reliance-adoption-1",` +
		`"frozen":"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",` +
		`"project":"billing","revision":1,` +
		`"store":"0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",` +
		`"task":"limits"}`
	if string(got) != want {
		t.Fatalf("Statement =\n%s\nwant\n%s", got, want)
	}
	// Every field changes the bytes.
	others := [][]byte{
		Statement(hashD, "billing", "limits", 1, hashA, hashB, hashC),
		Statement(testStoreID, "billing2", "limits", 1, hashA, hashB, hashC),
		Statement(testStoreID, "billing", "limits2", 1, hashA, hashB, hashC),
		Statement(testStoreID, "billing", "limits", 2, hashA, hashB, hashC),
		Statement(testStoreID, "billing", "limits", 1, hashD, hashB, hashC),
		Statement(testStoreID, "billing", "limits", 1, hashA, hashD, hashC),
		Statement(testStoreID, "billing", "limits", 1, hashA, hashB, hashD),
	}
	for i, o := range others {
		if bytes.Equal(o, got) {
			t.Errorf("statement %d has the same bytes", i)
		}
	}
}

// fakeClock is a clock that a test moves by hand.
type fakeClock struct{ t time.Time }

func (c *fakeClock) now() time.Time { return c.t }

func newClock() *fakeClock { return &fakeClock{t: time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)} }

// failingReader fails every read.
type failingReader struct{}

func (failingReader) Read([]byte) (int, error) { return 0, errors.New("no random bytes") }

func TestChallenges(t *testing.T) {
	const p, tk = "billing", "limits"
	clock := newClock()
	c := NewChallenges(rand.Reader, clock.now)

	first := c.Issue(p, tk, hashA)
	if !format.IsHash(first) {
		t.Fatalf("Issue = %q; want 64 lowercase hex digits", first)
	}
	if err := c.Check(p, tk, hashA, first); err != nil {
		t.Fatalf("a fresh challenge fails: %v", err)
	}

	tests := []struct {
		name                  string
		project, task, frozen string
		challenge             string
	}{
		{"an unknown challenge", p, tk, hashA, hashD},
		{"the empty challenge", p, tk, hashA, ""},
		{"another task", p, "other", hashA, first},
		{"another project", "other", tk, hashA, first},
		{"another freeze entry", p, tk, hashB, first},
	}
	for _, tc := range tests {
		if err := c.Check(tc.project, tc.task, tc.frozen, tc.challenge); err == nil {
			t.Errorf("%s passes", tc.name)
		}
	}

	// The challenge expires 600 seconds after it was issued.
	clock.t = clock.t.Add(599 * time.Second)
	if err := c.Check(p, tk, hashA, first); err != nil {
		t.Errorf("the challenge fails after 599 seconds: %v", err)
	}
	clock.t = clock.t.Add(time.Second)
	if err := c.Check(p, tk, hashA, first); err == nil {
		t.Error("the challenge passes after 600 seconds")
	}

	// A new challenge replaces the open one.
	second := c.Issue(p, tk, hashA)
	if second == first {
		t.Fatal("Issue gave the same challenge twice")
	}
	if err := c.Check(p, tk, hashA, first); err == nil {
		t.Error("a replaced challenge passes")
	}
	if err := c.Check(p, tk, hashA, second); err != nil {
		t.Errorf("the new challenge fails: %v", err)
	}

	// A challenge of another task is not touched.
	otherTask := c.Issue(p, "other", hashA)
	c.Consume(p, tk)
	if err := c.Check(p, tk, hashA, second); err == nil {
		t.Error("a consumed challenge passes")
	}
	if err := c.Check(p, "other", hashA, otherTask); err != nil {
		t.Errorf("the challenge of another task fails after a consume: %v", err)
	}
	c.Drop(p, "other")
	if err := c.Check(p, "other", hashA, otherTask); err == nil {
		t.Error("a dropped challenge passes")
	}

	// A restart knows no challenge.
	third := c.Issue(p, tk, hashA)
	restarted := NewChallenges(rand.Reader, clock.now)
	if err := restarted.Check(p, tk, hashA, third); err == nil {
		t.Error("a challenge passes after a restart")
	}
}

// A clock that goes back makes no challenge pass.
func TestChallengeClockGoesBack(t *testing.T) {
	clock := newClock()
	c := NewChallenges(rand.Reader, clock.now)
	ch := c.Issue("billing", "limits", hashA)
	clock.t = clock.t.Add(-time.Second)
	if err := c.Check("billing", "limits", hashA, ch); err == nil {
		t.Error("the challenge passes on a clock that went back")
	}
}

// Without random bytes no challenge is made, and the open one is gone.
func TestChallengeWithoutRandom(t *testing.T) {
	clock := newClock()
	c := NewChallenges(rand.Reader, clock.now)
	old := c.Issue("billing", "limits", hashA)
	c.random = failingReader{}
	if got := c.Issue("billing", "limits", hashA); got != "" {
		t.Fatalf("Issue without random bytes = %q", got)
	}
	for _, ch := range []string{"", old} {
		if err := c.Check("billing", "limits", hashA, ch); err == nil {
			t.Errorf("Check(%q) passes", ch)
		}
	}
}

// sshKeygen runs ssh-keygen in dir with no agent and no input, and stops it
// after 30 seconds.
func sshKeygen(t *testing.T, path, dir string, args ...string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Dir = dir
	cmd.Env = []string{"HOME=" + dir, "PATH=/usr/bin:/bin"}
	cmd.Stdin = nil
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("ssh-keygen %v: %v\n%s", args, err, out)
	}
}

func TestVerifyAdoption(t *testing.T) {
	keygen, err := exec.LookPath("ssh-keygen")
	if err != nil {
		t.Skip("ssh-keygen is missing")
	}
	dir := t.TempDir()
	sshKeygen(t, keygen, dir, "-q", "-t", "ed25519", "-N", "", "-C", "", "-f", filepath.Join(dir, "maintainer"))
	sshKeygen(t, keygen, dir, "-q", "-t", "ed25519", "-N", "", "-C", "", "-f", filepath.Join(dir, "other"))
	pubLine, err := os.ReadFile(filepath.Join(dir, "maintainer.pub"))
	if err != nil {
		t.Fatal(err)
	}
	key, err := sshsig.ParsePublicKey(bytes.TrimRight(pubLine, " \n"))
	if err != nil {
		t.Fatal(err)
	}
	otherLine, err := os.ReadFile(filepath.Join(dir, "other.pub"))
	if err != nil {
		t.Fatal(err)
	}
	otherKey, err := sshsig.ParsePublicKey(bytes.TrimRight(otherLine, " \n"))
	if err != nil {
		t.Fatal(err)
	}

	statement := Statement(testStoreID, "billing", "limits", 1, hashA, hashB, hashC)
	otherStatement := Statement(testStoreID, "billing", "limits", 1, hashA, hashB, hashD)
	sign := func(name, keyName, namespace string, msg []byte) []byte {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, msg, 0o600); err != nil {
			t.Fatal(err)
		}
		sshKeygen(t, keygen, dir, "-Y", "sign", "-f", filepath.Join(dir, keyName), "-n", namespace, path)
		sig, err := os.ReadFile(path + ".sig")
		if err != nil {
			t.Fatal(err)
		}
		return sig
	}
	const wrongNamespace = "reliance-adopt-2"
	good := sign("statement", "maintainer", AdoptNamespace, statement)
	otherNamespace := sign("statement-ns", "maintainer", wrongNamespace, statement)
	otherSigner := sign("statement-other", "other", AdoptNamespace, statement)

	trust := &Trust{Key: key, Namespace: AdoptNamespace}
	if err := VerifyAdoption(statement, good, trust); err != nil {
		t.Fatalf("VerifyAdoption of a good signature: %v", err)
	}
	tests := []struct {
		name      string
		statement []byte
		signature []byte
		trust     *Trust
		reason    sshsig.Reason
	}{
		{"another statement", otherStatement, good, trust, sshsig.SignatureInvalid},
		{"another namespace", statement, otherNamespace, trust, sshsig.NamespaceInvalid},
		{"another key", statement, otherSigner, trust, sshsig.KeyNotPinned},
		{"a trust file with the other key", statement, good, &Trust{Key: otherKey, Namespace: AdoptNamespace}, sshsig.KeyNotPinned},
		{"no signature", statement, nil, trust, sshsig.ArmorInvalid},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := VerifyAdoption(tc.statement, tc.signature, tc.trust)
			var se *sshsig.Error
			if !errors.As(err, &se) || se.Reason != tc.reason {
				t.Fatalf("VerifyAdoption = %v; want %q", err, tc.reason)
			}
		})
	}
	if err := VerifyAdoption(statement, good, nil); err == nil {
		t.Error("VerifyAdoption without a trust file passes")
	}
}
