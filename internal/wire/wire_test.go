package wire

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"reliance/internal/format"
)

// shortDir gives a new directory with a short path, because a socket path
// has room for only 107 bytes. It is removed when the test ends.
func shortDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "wire")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}

// echo is a handler that answers with the peer uid and the request it got.
// A request with the field "size" gets a reply of exactly that many bytes,
// with its line feed.
type echo struct {
	mu   sync.Mutex
	seen []format.Value
}

func (e *echo) Handle(peer uint32, request format.Value) format.Value {
	e.mu.Lock()
	e.seen = append(e.seen, request)
	e.mu.Unlock()
	if size, ok := request.Get("size"); ok {
		n, _ := size.AsInt()
		return paddedReply(int(n))
	}
	return format.MustRecord(
		format.Field{Key: "format", Value: format.MustInt(1)},
		format.Field{Key: "ok", Value: format.Bool(true)},
		format.Field{Key: "peer", Value: format.MustInt(int64(peer))},
		format.Field{Key: "request", Value: request},
		format.Field{Key: "type", Value: format.MustString("reply")},
	)
}

func (e *echo) requests() []format.Value {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]format.Value(nil), e.seen...)
}

// paddedReply gives a reply whose canonical text and line feed have exactly
// n bytes.
func paddedReply(n int) format.Value {
	build := func(pad string) format.Value {
		return format.MustRecord(
			format.Field{Key: "format", Value: format.MustInt(1)},
			format.Field{Key: "ok", Value: format.Bool(true)},
			format.Field{Key: "pad", Value: format.MustString(pad)},
			format.Field{Key: "type", Value: format.MustString("reply")},
		)
	}
	base := len(format.Canonical(build(""))) + 1
	if n < base {
		n = base
	}
	return build(strings.Repeat("x", n-base))
}

// startServer serves h on a new socket and gives its path. The server stops
// when the test ends, and the cleanup waits until Serve has returned.
func startServer(t *testing.T, h Handler) string {
	t.Helper()
	path := filepath.Join(shortDir(t), "s.sock")
	l, err := Listen(path, os.Getgid())
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- Serve(l, h) }()
	t.Cleanup(func() {
		l.Close()
		if err := <-done; err != nil {
			t.Errorf("Serve: %v", err)
		}
	})
	return path
}

// exchange sends the bytes on a new connection, without closing its write
// side, and gives every byte the server writes until it closes. It fails the
// test when the server does not close within the wait.
func exchange(t *testing.T, path string, send []byte, wait time.Duration) []byte {
	t.Helper()
	c, err := net.Dial("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	// The server may stop reading before every byte is sent, so the write
	// runs on its own and its error does not matter.
	go c.Write(send)
	if err := c.SetReadDeadline(time.Now().Add(wait)); err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(c)
	// A server that closes with bytes it did not read makes the kernel
	// report a reset after the reply. That is the end of the reply too.
	if err != nil && !errors.Is(err, syscall.ECONNRESET) {
		t.Fatalf("the server did not close the connection: %v (read %d bytes)", err, len(got))
	}
	return got
}

const (
	requestRead = `{"format":1,"op":"read","type":"request"}`
	tooLarge    = `{"detail":null,"format":1,"ok":false,"refusal":"request too large","type":"reply"}` + "\n"
	invalid     = `{"detail":null,"format":1,"ok":false,"refusal":"request invalid","type":"reply"}` + "\n"
	replyLarge  = `{"detail":null,"format":1,"ok":false,"refusal":"reply too large","type":"reply"}` + "\n"
)

func echoed(request string) string {
	return fmt.Sprintf(`{"format":1,"ok":true,"peer":%d,"request":%s,"type":"reply"}`+"\n", os.Getuid(), request)
}

// padded gives a valid request padded with spaces to exactly n bytes, line
// feed included.
func padded(n int) []byte {
	b := []byte(requestRead)
	b = append(b, bytes.Repeat([]byte(" "), n-len(b)-1)...)
	return append(b, '\n')
}

func TestFraming(t *testing.T) {
	path := startServer(t, &echo{})
	tests := []struct {
		name string
		send []byte
		want string
	}{
		{"one valid request", []byte(requestRead + "\n"), echoed(requestRead)},
		{"white space and any field order", []byte(` {"type":"request", "op":"read","format":1}` + "\n"), echoed(requestRead)},
		{"bytes after the line feed are ignored", []byte(requestRead + "\n" + `{"more`), echoed(requestRead)},
		{"a second request after the line feed is ignored", []byte(requestRead + "\n" + requestRead + "\n"), echoed(requestRead)},
		{"a frame of exactly the limit", padded(MaxRequest), echoed(requestRead)},
		{"no line feed up to the limit", bytes.Repeat([]byte(" "), MaxRequest), tooLarge},
		{"the line feed one byte past the limit", padded(MaxRequest + 1), tooLarge},
		{"more bytes than the limit", bytes.Repeat([]byte("{"), MaxRequest+4096), tooLarge},
		{"a frame that does not decode", []byte(`{"format":1,,}` + "\n"), invalid},
		{"a repeated key", []byte(`{"a":1,"a":2}` + "\n"), invalid},
		{"bytes that are not UTF-8", []byte("{\"a\":\"\xff\"}\n"), invalid},
		{"a fraction", []byte(`{"a":1.5}` + "\n"), invalid},
		{"an empty frame", []byte("\n"), invalid},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := exchange(t, path, tc.send, 5*time.Second)
			if string(got) != tc.want {
				t.Fatalf("reply %.200q, want %.200q", got, tc.want)
			}
		})
	}
}

func TestRequestReachesHandler(t *testing.T) {
	h := &echo{}
	path := startServer(t, h)
	exchange(t, path, []byte(` {"type":"request","op":"read","format":1}`+"\n"+"ignored"), 5*time.Second)
	seen := h.requests()
	if len(seen) != 1 || string(format.Canonical(seen[0])) != requestRead {
		t.Fatalf("the handler saw %d requests, want exactly %s", len(seen), requestRead)
	}
}

func TestReplySize(t *testing.T) {
	path := startServer(t, &echo{})
	request := func(n int) []byte {
		return []byte(fmt.Sprintf(`{"format":1,"op":"read","size":%d,"type":"request"}`+"\n", n))
	}
	got := exchange(t, path, request(MaxReply), 10*time.Second)
	if len(got) != MaxReply || !bytes.Equal(got, append(format.Canonical(paddedReply(MaxReply)), '\n')) {
		t.Fatalf("a reply of exactly the limit came back with %d bytes, want %d", len(got), MaxReply)
	}
	got = exchange(t, path, request(MaxReply+1), 10*time.Second)
	if string(got) != replyLarge {
		t.Fatalf("a reply over the limit gave %.200q, want %q", got, replyLarge)
	}
}

func TestNoRequestInTime(t *testing.T) {
	saved := requestTimeout
	requestTimeout = 300 * time.Millisecond
	t.Cleanup(func() { requestTimeout = saved })
	path := startServer(t, &echo{})
	for _, send := range []string{"", `{"format":1,"op":"read"`} {
		start := time.Now()
		got := exchange(t, path, []byte(send), 5*time.Second)
		took := time.Since(start)
		if len(got) != 0 {
			t.Fatalf("after %q the server replied %q, want no reply", send, got)
		}
		if took < 300*time.Millisecond {
			t.Fatalf("after %q the server closed after %v, before the timeout", send, took)
		}
	}
}

func TestListenModeAndGroup(t *testing.T) {
	path := filepath.Join(shortDir(t), "s.sock")
	l, err := Listen(path, os.Getgid())
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Type() != fs.ModeSocket {
		t.Fatalf("the path is %v, want a socket", info.Mode().Type())
	}
	if perm := info.Mode().Perm(); perm != 0o660 {
		t.Fatalf("the socket has mode %04o, want 0660", perm)
	}
	if gid := info.Sys().(*syscall.Stat_t).Gid; int(gid) != os.Getgid() {
		t.Fatalf("the socket has group %d, want %d", gid, os.Getgid())
	}
}

func TestListenRefusesExistingPath(t *testing.T) {
	dir := shortDir(t)
	file := filepath.Join(dir, "file")
	if err := os.WriteFile(file, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if l, err := Listen(file, os.Getgid()); err == nil {
		l.Close()
		t.Fatal("Listen took a path that holds a file")
	}
	if data, err := os.ReadFile(file); err != nil || string(data) != "keep" {
		t.Fatalf("the file changed: %q, %v", data, err)
	}

	sock := filepath.Join(dir, "s.sock")
	l, err := Listen(sock, os.Getgid())
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if l2, err := Listen(sock, os.Getgid()); err == nil {
		l2.Close()
		t.Fatal("Listen took a path that holds a socket")
	}
	if l, err := Listen(filepath.Join(dir, "other.sock"), -1); err == nil {
		l.Close()
		t.Fatal("Listen took a negative group")
	}
}

func TestRefusal(t *testing.T) {
	detail := "the reason"
	tests := []struct {
		reason string
		detail *string
		want   string
	}{
		{"stale state", nil, `{"detail":null,"format":1,"ok":false,"refusal":"stale state","type":"reply"}`},
		{"no result", &detail, `{"detail":"the reason","format":1,"ok":false,"refusal":"no result","type":"reply"}`},
	}
	for _, tc := range tests {
		if got := string(format.Canonical(Refusal(tc.reason, tc.detail))); got != tc.want {
			t.Errorf("Refusal(%q) = %s, want %s", tc.reason, got, tc.want)
		}
	}
}

// rawServer serves each connection with fn instead of Serve, so a test can
// play a server that breaks the rules. The cleanup waits for every fn.
func rawServer(t *testing.T, fn func(c *net.UnixConn)) string {
	t.Helper()
	path := filepath.Join(shortDir(t), "s.sock")
	l, err := Listen(path, os.Getgid())
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			c, err := l.AcceptUnix()
			if err != nil {
				return
			}
			wg.Add(1)
			go func() {
				defer wg.Done()
				defer c.Close()
				fn(c)
			}()
		}
	}()
	t.Cleanup(func() {
		l.Close()
		wg.Wait()
	})
	return path
}

// readRequest reads the request frame of a connection, so a raw server can
// answer it.
func readRequest(c *net.UnixConn) {
	c.SetReadDeadline(time.Now().Add(5 * time.Second))
	readFrame(c, MaxRequest)
	c.SetReadDeadline(time.Time{})
}

// waitForClose blocks until the client closes its end.
func waitForClose(c *net.UnixConn) {
	c.SetReadDeadline(time.Now().Add(10 * time.Second))
	io.Copy(io.Discard, c)
}

func readRequestValue() format.Value {
	return format.MustRecord(
		format.Field{Key: "format", Value: format.MustInt(1)},
		format.Field{Key: "op", Value: format.MustString("read")},
		format.Field{Key: "type", Value: format.MustString("request")},
	)
}

func ownUID() uint32 { return uint32(os.Getuid()) }

func TestCall(t *testing.T) {
	h := &echo{}
	path := startServer(t, h)
	reply, err := Call(path, ownUID(), readRequestValue(), 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if got := string(format.Canonical(reply)) + "\n"; got != echoed(requestRead) {
		t.Fatalf("reply %s, want %s", got, echoed(requestRead))
	}
	if seen := h.requests(); len(seen) != 1 || string(format.Canonical(seen[0])) != requestRead {
		t.Fatalf("the handler saw %v", seen)
	}
}

func TestCallGivesRefusalAsReply(t *testing.T) {
	path := rawServer(t, func(c *net.UnixConn) {
		readRequest(c)
		c.Write([]byte(`{"detail":null,"format":1,"ok":false,"refusal":"unknown task","type":"reply"}` + "\n"))
	})
	reply, err := Call(path, ownUID(), readRequestValue(), 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if ok, _ := reply.Get("ok"); !format.Equal(ok, format.Bool(false)) {
		t.Fatalf("reply %s, want ok false", format.Canonical(reply))
	}
}

func TestCallRefusesWrongServer(t *testing.T) {
	received := make(chan int, 1)
	path := rawServer(t, func(c *net.UnixConn) {
		c.SetReadDeadline(time.Now().Add(5 * time.Second))
		n, _ := io.Copy(io.Discard, c)
		received <- int(n)
	})
	_, err := Call(path, ownUID()+1, readRequestValue(), 5*time.Second)
	if !errors.Is(err, ErrWrongServer) {
		t.Fatalf("Call to a server of another account: %v, want ErrWrongServer", err)
	}
	if n := <-received; n != 0 {
		t.Fatalf("the client wrote %d bytes to a server of another account", n)
	}
}

func TestCallDeadline(t *testing.T) {
	const deadline = 400 * time.Millisecond
	tests := []struct {
		name  string
		serve func(c *net.UnixConn)
	}{
		{"part of a reply and then nothing", func(c *net.UnixConn) {
			readRequest(c)
			c.Write([]byte(`{"format":1`))
			waitForClose(c)
		}},
		{"a reply that comes one byte at a time", func(c *net.UnixConn) {
			readRequest(c)
			for {
				if _, err := c.Write([]byte(" ")); err != nil {
					return
				}
				time.Sleep(20 * time.Millisecond)
			}
		}},
		{"a server that never reads", func(c *net.UnixConn) {
			waitForClose(c)
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			path := rawServer(t, tc.serve)
			start := time.Now()
			_, err := Call(path, ownUID(), readRequestValue(), deadline)
			took := time.Since(start)
			if !errors.Is(err, ErrUnavailable) {
				t.Fatalf("Call: %v, want ErrUnavailable", err)
			}
			if took < deadline || took > deadline+2*time.Second {
				t.Fatalf("Call returned after %v, want it at the deadline of %v", took, deadline)
			}
		})
	}
}

func TestCallUnavailable(t *testing.T) {
	missing := filepath.Join(shortDir(t), "none.sock")
	if _, err := Call(missing, ownUID(), readRequestValue(), time.Second); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("Call with no socket: %v, want ErrUnavailable", err)
	}
	closes := rawServer(t, func(c *net.UnixConn) { readRequest(c) })
	if _, err := Call(closes, ownUID(), readRequestValue(), 5*time.Second); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("Call to a server that closes with no reply: %v, want ErrUnavailable", err)
	}
}

func TestCallReplyInvalid(t *testing.T) {
	tests := []struct {
		name  string
		reply string
	}{
		{"not a document", "hello\n"},
		{"not a record", "[1]\n"},
		{"a repeated key", `{"format":1,"ok":true,"ok":true,"type":"reply"}` + "\n"},
		{"the wrong type", `{"format":1,"ok":true,"type":"request"}` + "\n"},
		{"the wrong format", `{"format":2,"ok":true,"type":"reply"}` + "\n"},
		{"no ok", `{"format":1,"type":"reply"}` + "\n"},
		{"ok not a boolean", `{"format":1,"ok":1,"type":"reply"}` + "\n"},
		{"not canonical text", `{"type":"reply","format":1,"ok":true}` + "\n"},
		{"no line feed within the limit", strings.Repeat(" ", MaxReply)},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			path := rawServer(t, func(c *net.UnixConn) {
				readRequest(c)
				c.Write([]byte(tc.reply))
				waitForClose(c)
			})
			if _, err := Call(path, ownUID(), readRequestValue(), 5*time.Second); !errors.Is(err, ErrReplyInvalid) {
				t.Fatalf("Call: %v, want ErrReplyInvalid", err)
			}
		})
	}
}

// holdingHandler answers each request only after release is closed, so a
// test can keep connections in service. Each request that arrives sends on
// entered.
type holdingHandler struct {
	entered chan struct{}
	release chan struct{}
}

func (h *holdingHandler) Handle(peer uint32, request format.Value) format.Value {
	h.entered <- struct{}{}
	<-h.release
	return (&echo{}).Handle(peer, request)
}

// setConnLimits sets the limits of the connections served at one time for
// one test.
func setConnLimits(t *testing.T, total, perUID int) {
	savedTotal, savedPerUID := maxConns, maxConnsPerUID
	maxConns, maxConnsPerUID = total, perUID
	t.Cleanup(func() { maxConns, maxConnsPerUID = savedTotal, savedPerUID })
}

// askOnce sends the bytes on a new connection and gives every byte the
// server writes until it closes. Unlike exchange it can run in its own
// goroutine.
func askOnce(path string, send []byte, wait time.Duration) ([]byte, error) {
	c, err := net.Dial("unix", path)
	if err != nil {
		return nil, err
	}
	defer c.Close()
	go c.Write(send)
	if err := c.SetReadDeadline(time.Now().Add(wait)); err != nil {
		return nil, err
	}
	got, err := io.ReadAll(c)
	if err != nil && !errors.Is(err, syscall.ECONNRESET) {
		return got, err
	}
	return got, nil
}

// A connection over the limit of all connections, or over the limit of
// one uid, is closed with no reply, while the held connections still get
// their replies. Once they end, a new connection is served. Every
// connection of a test comes from the uid of the test, so the smaller
// limit is the one that is reached.
func TestServeBoundsConnections(t *testing.T) {
	tests := []struct {
		name          string
		total, perUID int
	}{
		{"over the limit of all connections", 2, 8},
		{"over the limit of one uid", 8, 2},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			setConnLimits(t, tc.total, tc.perUID)
			h := &holdingHandler{entered: make(chan struct{}, 16), release: make(chan struct{})}
			path := startServer(t, h)
			var once sync.Once
			free := func() { once.Do(func() { close(h.release) }) }
			// This cleanup runs before the server stops, so Serve can end.
			t.Cleanup(free)

			type result struct {
				got []byte
				err error
			}
			held := make([]chan result, 2)
			for i := range held {
				held[i] = make(chan result, 1)
				go func() {
					got, err := askOnce(path, []byte(requestRead+"\n"), 30*time.Second)
					held[i] <- result{got, err}
				}()
			}
			for range held {
				select {
				case <-h.entered:
				case <-time.After(10 * time.Second):
					t.Fatal("a held connection did not reach the handler in 10 seconds")
				}
			}

			start := time.Now()
			got, err := askOnce(path, []byte(requestRead+"\n"), 5*time.Second)
			if err != nil || len(got) != 0 {
				t.Fatalf("the connection over the limit got %q, %v; want it closed with no reply", got, err)
			}
			if took := time.Since(start); took > 2*time.Second {
				t.Fatalf("the connection over the limit was closed after %v, not at once", took)
			}

			free()
			for _, ch := range held {
				select {
				case r := <-ch:
					if r.err != nil || string(r.got) != echoed(requestRead) {
						t.Fatalf("a held connection got %q, %v; want %q", r.got, r.err, echoed(requestRead))
					}
				case <-time.After(30 * time.Second):
					t.Fatal("a held connection got no reply in 30 seconds")
				}
			}
			got, err = askOnce(path, []byte(requestRead+"\n"), 5*time.Second)
			if err != nil || string(got) != echoed(requestRead) {
				t.Fatalf("a connection after the held ones ended got %q, %v; want %q", got, err, echoed(requestRead))
			}
		})
	}
}

func TestServeEndsWhenListenerCloses(t *testing.T) {
	path := filepath.Join(shortDir(t), "s.sock")
	l, err := Listen(path, os.Getgid())
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- Serve(l, &echo{}) }()
	l.Close()
	select {
	case err := <-done:
		if err != nil && !errors.Is(err, net.ErrClosed) {
			t.Fatalf("Serve: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Serve did not return after the listener closed")
	}
}
