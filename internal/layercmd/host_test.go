package layercmd

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"syscall"
	"testing"
)

// The real machine reports kinds, owners and modes without following a
// link, and reads only a regular file at the path itself.
func TestHostFileSystem(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "f")
	if err := os.WriteFile(file, []byte("data"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Chmod(file, 0o4640); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "l")
	if err := os.Symlink(file, link); err != nil {
		t.Fatal(err)
	}
	fifo := filepath.Join(dir, "p")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	uid, gid := uint32(os.Getuid()), uint32(os.Getgid())
	var h Host
	for path, want := range map[string]Entry{
		dir:  {Kind: Directory, UID: uid, GID: gid, Perm: 0o750},
		file: {Kind: Regular, UID: uid, GID: gid, Perm: 0o4640},
		link: {Kind: Link, UID: uid, GID: gid, Perm: 0o777},
		fifo: {Kind: Other, UID: uid, GID: gid, Perm: 0o600},
	} {
		got, err := h.Lstat(path)
		if err != nil || got != want {
			t.Fatalf("%s: %+v, %v, want %+v", path, got, err, want)
		}
	}
	if _, err := h.Lstat(filepath.Join(dir, "none")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("an absent entry: %v", err)
	}
	if data, err := h.ReadFile(file); err != nil || string(data) != "data" {
		t.Fatalf("the file: %q, %v", data, err)
	}
	for _, path := range []string{link, fifo, dir, filepath.Join(dir, "none")} {
		if _, err := h.ReadFile(path); err == nil {
			t.Fatalf("%s was read", path)
		}
	}
	names, err := h.ReadDir(dir)
	slices.Sort(names)
	if err != nil || !slices.Equal(names, []string{"f", "l", "p"}) {
		t.Fatalf("names %v, %v", names, err)
	}
	if h.EffectiveUID() != uint32(os.Geteuid()) {
		t.Fatal("the effective uid is wrong")
	}
}
