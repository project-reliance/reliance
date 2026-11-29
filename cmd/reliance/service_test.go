package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"reliance/internal/format"
	"reliance/internal/layer"
	"reliance/internal/layercmd"
	"reliance/internal/proto"
	"reliance/internal/store"
	"reliance/internal/wire"
)

// The accounts of the service tests. They exist only in the account
// database in memory that the start checks read.
const (
	svcMaintainer = 50000
	svcAssistant  = 50001
	svcBuild      = 50002
)

// accountsInMemory is an account database for the start checks.
type accountsInMemory struct {
	users  []layercmd.User
	groups []layercmd.Group
}

func (a accountsInMemory) Users() ([]layercmd.User, error)   { return a.users, nil }
func (a accountsInMemory) Groups() ([]layercmd.Group, error) { return a.groups, nil }

// setServiceAccounts gives the start checks the accounts of the tests,
// the assistant with the primary group assistantGID.
func setServiceAccounts(t *testing.T, assistantGID uint32) {
	old := serviceAccounts
	serviceAccounts = accountsInMemory{users: []layercmd.User{
		{Name: "maintainer", UID: svcMaintainer, GID: 60000, Home: "/nonexistent/maintainer"},
		{Name: "assistant", UID: svcAssistant, GID: assistantGID, Home: "/nonexistent/assistant"},
		{Name: "build", UID: svcBuild, GID: 60002, Home: "/nonexistent/build"},
	}}
	t.Cleanup(func() { serviceAccounts = old })
}

// serviceSetup is a store with its layer and a trust file in which the
// account of the test is the service account and its group the client
// group.
type serviceSetup struct {
	dir, storeDir, trustPath, socket, id string
}

func newServiceSetup(t *testing.T, withLayer bool) serviceSetup {
	t.Helper()
	dir := t.TempDir()
	su := serviceSetup{dir: dir, storeDir: filepath.Join(dir, "store"), trustPath: filepath.Join(dir, "trust.json"),
		socket: filepath.Join(dir, "sock", "service.sock")}
	if err := os.Mkdir(filepath.Join(dir, "sock"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := store.Init(su.storeDir, store.Operator, time.Now()); err != nil {
		t.Fatal(err)
	}
	id := strings.Repeat("0", 64)
	if withLayer {
		s, err := store.Open(su.storeDir)
		if err != nil {
			t.Fatal(err)
		}
		if id, err = layer.InitLayer(s, rand.Reader); err != nil {
			t.Fatal(err)
		}
		s.Close()
	}
	su.id = id
	su.writeTrust(t, id, os.Getgid())
	return su
}

// writeTrust writes the trust file with the store identity id and the
// client group, and the account of the test as the service account.
func (su serviceSetup) writeTrust(t *testing.T, id string, group int) {
	t.Helper()
	su.writeTrustAs(t, id, group, os.Getuid())
}

// writeTrustAs writes the trust file with the store identity id, the
// client group and the service uid.
func (su serviceSetup) writeTrustAs(t *testing.T, id string, group, service int) {
	t.Helper()
	pub := ed25519.NewKeyFromSeed(make([]byte, ed25519.SeedSize)).Public().(ed25519.PublicKey)
	sshString := func(b []byte) []byte { return append(binary.BigEndian.AppendUint32(nil, uint32(len(b))), b...) }
	key := "ssh-ed25519 " + base64.StdEncoding.EncodeToString(append(sshString([]byte("ssh-ed25519")), sshString(pub)...))
	text := fmt.Sprintf(`{"format":1,"type":"trust","store":"%s","service":%d,"group":%d,"socket":"%s","key":"%s",`+
		`"namespace":"reliance-adopt-1","accounts":[{"uid":%d,"role":"maintainer","projects":[]},`+
		`{"uid":%d,"role":"assistant","projects":["ops"]},{"uid":%d,"role":"build","projects":["ops"]}]}`,
		id, service, group, su.socket, key, svcMaintainer, svcAssistant, svcBuild)
	if err := os.WriteFile(su.trustPath, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// serviceRun is one run of the command: its status and what it wrote.
type serviceRun struct {
	status      int
	out, errOut string
}

// startService runs the command in a goroutine until stop gets a signal.
// It gives the channel of the run, and returns once the socket accepts or
// the command ended.
func startService(t *testing.T, su serviceSetup, stop chan os.Signal) (<-chan serviceRun, bool) {
	t.Helper()
	ready := make(chan struct{})
	done := make(chan serviceRun, 1)
	go func() {
		var out, errOut strings.Builder
		status := serveService([]string{"--trust", su.trustPath, "--store", su.storeDir}, &out, &errOut, stop, ready)
		done <- serviceRun{status, out.String(), errOut.String()}
	}()
	select {
	case <-ready:
		return done, true
	case run := <-done:
		ch := make(chan serviceRun, 1)
		ch <- run
		return ch, false
	case <-time.After(30 * time.Second):
		t.Fatal("the service did not start in 30 seconds")
	}
	return nil, false
}

// The command serves on the socket of the trust file: a read through the
// client of the wire gets a reply, and a signal stops it, removes the
// socket and writes one record.
func TestServiceCommand(t *testing.T) {
	setServiceAccounts(t, 60001)
	su := newServiceSetup(t, true)
	stop := make(chan os.Signal, 1)
	done, started := startService(t, su, stop)
	if !started {
		run := <-done
		t.Fatalf("the service did not start: status %d, %s %s", run.status, run.out, run.errOut)
	}
	st, err := os.Lstat(su.socket)
	if err != nil || st.Mode()&fs.ModeSocket == 0 || st.Mode().Perm() != 0o660 {
		t.Fatalf("the socket: %v, %v", st, err)
	}

	req, err := proto.EncodeRequest(proto.Read{Project: "ops", Task: "deploy-window", Revision: 1, Summary: true})
	if err != nil {
		t.Fatal(err)
	}
	reply, err := wire.Call(su.socket, uint32(os.Getuid()), req, 30*time.Second)
	if err != nil {
		stop <- syscall.SIGTERM
		<-done
		t.Fatalf("the call: %v", err)
	}
	// The test runs as the service account, which is never enrolled, so
	// its own request is refused as an unknown caller.
	_, ref, err := proto.DecodeReply("read", reply)
	if err != nil || ref == nil || ref.Reason != "unknown caller" {
		t.Fatalf("the reply: %s, %v", format.Canonical(reply), err)
	}

	stop <- syscall.SIGTERM
	var run serviceRun
	select {
	case run = <-done:
	case <-time.After(30 * time.Second):
		t.Fatal("the service did not stop in 30 seconds")
	}
	if run.status != 0 || run.out != `{"stopped":true}`+"\n" {
		t.Fatalf("status %d, output %q, stderr %q", run.status, run.out, run.errOut)
	}
	if _, err := os.Lstat(su.socket); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("the socket is still there: %v", err)
	}
}

// The command does not start on a store without a layer, on the store of
// another trust file, or when an assistant is in a group that owns a
// place of the service.
func TestServiceRefusesToStart(t *testing.T) {
	tests := []struct {
		name         string
		withLayer    bool
		otherID      bool
		assistantGID uint32
		want         string
		status       int
	}{
		{"no layer", false, false, 60001, `{"problem":"store not initialized"}`, 3},
		{"another store", true, true, 60001, `{"problem":"wrong store"}`, 3},
		// The places of the test belong to the group of the test, which is
		// here not the client group.
		{"an assistant in the group of the store", true, false, uint32(os.Getgid()), "", 2},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			setServiceAccounts(t, tc.assistantGID)
			su := newServiceSetup(t, tc.withLayer)
			switch {
			case tc.otherID:
				su.writeTrust(t, strings.Repeat("1", 64), os.Getgid())
			case tc.want == "":
				su.writeTrust(t, su.id, 60099)
			}
			stop := make(chan os.Signal, 1)
			done, started := startService(t, su, stop)
			if started {
				stop <- syscall.SIGTERM
				<-done
				t.Fatal("the service started")
			}
			run := <-done
			if run.status != tc.status || (tc.want != "" && run.out != tc.want+"\n") {
				t.Fatalf("status %d, output %q, want %d %q", run.status, run.out, tc.status, tc.want)
			}
			if tc.want == "" && !strings.HasPrefix(run.out, `{"faults":[`) {
				t.Fatalf("output %q", run.out)
			}
			if _, err := os.Lstat(su.socket); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("a socket was made: %v", err)
			}
		})
	}
}

// The command does not start when it runs as another account than the
// service account of the trust file, or when that account is uid 0. Each
// fault names the uid it runs as and the service uid.
func TestServiceRefusesWrongServiceAccount(t *testing.T) {
	own := os.Getuid()
	tests := []struct {
		name    string
		service int // the service uid of the trust file
		euid    int // the uid that the command runs as
		faults  []string
	}{
		{"another account", own + 1, own, []string{
			fmt.Sprintf("the service runs as uid %d, not as the service account %d of the trust file", own, own+1)}},
		{"uid 0 as the service", 0, 0, []string{
			"the trust file names uid 0 as the service account; the service runs as uid 0"}},
		{"uid 0 as the service of another account", 0, own, []string{
			fmt.Sprintf("the service runs as uid %d, not as the service account 0 of the trust file", own),
			fmt.Sprintf("the trust file names uid 0 as the service account; the service runs as uid %d", own)}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			setServiceAccounts(t, 60001)
			old := effectiveUID
			effectiveUID = func() int { return tc.euid }
			t.Cleanup(func() { effectiveUID = old })
			su := newServiceSetup(t, true)
			su.writeTrustAs(t, su.id, os.Getgid(), tc.service)
			stop := make(chan os.Signal, 1)
			done, started := startService(t, su, stop)
			if started {
				stop <- syscall.SIGTERM
				<-done
				t.Fatal("the service started")
			}
			run := <-done
			want := `{"faults":["` + strings.Join(tc.faults, `","`) + `"],"problem":"setup not safe"}` + "\n"
			if run.status != 2 || run.out != want {
				t.Fatalf("status %d, output %q, want 2 %q", run.status, run.out, want)
			}
			if _, err := os.Lstat(su.socket); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("a socket was made: %v", err)
			}
		})
	}
}
