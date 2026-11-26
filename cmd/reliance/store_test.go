package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"reliance/internal/format"
	"reliance/internal/store"
)

var fixedTime = time.Date(2026, 12, 1, 14, 2, 0, 0, time.UTC)

const (
	initRecord     = `{"created":"2026-12-01T14:02:00Z","kind":"experiment"}` + "\n"
	newStoreRecord = `{"fault_count":0,"faults":[],"objects":0}` + "\n"
	cannotMake     = `{"problem":"cannot make a store here"}` + "\n"
	notAStore      = `{"problem":"not a store"}` + "\n"
	notSafe        = `{"problem":"store is not safe"}` + "\n"
)

// setClock replaces the clock of the program for one test.
func setClock(t *testing.T, now func() time.Time) {
	t.Helper()
	old := clock
	clock = now
	t.Cleanup(func() { clock = old })
}

func fixedClock(t *testing.T) {
	setClock(t, func() time.Time { return fixedTime })
}

// newStore makes a store of kind experiment through the command.
func newStore(t *testing.T) string {
	t.Helper()
	fixedClock(t)
	dir := filepath.Join(t.TempDir(), "store")
	expect(t, "store init", runArgs(nil, "store", "init", "--store", dir, "--kind", "experiment"), initRecord, 0)
	return dir
}

func TestStoreInitAndCheck(t *testing.T) {
	dir := newStore(t)
	expect(t, "store check", runArgs(nil, "store", "check", "--store", dir), newStoreRecord, 0)
	s, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if s.Kind() != store.Experiment || !s.Created().Equal(fixedTime) {
		t.Fatalf("kind %s, created %v", s.Kind(), s.Created())
	}
}

func TestStoreInitUsage(t *testing.T) {
	fixedClock(t)
	parent := t.TempDir()
	dir := filepath.Join(parent, "s")
	for _, args := range [][]string{
		{"store", "init", "--store", dir, "--kind", "other"},
		{"store", "init", "--store", dir},
		{"store", "init", "--store", dir, "--kind", "experiment", "--kind", "operator"},
		{"store", "init", "--store", dir, "--kind=operator"},
		{"store", "init", "--kind", "operator", "--store"},
		{"store", "init", "--store", dir, "--kind", "experiment", "--color", "yes"},
		{"store", "check", "--store", dir, "--kind", "experiment"},
		{"store", "check"},
	} {
		expect(t, fmt.Sprint(args), runArgs(nil, args...), usage, 2)
	}
	entries, err := os.ReadDir(parent)
	if err != nil || len(entries) != 0 {
		t.Fatalf("something was made: %v, %v", entries, err)
	}
}

func TestStoreEmptyPath(t *testing.T) {
	t.Chdir(t.TempDir())
	fixedClock(t)
	expect(t, "store init", runArgs(nil, "store", "init", "--store", "", "--kind", "experiment"), usage, 2)
	expect(t, "store check", runArgs(nil, "store", "check", "--store", ""), usage, 2)
	entries, err := os.ReadDir(".")
	if err != nil || len(entries) != 0 {
		t.Fatalf("something was made: %v, %v", entries, err)
	}
}

func TestStoreInitOnAFile(t *testing.T) {
	fixedClock(t)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "f"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	expect(t, "a directory that holds a file", runArgs(nil, "store", "init", "--store", dir, "--kind", "experiment"), cannotMake, 2)
}

func TestStoreValueAsItStands(t *testing.T) {
	t.Chdir(t.TempDir())
	fixedClock(t)
	got := runArgs(nil, "store", "init", "--store", "--kind", "--kind", "operator")
	expect(t, "a store named --kind", got, `{"created":"2026-12-01T14:02:00Z","kind":"operator"}`+"\n", 0)
	s, err := store.Open("--kind")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if s.Kind() != store.Operator {
		t.Fatalf("kind %s", s.Kind())
	}
}

func TestStoreSymbolicLinks(t *testing.T) {
	dir := newStore(t)
	t.Chdir(t.TempDir())
	if err := os.Symlink(dir, "link"); err != nil {
		t.Fatal(err)
	}
	empty := t.TempDir()
	if err := os.Symlink(empty, "empty"); err != nil {
		t.Fatal(err)
	}
	for _, spelling := range []string{"", "/", "/."} {
		expect(t, "store check on link"+spelling, runArgs(nil, "store", "check", "--store", "link"+spelling), notSafe, 3)
		expect(t, "store init on empty"+spelling, runArgs(nil, "store", "init", "--store", "empty"+spelling, "--kind", "experiment"), cannotMake, 2)
	}
	entries, err := os.ReadDir(empty)
	if err != nil || len(entries) != 0 {
		t.Fatalf("something was made: %v, %v", entries, err)
	}
}

func TestStoreCheckMachineFailure(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("the root user can open a directory of mode 0000")
	}
	dir := newStore(t)
	sub := filepath.Join(dir, "objects", "4f")
	if err := os.Mkdir(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(sub, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(sub, 0o700) })
	expect(t, "a directory of mode 0000", runArgs(nil, "store", "check", "--store", dir), `{"problem":"machine failure"}`+"\n", 4)
}

func TestStoreCheckProblems(t *testing.T) {
	fixedClock(t)
	plain := t.TempDir()
	if err := os.Chmod(plain, 0o700); err != nil {
		t.Fatal(err)
	}
	expect(t, "not a store", runArgs(nil, "store", "check", "--store", plain), notAStore, 3)
	dir := newStore(t)
	if err := os.Chmod(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	expect(t, "mode 0750", runArgs(nil, "store", "check", "--store", dir), notSafe, 3)
}

func TestStoreCheckSevenChanges(t *testing.T) {
	dir := newStore(t)
	s, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	unlock, err := s.Lock(time.Second)
	if err != nil {
		t.Fatal(err)
	}
	for _, data := range [][]byte{[]byte("[]"), {}} {
		if _, err := s.Put(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := unlock(); err != nil {
		t.Fatal(err)
	}
	s.Close()
	expect(t, "two objects", runArgs(nil, "store", "check", "--store", dir), `{"fault_count":0,"faults":[],"objects":2}`+"\n", 0)

	listObject := filepath.Join(dir, "objects", "4f", "53cda18c2baa0c0354bb5f9a3ecbe5ed12ab4d8e11ba873c2f11161202b945")
	emptyObject := filepath.Join(dir, "objects", "e3", "b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855")
	steps := []func() error{
		func() error { return os.Chmod(listObject, 0o600) },
		func() error { return os.WriteFile(listObject, []byte("[}"), 0o600) },
		func() error { return os.Chmod(emptyObject, 0o620) },
		func() error { return os.WriteFile(filepath.Join(dir, "my notes.txt"), nil, 0o600) },
		func() error { return os.WriteFile(filepath.Join(dir, "lines", "x"), nil, 0o600) },
		func() error { return os.Mkdir(filepath.Join(dir, "objects", "zz"), 0o700) },
		func() error { return os.WriteFile(filepath.Join(dir, "objects", "4f", "abc"), nil, 0o600) },
		func() error { return os.WriteFile(filepath.Join(dir, "objects", "ab"), nil, 0o600) },
	}
	for _, step := range steps {
		if err := step(); err != nil {
			t.Fatal(err)
		}
	}
	want := `{"fault_count":7,"faults":[{"reason":"unexpected entry","where":"lines/x"},{"reason":"unexpected entry","where":"my%20notes.txt"},{"reason":"does not match its name","where":"objects/4f/53cda18c2baa0c0354bb5f9a3ecbe5ed12ab4d8e11ba873c2f11161202b945"},{"reason":"unexpected entry","where":"objects/4f/abc"},{"reason":"wrong kind of entry","where":"objects/ab"},{"reason":"open to others","where":"objects/e3/b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"},{"reason":"unexpected entry","where":"objects/zz"}],"objects":2,"problem":"store has faults"}` + "\n"
	got := runArgs(nil, "store", "check", "--store", dir)
	expect(t, "the seven changes", got, want, 3)
	sum := sha256.Sum256([]byte(got.out))
	if len(got.out) != 566 || hex.EncodeToString(sum[:]) != "304445c922a36aa4614cf5a31a294a86d9ffb921eeeac4c84114931dd79e17bb" {
		t.Fatalf("record of %d bytes", len(got.out))
	}
}

func TestStoreCheckManyFaults(t *testing.T) {
	dir := newStore(t)
	for i := range 1500 {
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("x%04d", i)), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	got := runArgs(nil, "store", "check", "--store", dir)
	if got.status != 3 {
		t.Fatalf("status %d", got.status)
	}
	v, err := format.Decode([]byte(got.out[:len(got.out)-1]), format.DefaultLimits())
	if err != nil {
		t.Fatal(err)
	}
	f, err := format.ReadRecord(v, "", "fault_count", "faults", "objects", "problem")
	if err != nil {
		t.Fatal(err)
	}
	count, _ := f.Count("fault_count")
	faults, _ := f.List("faults")
	if count != 1500 || len(faults) != 1000 {
		t.Fatalf("fault_count %d, %d faults listed", count, len(faults))
	}
	firstWhere, _ := faults[0].Get("where")
	lastWhere, _ := faults[999].Get("where")
	if s, _ := firstWhere.AsString(); s != "x0000" {
		t.Fatalf("first %q", s)
	}
	if s, _ := lastWhere.AsString(); s != "x0999" {
		t.Fatalf("last %q", s)
	}
}
