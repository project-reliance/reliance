package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"reliance/internal/format"
	"reliance/internal/wire"
)

// The two programs of the attack checks. demo/attacks.sh copies this
// command into a temporary folder and runs them as other accounts:
//
//	reliance-demo send --trust PATH --request FILE
//	reliance-demo fake-server --socket PATH --group GID --log FILE
//
// send is the client that any account can write for itself: it sends one
// request document to the socket that the trust file names, after it has
// checked the server's uid, and prints the reply. It shows that the
// service, not a client, keeps the roles. fake-server holds a socket as the
// account it runs as, answers nothing, and logs how many bytes each
// connection sent, so a check can show that a client sent nothing to a
// server of the wrong account.

// sendTime is the deadline of one exchange of send.
const sendTime = 30 * time.Second

// problemLine prints the record {"problem":reason}.
func problemLine(w io.Writer, reason string) {
	fmt.Fprintf(w, "%s\n", format.Canonical(format.MustRecord(format.Field{Key: "problem", Value: format.MustString(reason)})))
}

// clientTrust reads the two fields of a trust file that a client needs,
// the socket and the service uid, with the strict decoder.
func clientTrust(path string) (socket string, service uint32, err error) {
	data, err := readFile(path)
	if err != nil {
		return "", 0, err
	}
	v, err := format.Decode(data, format.DefaultLimits())
	if err != nil {
		return "", 0, err
	}
	f, err := format.ReadDocument(v, "trust", "accounts", "group", "key", "namespace", "service", "socket", "store")
	if err != nil {
		return "", 0, err
	}
	n, err := f.Int("service")
	if err != nil {
		return "", 0, err
	}
	if n < 0 || n > 1<<32-1 {
		return "", 0, errors.New("service is not a uid")
	}
	if socket, err = f.String("socket"); err != nil {
		return "", 0, err
	}
	if !strings.HasPrefix(socket, "/") {
		return "", 0, errors.New("socket is not an absolute path")
	}
	return socket, uint32(n), nil
}

func runSend(args []string, stdout, stderr io.Writer) int {
	opts, ok := parseOptions(args, "--trust", "--request")
	if !ok {
		fmt.Fprintln(stderr, "usage: reliance-demo send --trust PATH --request FILE")
		return exitUsage
	}
	socket, service, err := clientTrust(opts["--trust"])
	if err != nil {
		fmt.Fprintln(stderr, escapeLine("reliance-demo send: the trust file does not read: "+err.Error()))
		problemLine(stdout, "trust file invalid")
		return exitUsage
	}
	data, err := readFile(opts["--request"])
	var request format.Value
	if err == nil {
		lim := format.DefaultLimits()
		lim.MaxBytes = wire.MaxRequest
		request, err = format.Decode(data, lim)
	}
	if err == nil && request.Kind() != format.KindRecord {
		err = errors.New("the request is not a record")
	}
	if err != nil {
		fmt.Fprintln(stderr, escapeLine("reliance-demo send: the request does not read: "+err.Error()))
		problemLine(stdout, "request invalid")
		return exitUsage
	}
	reply, err := wire.Call(socket, service, request, sendTime)
	if err != nil {
		fmt.Fprintln(stderr, escapeLine("reliance-demo send: "+err.Error()))
		switch {
		case errors.Is(err, wire.ErrWrongServer):
			problemLine(stdout, "wrong server")
		case errors.Is(err, wire.ErrReplyInvalid):
			problemLine(stdout, "reply invalid")
		default:
			problemLine(stdout, "service unavailable")
		}
		return exitMachine
	}
	fmt.Fprintf(stdout, "%s\n", format.Canonical(reply))
	return exitDone
}

func runFakeServer(args []string, stdout, stderr io.Writer) int {
	opts, ok := parseOptions(args, "--socket", "--group", "--log")
	gid, err := strconv.Atoi(opts["--group"])
	if !ok || err != nil || gid < 0 {
		fmt.Fprintln(stderr, "usage: reliance-demo fake-server --socket PATH --group GID --log FILE")
		return exitUsage
	}
	log, err := os.OpenFile(opts["--log"], os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		fmt.Fprintln(stderr, escapeLine("reliance-demo fake-server: "+err.Error()))
		return exitMachine
	}
	defer log.Close()
	l, err := wire.Listen(opts["--socket"], gid)
	if err != nil {
		fmt.Fprintln(stderr, escapeLine("reliance-demo fake-server: "+err.Error()))
		return exitMachine
	}
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-stop
		l.Close()
	}()
	fakeServe(l, log, 5*time.Second)
	os.Remove(opts["--socket"])
	return exitDone
}

// fakeServe answers no connection. It reads each one up to its first line
// feed, its end or the deadline, closes it, and logs the number of bytes
// it got. It returns when the listener is closed.
func fakeServe(l net.Listener, log io.Writer, deadline time.Duration) {
	n := 0
	for {
		c, err := l.Accept()
		if errors.Is(err, net.ErrClosed) {
			break
		}
		if err != nil {
			time.Sleep(10 * time.Millisecond)
			continue
		}
		n++
		c.SetReadDeadline(time.Now().Add(deadline))
		got := 0
		buf := make([]byte, 4096)
		for got < wire.MaxRequest {
			k, err := c.Read(buf)
			got += k
			if err != nil || bytes.IndexByte(buf[:k], '\n') >= 0 {
				break
			}
		}
		c.Close()
		fmt.Fprintf(log, "connection %d: %d bytes\n", n, got)
	}
	fmt.Fprintf(log, "stopped after %d connections\n", n)
}
