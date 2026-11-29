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

// The four rows of the table for a hash on the command line
// (docs/interface.md section 9.2). An absent object wraps ErrUnknownObject
// and ErrEvidenceMissing, so a caller that names the object from another
// object keeps evidence missing. An object that is there and cannot be used
// wraps ErrEvidenceMissing alone. Any other error of the operating system
// wraps neither. An object that passes gives its bytes, and the caller
// decides on its kind.
func TestGetTellsAbsentFromUnusable(t *testing.T) {
	requireNotRoot(t)
	const (
		absent = iota
		unusable
		failure
		passes
	)
	objectPath := func(dir string) string { return filepath.Join(dir, arrayFile) }
	objectDir := func(dir string) string { return filepath.Join(dir, "objects", "4f") }
	replace := func(t *testing.T, path string, make func(string) error) {
		t.Helper()
		if err := os.RemoveAll(path); err != nil {
			t.Fatal(err)
		}
		if err := make(path); err != nil {
			t.Fatal(err)
		}
	}
	tests := []struct {
		name   string
		change func(t *testing.T, dir string)
		want   int
	}{
		{"no directory of two digits", func(t *testing.T, dir string) {
			if err := os.RemoveAll(objectDir(dir)); err != nil {
				t.Fatal(err)
			}
		}, absent},
		{"no entry in the directory of two digits", func(t *testing.T, dir string) {
			if err := os.Remove(objectPath(dir)); err != nil {
				t.Fatal(err)
			}
		}, absent},
		{"the directory of two digits is a file", func(t *testing.T, dir string) {
			replace(t, objectDir(dir), func(p string) error { return os.WriteFile(p, []byte("[]"), 0o600) })
		}, unusable},
		{"the directory of two digits is a symbolic link", func(t *testing.T, dir string) {
			other := t.TempDir()
			if err := os.WriteFile(filepath.Join(other, arrayName[2:]), []byte("[]"), 0o600); err != nil {
				t.Fatal(err)
			}
			replace(t, objectDir(dir), func(p string) error { return os.Symlink(other, p) })
		}, unusable},
		{"the entry is a directory", func(t *testing.T, dir string) {
			replace(t, objectPath(dir), func(p string) error { return os.Mkdir(p, 0o700) })
		}, unusable},
		{"the entry is a symbolic link", func(t *testing.T, dir string) {
			copyPath := filepath.Join(t.TempDir(), "copy")
			if err := os.WriteFile(copyPath, []byte("[]"), 0o600); err != nil {
				t.Fatal(err)
			}
			replace(t, objectPath(dir), func(p string) error { return os.Symlink(copyPath, p) })
		}, unusable},
		{"the directory of two digits is writable by the group", func(t *testing.T, dir string) {
			if err := os.Chmod(objectDir(dir), 0o770); err != nil {
				t.Fatal(err)
			}
		}, unusable},
		{"the entry is writable by others", func(t *testing.T, dir string) {
			if err := os.Chmod(objectPath(dir), 0o602); err != nil {
				t.Fatal(err)
			}
		}, unusable},
		{"the entry changed while it was opened", func(t *testing.T, dir string) {
			afterLook = func(string) { os.Remove(objectPath(dir)) }
			t.Cleanup(func() { afterLook = nil })
		}, unusable},
		{"the entry is too large", func(t *testing.T, dir string) {
			if err := os.WriteFile(objectPath(dir), make([]byte, MaxObjectBytes+1), 0o600); err != nil {
				t.Fatal(err)
			}
		}, unusable},
		{"the bytes do not match the name", func(t *testing.T, dir string) {
			changeObject(t, dir)
		}, unusable},
		{"the directory of two digits cannot be searched", func(t *testing.T, dir string) {
			if err := os.Chmod(objectDir(dir), 0o600); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { os.Chmod(objectDir(dir), 0o700) })
		}, failure},
		{"the object passes", func(*testing.T, string) {}, passes},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir, s := storedArray(t)
			tt.change(t, dir)
			data, err := s.Get(arrayName)
			unknown, missing := errors.Is(err, ErrUnknownObject), errors.Is(err, ErrEvidenceMissing)
			var ok bool
			switch tt.want {
			case absent:
				ok = unknown && missing
			case unusable:
				ok = !unknown && missing
			case failure:
				ok = err != nil && !unknown && !missing
			case passes:
				ok = err == nil && string(data) == "[]"
			}
			if !ok {
				t.Fatalf("Get = %q, %v; unknown object %v, evidence missing %v", data, err, unknown, missing)
			}
		})
	}
}

// Put still writes an object whose directory or file is absent.
func TestPutAfterUnknownObject(t *testing.T) {
	_, s := lockedStore(t)
	if _, err := s.Get(arrayName); !errors.Is(err, ErrUnknownObject) {
		t.Fatalf("Get before Put = %v; want ErrUnknownObject", err)
	}
	if _, err := s.Put([]byte("[]")); err != nil {
		t.Fatal(err)
	}
	wantBytes(t, s, arrayName, []byte("[]"))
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

// fileID names a file by its device and inode.
type fileID struct{ dev, ino uint64 }

func idOf(t *testing.T, path string) fileID {
	t.Helper()
	fi, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	st := fi.Sys().(*syscall.Stat_t)
	return fileID{st.Dev, st.Ino}
}

// flushRecord records each flush of the package by the file of its
// descriptor. A flush of the file named by failOn fails.
type flushRecord struct {
	ids    []fileID
	failOn fileID
}

// recordFlushes routes every flush of the package through r for one test.
func recordFlushes(t *testing.T) *flushRecord {
	t.Helper()
	r := &flushRecord{}
	real := flush
	flush = func(fd int) error {
		var st syscall.Stat_t
		if err := syscall.Fstat(fd, &st); err != nil {
			t.Errorf("fstat of a flushed descriptor: %v", err)
			return err
		}
		id := fileID{st.Dev, st.Ino}
		r.ids = append(r.ids, id)
		if id == r.failOn {
			return syscall.EIO
		}
		return real(fd)
	}
	t.Cleanup(func() { flush = real })
	return r
}

// take gives the flushes recorded so far and starts a new record.
func (r *flushRecord) take() []fileID {
	ids := r.ids
	r.ids = nil
	return ids
}

func wantFlushes(t *testing.T, what string, got []fileID, want ...fileID) {
	t.Helper()
	if len(got) != len(want) {
		t.Errorf("%s: flushed %v; want %v", what, got, want)
		return
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("%s: flushed %v; want %v", what, got, want)
			return
		}
	}
}

// tmpUntouched sets an old time on tmp and gives a function that reports
// whether anything was made in tmp or removed from it since.
func tmpUntouched(t *testing.T, dir string) func() bool {
	t.Helper()
	tmp := filepath.Join(dir, "tmp")
	old := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	if err := os.Chtimes(tmp, old, old); err != nil {
		t.Fatal(err)
	}
	return func() bool {
		fi, err := os.Lstat(tmp)
		if err != nil {
			t.Fatal(err)
		}
		return fi.ModTime().Equal(old)
	}
}

func TestPutFlushesNewObject(t *testing.T) {
	dir, s := lockedStore(t)
	r := recordFlushes(t)
	var atPlace []fileID
	wrapPlaceFile(t, func(real func(int, string, int, string) error, oldDir int, oldName string, newDir int, newName string) error {
		atPlace = append([]fileID(nil), r.ids...)
		return real(oldDir, oldName, newDir, newName)
	})
	if _, err := s.Put(abcData); err != nil {
		t.Fatal(err)
	}
	file := idOf(t, filepath.Join(dir, abcFile))
	wantFlushes(t, "before the file is put in place", atPlace, file)
	wantFlushes(t, "Put of new bytes", r.take(), file,
		idOf(t, filepath.Join(dir, abcDir)), idOf(t, filepath.Join(dir, "objects")), idOf(t, filepath.Join(dir, "tmp")))
}

func TestPutFlushesObjectThatIsThere(t *testing.T) {
	dir, s := lockedStore(t)
	if _, err := s.Put(abcData); err != nil {
		t.Fatal(err)
	}
	untouched := tmpUntouched(t, dir)
	r := recordFlushes(t)
	if _, err := s.Put(abcData); err != nil {
		t.Fatal(err)
	}
	wantFlushes(t, "Put of the same bytes again", r.take(), idOf(t, filepath.Join(dir, abcFile)),
		idOf(t, filepath.Join(dir, abcDir)), idOf(t, filepath.Join(dir, "objects")))
	if !untouched() {
		t.Errorf("a file was made in tmp")
	}
}

func TestPutAfterFailedFlushOfDirectory(t *testing.T) {
	dir, s := lockedStore(t)
	if err := os.Mkdir(filepath.Join(dir, abcDir), 0o700); err != nil {
		t.Fatal(err)
	}
	r := recordFlushes(t)
	r.failOn = idOf(t, filepath.Join(dir, abcDir))
	if _, err := s.Put(abcData); err == nil || isProblem(err) {
		t.Fatalf("Put with a failing flush = %v; want an error that is none of the problems", err)
	}
	if data, err := os.ReadFile(filepath.Join(dir, abcFile)); err != nil || string(data) != "abc" {
		t.Fatalf("the object file is not in place: %q, %v", data, err)
	}
	r.failOn = fileID{}
	r.take()
	if _, err := s.Put(abcData); err != nil {
		t.Fatalf("Put with a working flush = %v", err)
	}
	wantFlushes(t, "Put after the failure", r.take(), idOf(t, filepath.Join(dir, abcFile)),
		idOf(t, filepath.Join(dir, abcDir)), idOf(t, filepath.Join(dir, "objects")))
}

func TestPutAfterFailedFlushOfObjects(t *testing.T) {
	dir, s := lockedStore(t)
	if _, err := os.Lstat(filepath.Join(dir, abcDir)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the directory of two digits is there already: %v", err)
	}
	r := recordFlushes(t)
	objects := idOf(t, filepath.Join(dir, "objects"))
	r.failOn = objects
	if _, err := s.Put(abcData); err == nil {
		t.Fatalf("Put with a failing flush of objects worked")
	}
	r.failOn = fileID{}
	r.take()
	if _, err := s.Put(abcData); err != nil {
		t.Fatalf("Put with a working flush = %v", err)
	}
	found := false
	for _, id := range r.take() {
		found = found || id == objects
	}
	if !found {
		t.Errorf("objects was not flushed by the second Put")
	}
}

func TestPutObjectWrittenByHand(t *testing.T) {
	dir, s := lockedStore(t)
	if err := os.Mkdir(filepath.Join(dir, abcDir), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, abcFile), abcData, 0o600); err != nil {
		t.Fatal(err)
	}
	r := recordFlushes(t)
	if _, err := s.Put(abcData); err != nil {
		t.Fatal(err)
	}
	wantFlushes(t, "Put of an object written by hand", r.take(), idOf(t, filepath.Join(dir, abcFile)),
		idOf(t, filepath.Join(dir, abcDir)), idOf(t, filepath.Join(dir, "objects")))

	dir, s = lockedStore(t)
	if err := os.Mkdir(filepath.Join(dir, abcDir), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, abcFile), []byte("abd"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Put(abcData); !errors.Is(err, ErrEvidenceMissing) {
		t.Errorf("Put over wrong bytes = %v; want ErrEvidenceMissing", err)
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
