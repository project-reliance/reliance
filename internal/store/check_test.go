package store

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

const (
	unexpected = "unexpected entry"
	wrongKind  = "wrong kind of entry"
	large      = "too large"
	noMatch    = "does not match its name"
	open       = "open to others"
)

// storedObjects makes a store that holds the two objects of the worked examples.
func storedObjects(t *testing.T) (string, *Store) {
	t.Helper()
	dir := newStore(t)
	s := openStore(t, dir)
	unlock := lockStore(t, s, 0)
	for _, data := range [][]byte{[]byte("[]"), {}} {
		if _, err := s.Put(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := unlock(); err != nil {
		t.Fatal(err)
	}
	return dir, s
}

func check(t *testing.T, s *Store) Report {
	t.Helper()
	r, err := s.Check()
	if err != nil {
		t.Fatalf("Check = %v", err)
	}
	return r
}

func wantReport(t *testing.T, got Report, objects int, faults []Fault) {
	t.Helper()
	if got.Objects != objects {
		t.Errorf("Objects = %d; want %d", got.Objects, objects)
	}
	if len(got.Faults) != len(faults) {
		t.Fatalf("Faults = %q; want %q", got.Faults, faults)
	}
	for i := range faults {
		if got.Faults[i] != faults[i] {
			t.Errorf("fault %d = %q; want %q", i, got.Faults[i], faults[i])
		}
	}
}

func writeFile(t *testing.T, path string) {
	t.Helper()
	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func makeDir700(t *testing.T, path string) {
	t.Helper()
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
}

func TestCheckNewStore(t *testing.T) {
	s := openStore(t, newStore(t))
	wantReport(t, check(t, s), 0, nil)
}

func TestCheckTwoObjects(t *testing.T) {
	_, s := storedObjects(t)
	wantReport(t, check(t, s), 2, nil)
}

// The two root files of the layer belong in the store directory; a name
// that is only close to one of them does not.
func TestCheckLayerRootFiles(t *testing.T) {
	dir, s := storedObjects(t)
	writeFile(t, filepath.Join(dir, "layer.json"))
	writeFile(t, filepath.Join(dir, "registry.json"))
	writeFile(t, filepath.Join(dir, "registry.json.old"))
	writeFile(t, filepath.Join(dir, "objects", "layer.json"))
	wantReport(t, check(t, s), 2, []Fault{
		{"objects/layer.json", unexpected},
		{"registry.json.old", unexpected},
	})
}

func TestCheckSevenChanges(t *testing.T) {
	dir, s := storedObjects(t)
	if err := os.WriteFile(filepath.Join(dir, arrayFile), []byte("[}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(dir, emptyFile), 0o620); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, "my notes.txt"))
	writeFile(t, filepath.Join(dir, "lines", "x"))
	makeDir700(t, filepath.Join(dir, "objects", "zz"))
	writeFile(t, filepath.Join(dir, "objects", "4f", "abc"))
	writeFile(t, filepath.Join(dir, "objects", "ab"))

	wantReport(t, check(t, s), 2, []Fault{
		{"lines/x", unexpected},
		{"my%20notes.txt", unexpected},
		{arrayFile, noMatch},
		{"objects/4f/abc", unexpected},
		{"objects/ab", wrongKind},
		{emptyFile, open},
		{"objects/zz", unexpected},
	})
	wantMissing(t, s, arrayName)
	wantMissing(t, s, emptyName)
}

func TestCheckTwoFaultsForOneObject(t *testing.T) {
	dir := newStore(t)
	s := openStore(t, dir)
	unlock := lockStore(t, s, 0)
	if _, err := s.Put([]byte("[]")); err != nil {
		t.Fatal(err)
	}
	unlock()
	path := filepath.Join(dir, arrayFile)
	if err := os.WriteFile(path, []byte("[}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o620); err != nil {
		t.Fatal(err)
	}
	wantReport(t, check(t, s), 1, []Fault{{arrayFile, noMatch}, {arrayFile, open}})
}

func TestCheckSymbolicLinkObject(t *testing.T) {
	dir, s := storedObjects(t)
	target := filepath.Join(t.TempDir(), "copy")
	if err := os.WriteFile(target, []byte("[]"), 0o600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, arrayFile)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
	wantReport(t, check(t, s), 1, []Fault{{arrayFile, wrongKind}})
}

func TestCheckSymbolicLinkDirectory(t *testing.T) {
	dir, s := storedObjects(t)
	target := filepath.Join(t.TempDir(), "cd")
	makeDir700(t, target)
	writeFile(t, filepath.Join(target, "bad name"))
	writeFile(t, filepath.Join(target, strings.Repeat("0", 62)))
	if err := os.Symlink(target, filepath.Join(dir, "objects", "cd")); err != nil {
		t.Fatal(err)
	}
	wantReport(t, check(t, s), 2, []Fault{{"objects/cd", wrongKind}})
}

func TestCheckUnexpectedDirectory(t *testing.T) {
	dir, s := storedObjects(t)
	zz := filepath.Join(dir, "objects", "zz")
	makeDir700(t, zz)
	writeFile(t, filepath.Join(zz, "inside"))
	wantReport(t, check(t, s), 2, []Fault{{"objects/zz", unexpected}})
}

func TestCheckOpenDirectory(t *testing.T) {
	dir := newStore(t)
	s := openStore(t, dir)
	unlock := lockStore(t, s, 0)
	if _, err := s.Put([]byte("[]")); err != nil {
		t.Fatal(err)
	}
	unlock()
	sub := filepath.Join(dir, "objects", "4f")
	writeFile(t, filepath.Join(sub, "abc"))
	if err := os.Chmod(sub, 0o770); err != nil {
		t.Fatal(err)
	}
	wantReport(t, check(t, s), 1, []Fault{{"objects/4f", open}, {"objects/4f/abc", unexpected}})
}

func TestCheckWhere(t *testing.T) {
	dir := newStore(t)
	s := openStore(t, dir)
	names := []struct{ name, where string }{
		{"notes.txt", "notes.txt"},
		{"my notes.txt", "my%20notes.txt"},
		{"A_b-c.d", "A_b-c.d"},
		{"100%", "100%25"},
		{"caf\xc3\xa9", "caf%c3%a9"},
		{"a\x0ab", "a%0ab"},
		{"a\x5cb", "a%5cb"},
	}
	var want []Fault
	for _, n := range names {
		if err := os.WriteFile(filepath.Join(dir, n.name), nil, 0o600); err != nil {
			t.Logf("the file system refuses the name %q: %v", n.name, err)
			continue
		}
		want = append(want, Fault{n.where, unexpected})
	}
	writeFile(t, filepath.Join(dir, "objects", "4F"))
	makeDir700(t, filepath.Join(dir, "objects", "4f"))
	writeFile(t, filepath.Join(dir, "objects", "4f", "abc"))
	want = append(want, Fault{"objects/4F", unexpected}, Fault{"objects/4f/abc", unexpected})
	sort.Slice(want, func(i, j int) bool { return want[i].Where < want[j].Where })
	wantReport(t, check(t, s), 0, want)
}

func TestCheckSkipsCacheAndTmp(t *testing.T) {
	dir, s := storedObjects(t)
	writeFile(t, filepath.Join(dir, "cache", "made again"))
	writeFile(t, filepath.Join(dir, "tmp", "being written"))
	wantReport(t, check(t, s), 2, nil)
}

func TestCheckCounts(t *testing.T) {
	dir, s := storedObjects(t)
	writeFile(t, filepath.Join(dir, "counts", "c"))
	wantReport(t, check(t, s), 2, []Fault{{"counts/c", unexpected}})
}

func TestFaultOrder(t *testing.T) {
	ordered := []string{"a", "a%20b", "a-b", "a.b", "a/b", "a0", "aB", "a_b", "ab"}
	// A fixed shuffle of the nine paths.
	shuffled := []int{6, 2, 8, 0, 4, 7, 1, 5, 3}
	var faults []Fault
	for _, i := range shuffled {
		faults = append(faults, Fault{ordered[i], unexpected})
	}
	faults = append(faults, Fault{"a", open}, Fault{"a", noMatch})
	sortFaults(faults)
	want := []Fault{{"a", noMatch}, {"a", open}, {"a", unexpected}}
	for _, w := range ordered[1:] {
		want = append(want, Fault{w, unexpected})
	}
	for i := range want {
		if faults[i] != want[i] {
			t.Fatalf("sorted faults = %q; want %q", faults, want)
		}
	}
}

// failingReader fails the test when the file is read.
type failingReader struct{ t *testing.T }

func (r failingReader) Read([]byte) (int, error) {
	r.t.Error("a file that is too large was read")
	return 0, nil
}

func TestObjectFaultsTooLarge(t *testing.T) {
	faults, err := objectFaults(failingReader{t}, arrayName, arrayFile, MaxObjectBytes+1, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(faults) != 1 || faults[0] != (Fault{arrayFile, large}) {
		t.Errorf("faults = %q; want one fault too large", faults)
	}
	faults, err = objectFaults(strings.NewReader("[]"), arrayName, arrayFile, 2, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(faults) != 1 || faults[0] != (Fault{arrayFile, open}) {
		t.Errorf("faults = %q; want one fault open to others", faults)
	}
}

func TestCheckUnreadableDirectory(t *testing.T) {
	dir, s := storedObjects(t)
	sub := filepath.Join(dir, "objects", "4f")
	if err := os.Chmod(sub, 0o000); err != nil {
		t.Fatal(err)
	}
	restoreMode(t, sub)
	r, err := s.Check()
	if err == nil || isProblem(err) {
		t.Fatalf("Check = %v; want an error that is none of the five problems", err)
	}
	if r.Objects != 0 || r.Faults != nil {
		t.Errorf("Check gave a report with an error: %+v", r)
	}
}
