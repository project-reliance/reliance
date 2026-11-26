package store

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestParseHolderTable(t *testing.T) {
	cases := []struct {
		content string
		holder  int64
		known   bool
	}{
		{"4242", 4242, true},
		{"1", 1, true},
		{"9007199254740991", 9007199254740991, true},
		{"", 0, false},
		{"0", 0, false},
		{"04242", 0, false},
		{"4242\n", 0, false},
		{" 4242", 0, false},
		{"4242 ", 0, false},
		{"+4242", 0, false},
		{"-1", 0, false},
		{"12a", 0, false},
		{"9007199254740992", 0, false},
		{"12345678901234567", 0, false},
		{"4242\x00", 0, false},
	}
	for _, c := range cases {
		holder, known := ParseHolder([]byte(c.content))
		if known != c.known || (known && holder != c.holder) {
			t.Errorf("ParseHolder(%q) = %d, %v; want %d, %v", c.content, holder, known, c.holder, c.known)
		}
	}
}

func TestReadOnceMakesOneCall(t *testing.T) {
	calls := 0
	read := func(b []byte) (int, error) {
		calls++
		if len(b) != maxHolderBytes {
			t.Errorf("read call with %d bytes; want %d", len(b), maxHolderBytes)
		}
		// A second call would see a holder that rewrote the file.
		content := "4242"
		if calls > 1 {
			content = "9999"
		}
		return copy(b, content), nil
	}
	got, err := readOnce(read)
	if err != nil {
		t.Fatal(err)
	}
	if calls != 1 || string(got) != "4242" {
		t.Errorf("readOnce = %q after %d calls; want %q after 1 call", got, calls, "4242")
	}
}

func TestReadOnceRepeatsOnlyWhenInterrupted(t *testing.T) {
	calls := 0
	read := func(b []byte) (int, error) {
		calls++
		if calls == 1 {
			return -1, syscall.EINTR
		}
		return copy(b, "4242"), nil
	}
	got, err := readOnce(read)
	if err != nil || calls != 2 || string(got) != "4242" {
		t.Errorf("readOnce = %q, %v after %d calls; want %q after 2 calls", got, err, calls, "4242")
	}

	calls = 0
	_, err = readOnce(func(b []byte) (int, error) {
		calls++
		return -1, syscall.EIO
	})
	if err == nil || calls != 1 {
		t.Errorf("readOnce = %v after %d calls; want an error after 1 call", err, calls)
	}

	got, err = readOnce(func(b []byte) (int, error) { return 0, nil })
	if err != nil || len(got) != 0 {
		t.Errorf("readOnce of an empty file = %q, %v; want no bytes", got, err)
	}
}

func TestReadHolderOfFile(t *testing.T) {
	cases := []struct {
		content string
		holder  int64
		known   bool
	}{
		{"4242", 4242, true},
		{"", 0, false},
		{"12345678901234567", 0, false},
	}
	for _, c := range cases {
		path := filepath.Join(t.TempDir(), "lock")
		if err := os.WriteFile(path, []byte(c.content), 0o600); err != nil {
			t.Fatal(err)
		}
		f, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		holder, known, err := readHolder(f)
		f.Close()
		if err != nil || known != c.known || holder != c.holder {
			t.Errorf("readHolder of %q = %d, %v, %v; want %d, %v", c.content, holder, known, err, c.holder, c.known)
		}
	}
}

func lockStore(t *testing.T, s *Store, wait time.Duration) func() error {
	t.Helper()
	unlock, err := s.Lock(wait)
	if err != nil {
		t.Fatal(err)
	}
	return unlock
}

func readLockFile(t *testing.T, dir string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, "lock"))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestLockUnlockLock(t *testing.T) {
	s := openStore(t, newStore(t))
	unlock := lockStore(t, s, 0)
	if err := unlock(); err != nil {
		t.Fatal(err)
	}
	unlock = lockStore(t, s, 0)
	if err := unlock(); err != nil {
		t.Fatal(err)
	}
}

func TestLockWritesProcessNumber(t *testing.T) {
	dir := newStore(t)
	s := openStore(t, dir)
	unlock := lockStore(t, s, 0)
	defer unlock()
	if got, want := readLockFile(t, dir), strconv.Itoa(os.Getpid()); got != want {
		t.Errorf("lock holds %q; want %q", got, want)
	}
}

func TestLockReplacesOldContent(t *testing.T) {
	dir := newStore(t)
	if err := os.WriteFile(filepath.Join(dir, "lock"), []byte(strings.Repeat("x", 30)), 0o600); err != nil {
		t.Fatal(err)
	}
	s := openStore(t, dir)
	unlock := lockStore(t, s, 0)
	defer unlock()
	if got, want := readLockFile(t, dir), strconv.Itoa(os.Getpid()); got != want {
		t.Errorf("lock holds %q; want %q", got, want)
	}
}

func TestLockStaysTaken(t *testing.T) {
	dir := newStore(t)
	first := openStore(t, dir)
	second := openStore(t, dir)
	unlock := lockStore(t, first, 0)
	defer unlock()

	start := time.Now()
	_, err := second.Lock(200 * time.Millisecond)
	elapsed := time.Since(start)
	var locked *LockedError
	if !errors.As(err, &locked) {
		t.Fatalf("Lock = %v; want a *LockedError", err)
	}
	if !errors.Is(err, ErrLocked) {
		t.Errorf("the error does not wrap ErrLocked")
	}
	if elapsed < 200*time.Millisecond {
		t.Errorf("Lock gave up after %v; want at least 200ms", elapsed)
	}
	if !locked.Known || locked.Holder != int64(os.Getpid()) {
		t.Errorf("holder = %d, %v; want %d, true", locked.Holder, locked.Known, os.Getpid())
	}
}

func TestLockWaitsForRelease(t *testing.T) {
	dir := newStore(t)
	first := openStore(t, dir)
	second := openStore(t, dir)
	unlock := lockStore(t, first, 0)
	done := make(chan error, 1)
	go func() {
		time.Sleep(100 * time.Millisecond)
		done <- unlock()
	}()
	unlockSecond, err := second.Lock(2 * time.Second)
	if err != nil {
		t.Fatalf("Lock = %v; want the lock", err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if err := unlockSecond(); err != nil {
		t.Fatal(err)
	}
}

func TestLockHolderUnknown(t *testing.T) {
	dir := newStore(t)
	first := openStore(t, dir)
	second := openStore(t, dir)
	unlock := lockStore(t, first, 0)
	defer unlock()
	if err := os.WriteFile(filepath.Join(dir, "lock"), []byte("abc"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := second.Lock(0)
	var locked *LockedError
	if !errors.As(err, &locked) {
		t.Fatalf("Lock = %v; want a *LockedError", err)
	}
	if locked.Known {
		t.Errorf("Known is true with holder %d; want false", locked.Holder)
	}
}

func TestUnlockTwice(t *testing.T) {
	dir := newStore(t)
	s := openStore(t, dir)
	unlock := lockStore(t, s, 0)
	if err := unlock(); err != nil {
		t.Fatal(err)
	}
	if err := unlock(); err == nil {
		t.Errorf("the second unlock gave no error")
	}
	// The second call must not have freed a lock taken after the first.
	unlock = lockStore(t, s, 0)
	defer unlock()
	other := openStore(t, dir)
	if _, err := other.Lock(0); !errors.Is(err, ErrLocked) {
		t.Errorf("Lock on another Store = %v; want ErrLocked", err)
	}
}

func TestUnlockKeepsLockFile(t *testing.T) {
	dir := newStore(t)
	s := openStore(t, dir)
	unlock := lockStore(t, s, 0)
	if err := unlock(); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Lstat(filepath.Join(dir, "lock"))
	if err != nil {
		t.Fatalf("the lock file is gone: %v", err)
	}
	if !fi.Mode().IsRegular() {
		t.Errorf("the lock file is not a regular file")
	}
}

func TestLockRemovesLeftoversInTmp(t *testing.T) {
	dir := newStore(t)
	left := filepath.Join(dir, "tmp", "left")
	if err := os.WriteFile(left, []byte("left by a stopped process"), 0o600); err != nil {
		t.Fatal(err)
	}
	kept := filepath.Join(dir, "cache", "kept")
	if err := os.WriteFile(kept, []byte("can be made again"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := openStore(t, dir)
	unlock := lockStore(t, s, 0)
	defer unlock()
	if _, err := os.Lstat(left); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the file in tmp is still there: %v", err)
	}
	if _, err := os.Lstat(kept); err != nil {
		t.Errorf("the file in cache is gone: %v", err)
	}
}
