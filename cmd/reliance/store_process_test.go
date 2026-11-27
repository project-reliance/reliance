package main

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"reliance/internal/store"
)

// procCleanCheck is the record of store check on a store with no fault
// and no object.
const procCleanCheck = `{"fault_count":0,"faults":[],"objects":0}` + "\n"

// procRunMasked runs the built program with the file creation mask mask.
// The shell sets the mask and then becomes the program, so the program
// inherits the mask as it would from any parent process.
func procRunMasked(t *testing.T, mask string, args ...string) (string, int) {
	t.Helper()
	path, err := builtProgram()
	if err != nil {
		t.Fatalf("build the program: %v", err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	shell := append([]string{"-c", "umask " + mask + `; exec "$0" "$@"`, path}, args...)
	cmd := exec.CommandContext(ctx, "/bin/sh", shell...)
	var out, errs bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errs
	err = cmd.Run()
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		t.Fatalf("run %v: %v", args, err)
	}
	return out.String(), cmd.ProcessState.ExitCode()
}

// procWantInitRecord tests the record of store init for the kind experiment.
func procWantInitRecord(t *testing.T, out string, status int) {
	t.Helper()
	rest, ok := strings.CutPrefix(out, `{"created":"`)
	if status != 0 || !ok || len(rest) < 20 {
		t.Fatalf("store init: status %d, output %q", status, out)
	}
	if _, ok := store.ParseTime(rest[:20]); !ok || rest[20:] != `","kind":"experiment"}`+"\n" {
		t.Fatalf("store init: output %q", out)
	}
}

// procWantModes tests the modes of what store init makes.
func procWantModes(t *testing.T, dir string) {
	t.Helper()
	for _, d := range []string{"", "objects", "lines", "counts", "cache", "tmp"} {
		fi, err := os.Lstat(filepath.Join(dir, d))
		if err != nil {
			t.Fatal(err)
		}
		if !fi.IsDir() || fi.Mode().Perm() != 0o700 {
			t.Errorf("%q: mode %v; want a directory with mode 0700", d, fi.Mode())
		}
	}
	for _, f := range []string{"store.json", "lock"} {
		fi, err := os.Lstat(filepath.Join(dir, f))
		if err != nil {
			t.Fatal(err)
		}
		if !fi.Mode().IsRegular() || fi.Mode().Perm() != 0o600 {
			t.Errorf("%s: mode %v; want a regular file with mode 0600", f, fi.Mode())
		}
	}
}

// procRequireNotRoot ends a test of permissions that would run as root.
// Root passes every test of permission, so such a test would prove nothing.
func procRequireNotRoot(t *testing.T) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Fatal("this test of permissions needs a user other than root")
	}
}

// procInit makes a store of kind experiment at dir with the built program.
func procInit(t *testing.T, dir string) {
	t.Helper()
	out, status := runBuilt(t, "", "store", "init", "--store", dir, "--kind", "experiment")
	procWantInitRecord(t, out, status)
}

// procExactMode gives the twelve permission bits of the entry at path.
func procExactMode(t *testing.T, path string) uint32 {
	t.Helper()
	var st syscall.Stat_t
	if err := syscall.Lstat(path, &st); err != nil {
		t.Fatal(err)
	}
	return st.Mode & 0o7777
}

func TestStoreProcessCheckModes(t *testing.T) {
	procRequireNotRoot(t)
	const (
		unsafe  = `{"problem":"store is not safe"}` + "\n"
		failure = `{"problem":"machine failure"}` + "\n"
	)
	cases := []struct {
		entry  string
		mode   os.FileMode
		out    string
		status int
	}{
		{"", 0o070, unsafe, 3},
		{"store.json", 0o020, unsafe, 3},
		{"lock", 0o020, unsafe, 3},
		{"objects", 0o020, unsafe, 3},
		{"lock", 0o200, procCleanCheck, 0},
		{"cache", 0o000, procCleanCheck, 0},
		{"tmp", 0o000, procCleanCheck, 0},
		{"store.json", 0o200, failure, 4},
		{"", 0o300, failure, 4},
		{"objects", 0o300, failure, 4},
	}
	for _, c := range cases {
		dir := filepath.Join(t.TempDir(), "store")
		procInit(t, dir)
		path := filepath.Join(dir, c.entry)
		fi, err := os.Lstat(path)
		if err != nil {
			t.Fatal(err)
		}
		back := fi.Mode().Perm()
		t.Cleanup(func() { os.Chmod(path, back) })
		if err := os.Chmod(path, c.mode); err != nil {
			t.Fatal(err)
		}
		out, status := runBuilt(t, "", "store", "check", "--store", dir)
		if out != c.out || status != c.status {
			t.Errorf("%q with mode %o: status %d, output %q; want status %d, output %q", c.entry, c.mode, status, out, c.status, c.out)
		}
	}
}

func TestStoreProcessTwelveInits(t *testing.T) {
	path, err := builtProgram()
	if err != nil {
		t.Fatalf("build the program: %v", err)
	}
	dir := filepath.Join(t.TempDir(), "store")
	const n = 12
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	cmds := make([]*exec.Cmd, n)
	outs := make([]bytes.Buffer, n)
	for i := range cmds {
		cmds[i] = exec.CommandContext(ctx, path, "store", "init", "--store", dir, "--kind", "experiment")
		cmds[i].Stdout = &outs[i]
	}
	for i, cmd := range cmds {
		if err := cmd.Start(); err != nil {
			t.Fatalf("start process %d: %v", i, err)
		}
	}
	worked := 0
	for i, cmd := range cmds {
		err := cmd.Wait()
		var exit *exec.ExitError
		if err != nil && !errors.As(err, &exit) {
			t.Fatalf("process %d: %v", i, err)
		}
		switch status := cmd.ProcessState.ExitCode(); status {
		case 0:
			worked++
			procWantInitRecord(t, outs[i].String(), status)
		case 2:
			if got := outs[i].String(); got != `{"problem":"cannot make a store here"}`+"\n" {
				t.Errorf("process %d: output %q", i, got)
			}
		default:
			t.Errorf("process %d: status %d, output %q", i, status, outs[i].String())
		}
	}
	if worked != 1 {
		t.Fatalf("%d processes made the store; want 1", worked)
	}
	out, status := runBuilt(t, "", "store", "check", "--store", dir)
	if out != procCleanCheck || status != 0 {
		t.Errorf("store check: status %d, output %q", status, out)
	}
	entries, err := os.ReadDir(filepath.Join(dir, "tmp"))
	if err != nil || len(entries) != 0 {
		t.Errorf("tmp holds %v, %v", entries, err)
	}
	if fi, err := os.Lstat(filepath.Join(dir, "lock")); err != nil || fi.Size() != 0 {
		t.Errorf("lock: %v, %v; want 0 bytes", fi, err)
	}
}

// The 28 bytes of a default access control list that gives the owner, the
// group and others nothing.
var procNoAccessACL = []byte{
	0x02, 0x00, 0x00, 0x00,
	0x01, 0x00, 0x00, 0x00, 0xff, 0xff, 0xff, 0xff,
	0x04, 0x00, 0x00, 0x00, 0xff, 0xff, 0xff, 0xff,
	0x20, 0x00, 0x00, 0x00, 0xff, 0xff, 0xff, 0xff,
}

func TestStoreProcessParentModes(t *testing.T) {
	acl := filepath.Join(t.TempDir(), "acl")
	setgid := filepath.Join(t.TempDir(), "setgid")
	for _, p := range []string{acl, setgid} {
		if err := os.Mkdir(p, 0o700); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			filepath.WalkDir(p, func(path string, d fs.DirEntry, err error) error {
				if d != nil && d.IsDir() {
					os.Chmod(path, 0o700)
				}
				return nil
			})
		})
	}
	if err := syscall.Setxattr(acl, "system.posix_acl_default", procNoAccessACL, 0); err != nil {
		t.Fatalf("set the default access control list: %v", err)
	}
	if err := os.Chmod(setgid, 0o700|os.ModeSetgid); err != nil {
		t.Fatal(err)
	}
	if m := procExactMode(t, setgid); m != 0o2700 {
		t.Fatalf("the parent has mode %o; want 2700", m)
	}
	for _, parent := range []string{acl, setgid} {
		dir := filepath.Join(parent, "store")
		procInit(t, dir)
		for _, d := range []string{"", "objects", "lines", "counts", "cache", "tmp"} {
			if m := procExactMode(t, filepath.Join(dir, d)); m != 0o700 {
				t.Errorf("%s %q: mode %o; want exactly 700", filepath.Base(parent), d, m)
			}
		}
		for _, f := range []string{"store.json", "lock"} {
			if m := procExactMode(t, filepath.Join(dir, f)); m != 0o600 {
				t.Errorf("%s %s: mode %o; want exactly 600", filepath.Base(parent), f, m)
			}
		}
		out, status := runBuilt(t, "", "store", "check", "--store", dir)
		if out != procCleanCheck || status != 0 {
			t.Errorf("%s: store check: status %d, output %q", filepath.Base(parent), status, out)
		}
	}
}

func TestStoreProcessCreationMask(t *testing.T) {
	for _, mask := range []string{"0777", "0277"} {
		dir := filepath.Join(t.TempDir(), "store")
		t.Cleanup(func() { os.Chmod(dir, 0o700) })
		out, status := procRunMasked(t, mask, "store", "init", "--store", dir, "--kind", "experiment")
		procWantInitRecord(t, out, status)
		procWantModes(t, dir)
		out, status = runBuilt(t, "", "store", "check", "--store", dir)
		if out != procCleanCheck || status != 0 {
			t.Errorf("mask %s: store check: status %d, output %q", mask, status, out)
		}
	}
}
