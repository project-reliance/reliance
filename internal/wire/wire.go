// Package wire carries one request and one reply over a unix socket. It
// makes the socket, learns the account of the peer from the kernel, and
// keeps the size and time limits of a frame. It knows nothing about tasks:
// a handler gets the peer uid and the request document and gives the reply.
package wire

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"strings"
	"sync"
	"syscall"
	"time"

	"reliance/internal/format"
)

// Handler answers one request. peer is the uid the kernel reported.
type Handler interface {
	Handle(peer uint32, request format.Value) format.Value
}

const (
	// MaxRequest is the most bytes of a request frame, its line feed
	// included.
	MaxRequest = 1 << 20
	// MaxReply is the most bytes of a reply frame, its line feed included.
	MaxReply = 4 << 20
	// RequestTimeout is how long the service waits for a complete request.
	RequestTimeout = 10 * time.Second
)

// requestTimeout is RequestTimeout. Tests make it shorter.
var requestTimeout = RequestTimeout

// replyTimeout bounds the write of a reply, so a client that never reads
// cannot keep a connection open.
var replyTimeout = 30 * time.Second

// The limits of the connections that Serve serves at one time: all of
// them, and those of one uid. A connection over either limit is closed
// before any byte of it is read, so a flood of connections cannot make the
// service hold more than this many request buffers. Tests make them small.
var (
	maxConns       = 64
	maxConnsPerUID = 8
)

// umaskMu keeps two calls of Listen from changing the file creation mask of
// the process at the same time. The mask belongs to the whole process, so a
// file or directory that another goroutine makes during the bind gets the
// mask 0177 too. The service calls Listen once, before it serves; a caller
// that makes files at the same time must set their modes itself.
var umaskMu sync.Mutex

// Listen makes the socket at path: under the file creation mask 0177, so it
// starts at mode 0600 and no other account can connect, then with the group
// gid and mode 0660. It returns only when the socket has that group and
// mode. It refuses a path that exists.
func Listen(path string, gid int) (*net.UnixListener, error) {
	if gid < 0 {
		return nil, fmt.Errorf("listen on %s: the group %d is not a group", path, gid)
	}
	if _, err := os.Lstat(path); err == nil {
		return nil, fmt.Errorf("listen on %s: the path exists", path)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("listen on %s: %w", path, err)
	}
	l, err := listenPrivate(path)
	if err != nil {
		return nil, fmt.Errorf("listen on %s: %w", path, err)
	}
	if err := shareWithGroup(path, gid); err != nil {
		l.Close()
		return nil, fmt.Errorf("listen on %s: %w", path, err)
	}
	return l, nil
}

// listenPrivate binds the socket while the file creation mask is 0177.
func listenPrivate(path string) (*net.UnixListener, error) {
	umaskMu.Lock()
	defer umaskMu.Unlock()
	old := syscall.Umask(0o177)
	defer syscall.Umask(old)
	return net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
}

// shareWithGroup gives the socket the group gid and mode 0660, then checks
// that it has them.
func shareWithGroup(path string, gid int) error {
	if err := os.Lchown(path, -1, gid); err != nil {
		return err
	}
	if err := os.Chmod(path, 0o660); err != nil {
		return err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok || info.Mode().Type() != fs.ModeSocket || info.Mode().Perm() != 0o660 || int(st.Gid) != gid {
		return errors.New("the socket did not take the group and mode 0660")
	}
	return nil
}

// Serve accepts connections until the listener closes, and answers each
// one on its own. It serves at most maxConns connections at one time, and
// at most maxConnsPerUID of one uid. It returns nil when the listener is
// closed, after every connection it accepted has ended.
func Serve(l *net.UnixListener, h Handler) error {
	var wg sync.WaitGroup
	defer wg.Wait()
	limits := &connLimits{total: maxConns, perUID: maxConnsPerUID, byUID: map[uint32]int{}}
	var pause time.Duration
	for {
		c, err := l.AcceptUnix()
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return nil
			}
			// A failure such as too many open files can pass. The pause
			// keeps the loop from spinning while it lasts.
			pause = min(max(2*pause, 5*time.Millisecond), time.Second)
			time.Sleep(pause)
			continue
		}
		pause = 0
		// The uid comes from the kernel before any byte of the request is
		// read. A connection over a limit gets no read and no reply.
		peer, err := peerUID(c)
		if err != nil || !limits.take(peer) {
			c.Close()
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer c.Close()
			// The count ends before the close, so a client that has seen the
			// end of its reply finds its place free.
			defer limits.give(peer)
			serveConn(c, peer, h)
		}()
	}
}

// connLimits counts the connections in service, in all and for each uid.
type connLimits struct {
	mu            sync.Mutex
	total, perUID int // the limits, read once when Serve starts
	all           int
	byUID         map[uint32]int
}

// take counts one more connection of peer. It reports false, and counts
// nothing, when that connection would be over a limit.
func (l *connLimits) take(peer uint32) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.all >= l.total || l.byUID[peer] >= l.perUID {
		return false
	}
	l.all++
	l.byUID[peer]++
	return true
}

// give ends the count of one connection of peer.
func (l *connLimits) give(peer uint32) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.all--
	l.byUID[peer]--
	if l.byUID[peer] == 0 {
		delete(l.byUID, peer)
	}
}

// requestLimits are the limits of the strict decoder for a request.
func requestLimits() format.Limits {
	lim := format.DefaultLimits()
	lim.MaxBytes = MaxRequest
	return lim
}

// serveConn answers one connection of the account peer. The caller closes
// it.
func serveConn(c *net.UnixConn, peer uint32, h Handler) {
	if err := c.SetReadDeadline(time.Now().Add(requestTimeout)); err != nil {
		return
	}
	frame, status := readFrame(c, MaxRequest)
	var reply format.Value
	switch status {
	case frameComplete:
		request, err := format.Decode(frame, requestLimits())
		if err != nil {
			reply = Refusal("request invalid", nil)
		} else {
			reply = h.Handle(peer, request)
		}
	case frameTooLarge:
		reply = Refusal("request too large", nil)
	default:
		// No complete request in time, or the client went away: no reply.
		return
	}
	out := append(format.Canonical(reply), '\n')
	if len(out) > MaxReply {
		out = append(format.Canonical(Refusal("reply too large", nil)), '\n')
	}
	if err := c.SetWriteDeadline(time.Now().Add(replyTimeout)); err != nil {
		return
	}
	c.Write(out)
}

// peerUID gives the uid of the account at the other end of the connection,
// as the kernel reports it. For a client this is the account that made the
// listening socket.
func peerUID(c *net.UnixConn) (uint32, error) {
	raw, err := c.SyscallConn()
	if err != nil {
		return 0, err
	}
	var cred *syscall.Ucred
	var credErr error
	err = raw.Control(func(fd uintptr) {
		cred, credErr = syscall.GetsockoptUcred(int(fd), syscall.SOL_SOCKET, syscall.SO_PEERCRED)
	})
	if err != nil {
		return 0, err
	}
	if credErr != nil {
		return 0, credErr
	}
	return cred.Uid, nil
}

type frameStatus int

const (
	frameComplete frameStatus = iota
	frameTooLarge
	frameIncomplete
)

// readFrame reads up to the first line feed and gives the bytes before it.
// It never reads more than limit bytes, and it does not wait for bytes
// after the line feed. A frame whose line feed is not within limit bytes is
// too large. The end of the stream, a deadline or an error before the line
// feed leaves the frame incomplete.
func readFrame(c net.Conn, limit int) ([]byte, frameStatus) {
	buf := make([]byte, 0, min(limit, 64<<10))
	for {
		if len(buf) == cap(buf) {
			grown := make([]byte, len(buf), min(2*cap(buf), limit))
			copy(grown, buf)
			buf = grown
		}
		n, err := c.Read(buf[len(buf):cap(buf)])
		if i := bytes.IndexByte(buf[len(buf):len(buf)+n], '\n'); i >= 0 {
			return buf[:len(buf)+i], frameComplete
		}
		buf = buf[:len(buf)+n]
		if len(buf) >= limit {
			return nil, frameTooLarge
		}
		if err != nil {
			return nil, frameIncomplete
		}
	}
}

// The failures of Call. Each error that Call returns wraps one of them.
var (
	// ErrWrongServer: the socket is held by another account than the
	// service. Nothing was sent.
	ErrWrongServer = errors.New("wrong server")
	// ErrUnavailable: no connection, or no complete reply by the deadline.
	ErrUnavailable = errors.New("service unavailable")
	// ErrReplyInvalid: the reply is not the canonical text of a reply
	// document.
	ErrReplyInvalid = errors.New("reply invalid")
)

// Call connects, checks that the peer uid of the server is wantUID before
// it writes a byte, writes the request, and reads the reply up to its line
// feed. The deadline covers the whole exchange from the start of Call, so a
// server that sends slowly cannot hold the client past it. A refusal of the
// service is a reply, not an error.
func Call(path string, wantUID uint32, request format.Value, deadline time.Duration) (format.Value, error) {
	end := time.Now().Add(deadline)
	dialer := net.Dialer{Deadline: end}
	conn, err := dialer.Dial("unix", path)
	if err != nil {
		return format.Value{}, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	defer conn.Close()
	c, ok := conn.(*net.UnixConn)
	if !ok {
		return format.Value{}, fmt.Errorf("%w: not a unix connection", ErrUnavailable)
	}
	if err := c.SetDeadline(end); err != nil {
		return format.Value{}, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	peer, err := peerUID(c)
	if err != nil {
		return format.Value{}, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	if peer != wantUID {
		return format.Value{}, fmt.Errorf("%w: the socket belongs to uid %d, not %d", ErrWrongServer, peer, wantUID)
	}
	// A failed write is not the end: a server that refused a request
	// before reading all of it has still sent its reply.
	_, writeErr := c.Write(append(format.Canonical(request), '\n'))
	frame, status := readFrame(c, MaxReply)
	switch status {
	case frameTooLarge:
		return format.Value{}, fmt.Errorf("%w: no line feed within %d bytes", ErrReplyInvalid, MaxReply)
	case frameIncomplete:
		if writeErr != nil {
			return format.Value{}, fmt.Errorf("%w: %v", ErrUnavailable, writeErr)
		}
		return format.Value{}, fmt.Errorf("%w: no complete reply", ErrUnavailable)
	}
	return readReply(frame)
}

// readReply checks that a frame is the canonical text of a reply document
// with a boolean ok. Anything else could be mistaken for an answer of the
// service, so it is refused as a whole.
func readReply(frame []byte) (format.Value, error) {
	lim := format.DefaultLimits()
	lim.MaxBytes = MaxReply
	v, err := format.Decode(frame, lim)
	if err != nil {
		return format.Value{}, fmt.Errorf("%w: %v", ErrReplyInvalid, err)
	}
	if !bytes.Equal(format.Canonical(v), frame) {
		return format.Value{}, fmt.Errorf("%w: the reply is not canonical text", ErrReplyInvalid)
	}
	if err := format.CheckDocumentType(v, "reply"); err != nil {
		return format.Value{}, fmt.Errorf("%w: %v", ErrReplyInvalid, err)
	}
	if ok, found := v.Get("ok"); !found || ok.Kind() != format.KindBool {
		return format.Value{}, fmt.Errorf("%w: the field ok is not true or false", ErrReplyInvalid)
	}
	return v, nil
}

// Refusal builds {"format":1,"type":"reply","ok":false,"refusal":R,"detail":D or null}.
func Refusal(reason string, detail *string) format.Value {
	d := format.Null()
	if detail != nil {
		d = text(*detail)
	}
	return format.MustRecord(
		format.Field{Key: "detail", Value: d},
		format.Field{Key: "format", Value: format.MustInt(1)},
		format.Field{Key: "ok", Value: format.Bool(false)},
		format.Field{Key: "refusal", Value: text(reason)},
		format.Field{Key: "type", Value: format.MustString("reply")},
	)
}

// text gives a string value. Bytes that are not valid UTF-8 become U+FFFD,
// so a refusal can always be built.
func text(s string) format.Value {
	return format.MustString(strings.ToValidUTF8(s, "�"))
}
