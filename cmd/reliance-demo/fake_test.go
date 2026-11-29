package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"reliance/internal/console"
	"reliance/internal/dialect"
	"reliance/internal/format"
	"reliance/internal/layer"
	"reliance/internal/layercmd"
	"reliance/internal/profile"
	"reliance/internal/service"
	"reliance/internal/store"
	"reliance/internal/tabulate"
	"reliance/internal/wire"
)

// The accounts of the story, with the uids of the test machine. The
// maintainer account does not exist there yet, so it gets a uid that no
// other account has.
var storyUIDs = map[string]uint32{
	"rltest-service": 1000,
	"rltest-asst-a":  1001,
	"rltest-asst-b":  1002,
	"rltest-ci":      1003,
	"rltest-maint":   1010,
}

const (
	clientGID  = 1005
	keygenPath = "/usr/bin/ssh-keygen"
)

// trustAccount is one entry of the trust file of a test world.
type trustAccount struct {
	name     string
	role     string
	projects []string
}

// storyAccounts are the enrolled accounts of the story.
func storyAccounts() []trustAccount {
	return []trustAccount{
		{"rltest-maint", "maintainer", nil},
		{"rltest-asst-a", "assistant", []string{"ops"}},
		{"rltest-asst-b", "assistant", []string{"ops"}},
		{"rltest-ci", "build", []string{"ops"}},
	}
}

// seeded is a random source that gives the same bytes for the same seed:
// the SHA-256 of the seed and a counter, block after block.
type seeded struct {
	mu    sync.Mutex
	seed  string
	n     uint64
	block []byte
}

func (s *seeded) Read(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range p {
		if len(s.block) == 0 {
			h := sha256.Sum256(binary.BigEndian.AppendUint64([]byte(s.seed), s.n))
			s.n++
			s.block = h[:]
		}
		p[i] = s.block[0]
		s.block = s.block[1:]
	}
	return len(p), nil
}

// testKey is an ed25519 key that ssh-keygen made in a temporary directory,
// with no agent and no home of the user.
type testKey struct {
	path, line string
}

func newTestKey(t *testing.T) testKey {
	t.Helper()
	if _, err := os.Stat(keygenPath); err != nil {
		t.Skip("ssh-keygen is missing")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "maintainer")
	runKeygen(t, dir, "-q", "-t", "ed25519", "-N", "", "-C", "", "-f", path)
	pub, err := os.ReadFile(path + ".pub")
	if err != nil {
		t.Fatal(err)
	}
	fields := strings.Fields(string(pub))
	if len(fields) < 2 {
		t.Fatalf("the public key %q does not read", pub)
	}
	return testKey{path: path, line: fields[0] + " " + fields[1]}
}

func runKeygen(t *testing.T, dir string, args ...string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, keygenPath, args...)
	cmd.Dir = dir
	cmd.Env = []string{"HOME=" + dir, "PATH=/usr/bin:/bin"}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("ssh-keygen %v: %v\n%s", args, err, out)
	}
}

// sign signs the statement as reliance review does: ssh-keygen with the
// statement on standard input and only PATH in the environment.
func sign(statement []byte, keyPath string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, keygenPath, "-Y", "sign", "-f", keyPath, "-n", layer.AdoptNamespace)
	cmd.Env = []string{"PATH=/usr/bin:/bin"}
	cmd.Stdin = bytes.NewReader(statement)
	var out, errs bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errs
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("ssh-keygen: %v: %s", err, errs.String())
	}
	return out.String(), nil
}

// world is one machine of the story in this process: a store with its
// layer, a trust file, the service handler over them, and a fake of the
// accounts that runs each program of the story against the handler with
// the uid of its account.
type world struct {
	t         *testing.T
	dir       string
	trustPath string
	storeID   string
	key       testKey
	svc       *service.Service
	runner    *inProcessStarter
	host      *fakeHost
}

// newWorld makes a world. The random source gives the store identity and
// the challenges, so two worlds with the same seed and the same key make
// the same documents.
func newWorld(t *testing.T, seed string, key testKey, accounts []trustAccount) *world {
	t.Helper()
	w := &world{t: t, dir: t.TempDir(), key: key, runner: &inProcessStarter{}}
	random := &seeded{seed: seed}
	now := time.Date(2026, 11, 28, 9, 0, 0, 0, time.UTC)
	dir := filepath.Join(w.dir, "store")
	if err := store.Init(dir, store.Operator, now); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	if w.storeID, err = layer.InitLayer(st, random); err != nil {
		t.Fatal(err)
	}
	w.trustPath = filepath.Join(w.dir, "trust.json")
	w.writeTrust(accounts)
	w.svc, err = service.New(service.Config{
		Store: st, TrustPath: w.trustPath, Binary: strings.Repeat("ab", 32),
		Profile: profile.Default(profile.ThisGate()), Gate: tabulate.Identity{Version: "0.3.0-dev", Revision: "unknown"},
		Start: w.runner.start, Random: random, Now: func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	w.host = &fakeHost{t: t, w: w}
	return w
}

// trustText gives a trust file with these accounts and the given socket
// and service uid.
func (w *world) trustText(accounts []trustAccount, socket string, serviceUID int) string {
	items := make([]string, len(accounts))
	for i, a := range accounts {
		projects := make([]string, len(a.projects))
		for j, p := range a.projects {
			projects[j] = `"` + p + `"`
		}
		items[i] = fmt.Sprintf(`{"uid":%d,"role":"%s","projects":[%s]}`, storyUIDs[a.name], a.role, strings.Join(projects, ","))
	}
	return fmt.Sprintf(`{"format":1,"type":"trust","store":"%s","service":%d,"group":%d,"socket":"%s","key":"%s","namespace":"reliance-adopt-1","accounts":[%s]}`,
		w.storeID, serviceUID, clientGID, socket, w.key.line, strings.Join(items, ","))
}

func (w *world) writeTrust(accounts []trustAccount) {
	w.t.Helper()
	text := w.trustText(accounts, "/var/lib/reliance/sock/service.sock", int(storyUIDs["rltest-service"]))
	if err := os.WriteFile(w.trustPath, []byte(text), 0o644); err != nil {
		w.t.Fatal(err)
	}
}

// fakeHost is the Runner of the tests. It runs reliance-mcp, reliance
// review, reliance accept and reliance call in this process, each against
// the service handler with the uid of the account it runs as.
type fakeHost struct {
	t *testing.T
	w *world

	mu      sync.Mutex
	started []string
	// clientTrust holds, for each uid, a trust file that points the build
	// commands to a socket served for that uid alone.
	clientTrust map[uint32]string
	// acceptRecord, when set, replaces the record of reliance accept, so a
	// test can give the driver a record that the service would not give.
	acceptRecord func(record format.Value) format.Value
}

func (h *fakeHost) Start(account, program string, args []string) (*Process, error) {
	uid, ok := storyUIDs[account]
	if !ok {
		return nil, fmt.Errorf("the account %s does not exist", account)
	}
	h.mu.Lock()
	h.started = append(h.started, account+" "+program+" "+strings.Join(args, " "))
	h.mu.Unlock()
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	errs := &lockedBuffer{}
	done := make(chan int, 1)
	go func() {
		status := h.play(uid, program, args, inR, outW, errs)
		outW.Close()
		inR.CloseWithError(errors.New("the program has ended"))
		done <- status
	}()
	var once sync.Once
	var status int
	wait := func() (int, string) {
		once.Do(func() { status = <-done })
		return status, errs.String()
	}
	kill := func() {
		inR.CloseWithError(errors.New("killed"))
		outW.CloseWithError(errors.New("killed"))
	}
	return &Process{Stdin: inW, Stdout: outR, Wait: wait, Kill: kill}, nil
}

// play runs one program and gives its exit status.
func (h *fakeHost) play(uid uint32, program string, args []string, in io.Reader, out io.Writer, errs io.Writer) int {
	switch {
	case program == mcpProgram && len(args) == 0:
		return fakeMCP(h.w.svc, uid, in, out)
	case program == relianceProgram && len(args) == 5 && args[0] == "review" && args[1] == "--task" && args[3] == "--key":
		project, task, _ := strings.Cut(args[2], "/")
		client := func(request format.Value, _ time.Duration) (format.Value, error) {
			return h.w.svc.Handle(uid, request), nil
		}
		return console.Run(project, task, args[4], in, out, client, sign)
	case program == relianceProgram && len(args) == 5 && args[0] == "accept" && args[1] == "--task" && args[3] == "--source":
		project, task, revision, ok := layer.ParseRef(args[2])
		if !ok {
			return 2
		}
		res := layercmd.Accept(h.trustFor(uid), project, task, revision, args[4])
		if h.acceptRecord != nil {
			res.Record = h.acceptRecord(res.Record)
		}
		return emitRecord(out, errs, res)
	case program == relianceProgram && len(args) == 5 && args[0] == "call" && args[1] == "--release" && args[3] == "--input":
		return emitRecord(out, errs, layercmd.Call(h.trustFor(uid), args[2], args[4]))
	}
	fmt.Fprintf(errs, "the fake cannot run %s %v\n", program, args)
	return 2
}

func emitRecord(out, errs io.Writer, res layercmd.Result) int {
	if res.Note != "" {
		fmt.Fprintln(errs, res.Note)
	}
	out.Write(append(format.Canonical(res.Record), '\n'))
	return res.Status
}

// asAccount serves the requests of one socket as one uid, so the build
// commands reach the handler as their account.
type asAccount struct {
	svc *service.Service
	uid uint32
}

func (a asAccount) Handle(_ uint32, request format.Value) format.Value {
	return a.svc.Handle(a.uid, request)
}

// trustFor gives the path of a trust file that names a socket served as
// uid, and starts that socket on first use. The socket is held by this
// process, so the trust file names this process's uid as the service.
func (h *fakeHost) trustFor(uid uint32) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	if path, ok := h.clientTrust[uid]; ok {
		return path
	}
	if h.clientTrust == nil {
		h.clientTrust = map[uint32]string{}
	}
	// A socket path has room for only 107 bytes.
	dir, err := os.MkdirTemp("", "demo")
	if err != nil {
		h.t.Error(err)
		return ""
	}
	h.t.Cleanup(func() { os.RemoveAll(dir) })
	// wire.Listen of a story that runs in parallel sets the file creation
	// mask of the whole process for a moment, so the directory may have
	// been made without its search bit.
	if err := os.Chmod(dir, 0o700); err != nil {
		h.t.Error(err)
		return ""
	}
	socket := filepath.Join(dir, "s.sock")
	l, err := wire.Listen(socket, os.Getgid())
	if err != nil {
		h.t.Error(err)
		return ""
	}
	served := make(chan error, 1)
	go func() { served <- wire.Serve(l, asAccount{svc: h.w.svc, uid: uid}) }()
	h.t.Cleanup(func() {
		l.Close()
		<-served
	})
	path := filepath.Join(dir, "trust.json")
	text := h.w.trustText(storyAccounts(), socket, os.Getuid())
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		h.t.Error(err)
		return ""
	}
	h.clientTrust[uid] = path
	return path
}

// lockedBuffer is a buffer that two goroutines may use.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// fakeMCP is the adapter of the tests: it answers the lines of an MCP
// client as reliance-mcp does, and sends each tool call to the handler as
// one request of uid. Its tool results have the header line of the
// adapter, then the canonical text of the reply.
func fakeMCP(svc *service.Service, uid uint32, in io.Reader, out io.Writer) int {
	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 0, 64<<10), 16<<20)
	lim := format.DefaultLimits()
	lim.MaxBytes = 16 << 20
	send := func(id format.Value, key string, v format.Value) bool {
		resp := format.MustRecord(
			format.Field{Key: "id", Value: id},
			format.Field{Key: "jsonrpc", Value: format.MustString("2.0")},
			format.Field{Key: key, Value: v},
		)
		_, err := out.Write(append(format.Canonical(resp), '\n'))
		return err == nil
	}
	for sc.Scan() {
		msg, err := format.Decode(sc.Bytes(), lim)
		if err != nil {
			return 4
		}
		methodValue, _ := msg.Get("method")
		method, _ := methodValue.AsString()
		id, hasID := msg.Get("id")
		if !hasID {
			continue
		}
		params, _ := msg.Get("params")
		var ok bool
		switch method {
		case "initialize":
			ok = send(id, "result", format.MustRecord(
				format.Field{Key: "capabilities", Value: format.MustRecord(format.Field{Key: "tools", Value: format.MustRecord()})},
				format.Field{Key: "protocolVersion", Value: format.MustString("2025-06-18")},
				format.Field{Key: "serverInfo", Value: format.MustRecord(
					format.Field{Key: "name", Value: format.MustString("reliance")},
					format.Field{Key: "version", Value: format.MustString("0.1.0-dev")},
				)},
			))
		case "tools/list":
			var tools []format.Value
			for _, name := range []string{"propose", "read", "submit"} {
				tools = append(tools, format.MustRecord(format.Field{Key: "name", Value: format.MustString(name)}))
			}
			ok = send(id, "result", format.MustRecord(format.Field{Key: "tools", Value: format.List(tools)}))
		case "tools/call":
			nameValue, _ := params.Get("name")
			name, _ := nameValue.AsString()
			arguments, _ := params.Get("arguments")
			fields, _ := arguments.AsRecord()
			fields = append(fields,
				format.Field{Key: "format", Value: format.MustInt(1)},
				format.Field{Key: "op", Value: format.MustString(name)},
				format.Field{Key: "type", Value: format.MustString("request")},
			)
			request, err := format.Record(fields)
			if err != nil {
				return 4
			}
			reply := svc.Handle(uid, request)
			okValue, _ := reply.Get("ok")
			accepted, _ := okValue.AsBool()
			ok = send(id, "result", format.MustRecord(
				format.Field{Key: "content", Value: format.List([]format.Value{format.MustRecord(
					format.Field{Key: "text", Value: format.MustString(replyHeader + string(format.Canonical(reply)))},
					format.Field{Key: "type", Value: format.MustString("text")},
				)})},
				format.Field{Key: "isError", Value: format.Bool(!accepted)},
			))
		default:
			ok = send(id, "error", format.MustRecord(
				format.Field{Key: "code", Value: format.MustInt(-32601)},
				format.Field{Key: "message", Value: format.MustString("Method not found")},
			))
		}
		if !ok {
			return 4
		}
	}
	return 0
}

// inProcess is the runner of generated code in these tests. It runs a
// source in this process through the dialect, under the step limit and the
// value size limit of the profile, and gives a value as its canonical
// text, as a worker does. It has none of the restrictions of a worker, so
// it exists only in a test file.
type inProcess struct {
	lim    dialect.Limits
	module *dialect.Module
	params map[string]int
}

// inProcessStarter starts in-process runners.
type inProcessStarter struct{}

func (s *inProcessStarter) start(ctx context.Context, role tabulate.Role, p *profile.Profile) (tabulate.Runner, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return &inProcess{lim: dialect.Limits{Steps: p.Steps(), ValueBytes: p.ValueBytes()}}, nil
}

func (r *inProcess) Load(ctx context.Context, source []byte, needs []dialect.Need) error {
	if r.module != nil {
		return errors.New("in-process runner: a runner loads one source once")
	}
	m, lerr := dialect.Load(source, needs, r.lim)
	if lerr != nil {
		return lerr
	}
	r.module = m
	r.params = make(map[string]int, len(needs))
	for _, n := range needs {
		r.params[n.Name] = n.Params
	}
	return nil
}

func (r *inProcess) Call(ctx context.Context, name string, args ...format.Value) (format.OutcomeKind, []byte, error) {
	if r.module == nil {
		return 0, nil, errors.New("in-process runner: call before a load")
	}
	// The dialect panics on a call that is not one of the needs; a worker
	// would refuse it, so this runner refuses it too.
	if n, ok := r.params[name]; !ok || n != len(args) {
		return 0, nil, errors.New("in-process runner: a call of a function that was not needed")
	}
	o := r.module.Call(name, args...)
	if o.Kind != format.OutcomeValue {
		return o.Kind, nil, nil
	}
	return format.OutcomeValue, format.Canonical(o.Value), nil
}

func (r *inProcess) Stop() {}
