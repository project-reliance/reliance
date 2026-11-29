package main

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"reliance/internal/format"
	"reliance/internal/layer"
	"reliance/internal/layercmd"
	"reliance/internal/proto"
	"reliance/internal/store"
	"reliance/internal/wire"
)

func TestBuildCommandsUsage(t *testing.T) {
	h := strings.Repeat("a", 64)
	for _, args := range [][]string{
		{"accept"},
		{"accept", "--task", "deploy/window@1"},
		{"accept", "--source", "f"},
		{"accept", "--task", "deploy/window", "--source", "f"},
		{"accept", "--task", "deploy/window@0", "--source", "f"},
		{"accept", "--task", "deploy/window@01", "--source", "f"},
		{"accept", "--task", "Deploy/window@1", "--source", "f"},
		{"accept", "--task", "deploy@1", "--source", "f"},
		{"accept", "--task", "deploy/window@1", "--source", ""},
		{"accept", "--task", "deploy/window@1", "--source", "f", "--trust", "t"},
		{"accept", "--task", "deploy/window@1", "--task", "deploy/window@1"},
		{"accept", "--task=deploy/window@1", "--source", "f"},
		{"call"},
		{"call", "--release", h},
		{"call", "--input", "f"},
		{"call", "--release", strings.ToUpper(h), "--input", "f"},
		{"call", "--release", h[:63], "--input", "f"},
		{"call", "--release", h, "--input", ""},
		{"call", "--release", h, "--input", "f", "--other", "x"},
	} {
		expect(t, strings.Join(args, " "), runArgs(nil, args...), usage, 2)
	}
}

// callService answers every call with the value false.
type callService struct{}

func (callService) Handle(peer uint32, request format.Value) format.Value {
	input, _ := request.Get("input")
	outcome := format.Outcome{Kind: format.OutcomeValue, Value: format.Bool(false)}
	v, err := proto.EncodeReply(proto.CallReply{Outcome: outcome, Case: 0, Revision: 1,
		InputHash: format.Hash(input), OutcomeHash: format.Hash(outcome.Record())})
	if err != nil {
		return wire.Refusal("machine failure", nil)
	}
	return v
}

// The build commands find the service through the trust file and write
// one record. A value false is a success with status 0.
func TestBuildCommandsReadTheTrustFile(t *testing.T) {
	dir, err := os.MkdirTemp("", "build")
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
	go func() { done <- wire.Serve(l, callService{}) }()
	t.Cleanup(func() {
		l.Close()
		<-done
	})
	write := func(name, content string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	old := buildTrustPath
	t.Cleanup(func() { buildTrustPath = old })
	buildTrustPath = write("trust.json", `{"accounts":[],"format":1,"group":`+strconv.Itoa(os.Getgid())+
		`,"key":"ssh-ed25519 AAAA","namespace":"reliance-adopt-1","service":`+strconv.Itoa(os.Getuid())+
		`,"socket":"`+sock+`","store":"`+strings.Repeat("5", 64)+`","type":"trust"}`)
	input := write("input.json", `"x"`)
	release := strings.Repeat("e", 64)

	got := runArgs(nil, "call", "--release", release, "--input", input)
	want := `{"case":0,"input_hash":"` + format.Hash(format.MustString("x")) + `","outcome":{"kind":"value","value":false},"outcome_hash":"` +
		format.Hash(format.MustRecord(format.Field{Key: "kind", Value: format.MustString("value")}, format.Field{Key: "value", Value: format.Bool(false)})) +
		`","release":"` + release + `","revision":1}` + "\n"
	expect(t, "call", got, want, 0)

	// The service gives a call reply to an accept, which is not an answer.
	got = runArgs(nil, "accept", "--task", "deploy/window@1", "--source", input)
	expect(t, "accept", got, `{"problem":"reply invalid"}`+"\n", 4)
	if got.err == "" {
		t.Fatal("nothing on standard error")
	}

	buildTrustPath = filepath.Join(dir, "missing.json")
	expect(t, "no trust file", runArgs(nil, "call", "--release", release, "--input", input), `{"problem":"trust file invalid"}`+"\n", 4)
}

func TestLayerInitUsage(t *testing.T) {
	for _, args := range [][]string{
		{"layer"},
		{"layer", "other"},
		{"layer", "init"},
		{"layer", "init", "--store"},
		{"layer", "init", "--store", "s", "--store", "s"},
		{"layer", "init", "--store", "s", "--kind", "operator"},
		{"layer", "init", "--store=s"},
		{"layers", "init", "--store", "s"},
	} {
		expect(t, strings.Join(args, " "), runArgs(nil, args...), usage, 2)
	}
}

// setLayerRandom gives layer init fixed bytes for one test.
func setLayerRandom(t *testing.T, r io.Reader) {
	t.Helper()
	old := layerRandom
	layerRandom = r
	t.Cleanup(func() { layerRandom = old })
}

// layer init writes the identity and an empty registry and prints the
// identity. A second run refuses with "layer exists" and changes nothing.
func TestLayerInit(t *testing.T) {
	random := make([]byte, 64)
	for i := range random {
		random[i] = byte(i + 1)
	}
	setLayerRandom(t, bytes.NewReader(random))
	const id = "0102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f20"
	dir := newStore(t)

	expect(t, "layer init", runArgs(nil, "layer", "init", "--store", dir), `{"store":"`+id+`"}`+"\n", 0)
	files := map[string]string{
		"layer.json":    `{"format":1,"id":"` + id + `","type":"layer"}`,
		"registry.json": `{"format":1,"receipts":[],"releases":[],"tasks":[],"type":"registry"}`,
	}
	for name, want := range files {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || string(data) != want {
			t.Fatalf("%s: %q, %v, want %q", name, data, err, want)
		}
	}
	s, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	got, err := layer.LayerID(s)
	s.Close()
	if err != nil || got != id {
		t.Fatalf("the identity reads as %q, %v", got, err)
	}

	// The second run gets other bytes, and they must not reach the store.
	expect(t, "second layer init", runArgs(nil, "layer", "init", "--store", dir), `{"problem":"layer exists"}`+"\n", 2)
	for name, want := range files {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || string(data) != want {
			t.Fatalf("after the second run %s: %q, %v, want %q", name, data, err, want)
		}
	}
}

// layer init refuses a registry without an identity too.
func TestLayerInitWithARegistryOnly(t *testing.T) {
	dir := newStore(t)
	registry := `{"format":1,"receipts":[],"releases":[],"tasks":[],"type":"registry"}`
	if err := os.WriteFile(filepath.Join(dir, "registry.json"), []byte(registry), 0o600); err != nil {
		t.Fatal(err)
	}
	expect(t, "layer init", runArgs(nil, "layer", "init", "--store", dir), `{"problem":"layer exists"}`+"\n", 2)
	if _, err := os.Lstat(filepath.Join(dir, "layer.json")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("layer.json was written: %v", err)
	}
}

// A place that is not a store gives the problems of the store.
func TestLayerInitNeedsAStore(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "d")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	expect(t, "empty directory", runArgs(nil, "layer", "init", "--store", dir), notAStore, 3)
	expect(t, "nothing there", runArgs(nil, "layer", "init", "--store", filepath.Join(dir, "none")), notAStore, 3)
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	expect(t, "open to others", runArgs(nil, "layer", "init", "--store", dir), notSafe, 3)
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 0 {
		t.Fatalf("something was made: %v, %v", entries, err)
	}
}

func TestLayerCheckUsage(t *testing.T) {
	for _, args := range [][]string{
		{"layer", "check", "--store", "s"},
		{"layer", "check", "extra"},
		{"layer", "checks"},
	} {
		expect(t, strings.Join(args, " "), runArgs(nil, args...), usage, 2)
	}
}

// emptyMachine is a machine where nothing can be read, so the test never
// looks at the real setup and never runs sudo.
type emptyMachine struct{}

func (emptyMachine) Lstat(string) (layercmd.Entry, error) { return layercmd.Entry{}, fs.ErrNotExist }
func (emptyMachine) ReadFile(string) ([]byte, error)      { return nil, fs.ErrNotExist }
func (emptyMachine) ReadDir(string) ([]string, error)     { return nil, fs.ErrNotExist }
func (emptyMachine) Users() ([]layercmd.User, error)      { return nil, fs.ErrNotExist }
func (emptyMachine) Groups() ([]layercmd.Group, error)    { return nil, fs.ErrNotExist }
func (emptyMachine) HasSudoRule(string) (bool, error)     { return false, errors.New("no sudo here") }
func (emptyMachine) EffectiveUID() uint32                 { return 0 }

// layer check writes the record of the check and its status.
func TestLayerCheckOnAMachineWithoutASetup(t *testing.T) {
	old := layerMachine
	layerMachine = emptyMachine{}
	t.Cleanup(func() { layerMachine = old })
	got := runArgs(nil, "layer", "check")
	expect(t, "layer check", got, `{"faults":["/etc/reliance/trust.json does not read: file does not exist"],"problem":"setup not safe"}`+"\n", 2)
	if got.err == "" {
		t.Fatal("nothing on standard error")
	}
}

// A result without a record, or whose record and status disagree, is a
// fault of the program, never a success.
func TestResultThatBreaksTheRulesIsAFault(t *testing.T) {
	for name, res := range map[string]layercmd.Result{
		"no record":                {},
		"a problem with status 0":  {Record: problem("refused"), Status: 0},
		"no problem with status 1": {Record: format.MustRecord(format.Field{Key: "release", Value: format.MustString("x")}), Status: 1},
		"a list for a record":      {Record: format.List(nil), Status: 0},
	} {
		var out, errs strings.Builder
		status := emitResult(&out, &errs, "accept", res)
		if status != 5 || out.String() != `{"problem":"gate fault"}`+"\n" {
			t.Fatalf("%s: status %d, output %q", name, status, out.String())
		}
	}
}
