package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"reliance/internal/format"
	"reliance/internal/proto"
	"reliance/internal/sshsig"
	"reliance/internal/wire"
)

func TestReviewUsage(t *testing.T) {
	for _, args := range [][]string{
		{"review"},
		{"review", "--task", "deploy/window"},
		{"review", "--key", "k"},
		{"review", "--task", "deploy", "--key", "k"},
		{"review", "--task", "Deploy/window", "--key", "k"},
		{"review", "--task", "deploy/window/x", "--key", "k"},
		{"review", "--task", "deploy/window@1", "--key", "k"},
		{"review", "--task", "deploy/window", "--key", ""},
		{"review", "--task", "deploy/window", "--key", "k", "--other", "x"},
		{"review", "--task", "deploy/window", "--task", "deploy/window"},
	} {
		got := runArgs(nil, args...)
		if got.out != usage || got.status != 2 {
			t.Fatalf("%v: status %d, output %q", args, got.status, got.out)
		}
	}
}

// adoptedTask is a service that answers every review: the task is adopted.
type adoptedTask struct{}

func (adoptedTask) Handle(peer uint32, request format.Value) format.Value {
	v, err := proto.EncodeReply(proto.ReviewReply{Head: strings.Repeat("1", 64), State: "adopted", Request: "r",
		Candidates: []proto.ReviewCandidate{}, Relayed: []proto.Relayed{}})
	if err != nil {
		return wire.Refusal("machine failure", nil)
	}
	return v
}

// The command finds the socket and the service uid in the trust file and
// runs the console against them.
func TestReviewReadsTheTrustFile(t *testing.T) {
	dir, err := os.MkdirTemp("", "review")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "s.sock")
	l, err := wire.Listen(sock, os.Getgid())
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- wire.Serve(l, adoptedTask{}) }()
	t.Cleanup(func() {
		l.Close()
		<-done
	})
	trust := func(service int, socket string) string {
		return `{"accounts":[],"format":1,"group":` + strconv.Itoa(os.Getgid()) + `,"key":"ssh-ed25519 AAAA","namespace":"reliance-adopt-1","service":` +
			strconv.Itoa(service) + `,"socket":"` + socket + `","store":"` + strings.Repeat("5", 64) + `","type":"trust"}`
	}
	write := func(name, content string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	old := reviewTrustPath
	t.Cleanup(func() { reviewTrustPath = old })
	args := []string{"review", "--task", "deploy/window", "--key", "k"}

	reviewTrustPath = write("good.json", trust(os.Getuid(), sock))
	got := runArgs(nil, args...)
	if got.status != 0 || !strings.Contains(got.out, "The task is adopted.") {
		t.Fatalf("status %d, output %q, stderr %q", got.status, got.out, got.err)
	}

	reviewTrustPath = write("wrong.json", trust(os.Getuid()+1, sock))
	got = runArgs(nil, args...)
	if got.status != 4 || !strings.Contains(got.out, "Problem: wrong server") {
		t.Fatalf("wrong server: status %d, output %q", got.status, got.out)
	}

	for name, content := range map[string]string{
		"missing.json":  "",
		"extra.json":    strings.Replace(trust(os.Getuid(), sock), `"type"`, `"extra":1,"type"`, 1),
		"relative.json": trust(os.Getuid(), "s.sock"),
		"uid.json":      trust(-1, sock),
	} {
		reviewTrustPath = filepath.Join(dir, name)
		if content != "" {
			write(name, content)
		}
		got = runArgs(nil, args...)
		if got.status != 4 || got.out != "Problem: trust file invalid\n" {
			t.Fatalf("%s: status %d, output %q", name, got.status, got.out)
		}
	}
}

// keygen runs ssh-keygen with only PATH in its environment.
func keygen(t *testing.T, args ...string) {
	t.Helper()
	cmd := exec.Command(keygenPath, args...)
	cmd.Env = []string{"PATH=/usr/bin:/bin"}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("ssh-keygen %v: %v: %s", args, err, out)
	}
}

// The signer gives a signature that the verifier of the service accepts,
// for a key made here in a temporary directory.
func TestSignerWithARealKey(t *testing.T) {
	if _, err := os.Stat(keygenPath); err != nil {
		t.Skip("no " + keygenPath)
	}
	dir := t.TempDir()
	key := filepath.Join(dir, "id_ed25519")
	keygen(t, "-q", "-t", "ed25519", "-N", "", "-C", "test", "-f", key)
	line, err := os.ReadFile(key + ".pub")
	if err != nil {
		t.Fatal(err)
	}
	pinned, err := sshsig.ParsePublicKey(line)
	if err != nil {
		t.Fatal(err)
	}
	statement := []byte(`{"agreement":"` + strings.Repeat("a", 64) + `","challenge":"` + strings.Repeat("c", 64) +
		`","format":"reliance-adoption-1","frozen":"` + strings.Repeat("f", 64) + `","project":"deploy","revision":1,"store":"` +
		strings.Repeat("5", 64) + `","task":"window"}`)
	signature, err := sshKeygenSign(statement, key)
	if err != nil {
		t.Fatal(err)
	}
	if err := sshsig.Verify([]byte(signature), statement, pinned, "reliance-adopt-1"); err != nil {
		t.Fatalf("the signature does not verify: %v\n%s", err, signature)
	}
	if err := sshsig.Verify([]byte(signature), append(statement, ' '), pinned, "reliance-adopt-1"); err == nil {
		t.Fatal("the signature verifies for other bytes")
	}
}

func TestSignerWithoutAKey(t *testing.T) {
	if _, err := os.Stat(keygenPath); err != nil {
		t.Skip("no " + keygenPath)
	}
	start := time.Now()
	_, err := sshKeygenSign([]byte("{}"), filepath.Join(t.TempDir(), "none"))
	if err == nil {
		t.Fatal("a signature without a key")
	}
	if time.Since(start) > 30*time.Second {
		t.Fatal("the signer took too long")
	}
}
