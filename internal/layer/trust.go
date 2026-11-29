// Package layer holds what the service keeps in the store for the
// verification layer: the trust file, the store identity, the task
// entries, the registry and its transactions, the state of a draft
// replayed from its entries, the adoption statement and its challenges,
// and the receipt, check record and release documents. It has no socket
// and runs no generated code.
package layer

import (
	"crypto/ed25519"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"reliance/internal/format"
	"reliance/internal/sshsig"
)

// Role is what an enrolled account may do.
type Role string

const (
	Maintainer Role = "maintainer"
	Assistant  Role = "assistant"
	Build      Role = "build"
)

// Account is one enrolled account of the trust file.
type Account struct {
	UID      uint32
	Role     Role
	Projects []string // empty for the maintainer
}

// Trust is a trust file that passed every rule of section 19.2.
type Trust struct {
	Store     string // 64 hex digits
	Service   uint32
	Group     uint32
	Socket    string
	Key       ed25519.PublicKey
	Namespace string
	Accounts  []Account
}

// AdoptNamespace is the one namespace of an adoption signature.
const AdoptNamespace = "reliance-adopt-1"

// maxSocketPath is the longest socket path that fits the address of a
// local socket, which holds 108 bytes with the ending zero byte.
const maxSocketPath = 107

// The reasons why a trust file breaks a rule of section 19.2.
const (
	reasonStore              = "store invalid"
	reasonUID                = "uid out of range"
	reasonSocket             = "socket invalid"
	reasonKey                = "key invalid"
	reasonNamespace          = "namespace invalid"
	reasonRole               = "role unknown"
	reasonProject            = "project name invalid"
	reasonMaintainers        = "not exactly one maintainer"
	reasonMaintainerProjects = "maintainer has projects"
	reasonServiceEnrolled    = "service uid enrolled"
	reasonRootEnrolled       = "uid 0 enrolled"
	reasonTwice              = "uid enrolled twice"
)

// trustError says which rule of section 19.2 a trust file breaks. Every
// error of ParseTrust and ReadTrust means "trust file invalid".
type trustError struct {
	Path   string
	Reason string
}

func (e *trustError) Error() string {
	return fmt.Sprintf("trust file invalid at %s: %s", e.Path, e.Reason)
}

// ParseTrust reads a trust file with the strict decoder and checks every
// rule of section 19.2.
func ParseTrust(data []byte) (*Trust, error) {
	v, err := format.Decode(data, format.DefaultLimits())
	if err != nil {
		return nil, err
	}
	f, err := format.ReadDocument(v, "trust", "store", "service", "group", "socket", "key", "namespace", "accounts")
	if err != nil {
		return nil, err
	}
	t := &Trust{}
	if t.Store, err = f.String("store"); err != nil {
		return nil, err
	}
	if !format.IsHash(t.Store) {
		return nil, &trustError{"store", reasonStore}
	}
	if t.Service, err = readUID(f, "service"); err != nil {
		return nil, err
	}
	if t.Group, err = readUID(f, "group"); err != nil {
		return nil, err
	}
	if t.Socket, err = f.String("socket"); err != nil {
		return nil, err
	}
	if !validSocket(t.Socket) {
		return nil, &trustError{"socket", reasonSocket}
	}
	line, err := f.String("key")
	if err != nil {
		return nil, err
	}
	if t.Key, err = parseKeyLine(line); err != nil {
		return nil, err
	}
	if t.Namespace, err = f.String("namespace"); err != nil {
		return nil, err
	}
	if t.Namespace != AdoptNamespace {
		return nil, &trustError{"namespace", reasonNamespace}
	}
	items, err := f.List("accounts")
	if err != nil {
		return nil, err
	}
	if t.Accounts, err = readAccounts(items, t.Service); err != nil {
		return nil, err
	}
	return t, nil
}

// readUID gives a field as a uid or gid: a whole number from 0 to
// 4,294,967,295.
func readUID(f *format.Fields, name string) (uint32, error) {
	n, err := f.Int(name)
	if err != nil {
		return 0, err
	}
	if n < 0 || n > 4294967295 {
		return 0, &trustError{f.Path(name), reasonUID}
	}
	return uint32(n), nil
}

// validSocket reports whether s is a clean absolute path of printable
// ASCII that fits the address of a local socket.
func validSocket(s string) bool {
	return len(s) <= maxSocketPath && strings.HasPrefix(s, "/") &&
		format.IsPrintableASCII(s) && filepath.Clean(s) == s
}

// parseKeyLine reads the key: one line of an OpenSSH public key file with
// exactly the type and the key, no comment and no line feed. It must be an
// ed25519 key.
func parseKeyLine(line string) (ed25519.PublicKey, error) {
	if !format.IsPrintableASCII(line) || strings.Count(line, " ") != 1 {
		return nil, &trustError{"key", reasonKey}
	}
	key, err := sshsig.ParsePublicKey([]byte(line))
	if err != nil {
		return nil, &trustError{"key", reasonKey}
	}
	return key, nil
}

// readAccounts reads the list of accounts and checks the rules that join
// them: exactly one maintainer with no projects, every uid once, and no
// uid that is the service or 0.
func readAccounts(items []format.Value, service uint32) ([]Account, error) {
	accounts := make([]Account, 0, len(items))
	maintainers := 0
	for i, item := range items {
		path := fmt.Sprintf("accounts[%d]", i)
		f, err := format.ReadRecord(item, path, "uid", "role", "projects")
		if err != nil {
			return nil, err
		}
		var a Account
		if a.UID, err = readUID(f, "uid"); err != nil {
			return nil, err
		}
		role, err := f.String("role")
		if err != nil {
			return nil, err
		}
		a.Role = Role(role)
		if a.Role != Maintainer && a.Role != Assistant && a.Role != Build {
			return nil, &trustError{f.Path("role"), reasonRole}
		}
		projects, err := f.List("projects")
		if err != nil {
			return nil, err
		}
		a.Projects = make([]string, 0, len(projects))
		for j, p := range projects {
			s, ok := p.AsString()
			if !ok || !IsProjectName(s) {
				return nil, &trustError{fmt.Sprintf("%s.projects[%d]", path, j), reasonProject}
			}
			a.Projects = append(a.Projects, s)
		}
		switch {
		case a.UID == 0:
			return nil, &trustError{f.Path("uid"), reasonRootEnrolled}
		case a.UID == service:
			return nil, &trustError{f.Path("uid"), reasonServiceEnrolled}
		case slices.ContainsFunc(accounts, func(b Account) bool { return b.UID == a.UID }):
			return nil, &trustError{f.Path("uid"), reasonTwice}
		}
		if a.Role == Maintainer {
			maintainers++
			if len(a.Projects) != 0 {
				return nil, &trustError{f.Path("projects"), reasonMaintainerProjects}
			}
		}
		accounts = append(accounts, a)
	}
	if maintainers != 1 {
		return nil, &trustError{"accounts", reasonMaintainers}
	}
	return accounts, nil
}

// ReadTrust reads the trust file at path and checks it. The file must be a
// regular file at the path itself, not a link. It is opened without
// waiting, so a pipe or a device at the path cannot stop the caller.
func ReadTrust(path string) (*Trust, error) {
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, fmt.Errorf("open the trust file: %w", err)
	}
	f := os.NewFile(uintptr(fd), path)
	defer f.Close()
	var st syscall.Stat_t
	if err := syscall.Fstat(fd, &st); err != nil {
		return nil, fmt.Errorf("look at the trust file: %w", err)
	}
	if st.Mode&syscall.S_IFMT != syscall.S_IFREG {
		return nil, errors.New("the trust file is not a regular file")
	}
	limit := format.DefaultLimits().MaxBytes
	data, err := io.ReadAll(io.LimitReader(f, int64(limit)+1))
	if err != nil {
		return nil, fmt.Errorf("read the trust file: %w", err)
	}
	return ParseTrust(data)
}

// Lookup gives the enrolled account of uid.
func (t *Trust) Lookup(uid uint32) (Account, bool) {
	for _, a := range t.Accounts {
		if a.UID == uid {
			return a, true
		}
	}
	return Account{}, false
}

// MayUse reports whether the account may use the project. The maintainer
// may use every project.
func (a Account) MayUse(project string) bool {
	if a.Role == Maintainer {
		return true
	}
	return slices.Contains(a.Projects, project)
}
