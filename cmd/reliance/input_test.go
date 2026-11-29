package main

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// readWithin runs readInput and fails the test when it takes 2 seconds, so
// no test waits long on an entry that nobody writes to.
func readWithin(t *testing.T, path string, limit int) ([]byte, error) {
	t.Helper()
	type answer struct {
		data []byte
		err  error
	}
	done := make(chan answer, 1)
	go func() {
		data, err := readInput(path, limit)
		done <- answer{data, err}
	}()
	select {
	case a := <-done:
		return a.data, a.err
	case <-time.After(2 * time.Second):
		t.Fatalf("reading %s waits", path)
	}
	return nil, nil
}

// The rows of the first table of interface section 9.2.
func TestReadInput(t *testing.T) {
	procRequireNotRoot(t)
	dir := t.TempDir()
	write := func(name, content string, mode os.FileMode) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(content), mode); err != nil {
			t.Fatal(err)
		}
		return path
	}
	good := write("good", "12345", 0o600)
	link := filepath.Join(dir, "link")
	if err := os.Symlink(good, link); err != nil {
		t.Fatal(err)
	}
	loop := filepath.Join(dir, "loop")
	if err := os.Symlink(loop, loop); err != nil {
		t.Fatal(err)
	}
	fifo := filepath.Join(dir, "fifo")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	socket := filepath.Join(dir, "socket")
	l, err := net.Listen("unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	closed := write("closed", "12345", 0o000)
	hidden := filepath.Join(dir, "hidden")
	if err := os.Mkdir(hidden, 0o700); err != nil {
		t.Fatal(err)
	}
	write("hidden/file", "12345", 0o600)
	if err := os.Chmod(hidden, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(hidden, 0o700) })

	const (
		bytesRead = iota
		cannotUse
		overLimit
	)
	tests := []struct {
		name  string
		path  string
		limit int
		want  int
		data  string
	}{
		{"a good file", good, 5, bytesRead, "12345"},
		{"a symbolic link to a good file", link, 5, bytesRead, "12345"},
		{"an empty file", write("empty", "", 0o600), 5, bytesRead, ""},
		{"nothing at the path", filepath.Join(dir, "absent"), 5, cannotUse, ""},
		{"a part of the path that is not a directory", filepath.Join(good, "x"), 5, cannotUse, ""},
		{"a loop of symbolic links", loop, 5, cannotUse, ""},
		{"a name that is too long", filepath.Join(dir, strings.Repeat("n", 256)), 5, cannotUse, ""},
		{"a file without read permission", closed, 5, cannotUse, ""},
		{"a directory that cannot be searched", filepath.Join(hidden, "file"), 5, cannotUse, ""},
		{"a directory", dir, 5, cannotUse, ""},
		{"a named pipe that nobody writes to", fifo, 5, cannotUse, ""},
		{"a unix socket", socket, 5, cannotUse, ""},
		{"a device", "/dev/null", 5, cannotUse, ""},
		{"one byte over the limit", good, 4, overLimit, ""},
	}
	for _, tt := range tests {
		data, err := readWithin(t, tt.path, tt.limit)
		var ok bool
		switch tt.want {
		case bytesRead:
			ok = err == nil && data != nil && string(data) == tt.data
		case cannotUse:
			ok = errors.Is(err, errInputFile) && !errors.Is(err, errOverLimit)
		case overLimit:
			ok = errors.Is(err, errInputFile) && errors.Is(err, errOverLimit)
		}
		if !ok {
			t.Errorf("%s: %q, %v", tt.name, data, err)
		}
	}
}

// The table of the plan for input files, for each option that takes one,
// on the built program.
func TestInputFilesOfTheBuiltProgram(t *testing.T) {
	t.Parallel()
	procRequireNotRoot(t)
	g := gate(t)
	dir := t.TempDir()
	write := func(name, content string, mode os.FileMode) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(content), mode); err != nil {
			t.Fatal(err)
		}
		return path
	}
	link := func(name, target string) string {
		path := filepath.Join(dir, name)
		if err := os.Symlink(target, path); err != nil {
			t.Fatal(err)
		}
		return path
	}
	fifo := filepath.Join(dir, "fifo")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	plain := write("plain.json", sourceDoc(listsText, "null", listsText), 0o600)
	filtered := write("filtered.json", sourceDoc(listsText, `"distinct"`, listsText), 0o600)
	module := write("module.star", distinctModule, 0o600)
	profileFile := write("profile.json", g.profileText, 0o600)
	bad := map[string]string{
		"absent":    filepath.Join(dir, "absent"),
		"directory": dir,
		"fifo":      fifo,
		"closed":    write("closed", "{}", 0o000),
	}
	type option struct {
		name     string
		args     func(path string) []string
		overSize int
		over     string
		linked   string
		success  string
	}
	options := []option{
		{"--source", func(p string) []string { return []string{"--source", p} }, 67108865,
			`{"option":"--source","problem":"input file cannot be used"}`, link("plain-link", plain), g.adapt(plainCommandRecord)},
		{"--module", func(p string) []string { return []string{"--source", filtered, "--module", p} }, 65537,
			`{"column":null,"line":null,"message":"the source has more bytes than the limit","option":"--module","problem":"source does not load","step":"size"}`,
			link("module-link", module), g.adapt(filteredCommandRecord)},
		{"--profile", func(p string) []string { return []string{"--source", plain, "--profile", p} }, 4097,
			`{"option":"--profile","problem":"input file cannot be used"}`, link("profile-link", profileFile), g.adapt(plainCommandRecord)},
	}
	for _, o := range options {
		st := procStore(t)
		cannot := `{"option":"` + o.name + `","problem":"input file cannot be used"}`
		for _, kind := range []string{"absent", "directory", "fifo", "closed"} {
			got := procRunFor(t, 2*time.Second, append([]string{"scope", "build", "--store", st}, o.args(bad[kind])...)...)
			wantRecord(t, o.name+" "+kind, got, cannot, 2)
		}
		over := write("over"+o.name, strings.Repeat(" ", o.overSize), 0o600)
		wantRecord(t, o.name+" one byte over its limit", procRun(t, append([]string{"scope", "build", "--store", st}, o.args(over)...)...), o.over, 2)
		wantObjects(t, st, 0)
		wantRecord(t, o.name+" a symbolic link", procRun(t, append([]string{"scope", "build", "--store", st}, o.args(o.linked)...)...), o.success, 0)
	}
}
