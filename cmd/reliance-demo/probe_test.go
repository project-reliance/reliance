package main

import (
	"bytes"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"reliance/internal/format"
	"reliance/internal/wire"
)

// shortDir gives a new folder with a short path, because a socket path
// has room for only 107 bytes.
func shortDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "probe")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	// wire.Listen of a test that runs in parallel sets the file creation
	// mask of the whole process for a moment, so the directory may have
	// been made without its search bit.
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	return dir
}

// refuseAll answers every request with a refusal.
type refuseAll struct{}

func (refuseAll) Handle(peer uint32, request format.Value) format.Value {
	return wire.Refusal("not allowed", nil)
}

func writeFile(t *testing.T, path, text string) string {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// probeTrust writes a trust file that names the socket and the service
// uid.
func probeTrust(t *testing.T, dir, name, socket string, service int) string {
	return writeFile(t, filepath.Join(dir, name), fmt.Sprintf(`{"format":1,"type":"trust","store":"%s","service":%d,"group":%d,
 "socket":%q,"key":"ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl",
 "namespace":"reliance-adopt-1","accounts":[]}`, strings.Repeat("ab", 32), service, os.Getgid(), socket))
}

const decideRequest = `{"format":1,"type":"request","op":"decide","project":"ops","task":"deploy-window",` +
	`"expects":"0000000000000000000000000000000000000000000000000000000000000000","case":82,"chosen":null,"confirms":null}`

func TestSend(t *testing.T) {
	dir := shortDir(t)
	socket := filepath.Join(dir, "s.sock")
	l, err := wire.Listen(socket, os.Getgid())
	if err != nil {
		t.Fatal(err)
	}
	served := make(chan error, 1)
	go func() { served <- wire.Serve(l, refuseAll{}) }()
	defer func() {
		l.Close()
		<-served
	}()
	request := writeFile(t, filepath.Join(dir, "request.json"), decideRequest)
	tests := []struct {
		name   string
		trust  string
		status int
		out    string
	}{
		{"the service answers", probeTrust(t, dir, "good.json", socket, os.Getuid()), 0,
			`{"detail":null,"format":1,"ok":false,"refusal":"not allowed","type":"reply"}` + "\n"},
		{"another account holds the socket", probeTrust(t, dir, "wrong.json", socket, os.Getuid()+1), 4,
			`{"problem":"wrong server"}` + "\n"},
		{"no socket", probeTrust(t, dir, "none.json", filepath.Join(dir, "none.sock"), os.Getuid()), 4,
			`{"problem":"service unavailable"}` + "\n"},
		{"a trust file that does not read", writeFile(t, filepath.Join(dir, "bad.json"), `{"format":1}`), 2,
			`{"problem":"trust file invalid"}` + "\n"},
	}
	for _, tc := range tests {
		var stdout, stderr bytes.Buffer
		status := run([]string{"send", "--trust", tc.trust, "--request", request}, &stdout, &stderr, nil)
		if status != tc.status || stdout.String() != tc.out {
			t.Errorf("%s: status %d, output %q, want %d, %q (stderr %q)", tc.name, status, stdout.String(), tc.status, tc.out, stderr.String())
		}
	}
	var stdout, stderr bytes.Buffer
	notRequest := writeFile(t, filepath.Join(dir, "x.json"), `[1]`)
	if status := run([]string{"send", "--trust", tests[0].trust, "--request", notRequest}, &stdout, &stderr, nil); status != 2 {
		t.Errorf("a request that is not a record: status %d", status)
	}
}

// The fake server counts the bytes of each connection. A client that
// checks the server's uid connects and sends nothing; a client that
// does not check sends its request.
func TestFakeServer(t *testing.T) {
	dir := shortDir(t)
	socket := filepath.Join(dir, "fake.sock")
	l, err := wire.Listen(socket, os.Getgid())
	if err != nil {
		t.Fatal(err)
	}
	log := &lockedBuffer{}
	done := make(chan struct{})
	go func() {
		fakeServe(l, log, 2*time.Second)
		close(done)
	}()

	v, err := format.Decode([]byte(decideRequest), format.DefaultLimits())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := wire.Call(socket, uint32(os.Getuid())+1, v, 5*time.Second); err == nil || !strings.Contains(err.Error(), "wrong server") {
		t.Fatalf("a client that expects another server: %v", err)
	}
	if _, err := wire.Call(socket, uint32(os.Getuid()), v, 5*time.Second); err == nil {
		t.Fatal("the fake server answered")
	}
	c, err := net.Dial("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	c.Write([]byte("abc"))
	c.Close()
	// A request is only counted once its connection is read to its end.
	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(log.String(), "connection 3:") && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	l.Close()
	<-done
	want := fmt.Sprintf("connection 1: 0 bytes\nconnection 2: %d bytes\nconnection 3: 3 bytes\nstopped after 3 connections\n", len(decideRequest)+1)
	if log.String() != want {
		t.Fatalf("the log is\n%s\nwant\n%s", log.String(), want)
	}
}
