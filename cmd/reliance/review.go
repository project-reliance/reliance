package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"reliance/internal/console"
	"reliance/internal/format"
	"reliance/internal/layer"
	"reliance/internal/wire"
)

// reviewTrustPath is the only place the console learns where the service
// is and which account runs it. Tests point it elsewhere.
var reviewTrustPath = "/etc/reliance/trust.json"

// The signing program and how it runs. It is the only program the console
// starts.
const (
	keygenPath    = "/usr/bin/ssh-keygen"
	signNamespace = "reliance-adopt-1"
	signTime      = 60 * time.Second
	// maxSignature bounds what the signer reads: an armored signature is a
	// text of at most 4,096 bytes.
	maxSignature = 4096
)

// runReview runs the maintainer's console: reliance review --task
// PROJECT/TASK --key PATH.
func runReview(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	opts, ok := parseOptions(args, "--task", "--key")
	if !ok || len(opts) != 2 || opts["--key"] == "" {
		return usageProblem(stdout, stderr, "review")
	}
	project, task, found := strings.Cut(opts["--task"], "/")
	if !found || !layer.IsProjectName(project) || !layer.IsTaskName(task) {
		return usageProblem(stdout, stderr, "review")
	}
	t, err := readReviewTrust(reviewTrustPath)
	if err != nil {
		say(stderr, "reliance review: the trust file does not read: "+err.Error())
		io.WriteString(stdout, "Problem: trust file invalid\n")
		return exitMachine
	}
	call := func(request format.Value, deadline time.Duration) (format.Value, error) {
		return wire.Call(t.socket, t.service, request, deadline)
	}
	return console.Run(project, task, opts["--key"], stdin, stdout, call, sshKeygenSign)
}

// reviewTrust holds the two facts of the trust file that the console needs.
type reviewTrust struct {
	socket  string
	service uint32
}

// readReviewTrust reads the trust file with the strict decoder. It checks
// every field name of the document, but only the fields it uses. It does
// not wait on an entry that is not a regular file.
func readReviewTrust(path string) (reviewTrust, error) {
	const maxTrustBytes = 1 << 20
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return reviewTrust{}, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return reviewTrust{}, err
	}
	if !info.Mode().IsRegular() {
		return reviewTrust{}, errors.New("the trust file is not a regular file")
	}
	data, err := io.ReadAll(io.LimitReader(f, maxTrustBytes+1))
	if err != nil {
		return reviewTrust{}, err
	}
	if len(data) > maxTrustBytes {
		return reviewTrust{}, fmt.Errorf("the trust file has more than %d bytes", maxTrustBytes)
	}
	lim := format.DefaultLimits()
	lim.MaxBytes = maxTrustBytes
	v, err := format.Decode(data, lim)
	if err != nil {
		return reviewTrust{}, err
	}
	doc, err := format.ReadDocument(v, "trust", "accounts", "group", "key", "namespace", "service", "socket", "store")
	if err != nil {
		return reviewTrust{}, err
	}
	service, err := doc.Int("service")
	if err != nil {
		return reviewTrust{}, err
	}
	if service < 0 || service > 1<<32-1 {
		return reviewTrust{}, errors.New("service is not a uid")
	}
	socket, err := doc.String("socket")
	if err != nil {
		return reviewTrust{}, err
	}
	if !strings.HasPrefix(socket, "/") || strings.IndexByte(socket, 0) >= 0 {
		return reviewTrust{}, errors.New("socket is not an absolute path")
	}
	return reviewTrust{socket: socket, service: uint32(service)}, nil
}

// limitedBuffer keeps at most limit bytes and notes that more came.
type limitedBuffer struct {
	buf   bytes.Buffer
	limit int
	over  bool
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	room := b.limit - b.buf.Len()
	if len(p) > room {
		b.over = true
		p = p[:max(room, 0)]
	}
	b.buf.Write(p)
	return len(p), nil
}

// sshKeygenSign signs the statement with exactly "/usr/bin/ssh-keygen -Y
// sign -f KEY -n reliance-adopt-1", the statement on standard input and the
// signature on standard output. The program gets no environment other than
// PATH, so it uses no agent, and it is stopped after 60 seconds.
func sshKeygenSign(statement []byte, keyPath string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), signTime)
	defer cancel()
	cmd := exec.CommandContext(ctx, keygenPath, "-Y", "sign", "-f", keyPath, "-n", signNamespace)
	cmd.Env = []string{"PATH=/usr/bin:/bin"}
	cmd.Stdin = bytes.NewReader(statement)
	stdout := &limitedBuffer{limit: maxSignature}
	stderr := &limitedBuffer{limit: 1024}
	cmd.Stdout, cmd.Stderr = stdout, stderr
	cmd.WaitDelay = 5 * time.Second
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("ssh-keygen: %v: %s", err, strings.TrimSpace(stderr.buf.String()))
	}
	if stdout.over {
		return "", fmt.Errorf("ssh-keygen: the signature has more than %d bytes", maxSignature)
	}
	signature := stdout.buf.String()
	if !utf8.ValidString(signature) || signature == "" {
		return "", errors.New("ssh-keygen: the signature is not a text")
	}
	return signature, nil
}
