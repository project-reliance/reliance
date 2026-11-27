package store

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"syscall"
	"testing"
	"time"
)

// storeTime is the time of the worked examples.
var storeTime = time.Date(2026, 12, 1, 14, 2, 0, 0, time.UTC)

const (
	experimentDocument = `{"created":"2026-12-01T14:02:00Z","format":1,"kind":"experiment","type":"store"}`
	experimentHash     = "5131baeeb168f583eeb61c5b8f4ff411ea47538cc97f930b44697ef057712d1e"
	operatorDocument   = `{"created":"2026-12-01T14:02:00Z","format":1,"kind":"operator","type":"store"}`
	operatorHash       = "355078c23d3b41a1768ea4daecd804257e8564d50c7518943e3f1746eccbe5b0"
)

// isProblem reports whether err wraps one of the five problems.
func isProblem(err error) bool {
	for _, p := range []error{ErrNotAStore, ErrUnsafe, ErrLocked, ErrEvidenceMissing, ErrCannotMake} {
		if errors.Is(err, p) {
			return true
		}
	}
	return false
}

// entryNames lists the names in dir, sorted.
func entryNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	return names
}

func permOf(t *testing.T, path string) os.FileMode {
	t.Helper()
	fi, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	return fi.Mode().Perm()
}

// restoreMode gives path the mode 0700 at the end of the test,
// so that the temporary directory can be removed.
func restoreMode(t *testing.T, path string) {
	t.Cleanup(func() { os.Chmod(path, 0o700) })
}

func wantLayout(t *testing.T, dir string, kind Kind, document, hash string) {
	t.Helper()
	want := []string{"cache", "counts", "lines", "lock", "objects", "store.json", "tmp"}
	if got := entryNames(t, dir); !equalStrings(got, want) {
		t.Fatalf("entries = %q; want %q", got, want)
	}
	if p := permOf(t, dir); p != 0o700 {
		t.Errorf("store directory mode = %o; want 700", p)
	}
	for _, name := range []string{"objects", "lines", "counts", "cache", "tmp"} {
		path := filepath.Join(dir, name)
		fi, err := os.Lstat(path)
		if err != nil {
			t.Fatal(err)
		}
		if !fi.IsDir() || fi.Mode().Perm() != 0o700 {
			t.Errorf("%s: mode %v; want a directory with mode 0700", name, fi.Mode())
		}
		if names := entryNames(t, path); len(names) != 0 {
			t.Errorf("%s holds %q; want nothing", name, names)
		}
	}
	for _, name := range []string{"lock", "store.json"} {
		fi, err := os.Lstat(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if !fi.Mode().IsRegular() || fi.Mode().Perm() != 0o600 {
			t.Errorf("%s: mode %v; want a regular file with mode 0600", name, fi.Mode())
		}
	}
	lock, err := os.ReadFile(filepath.Join(dir, "lock"))
	if err != nil {
		t.Fatal(err)
	}
	if len(lock) != 0 {
		t.Errorf("lock holds %q; want nothing", lock)
	}
	doc, err := os.ReadFile(filepath.Join(dir, "store.json"))
	if err != nil {
		t.Fatal(err)
	}
	if string(doc) != document {
		t.Errorf("store.json = %q; want %q", doc, document)
	}
	if len(doc) != len(document) {
		t.Errorf("store.json has %d bytes; want %d", len(doc), len(document))
	}
	sum := sha256.Sum256(doc)
	if got := hex.EncodeToString(sum[:]); got != hash {
		t.Errorf("store.json hash = %s; want %s", got, hash)
	}
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestInitExperiment(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "s")
	if err := Init(dir, Experiment, storeTime); err != nil {
		t.Fatal(err)
	}
	if len(experimentDocument) != 80 {
		t.Fatalf("the example document has %d bytes", len(experimentDocument))
	}
	wantLayout(t, dir, Experiment, experimentDocument, experimentHash)
}

func TestInitOperator(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "s")
	if err := Init(dir, Operator, storeTime); err != nil {
		t.Fatal(err)
	}
	if len(operatorDocument) != 78 {
		t.Fatalf("the example document has %d bytes", len(operatorDocument))
	}
	wantLayout(t, dir, Operator, operatorDocument, operatorHash)
}

func TestInitExistingEmptyDirectory(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "s")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := Init(dir, Experiment, storeTime); err != nil {
		t.Fatal(err)
	}
	wantLayout(t, dir, Experiment, experimentDocument, experimentHash)
}

func TestInitDirectoryWithFile(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "s")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "keep")
	if err := os.WriteFile(file, []byte("keep me"), 0o600); err != nil {
		t.Fatal(err)
	}
	before, err := os.Lstat(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := Init(dir, Experiment, storeTime); !errors.Is(err, ErrCannotMake) {
		t.Fatalf("Init = %v; want ErrCannotMake", err)
	}
	after, err := os.Lstat(file)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "keep me" || !after.ModTime().Equal(before.ModTime()) {
		t.Errorf("the file was changed")
	}
	if got := entryNames(t, dir); !equalStrings(got, []string{"keep"}) {
		t.Errorf("entries = %q", got)
	}
}

func TestInitDirectoryWithTmp(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "s")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "tmp"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := Init(dir, Experiment, storeTime); !errors.Is(err, ErrCannotMake) {
		t.Fatalf("Init = %v; want ErrCannotMake", err)
	}
	if got := entryNames(t, dir); !equalStrings(got, []string{"tmp"}) {
		t.Errorf("entries = %q; want only tmp", got)
	}
	if got := entryNames(t, filepath.Join(dir, "tmp")); len(got) != 0 {
		t.Errorf("tmp holds %q", got)
	}
}

func TestInitMissingParent(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "missing", "s")
	if err := Init(dir, Experiment, storeTime); !errors.Is(err, ErrCannotMake) {
		t.Fatalf("Init = %v; want ErrCannotMake", err)
	}
}

func TestInitParentIsFile(t *testing.T) {
	parent := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(parent, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Init(filepath.Join(parent, "s"), Experiment, storeTime); !errors.Is(err, ErrCannotMake) {
		t.Fatalf("Init = %v; want ErrCannotMake", err)
	}
}

func TestInitSymbolicLink(t *testing.T) {
	base := t.TempDir()
	target := filepath.Join(base, "target")
	if err := os.Mkdir(target, 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(base, "link")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{link, link + "/", link + "/."} {
		if err := Init(p, Experiment, storeTime); !errors.Is(err, ErrCannotMake) {
			t.Errorf("Init(%q) = %v; want ErrCannotMake", p, err)
		}
		if got := entryNames(t, target); len(got) != 0 {
			t.Errorf("Init(%q) made %q", p, got)
		}
	}
}

func TestInitPathIsFile(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Init(file, Experiment, storeTime); !errors.Is(err, ErrCannotMake) {
		t.Fatalf("Init = %v; want ErrCannotMake", err)
	}
}

func TestInitParentNotWritable(t *testing.T) {
	parent := filepath.Join(t.TempDir(), "closed")
	if err := os.Mkdir(parent, 0o500); err != nil {
		t.Fatal(err)
	}
	restoreMode(t, parent)
	err := Init(filepath.Join(parent, "s"), Experiment, storeTime)
	if err == nil || isProblem(err) {
		t.Fatalf("Init = %v; want an error that is none of the five problems", err)
	}
	if got := entryNames(t, parent); len(got) != 0 {
		t.Errorf("Init made %q", got)
	}
}

func TestInitAndOpenEmptyPath(t *testing.T) {
	if err := Init("", Experiment, storeTime); err == nil {
		t.Errorf("Init with the empty path worked")
	}
	if s, err := Open(""); err == nil {
		s.Close()
		t.Errorf("Open with the empty path worked")
	}
}

func TestInitUnknownKind(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "s")
	if err := Init(dir, Kind("other"), storeTime); err == nil {
		t.Fatalf("Init with the kind other worked")
	}
	if _, err := os.Lstat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("Init with the kind other made something: %v", err)
	}
}

func TestInitTwice(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "s")
	if err := Init(dir, Experiment, storeTime); err != nil {
		t.Fatal(err)
	}
	if err := Init(dir, Operator, storeTime.Add(time.Hour)); !errors.Is(err, ErrCannotMake) {
		t.Fatalf("second Init = %v; want ErrCannotMake", err)
	}
	wantLayout(t, dir, Experiment, experimentDocument, experimentHash)
}

func TestInitConcurrent(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "s")
	const n = 8
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs[i] = Init(dir, Experiment, storeTime)
		}()
	}
	wg.Wait()
	worked := 0
	for _, err := range errs {
		switch {
		case err == nil:
			worked++
		case !errors.Is(err, ErrCannotMake):
			t.Errorf("Init = %v; want ErrCannotMake", err)
		}
	}
	if worked != 1 {
		t.Fatalf("%d calls of Init worked; want 1", worked)
	}
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
}

// A file creation mask that the gate inherits must not change the modes of
// what it makes. The test changes the mask of the whole test process, so it
// does not run in parallel, and it puts the mask back at its end.
func TestCreationMask(t *testing.T) {
	cases := []struct {
		name string
		mask int
	}{
		{"0777", 0o777},
		{"0000", 0o000},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "s")
			openEverything(t, dir)
			old := syscall.Umask(c.mask)
			defer syscall.Umask(old)
			wantExactModes(t, dir)
		})
	}
}

// The documents must be the exact bytes of the examples.
func TestStoreDocumentBytes(t *testing.T) {
	if got := storeDocument(Experiment, "2026-12-01T14:02:00Z"); !bytes.Equal([]byte(got), []byte(experimentDocument)) {
		t.Errorf("storeDocument = %q", got)
	}
}
