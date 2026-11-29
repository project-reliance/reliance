package main

import (
	"context"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"reliance/internal/format"
)

func TestVersionRecordStamps(t *testing.T) {
	const rev = "0123456789abcdef0123456789abcdef01234567"
	record := func(revision string) string {
		return `{"format":1,"go":"go1.26.10","interpreter":"` + interpreterVersion + `","revision":"` + revision + `","version":"0.2.0-dev"}`
	}
	tests := []struct {
		name, stamp, want string
	}{
		{"unknown", "unknown", record("unknown")},
		{"40 digits", rev, record(rev)},
		{"40 digits with +dirty", rev + "+dirty", record(rev + "+dirty")},
		{"39 digits", rev[:39], record("unknown")},
		{"40 digits with an uppercase letter", "A" + rev[1:], record("unknown")},
		{"40 digits with +other", rev + "+other", record("unknown")},
		{"the empty string", "", record("unknown")},
	}
	for _, tt := range tests {
		if got := string(format.Canonical(versionRecord(gateVersion, "go1.26.10", interpreterVersion, tt.stamp))); got != tt.want {
			t.Fatalf("%s: %s", tt.name, got)
		}
	}
	if got := string(format.Canonical(versionRecord(gateVersion, "go1.26.10", interpreterVersion, revision))); got != record("unknown") {
		t.Fatalf("a build without a stamp: %s", got)
	}
}

// moduleRoot gives the directory that holds go.mod.
func moduleRoot(t *testing.T) string {
	t.Helper()
	dir, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "go.mod")); err != nil {
		t.Fatalf("no go.mod in %s: %v", dir, err)
	}
	return dir
}

// copyModule copies the module into dst, without .git and bin at its top.
func copyModule(t *testing.T, src, dst string) {
	t.Helper()
	err := filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		if rel == ".git" || rel == "bin" {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		target := filepath.Join(dst, rel)
		info, err := d.Info()
		if err != nil {
			return err
		}
		switch {
		case d.IsDir():
			return os.MkdirAll(target, 0o755)
		case info.Mode()&fs.ModeSymlink != 0:
			link, err := os.Readlink(path)
			if err != nil {
				return err
			}
			return os.Symlink(link, target)
		case info.Mode().IsRegular():
			return copyFile(path, target, info.Mode().Perm())
		}
		return nil
	})
	if err != nil {
		t.Fatalf("copy the module: %v", err)
	}
}

func copyFile(src, dst string, perm fs.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// isolatedEnv gives the environment of the test without the variables that
// point git at another repository or carry the state of an outer make, and
// with a git that reads no configuration of this machine.
func isolatedEnv() []string {
	var env []string
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(name, "GIT_") || name == "MAKEFLAGS" || name == "MFLAGS" || name == "MAKELEVEL" {
			continue
		}
		env = append(env, kv)
	}
	return append(env,
		"GIT_CONFIG_GLOBAL=/dev/null",
		"GIT_CONFIG_SYSTEM=/dev/null",
		"GIT_AUTHOR_NAME=Test Author",
		"GIT_AUTHOR_EMAIL=author@example.invalid",
		"GIT_COMMITTER_NAME=Test Committer",
		"GIT_COMMITTER_EMAIL=committer@example.invalid",
		"GOTOOLCHAIN=local",
		"GOPROXY=off",
	)
}

// inDir runs a program in dir and gives its trimmed output.
func inDir(t *testing.T, dir, name string, args ...string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 120*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	cmd.Env = isolatedEnv()
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s %v in %s: %v\n%s", name, args, dir, err, out)
	}
	return strings.TrimSpace(string(out))
}

// newRepository makes a git repository in dir with one commit of what dir
// holds, and gives the commit.
func newRepository(t *testing.T, dir string) string {
	t.Helper()
	inDir(t, dir, "git", "init", "-q")
	inDir(t, dir, "git", "add", "-A")
	inDir(t, dir, "git", "commit", "-q", "-m", "the first commit")
	return inDir(t, dir, "git", "rev-parse", "HEAD")
}

// builtRevision runs make build in dir, then the built program from another
// working directory, and gives the revision of its version record.
func builtRevision(t *testing.T, dir string) string {
	t.Helper()
	inDir(t, dir, "make", "build")
	return revisionOf(t, filepath.Join(dir, "bin", "reliance"))
}

// revisionOf runs version of the program at path from a new working
// directory and gives the revision of the record.
func revisionOf(t *testing.T, path string) string {
	t.Helper()
	out := inDir(t, t.TempDir(), path, "version")
	v, err := format.Decode([]byte(out), format.DefaultLimits())
	if err != nil {
		t.Fatalf("version record %q: %v", out, err)
	}
	f, err := format.ReadRecord(v, "", "format", "go", "interpreter", "revision", "version")
	if err != nil {
		t.Fatalf("version record %q: %v", out, err)
	}
	revision, err := f.String("revision")
	if err != nil {
		t.Fatalf("version record %q: %v", out, err)
	}
	return revision
}

func writeText(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestRevisionStamp(t *testing.T) {
	root := moduleRoot(t)
	base := t.TempDir()

	first := filepath.Join(base, "first")
	copyModule(t, root, first)
	commit := newRepository(t, first)

	second := filepath.Join(base, "second")
	if err := os.Mkdir(second, 0o755); err != nil {
		t.Fatal(err)
	}
	writeText(t, filepath.Join(second, "other.txt"), "another repository\n")
	otherCommit := newRepository(t, second)
	if otherCommit == commit {
		t.Fatal("the two repositories have the same commit")
	}

	if got := builtRevision(t, first); got != commit {
		t.Fatalf("the clean repository: revision %q, want %q", got, commit)
	}

	worktree := filepath.Join(second, "linked")
	inDir(t, first, "git", "worktree", "add", "-q", "--detach", worktree)
	if got := builtRevision(t, worktree); got != commit {
		t.Fatalf("a linked worktree inside another repository: revision %q, want %q (the other commit is %q)", got, commit, otherCommit)
	}

	tracked := filepath.Join(first, "docs", "format.md")
	original, err := os.ReadFile(tracked)
	if err != nil {
		t.Fatal(err)
	}
	changed := string(original) + "\nA change that is not committed.\n"

	writeText(t, tracked, changed)
	inDir(t, first, "git", "add", "--", "docs/format.md")
	if got := builtRevision(t, first); got != commit+"+dirty" {
		t.Fatalf("a staged change: revision %q", got)
	}
	writeText(t, tracked, string(original))
	inDir(t, first, "git", "add", "--", "docs/format.md")
	if status := inDir(t, first, "git", "status", "--porcelain", "--untracked-files=normal"); status != "" {
		t.Fatalf("the repository is not clean again: %q", status)
	}

	writeText(t, tracked, changed)
	if got := builtRevision(t, first); got != commit+"+dirty" {
		t.Fatalf("a change that is not staged: revision %q", got)
	}
	writeText(t, tracked, string(original))

	untracked := filepath.Join(first, "notes.txt")
	writeText(t, untracked, "a new file\n")
	if got := builtRevision(t, first); got != commit+"+dirty" {
		t.Fatalf("a new file that is not ignored: revision %q", got)
	}
	if err := os.Remove(untracked); err != nil {
		t.Fatal(err)
	}

	writeText(t, filepath.Join(first, "bin", "extra"), "an ignored file\n")
	if got := builtRevision(t, first); got != commit {
		t.Fatalf("a new file only under bin: revision %q", got)
	}

	plain := filepath.Join(second, "plain")
	copyModule(t, root, plain)
	if got := builtRevision(t, plain); got != "unknown" {
		t.Fatalf("a copy without .git inside another repository: revision %q", got)
	}

	unstamped := filepath.Join(t.TempDir(), "reliance")
	inDir(t, first, "go", "build", "-trimpath", "-o", unstamped, "./cmd/reliance")
	if got := revisionOf(t, unstamped); got != "unknown" {
		t.Fatalf("a build without a stamp: revision %q", got)
	}
}
