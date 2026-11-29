package layercmd

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Host is the real machine: owners and modes by lstat, the account
// database from /etc/passwd and /etc/group, and the sudo rules from
// "/usr/bin/sudo -n -l -U NAME".
type Host struct{}

// The sudo program and how it runs.
const (
	sudoPath = "/usr/bin/sudo"
	sudoTime = 10 * time.Second
	// maxSudoOutput bounds what the check reads from sudo.
	maxSudoOutput = 1 << 20
	// maxHostFile bounds a file that the check reads.
	maxHostFile = 1 << 20
)

// Lstat describes the entry at path without following a link at its end.
func (Host) Lstat(path string) (Entry, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return Entry{}, err
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return Entry{}, fmt.Errorf("%s: the owner cannot be read", path)
	}
	e := Entry{UID: st.Uid, GID: st.Gid, Perm: st.Mode & 0o7777}
	switch st.Mode & syscall.S_IFMT {
	case syscall.S_IFDIR:
		e.Kind = Directory
	case syscall.S_IFREG:
		e.Kind = Regular
	case syscall.S_IFLNK:
		e.Kind = Link
	default:
		e.Kind = Other
	}
	return e, nil
}

// ReadFile reads the regular file at path. A link at the end of the path
// is not followed, and an entry that is not a regular file is not waited
// on.
func (Host) ReadFile(path string) ([]byte, error) {
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	f := os.NewFile(uintptr(fd), path)
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", path)
	}
	data, err := io.ReadAll(io.LimitReader(f, maxHostFile+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxHostFile {
		return nil, fmt.Errorf("%s has more than %d bytes", path, maxHostFile)
	}
	return data, nil
}

// ReadDir gives the names in the directory at path.
func (Host) ReadDir(path string) ([]string, error) {
	entries, err := os.ReadDir(path)
	if err != nil {
		return nil, err
	}
	names := make([]string, len(entries))
	for i, e := range entries {
		names[i] = e.Name()
	}
	return names, nil
}

// Users reads /etc/passwd.
func (h Host) Users() ([]User, error) {
	data, err := h.ReadFile("/etc/passwd")
	if err != nil {
		return nil, err
	}
	return parsePasswd(data)
}

// Groups reads /etc/group.
func (h Host) Groups() ([]Group, error) {
	data, err := h.ReadFile("/etc/group")
	if err != nil {
		return nil, err
	}
	return parseGroup(data)
}

// EffectiveUID gives the effective uid of the process.
func (Host) EffectiveUID() uint32 { return uint32(os.Geteuid()) }

// limitedBuffer keeps at most limit bytes and notes that more came.
type limitedBuffer struct {
	buf   bytes.Buffer
	limit int
	over  bool
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	room := b.limit - b.buf.Len()
	if len(p) > room {
		b.over = true
		p = p[:max(room, 0)]
	}
	b.buf.Write(p)
	return len(p), nil
}

// HasSudoRule runs "/usr/bin/sudo -n -l -U NAME" with only PATH and the C
// locale in its environment, so its messages are the ones parseSudoList
// knows, and stops it after 10 seconds. Only the administrator can list
// the rules of another account.
func (Host) HasSudoRule(name string) (bool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), sudoTime)
	defer cancel()
	cmd := exec.CommandContext(ctx, sudoPath, "-n", "-l", "-U", name)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LC_ALL=C"}
	stdout := &limitedBuffer{limit: maxSudoOutput}
	stderr := &limitedBuffer{limit: 1024}
	cmd.Stdout, cmd.Stderr = stdout, stderr
	cmd.WaitDelay = 2 * time.Second
	err := cmd.Run()
	if ctx.Err() != nil {
		return false, fmt.Errorf("sudo did not finish within %v", sudoTime)
	}
	if err != nil {
		var exit *exec.ExitError
		// sudo ends with status 1 when the account may not run sudo.
		if !errors.As(err, &exit) || exit.ExitCode() != 1 {
			return false, fmt.Errorf("sudo: %v: %s", err, strings.TrimSpace(stderr.buf.String()))
		}
	}
	if stdout.over {
		return false, fmt.Errorf("sudo wrote more than %d bytes", maxSudoOutput)
	}
	rule, err := parseSudoList(name, stdout.buf.Bytes())
	if err != nil {
		return false, fmt.Errorf("%v: %s", err, strings.TrimSpace(stderr.buf.String()))
	}
	return rule, nil
}

// parseSudoList reads the output of "sudo -l -U NAME". A rule exists when
// the listing for NAME names at least one command under its header. No
// rule is the one line that says NAME is not allowed to run sudo. Any
// other output is an error, so an output that is not understood never
// counts as no rule.
func parseSudoList(name string, output []byte) (bool, error) {
	lines := strings.Split(string(output), "\n")
	header := "User " + name + " may run the following commands on "
	for i, line := range lines {
		if !strings.HasPrefix(line, header) || !strings.HasSuffix(line, ":") {
			continue
		}
		commands := 0
		for _, next := range lines[i+1:] {
			if next == "" || (next[0] != ' ' && next[0] != '\t') {
				break
			}
			if strings.TrimSpace(next) != "" {
				commands++
			}
		}
		if commands == 0 {
			return false, errors.New("sudo shows the header of a listing without a command")
		}
		return true, nil
	}
	denied := "User " + name + " is not allowed to run sudo on "
	for _, line := range lines {
		if strings.HasPrefix(line, denied) {
			return false, nil
		}
	}
	return false, errors.New("the output of sudo is not a listing of rules")
}

// parseID reads a uid or gid: digits only, from 0 to 4294967295.
func parseID(s string) (uint32, error) {
	n, err := strconv.ParseUint(s, 10, 32)
	if err != nil {
		return 0, fmt.Errorf("%q is not a uid or gid", s)
	}
	return uint32(n), nil
}

// parsePasswd reads /etc/passwd: lines of seven fields separated by
// colons. Empty lines and lines that start with "#" are skipped.
func parsePasswd(data []byte) ([]User, error) {
	var users []User
	for n, line := range strings.Split(string(data), "\n") {
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		f := strings.Split(line, ":")
		if len(f) != 7 {
			return nil, fmt.Errorf("line %d of /etc/passwd has %d fields, not 7", n+1, len(f))
		}
		uid, err := parseID(f[2])
		if err != nil {
			return nil, fmt.Errorf("line %d of /etc/passwd: %v", n+1, err)
		}
		gid, err := parseID(f[3])
		if err != nil {
			return nil, fmt.Errorf("line %d of /etc/passwd: %v", n+1, err)
		}
		users = append(users, User{Name: f[0], UID: uid, GID: gid, Home: f[5]})
	}
	return users, nil
}

// parseGroup reads /etc/group: lines of four fields separated by colons,
// the last a list of member names separated by commas.
func parseGroup(data []byte) ([]Group, error) {
	var groups []Group
	for n, line := range strings.Split(string(data), "\n") {
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		f := strings.Split(line, ":")
		if len(f) != 4 {
			return nil, fmt.Errorf("line %d of /etc/group has %d fields, not 4", n+1, len(f))
		}
		gid, err := parseID(f[2])
		if err != nil {
			return nil, fmt.Errorf("line %d of /etc/group: %v", n+1, err)
		}
		var members []string
		if f[3] != "" {
			members = strings.Split(f[3], ",")
		}
		groups = append(groups, Group{Name: f[0], GID: gid, Members: members})
	}
	return groups, nil
}
