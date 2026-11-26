package store

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// The two objects of the worked examples.
const (
	arrayName = "4f53cda18c2baa0c0354bb5f9a3ecbe5ed12ab4d8e11ba873c2f11161202b945"
	arrayFile = "objects/4f/53cda18c2baa0c0354bb5f9a3ecbe5ed12ab4d8e11ba873c2f11161202b945"
	emptyName = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
	emptyFile = "objects/e3/b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
)

// lockedStore makes a store, opens it and takes its lock until the end of the test.
func lockedStore(t *testing.T) (string, *Store) {
	t.Helper()
	dir := newStore(t)
	s := openStore(t, dir)
	unlock := lockStore(t, s, 0)
	t.Cleanup(func() { unlock() })
	return dir, s
}

// storedArray makes a locked store that holds the object [].
func storedArray(t *testing.T) (string, *Store) {
	t.Helper()
	dir, s := lockedStore(t)
	name, err := s.Put([]byte("[]"))
	if err != nil {
		t.Fatal(err)
	}
	if name != arrayName {
		t.Fatalf("Put gave %s; want %s", name, arrayName)
	}
	return dir, s
}

func wantMissing(t *testing.T, s *Store, name string) {
	t.Helper()
	if _, err := s.Get(name); !errors.Is(err, ErrEvidenceMissing) {
		t.Errorf("Get(%q) = %v; want ErrEvidenceMissing", name, err)
	}
}

func wantBytes(t *testing.T, s *Store, name string, want []byte) {
	t.Helper()
	got, err := s.Get(name)
	if err != nil {
		t.Fatalf("Get(%q) = %v", name, err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("Get(%q) = %q; want %q", name, got, want)
	}
}

func inode(t *testing.T, fi os.FileInfo) uint64 {
	t.Helper()
	return fi.Sys().(*syscall.Stat_t).Ino
}

func TestPutWithoutLock(t *testing.T) {
	dir := newStore(t)
	s := openStore(t, dir)
	if _, err := s.Put([]byte("[]")); !errors.Is(err, ErrNotLocked) {
		t.Fatalf("Put = %v; want ErrNotLocked", err)
	}
	for _, name := range []string{"objects", "tmp"} {
		if got := entryNames(t, filepath.Join(dir, name)); len(got) != 0 {
			t.Errorf("%s holds %q", name, got)
		}
	}
	// The lock was taken and given back: Put needs it again.
	unlock := lockStore(t, s, 0)
	if err := unlock(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Put([]byte("[]")); !errors.Is(err, ErrNotLocked) {
		t.Errorf("Put after unlock = %v; want ErrNotLocked", err)
	}
}

func TestPutArray(t *testing.T) {
	dir, _ := storedArray(t)
	if p := permOf(t, filepath.Join(dir, arrayFile)); p != 0o600 {
		t.Errorf("object file mode = %o; want 600", p)
	}
	if p := permOf(t, filepath.Join(dir, "objects", "4f")); p != 0o700 {
		t.Errorf("object directory mode = %o; want 700", p)
	}
	data, err := os.ReadFile(filepath.Join(dir, arrayFile))
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "[]" {
		t.Errorf("object file holds %q", data)
	}
}

func TestPutAgainWritesNothing(t *testing.T) {
	dir, s := storedArray(t)
	path := filepath.Join(dir, arrayFile)
	old := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	before, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	name, err := s.Put([]byte("[]"))
	if err != nil || name != arrayName {
		t.Fatalf("Put = %s, %v", name, err)
	}
	after, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	if inode(t, before) != inode(t, after) || !after.ModTime().Equal(before.ModTime()) {
		t.Errorf("the object file was written again")
	}
}

func TestGetStored(t *testing.T) {
	_, s := storedArray(t)
	wantBytes(t, s, arrayName, []byte("[]"))
}

func changeObject(t *testing.T, dir string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, arrayFile), []byte("[}"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestGetChanged(t *testing.T) {
	dir, s := storedArray(t)
	changeObject(t, dir)
	wantMissing(t, s, arrayName)
}

func TestPutOverChanged(t *testing.T) {
	dir, s := storedArray(t)
	changeObject(t, dir)
	if _, err := s.Put([]byte("[]")); !errors.Is(err, ErrEvidenceMissing) {
		t.Fatalf("Put = %v; want ErrEvidenceMissing", err)
	}
	data, err := os.ReadFile(filepath.Join(dir, arrayFile))
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "[}" {
		t.Errorf("the object file was written over: %q", data)
	}
}

func TestGetNotStored(t *testing.T) {
	_, s := storedArray(t)
	wantMissing(t, s, emptyName)
}

func TestGetBadNames(t *testing.T) {
	dir := newStore(t)
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	// On a closed store every access to the file system fails. A bad name
	// must be refused before any such access.
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	bad := []string{"../store.json", strings.ToUpper(arrayName), "", arrayName[:63]}
	for _, name := range bad {
		_, err := s.Get(name)
		if !errors.Is(err, ErrEvidenceMissing) || errors.Is(err, os.ErrClosed) {
			t.Errorf("Get(%q) = %v; want ErrEvidenceMissing with no access", name, err)
		}
	}
	// A good name does reach the file system, which fails.
	if _, err := s.Get(arrayName); errors.Is(err, ErrEvidenceMissing) {
		t.Errorf("Get of a good name on a closed store = %v; want a failure of the file system", err)
	}
}

func TestGetSymbolicLink(t *testing.T) {
	dir, s := storedArray(t)
	copyPath := filepath.Join(t.TempDir(), "copy")
	if err := os.WriteFile(copyPath, []byte("[]"), 0o600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, arrayFile)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(copyPath, path); err != nil {
		t.Fatal(err)
	}
	wantMissing(t, s, arrayName)
}

func TestGetDirectory(t *testing.T) {
	dir, s := storedArray(t)
	path := filepath.Join(dir, arrayFile)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	wantMissing(t, s, arrayName)
}

func TestGetObjectFileMode(t *testing.T) {
	for _, mode := range []os.FileMode{0o620, 0o602} {
		dir, s := storedArray(t)
		if err := os.Chmod(filepath.Join(dir, arrayFile), mode); err != nil {
			t.Fatal(err)
		}
		wantMissing(t, s, arrayName)
	}
	dir, s := storedArray(t)
	if err := os.Chmod(filepath.Join(dir, arrayFile), 0o640); err != nil {
		t.Fatal(err)
	}
	wantBytes(t, s, arrayName, []byte("[]"))
}

func TestGetObjectDirectoryMode(t *testing.T) {
	dir, s := storedArray(t)
	if err := os.Chmod(filepath.Join(dir, "objects", "4f"), 0o770); err != nil {
		t.Fatal(err)
	}
	wantMissing(t, s, arrayName)
}

func TestGetObjectDirectorySymbolicLink(t *testing.T) {
	dir, s := storedArray(t)
	other := filepath.Join(t.TempDir(), "4f")
	if err := os.Mkdir(other, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(other, arrayName[2:]), []byte("[]"), 0o600); err != nil {
		t.Fatal(err)
	}
	place := filepath.Join(dir, "objects", "4f")
	if err := os.Rename(place, filepath.Join(t.TempDir(), "moved")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, place); err != nil {
		t.Fatal(err)
	}
	wantMissing(t, s, arrayName)
}

func TestPutIntoOpenDirectory(t *testing.T) {
	dir, s := lockedStore(t)
	data := []byte("new data")
	sum := sha256.Sum256(data)
	name := hex.EncodeToString(sum[:])
	sub := filepath.Join(dir, "objects", name[:2])
	if err := os.Mkdir(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(sub, 0o770); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Put(data); !errors.Is(err, ErrEvidenceMissing) {
		t.Fatalf("Put = %v; want ErrEvidenceMissing", err)
	}
	if got := entryNames(t, sub); len(got) != 0 {
		t.Errorf("Put put %q in place", got)
	}
	if got := entryNames(t, filepath.Join(dir, "tmp")); len(got) != 0 {
		t.Errorf("tmp holds %q", got)
	}
}

func TestHas(t *testing.T) {
	dir, s := storedArray(t)
	if !s.Has(arrayName) {
		t.Errorf("Has of a stored name is false")
	}
	if s.Has(emptyName) {
		t.Errorf("Has of another name is true")
	}
	changeObject(t, dir)
	if s.Has(arrayName) {
		t.Errorf("Has of a changed object is true")
	}
}

func TestPutEmpty(t *testing.T) {
	dir, s := lockedStore(t)
	name, err := s.Put([]byte{})
	if err != nil {
		t.Fatal(err)
	}
	if name != emptyName {
		t.Fatalf("Put gave %s; want %s", name, emptyName)
	}
	fi, err := os.Lstat(filepath.Join(dir, emptyFile))
	if err != nil {
		t.Fatal(err)
	}
	if !fi.Mode().IsRegular() || fi.Size() != 0 || fi.Mode().Perm() != 0o600 {
		t.Errorf("object file: mode %v, size %d", fi.Mode(), fi.Size())
	}
	wantBytes(t, s, emptyName, []byte{})
}

func TestPutLeavesTmpEmpty(t *testing.T) {
	dir, _ := storedArray(t)
	if got := entryNames(t, filepath.Join(dir, "tmp")); len(got) != 0 {
		t.Errorf("tmp holds %q", got)
	}
}

func TestPutConcurrent(t *testing.T) {
	_, s := lockedStore(t)
	const n = 50
	names := make([]string, n)
	errs := make([]error, n)
	work := make(chan int)
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range work {
				names[i], errs[i] = s.Put([]byte(fmt.Sprintf("object %d", i)))
			}
		}()
	}
	for i := 0; i < n; i++ {
		work <- i
	}
	close(work)
	wg.Wait()
	for i := 0; i < n; i++ {
		if errs[i] != nil {
			t.Fatalf("Put %d: %v", i, errs[i])
		}
		wantBytes(t, s, names[i], []byte(fmt.Sprintf("object %d", i)))
	}
}

func TestTooLarge(t *testing.T) {
	if !tooLarge(MaxObjectBytes + 1) {
		t.Errorf("a size of MaxObjectBytes + 1 is not too large")
	}
	if tooLarge(MaxObjectBytes) {
		t.Errorf("a size of MaxObjectBytes is too large")
	}
}

func TestGetAfterStoreRenamed(t *testing.T) {
	dir, s := storedArray(t)
	if err := os.Rename(dir, dir+".moved"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	wantBytes(t, s, arrayName, []byte("[]"))
}
