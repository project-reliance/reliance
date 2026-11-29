package layercmd

import (
	"errors"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strings"

	"reliance/internal/format"
	"reliance/internal/layer"
	"reliance/internal/sshsig"
)

// EntryKind is what an entry of the file system is.
type EntryKind int

const (
	Other EntryKind = iota
	Directory
	Regular
	Link
)

// Entry is what the file system says about one entry, without following a
// link at its end. Perm holds the permission bits with the setuid, setgid
// and sticky bits.
type Entry struct {
	Kind     EntryKind
	UID, GID uint32
	Perm     uint32
}

// User is one entry of /etc/passwd.
type User struct {
	Name     string
	UID, GID uint32
	Home     string
}

// Group is one entry of /etc/group.
type Group struct {
	Name    string
	GID     uint32
	Members []string
}

// FileSystem is the part of the machine that holds the places.
type FileSystem interface {
	// Lstat describes the entry at path. An absent entry gives an error
	// that wraps fs.ErrNotExist.
	Lstat(path string) (Entry, error)
	// ReadFile reads the regular file at path, not through a link.
	ReadFile(path string) ([]byte, error)
	// ReadDir gives the names in the directory at path.
	ReadDir(path string) ([]string, error)
}

// AccountDB is the account database.
type AccountDB interface {
	Users() ([]User, error)
	Groups() ([]Group, error)
}

// SudoRules tells whether an account has a sudo rule.
type SudoRules interface {
	// HasSudoRule reports whether the account named has a rule. An error
	// means that the rules could not be read.
	HasSudoRule(name string) (bool, error)
}

// Machine is everything the setup check looks at.
type Machine interface {
	FileSystem
	AccountDB
	SudoRules
	// EffectiveUID gives the account that the check runs as.
	EffectiveUID() uint32
}

// The fixed paths of section 19.1.
const (
	TrustPath = "/etc/reliance/trust.json"
	binDir    = "/opt/reliance/bin"
)

// installedPrograms must be in binDir. Every other entry there is checked
// as a program too.
var installedPrograms = []string{"reliance", "reliance-mcp"}

// The modes that section 22.1 asks for.
const (
	trustMode = 0o644
	keyMode   = 0o600
	homeMode  = 0o700
	// groupOrOtherWrite are the write bits of the group and of others.
	groupOrOtherWrite = 0o022
)

// checker collects the faults of one run of the check.
type checker struct {
	m      Machine
	faults []string
	seen   map[string]bool
}

func (c *checker) fault(text string, args ...any) {
	c.faults = append(c.faults, fmt.Sprintf(text, args...))
}

// Check is reliance layer check (section 22.1). It reads the trust file,
// the account database, the sudo rules and the places of section 19.1, and
// gives {"checked":N} with the number of enrolled accounts, or the problem
// "setup not safe" with every fault it found. Anything it cannot read is a
// fault, so a machine it cannot see never passes.
func Check(m Machine) Result {
	c := &checker{m: m, seen: map[string]bool{}}
	if euid := m.EffectiveUID(); euid != 0 {
		c.fault("the check runs as uid %d, not as the administrator (uid 0)", euid)
	}
	data, err := m.ReadFile(TrustPath)
	if err != nil {
		c.fault("%s does not read: %v", TrustPath, err)
		return c.result(0)
	}
	t, err := layer.ParseTrust(data)
	if err != nil {
		c.fault("%s does not read: %v", TrustPath, err)
		return c.result(0)
	}
	// The service runs generated code and owns the store, so it must not
	// have the rights of the administrator.
	if t.Service == 0 {
		c.fault("the trust file names uid 0 as the service account")
	}
	users, err := m.Users()
	if err != nil {
		c.fault("/etc/passwd does not read: %v", err)
		return c.result(0)
	}
	groups, err := m.Groups()
	if err != nil {
		c.fault("/etc/group does not read: %v", err)
		return c.result(0)
	}
	db := accounts{users: users, groups: groups}
	c.checkOneName(t, db)
	c.checkAccounts(t, db)
	c.checkClientGroup(t, db)
	c.checkPlaces(t)
	c.checkPrograms()
	maintainer, ok := maintainerUID(t)
	if !ok {
		c.fault("%s names no maintainer", TrustPath)
		return c.result(len(t.Accounts))
	}
	c.checkTrustFile(maintainer)
	if u, ok := db.user(maintainer); ok {
		c.checkKey(t, u)
	}
	return c.result(len(t.Accounts))
}

// result gives the record of the check.
func (c *checker) result(checked int) Result {
	if len(c.faults) == 0 {
		return Result{Record: format.MustRecord(field("checked", format.MustInt(int64(checked)))), Status: StatusDone}
	}
	faults := make([]format.Value, len(c.faults))
	for i, f := range c.faults {
		faults[i] = format.MustString(strings.ToValidUTF8(f, "�"))
	}
	return Result{Record: format.MustRecord(
		field("faults", format.List(faults)),
		field("problem", format.MustString("setup not safe")),
	), Status: StatusInput, Note: fmt.Sprintf("the setup is not safe: %d faults", len(c.faults))}
}

// maintainerUID gives the uid of the maintainer. ParseTrust promises
// exactly one; without it the files of the maintainer cannot be checked.
func maintainerUID(t *layer.Trust) (uint32, bool) {
	for _, a := range t.Accounts {
		if a.Role == layer.Maintainer {
			return a.UID, true
		}
	}
	return 0, false
}

// accounts is the account database as read once for the check.
type accounts struct {
	users  []User
	groups []Group
}

func (db accounts) user(uid uint32) (User, bool) {
	for _, u := range db.users {
		if u.UID == uid {
			return u, true
		}
	}
	return User{}, false
}

// names gives the names of every entry with the uid, in file order.
func (db accounts) names(uid uint32) []string {
	var names []string
	for _, u := range db.users {
		if u.UID == uid {
			names = append(names, u.Name)
		}
	}
	return names
}

// checkOneName checks that every enrolled uid and the service uid have one
// name. The kernel and the service see only the uid, so a second name is
// the same account with the same role, but the checks of an account look
// at its first name only and would miss the sudo rules and groups of the
// other.
func (c *checker) checkOneName(t *layer.Trust, db accounts) {
	uids := []uint32{}
	for _, a := range t.Accounts {
		uids = append(uids, a.UID)
	}
	uids = append(uids, t.Service)
	reported := map[uint32]bool{}
	for _, uid := range uids {
		if reported[uid] {
			continue
		}
		if names := db.names(uid); len(names) > 1 {
			reported[uid] = true
			c.fault("uid %d has more than one name in /etc/passwd: %s", uid, strings.Join(names, ", "))
		}
	}
}

// groupName gives the gid and, when the database has it, the name.
func (db accounts) groupName(gid uint32) string {
	for _, g := range db.groups {
		if g.GID == gid {
			return fmt.Sprintf("%d (%s)", gid, g.Name)
		}
	}
	return fmt.Sprint(gid)
}

// groupsOf gives the groups of the account: its primary group, then every
// group that lists it as a member, each once.
func (db accounts) groupsOf(u User) []uint32 {
	gids := []uint32{u.GID}
	for _, g := range db.groups {
		if slices.Contains(g.Members, u.Name) && !slices.Contains(gids, g.GID) {
			gids = append(gids, g.GID)
		}
	}
	return gids
}

// notOwn says why the primary group of the account is shared with another
// account, or gives "" when it is the account's own.
func (db accounts) notOwn(u User) string {
	for _, other := range db.users {
		if other.GID == u.GID && other.UID != u.UID {
			return fmt.Sprintf("uid %d (%s) has it too", other.UID, other.Name)
		}
	}
	for _, g := range db.groups {
		if g.GID != u.GID {
			continue
		}
		for _, member := range g.Members {
			if member != u.Name {
				return member + " is a member"
			}
		}
	}
	return ""
}

// checkAccounts checks every enrolled account: no sudo rule for any of
// them, and an assistant or build account is in no group other than its
// own and the client group.
func (c *checker) checkAccounts(t *layer.Trust, db accounts) {
	for _, a := range t.Accounts {
		u, ok := db.user(a.UID)
		if !ok {
			c.fault("uid %d is not in /etc/passwd", a.UID)
			continue
		}
		who := fmt.Sprintf("uid %d (%s)", a.UID, u.Name)
		rule, err := c.m.HasSudoRule(u.Name)
		switch {
		case err != nil:
			c.fault("the sudo rules of %s cannot be read: %v", who, err)
		case rule:
			c.fault("%s has a sudo rule", who)
		}
		if a.Role == layer.Maintainer {
			continue
		}
		for _, gid := range db.groupsOf(u) {
			switch gid {
			case t.Group:
			case u.GID:
				if why := db.notOwn(u); why != "" {
					c.fault("%s is in the group %s, which is not its own: %s", who, db.groupName(gid), why)
				}
			default:
				c.fault("%s is in the group %s, which is neither its own group nor the client group", who, db.groupName(gid))
			}
		}
	}
}

// checkClientGroup checks that every member of the client group is an
// enrolled account or the service account, because every member can
// connect to the socket. The members are the names that /etc/group lists
// for the group, then the accounts of /etc/passwd whose own group it is.
// A name is named by the trust file only when every account with that
// name is, so a name that is not in /etc/passwd is a fault too.
func (c *checker) checkClientGroup(t *layer.Trust, db accounts) {
	named := map[uint32]bool{t.Service: true}
	for _, a := range t.Accounts {
		named[a.UID] = true
	}
	trusted := func(name string) bool {
		found := false
		for _, u := range db.users {
			if u.Name == name {
				if !named[u.UID] {
					return false
				}
				found = true
			}
		}
		return found
	}
	// The group is shown by its first name in /etc/group, or by its gid
	// when it has none there.
	groupName, listed := fmt.Sprint(t.Group), false
	var members []string
	for _, g := range db.groups {
		if g.GID != t.Group {
			continue
		}
		if !listed {
			groupName, listed = g.Name, true
		}
		members = append(members, g.Members...)
	}
	for _, u := range db.users {
		if u.GID == t.Group {
			members = append(members, u.Name)
		}
	}
	reported := map[string]bool{}
	for _, name := range members {
		if reported[name] || trusted(name) {
			continue
		}
		reported[name] = true
		c.fault("the client group %s has the member %s, which the trust file does not name", groupName, name)
	}
}

// place is a directory of section 19.1 with its owner and mode, and its
// group when the section gives one.
type place struct {
	path  string
	owner uint32
	group *uint32
	mode  uint32
}

// checkPlaces checks each place and every directory above it.
func (c *checker) checkPlaces(t *layer.Trust) {
	client := t.Group
	places := []place{
		{binDir, 0, nil, 0o755},
		{"/etc/reliance", 0, nil, 0o755},
		{"/var/lib/reliance/store", t.Service, nil, 0o700},
		{"/var/lib/reliance/sock", t.Service, &client, 0o750},
	}
	for _, p := range places {
		for _, d := range above(p.path) {
			if !c.seen[d] {
				c.seen[d] = true
				c.checkAbove(d)
			}
		}
		c.checkPlace(p)
	}
}

// above gives the directories above an absolute path, from the root down.
func above(p string) []string {
	var dirs []string
	for d := path.Dir(p); ; d = path.Dir(d) {
		dirs = append(dirs, d)
		if d == "/" {
			break
		}
	}
	slices.Reverse(dirs)
	return dirs
}

// look describes the entry at p, or notes the fault and gives false.
func (c *checker) look(p string) (Entry, bool) {
	e, err := c.m.Lstat(p)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		c.fault("%s is not there", p)
		return Entry{}, false
	case err != nil:
		c.fault("%s cannot be looked at: %v", p, err)
		return Entry{}, false
	}
	return e, true
}

// checkAbove checks a directory above a place: no client account may
// write it, so it belongs to root and is not writable by group or others.
func (c *checker) checkAbove(d string) {
	e, ok := c.look(d)
	if !ok {
		return
	}
	if e.Kind != Directory {
		c.fault("%s is not a directory", d)
		return
	}
	if e.UID != 0 {
		c.fault("%s is owned by uid %d, not 0", d, e.UID)
	}
	if e.Perm&groupOrOtherWrite != 0 {
		c.fault("%s is writable by group or others (mode %04o)", d, e.Perm)
	}
}

func (c *checker) checkPlace(p place) {
	e, ok := c.look(p.path)
	if !ok {
		return
	}
	if e.Kind != Directory {
		c.fault("%s is not a directory", p.path)
		return
	}
	if e.UID != p.owner {
		c.fault("%s is owned by uid %d, not %d", p.path, e.UID, p.owner)
	}
	if p.group != nil && e.GID != *p.group {
		c.fault("%s has the group %d, not the client group %d", p.path, e.GID, *p.group)
	}
	if e.Perm != p.mode {
		c.fault("%s has mode %04o, not %04o", p.path, e.Perm, p.mode)
	}
}

// checkPrograms checks the installed programs: each is a regular file
// owned by root and not writable by group or others.
func (c *checker) checkPrograms() {
	names := slices.Clone(installedPrograms)
	listed, err := c.m.ReadDir(binDir)
	if err != nil {
		c.fault("%s cannot be listed: %v", binDir, err)
	}
	slices.Sort(listed)
	for _, name := range listed {
		if !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	for _, name := range names {
		p := path.Join(binDir, name)
		e, ok := c.look(p)
		if !ok {
			continue
		}
		if e.Kind != Regular {
			c.fault("%s is not a regular file", p)
			continue
		}
		if e.UID != 0 {
			c.fault("%s is owned by uid %d, not 0", p, e.UID)
		}
		if e.Perm&groupOrOtherWrite != 0 {
			c.fault("%s is writable by group or others (mode %04o)", p, e.Perm)
		}
	}
}

// checkTrustFile checks that the trust file is owned by the maintainer
// with mode 0644.
func (c *checker) checkTrustFile(maintainer uint32) {
	c.checkOwnFile(TrustPath, maintainer, trustMode)
}

// checkOwnFile checks a regular file of the maintainer with an exact mode.
func (c *checker) checkOwnFile(p string, maintainer, mode uint32) {
	e, ok := c.look(p)
	if !ok {
		return
	}
	if e.Kind != Regular {
		c.fault("%s is not a regular file", p)
		return
	}
	if e.UID != maintainer {
		c.fault("%s is owned by uid %d, not the maintainer %d", p, e.UID, maintainer)
	}
	if e.Perm != mode {
		c.fault("%s has mode %04o, not %04o", p, e.Perm, mode)
	}
}

// checkKey checks the maintainer's home and key file. The key file is the
// private key in HOME/.ssh whose public key file, the same name with
// ".pub", holds the key of the trust file. It must have mode 0600, in a
// home of mode 0700.
func (c *checker) checkKey(t *layer.Trust, u User) {
	home := u.Home
	if !path.IsAbs(home) || path.Clean(home) != home {
		c.fault("the home %q of uid %d is not a clean absolute path", home, u.UID)
		return
	}
	if e, ok := c.look(home); ok {
		switch {
		case e.Kind != Directory:
			c.fault("%s is not a directory", home)
		default:
			if e.UID != u.UID {
				c.fault("%s is owned by uid %d, not the maintainer %d", home, e.UID, u.UID)
			}
			if e.Perm != homeMode {
				c.fault("%s has mode %04o, not %04o", home, e.Perm, homeMode)
			}
		}
	}
	sshDir := path.Join(home, ".ssh")
	names, err := c.m.ReadDir(sshDir)
	if err != nil {
		c.fault("%s cannot be listed: %v", sshDir, err)
		return
	}
	slices.Sort(names)
	found := 0
	for _, name := range names {
		if !strings.HasSuffix(name, ".pub") || name == ".pub" {
			continue
		}
		data, err := c.m.ReadFile(path.Join(sshDir, name))
		if err != nil {
			continue
		}
		// The file is ssh-keygen's, not a document of the format: its
		// comment is free text, which ssh-keygen writes as one space when
		// it is empty. Only the key type and the key are compared.
		line, _, _ := strings.Cut(string(data), "\n")
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		key, err := sshsig.ParsePublicKey([]byte(fields[0] + " " + fields[1]))
		if err != nil || !key.Equal(t.Key) {
			continue
		}
		found++
		c.checkOwnFile(path.Join(sshDir, strings.TrimSuffix(name, ".pub")), u.UID, keyMode)
	}
	if found == 0 {
		c.fault("no key file in %s holds the key of the trust file", sshDir)
	}
}
