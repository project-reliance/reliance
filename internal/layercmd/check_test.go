package layercmd

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"io/fs"
	"maps"
	"slices"
	"strings"
	"testing"
)

// fakeMachine is a machine in memory: entries by path, file contents, the
// names in directories, the account database and the accounts with a sudo
// rule.
type fakeMachine struct {
	euid     uint32
	entries  map[string]Entry
	files    map[string]string
	dirs     map[string][]string
	users    []User
	groups   []Group
	sudo     map[string]bool
	sudoFail map[string]bool
}

func (m *fakeMachine) Lstat(path string) (Entry, error) {
	e, ok := m.entries[path]
	if !ok {
		return Entry{}, fs.ErrNotExist
	}
	return e, nil
}

func (m *fakeMachine) ReadFile(path string) ([]byte, error) {
	if e, ok := m.entries[path]; ok && e.Kind != Regular {
		return nil, errors.New("not a regular file")
	}
	data, ok := m.files[path]
	if !ok {
		return nil, fs.ErrNotExist
	}
	return []byte(data), nil
}

func (m *fakeMachine) ReadDir(path string) ([]string, error) {
	names, ok := m.dirs[path]
	if !ok {
		return nil, fs.ErrNotExist
	}
	return slices.Clone(names), nil
}

func (m *fakeMachine) Users() ([]User, error)   { return slices.Clone(m.users), nil }
func (m *fakeMachine) Groups() ([]Group, error) { return slices.Clone(m.groups), nil }

func (m *fakeMachine) HasSudoRule(name string) (bool, error) {
	if m.sudoFail[name] {
		return false, errors.New("sudo: a password is required")
	}
	return m.sudo[name], nil
}

func (m *fakeMachine) EffectiveUID() uint32 { return m.euid }

func sshString(b []byte) []byte {
	return append(binary.BigEndian.AppendUint32(nil, uint32(len(b))), b...)
}

// keyLine gives the public key as one line of an OpenSSH public key file,
// without a comment.
func keyLine(pub ed25519.PublicKey) string {
	blob := append(sshString([]byte("ssh-ed25519")), sshString(pub)...)
	return "ssh-ed25519 " + base64.StdEncoding.EncodeToString(blob)
}

// keyOf gives the key line of the ed25519 key whose seed is 32 times b.
func keyOf(b byte) string {
	seed := bytes.Repeat([]byte{b}, ed25519.SeedSize)
	return keyLine(ed25519.NewKeyFromSeed(seed).Public().(ed25519.PublicKey))
}

// The accounts of the clean machine.
const (
	maintUID   = 1000
	asstUID    = 1001
	buildUID   = 1002
	serviceUID = 990
	clientGID  = 991
)

func dir(uid, gid, perm uint32) Entry  { return Entry{Kind: Directory, UID: uid, GID: gid, Perm: perm} }
func file(uid, gid, perm uint32) Entry { return Entry{Kind: Regular, UID: uid, GID: gid, Perm: perm} }

// cleanMachine is a machine set up as sections 19.1 and 22.1 ask, with one
// maintainer, one assistant and one build account.
func cleanMachine() *fakeMachine {
	key := keyOf(1)
	trust := `{"format":1,"type":"trust","store":"` + strings.Repeat("5", 64) + `","service":990,"group":991,
		"socket":"/var/lib/reliance/sock/service.sock","key":"` + key + `","namespace":"reliance-adopt-1",
		"accounts":[{"uid":1000,"role":"maintainer","projects":[]},
		{"uid":1001,"role":"assistant","projects":["deploy"]},
		{"uid":1002,"role":"build","projects":["deploy"]}]}`
	return &fakeMachine{
		euid: 0,
		entries: map[string]Entry{
			"/":                                  dir(0, 0, 0o555),
			"/opt":                               dir(0, 0, 0o755),
			"/opt/reliance":                      dir(0, 0, 0o755),
			"/opt/reliance/bin":                  dir(0, 0, 0o755),
			"/opt/reliance/bin/reliance":         file(0, 0, 0o755),
			"/opt/reliance/bin/reliance-mcp":     file(0, 0, 0o755),
			"/etc":                               dir(0, 0, 0o755),
			"/etc/reliance":                      dir(0, 0, 0o755),
			"/etc/reliance/trust.json":           file(maintUID, maintUID, 0o644),
			"/var":                               dir(0, 0, 0o755),
			"/var/lib":                           dir(0, 0, 0o755),
			"/var/lib/reliance":                  dir(0, 0, 0o755),
			"/var/lib/reliance/store":            dir(serviceUID, serviceUID, 0o700),
			"/var/lib/reliance/sock":             dir(serviceUID, clientGID, 0o750),
			"/home/maint":                        dir(maintUID, maintUID, 0o700),
			"/home/maint/.ssh":                   dir(maintUID, maintUID, 0o700),
			"/home/maint/.ssh/id_ed25519":        file(maintUID, maintUID, 0o600),
			"/home/maint/.ssh/id_ed25519.pub":    file(maintUID, maintUID, 0o644),
			"/home/maint/.ssh/other_ed25519.pub": file(maintUID, maintUID, 0o644),
		},
		files: map[string]string{
			"/etc/reliance/trust.json":           trust,
			"/home/maint/.ssh/id_ed25519.pub":    key + " maint@host\n",
			"/home/maint/.ssh/other_ed25519.pub": keyOf(2) + "\n",
		},
		dirs: map[string][]string{
			"/opt/reliance/bin": {"reliance", "reliance-mcp"},
			"/home/maint/.ssh":  {"id_ed25519", "id_ed25519.pub", "other_ed25519.pub"},
		},
		users: []User{
			{Name: "root", UID: 0, GID: 0, Home: "/root"},
			{Name: "reliance", UID: serviceUID, GID: serviceUID, Home: "/var/lib/reliance"},
			{Name: "maint", UID: maintUID, GID: maintUID, Home: "/home/maint"},
			{Name: "asst", UID: asstUID, GID: asstUID, Home: "/home/asst"},
			{Name: "bld", UID: buildUID, GID: buildUID, Home: "/home/bld"},
		},
		groups: []Group{
			{Name: "root", GID: 0},
			{Name: "wheel", GID: 10, Members: []string{"root"}},
			{Name: "reliance", GID: serviceUID},
			{Name: "reliance-clients", GID: clientGID, Members: []string{"reliance", "asst", "bld"}},
			{Name: "maint", GID: maintUID},
			{Name: "asst", GID: asstUID},
			{Name: "bld", GID: buildUID},
		},
		sudo:     map[string]bool{},
		sudoFail: map[string]bool{},
	}
}

// expectFaults checks that the check found exactly these faults.
func expectFaults(t *testing.T, name string, got Result, faults ...string) {
	t.Helper()
	want := `{"faults":[`
	for i, f := range faults {
		if i > 0 {
			want += ","
		}
		want += `"` + f + `"`
	}
	want += `],"problem":"setup not safe"}`
	expectResult(t, name, got, want, StatusInput)
}

// The clean machine passes, with the number of enrolled accounts.
func TestCheckCleanMachine(t *testing.T) {
	expectResult(t, "clean", Check(cleanMachine()), `{"checked":3}`, StatusDone)
}

// The maintainer is enrolled, so it may be a member of the client group,
// as the setup of the demonstration makes it.
func TestCheckMaintainerInClientGroup(t *testing.T) {
	m := cleanMachine()
	m.groups[3].Members = append(m.groups[3].Members, "maint")
	expectResult(t, "maintainer in the client group", Check(m), `{"checked":3}`, StatusDone)
}

// A public key file is matched by its key alone, whatever its comment.
// ssh-keygen with an empty comment writes the key and one space; a comment
// may hold spaces; a file may end without a newline or with CRLF.
func TestCheckKeyFileComments(t *testing.T) {
	key := keyOf(1)
	for name, text := range map[string]string{
		"an empty comment":         key + " \n",
		"no comment":               key + "\n",
		"a comment with spaces":    key + " the maintainer at host\n",
		"no newline":               key,
		"a line that ends in CRLF": key + " maint@host\r\n",
	} {
		t.Run(name, func(t *testing.T) {
			m := cleanMachine()
			m.files["/home/maint/.ssh/id_ed25519.pub"] = text
			expectResult(t, name, Check(m), `{"checked":3}`, StatusDone)
		})
	}
	// A file whose first line names another key still does not match.
	m := cleanMachine()
	m.files["/home/maint/.ssh/id_ed25519.pub"] = keyOf(2) + " \n"
	expectFaults(t, "another key", Check(m), "no key file in /home/maint/.ssh holds the key of the trust file")
}

// One row for each fault of section 22.1, each on an otherwise clean
// machine.
func TestCheckFaults(t *testing.T) {
	tests := []struct {
		name   string
		change func(m *fakeMachine)
		faults []string
	}{
		{"a sudo rule for the maintainer", func(m *fakeMachine) { m.sudo["maint"] = true },
			[]string{"uid 1000 (maint) has a sudo rule"}},
		{"an assistant in an extra group", func(m *fakeMachine) { m.groups[1].Members = append(m.groups[1].Members, "asst") },
			[]string{"uid 1001 (asst) is in the group 10 (wheel), which is neither its own group nor the client group"}},
		{"a place with the wrong owner", func(m *fakeMachine) { m.entries["/var/lib/reliance/store"] = dir(maintUID, serviceUID, 0o700) },
			[]string{"/var/lib/reliance/store is owned by uid 1000, not 990"}},
		{"a directory above a place writable by group", func(m *fakeMachine) { m.entries["/var/lib"] = dir(0, 0, 0o775) },
			[]string{"/var/lib is writable by group or others (mode 0775)"}},
		{"an installed program writable by group", func(m *fakeMachine) { m.entries["/opt/reliance/bin/reliance"] = file(0, 0, 0o775) },
			[]string{"/opt/reliance/bin/reliance is writable by group or others (mode 0775)"}},
		{"a trust file with mode 0664", func(m *fakeMachine) { m.entries["/etc/reliance/trust.json"] = file(maintUID, maintUID, 0o664) },
			[]string{"/etc/reliance/trust.json has mode 0664, not 0644"}},
		{"a key file with mode 0644", func(m *fakeMachine) { m.entries["/home/maint/.ssh/id_ed25519"] = file(maintUID, maintUID, 0o644) },
			[]string{"/home/maint/.ssh/id_ed25519 has mode 0644, not 0600"}},
		{"a home with mode 0755", func(m *fakeMachine) { m.entries["/home/maint"] = dir(maintUID, maintUID, 0o755) },
			[]string{"/home/maint has mode 0755, not 0700"}},

		// More rows of the same rules.
		{"a sudo rule for a build account", func(m *fakeMachine) { m.sudo["bld"] = true },
			[]string{"uid 1002 (bld) has a sudo rule"}},
		{"sudo rules that cannot be read", func(m *fakeMachine) { m.sudoFail["asst"] = true },
			[]string{"the sudo rules of uid 1001 (asst) cannot be read: sudo: a password is required"}},
		{"a build account in the service group", func(m *fakeMachine) { m.groups[2].Members = []string{"bld"} },
			[]string{"uid 1002 (bld) is in the group 990 (reliance), which is neither its own group nor the client group"}},
		{"an assistant whose group is the maintainer's", func(m *fakeMachine) { m.users[3].GID = maintUID },
			[]string{"uid 1001 (asst) is in the group 1000 (maint), which is not its own: uid 1000 (maint) has it too"}},
		{"an assistant whose group lists another member", func(m *fakeMachine) { m.groups[5].Members = []string{"maint"} },
			[]string{"uid 1001 (asst) is in the group 1001 (asst), which is not its own: maint is a member"}},
		// The client group still lists the name of the missing account, and
		// no account with that name is one the trust file names.
		{"an enrolled uid without an account", func(m *fakeMachine) { m.users = m.users[:4] },
			[]string{"uid 1002 is not in /etc/passwd", "the client group reliance-clients has the member bld, which the trust file does not name"}},
		{"a place with the wrong mode", func(m *fakeMachine) { m.entries["/opt/reliance/bin"] = dir(0, 0, 0o775) },
			[]string{"/opt/reliance/bin has mode 0775, not 0755"}},
		{"a socket directory of another group", func(m *fakeMachine) { m.entries["/var/lib/reliance/sock"] = dir(serviceUID, 10, 0o750) },
			[]string{"/var/lib/reliance/sock has the group 10, not the client group 991"}},
		{"a place that is a link", func(m *fakeMachine) { m.entries["/etc/reliance"] = Entry{Kind: Link, Perm: 0o777} },
			[]string{"/etc/reliance is not a directory"}},
		{"a place that is not there", func(m *fakeMachine) { delete(m.entries, "/var/lib/reliance/sock") },
			[]string{"/var/lib/reliance/sock is not there"}},
		{"a directory above a place owned by an account", func(m *fakeMachine) { m.entries["/opt/reliance"] = dir(maintUID, 0, 0o755) },
			[]string{"/opt/reliance is owned by uid 1000, not 0"}},
		{"a directory above a place writable by others", func(m *fakeMachine) { m.entries["/var"] = dir(0, 0, 0o757) },
			[]string{"/var is writable by group or others (mode 0757)"}},
		{"an installed program owned by an account", func(m *fakeMachine) { m.entries["/opt/reliance/bin/reliance-mcp"] = file(buildUID, 0, 0o755) },
			[]string{"/opt/reliance/bin/reliance-mcp is owned by uid 1002, not 0"}},
		{"an installed program that is a link", func(m *fakeMachine) { m.entries["/opt/reliance/bin/reliance"] = Entry{Kind: Link, Perm: 0o777} },
			[]string{"/opt/reliance/bin/reliance is not a regular file"}},
		{"an installed program that is missing", func(m *fakeMachine) {
			m.dirs["/opt/reliance/bin"] = []string{"reliance"}
			delete(m.entries, "/opt/reliance/bin/reliance-mcp")
		}, []string{"/opt/reliance/bin/reliance-mcp is not there"}},
		{"another program writable by others", func(m *fakeMachine) {
			m.dirs["/opt/reliance/bin"] = append(m.dirs["/opt/reliance/bin"], "helper")
			m.entries["/opt/reliance/bin/helper"] = file(0, 0, 0o757)
		}, []string{"/opt/reliance/bin/helper is writable by group or others (mode 0757)"}},
		{"a trust file of another owner", func(m *fakeMachine) { m.entries["/etc/reliance/trust.json"] = file(0, 0, 0o644) },
			[]string{"/etc/reliance/trust.json is owned by uid 0, not the maintainer 1000"}},
		{"a key file of another owner", func(m *fakeMachine) { m.entries["/home/maint/.ssh/id_ed25519"] = file(asstUID, maintUID, 0o600) },
			[]string{"/home/maint/.ssh/id_ed25519 is owned by uid 1001, not the maintainer 1000"}},
		{"a key file that is missing", func(m *fakeMachine) { delete(m.entries, "/home/maint/.ssh/id_ed25519") },
			[]string{"/home/maint/.ssh/id_ed25519 is not there"}},
		{"no key file of the trust key", func(m *fakeMachine) { delete(m.files, "/home/maint/.ssh/id_ed25519.pub") },
			[]string{"no key file in /home/maint/.ssh holds the key of the trust file"}},
		{"a home of another owner", func(m *fakeMachine) { m.entries["/home/maint"] = dir(0, 0, 0o700) },
			[]string{"/home/maint is owned by uid 0, not the maintainer 1000"}},
		{"not run as the administrator", func(m *fakeMachine) { m.euid = maintUID },
			[]string{"the check runs as uid 1000, not as the administrator (uid 0)"}},
		{"two faults", func(m *fakeMachine) {
			m.sudo["asst"] = true
			m.entries["/home/maint"] = dir(maintUID, maintUID, 0o750)
		}, []string{"uid 1001 (asst) has a sudo rule", "/home/maint has mode 0750, not 0700"}},

		// A second name for a trusted uid is the same account to the kernel,
		// but its sudo rules and groups would go unchecked.
		{"a second name for the maintainer after its own", func(m *fakeMachine) {
			m.users = append(m.users, User{Name: "maint-alias", UID: maintUID, GID: maintUID, Home: "/home/maint-alias"})
		}, []string{"uid 1000 has more than one name in /etc/passwd: maint, maint-alias"}},
		// The second name comes first in the file, so the other checks of the
		// uid now run on it: its home is not there, so the home fault and the
		// fault of its .ssh directory appear as well.
		{"a second name for the maintainer before its own", func(m *fakeMachine) {
			m.users = slices.Insert(m.users, 2, User{Name: "maint-alias", UID: maintUID, GID: maintUID, Home: "/home/maint-alias"})
		}, []string{
			"uid 1000 has more than one name in /etc/passwd: maint-alias, maint",
			"/home/maint-alias is not there",
			"/home/maint-alias/.ssh cannot be listed: file does not exist",
		}},
		{"a second name for an assistant", func(m *fakeMachine) {
			m.users = append(m.users, User{Name: "asst-alias", UID: asstUID, GID: asstUID, Home: "/home/asst"})
		}, []string{"uid 1001 has more than one name in /etc/passwd: asst, asst-alias"}},
		{"a second name for the service", func(m *fakeMachine) {
			m.users = append(m.users, User{Name: "reliance-alias", UID: serviceUID, GID: serviceUID, Home: "/var/lib/reliance"})
		}, []string{"uid 990 has more than one name in /etc/passwd: reliance, reliance-alias"}},

		// The service account is never uid 0. The places of the service
		// belong to uid 0 here and the client group lists no other service
		// account, so the one fault is the service uid itself.
		{"the service is uid 0", func(m *fakeMachine) {
			m.files["/etc/reliance/trust.json"] = strings.Replace(m.files["/etc/reliance/trust.json"], `"service":990`, `"service":0`, 1)
			m.entries["/var/lib/reliance/store"] = dir(0, 0, 0o700)
			m.entries["/var/lib/reliance/sock"] = dir(0, clientGID, 0o750)
			m.groups[3].Members = []string{"asst", "bld"}
		}, []string{"the trust file names uid 0 as the service account"}},

		// Every account in the client group can connect to the socket, so
		// each one is an enrolled account or the service account.
		{"a client group member that the trust file does not name", func(m *fakeMachine) {
			m.users = append(m.users, User{Name: "other", UID: 1500, GID: 1500, Home: "/home/other"})
			m.groups[3].Members = append(m.groups[3].Members, "other")
		}, []string{"the client group reliance-clients has the member other, which the trust file does not name"}},
		{"a client group member that is not in /etc/passwd", func(m *fakeMachine) {
			m.groups[3].Members = append(m.groups[3].Members, "ghost")
		}, []string{"the client group reliance-clients has the member ghost, which the trust file does not name"}},
		{"an account whose own group is the client group", func(m *fakeMachine) {
			m.users = append(m.users, User{Name: "other", UID: 1500, GID: clientGID, Home: "/home/other"})
		}, []string{"the client group reliance-clients has the member other, which the trust file does not name"}},
		{"a member listed twice and by its own group", func(m *fakeMachine) {
			m.users = append(m.users, User{Name: "other", UID: 1500, GID: clientGID, Home: "/home/other"})
			m.groups[3].Members = append(m.groups[3].Members, "other", "other")
		}, []string{"the client group reliance-clients has the member other, which the trust file does not name"}},
		{"a member name that a second, unnamed uid has too", func(m *fakeMachine) {
			m.users = append(m.users, User{Name: "asst", UID: 1500, GID: 1500, Home: "/home/asst2"})
		}, []string{"the client group reliance-clients has the member asst, which the trust file does not name"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			m := cleanMachine()
			tc.change(m)
			expectFaults(t, tc.name, Check(m), tc.faults...)
		})
	}
}

// A trust file that does not read, or is not a regular file, is a fault,
// and nothing else is checked without it.
func TestCheckTrustFileThatDoesNotRead(t *testing.T) {
	m := cleanMachine()
	m.files["/etc/reliance/trust.json"] = strings.Replace(m.files["/etc/reliance/trust.json"], `"uid":1002`, `"uid":990`, 1)
	expectFaults(t, "service enrolled", Check(m), "/etc/reliance/trust.json does not read: trust file invalid at accounts[2].uid: service uid enrolled")

	m = cleanMachine()
	m.entries["/etc/reliance/trust.json"] = Entry{Kind: Link, Perm: 0o777}
	expectFaults(t, "a link", Check(m), "/etc/reliance/trust.json does not read: not a regular file")

	m = cleanMachine()
	delete(m.files, "/etc/reliance/trust.json")
	delete(m.entries, "/etc/reliance/trust.json")
	expectFaults(t, "absent", Check(m), "/etc/reliance/trust.json does not read: file does not exist")
}

// The check reads every place the real machine has, with no fault that
// the clean machine does not have.
func TestCheckReadsEveryPlace(t *testing.T) {
	m := cleanMachine()
	read := map[string]bool{}
	spy := &spyMachine{fakeMachine: m, seen: read}
	expectResult(t, "clean", Check(spy), `{"checked":3}`, StatusDone)
	for path := range maps.Keys(m.entries) {
		if !read[path] && path != "/home/maint/.ssh" && !strings.HasSuffix(path, ".pub") {
			t.Errorf("%s was not looked at", path)
		}
	}
}

// spyMachine notes every path that the check looks at.
type spyMachine struct {
	*fakeMachine
	seen map[string]bool
}

func (s *spyMachine) Lstat(path string) (Entry, error) {
	s.seen[path] = true
	return s.fakeMachine.Lstat(path)
}

// The output of sudo -n -l, recorded once on a Fedora machine with sudo
// 1.9.17p2 for an account with a rule. The account and host names are
// changed.
const sudoListWithRule = `Matching Defaults entries for maint on host:
    !visiblepw, always_set_home, match_group_by_gid, always_query_group_plugin,
    env_reset, env_keep="COLORS DISPLAY HOSTNAME HISTSIZE KDEDIR LS_COLORS",
    env_keep+="MAIL QTDIR USERNAME LANG LC_ADDRESS LC_CTYPE",
    env_keep+="LC_COLLATE LC_IDENTIFICATION LC_MEASUREMENT LC_MESSAGES",
    env_keep+="LC_MONETARY LC_NAME LC_NUMERIC LC_PAPER LC_TELEPHONE",
    env_keep+="LC_TIME LC_ALL LANGUAGE LINGUAS _XKB_CHARSET XAUTHORITY",
    secure_path=/usr/local/sbin\:/usr/local/bin\:/usr/sbin\:/usr/bin\:/sbin\:/bin\:/var/lib/snapd/snap/bin

User maint may run the following commands on host:
    (ALL) NOPASSWD: ALL
`

// The line that sudo writes for an account without a rule. It is the
// message of the sudo source, not a recording: listing another account's
// rules needs the administrator.
const sudoListWithoutRule = "User asst is not allowed to run sudo on host.\n"

func TestParseSudoList(t *testing.T) {
	tests := []struct {
		name    string
		account string
		output  string
		rule    bool
		ok      bool
	}{
		{"the recorded rule", "maint", sudoListWithRule, true, true},
		{"no rule", "asst", sudoListWithoutRule, false, true},
		{"no rule with the defaults first", "asst", "Matching Defaults entries for asst on host:\n    env_reset\n\n" + sudoListWithoutRule, false, true},
		{"two commands", "maint", "User maint may run the following commands on host:\n    (root) /usr/bin/systemctl\n    (root) /usr/bin/journalctl\n", true, true},
		{"a header without a command", "maint", "User maint may run the following commands on host:\n", false, false},
		{"the listing of another account", "asst", strings.Replace(sudoListWithoutRule, "asst", "other", 1), false, false},
		{"a password asked for", "maint", "sudo: a password is required\n", false, false},
		{"an unknown user", "maint", "sudo: unknown user maint\n", false, false},
		{"nothing", "maint", "", false, false},
	}
	for _, tc := range tests {
		rule, err := parseSudoList(tc.account, []byte(tc.output))
		if rule != tc.rule || (err == nil) != tc.ok {
			t.Errorf("%s: rule %v, error %v; want rule %v, ok %v", tc.name, rule, err, tc.rule, tc.ok)
		}
	}
}

func TestParseAccounts(t *testing.T) {
	passwd := "root:x:0:0:root:/root:/bin/bash\n" +
		"# a comment\n" +
		"\n" +
		"maint:x:1000:1000:The Maintainer:/home/maint:/bin/bash\n" +
		"asst:x:1001:1001::/home/asst:/sbin/nologin\n"
	users, err := parsePasswd([]byte(passwd))
	if err != nil {
		t.Fatal(err)
	}
	want := []User{{"root", 0, 0, "/root"}, {"maint", 1000, 1000, "/home/maint"}, {"asst", 1001, 1001, "/home/asst"}}
	if !slices.EqualFunc(users, want, func(a, b User) bool { return a == b }) {
		t.Fatalf("users %+v", users)
	}
	group := "root:x:0:\nwheel:x:10:maint,asst\nreliance-clients:x:991:asst\n"
	groups, err := parseGroup([]byte(group))
	if err != nil {
		t.Fatal(err)
	}
	if len(groups) != 3 || groups[0].Name != "root" || len(groups[0].Members) != 0 ||
		groups[1].GID != 10 || !slices.Equal(groups[1].Members, []string{"maint", "asst"}) ||
		groups[2].Name != "reliance-clients" || groups[2].GID != 991 || !slices.Equal(groups[2].Members, []string{"asst"}) {
		t.Fatalf("groups %+v", groups)
	}
	for _, bad := range []string{"maint:x:1000\n", "maint:x:-1:1000::/home/maint:/bin/sh\n", "maint:x:1000:x::/home/maint:/bin/sh\n", "maint:x:4294967296:0::/:/bin/sh\n"} {
		if _, err := parsePasswd([]byte(bad)); err == nil {
			t.Errorf("passwd %q was read", bad)
		}
	}
	for _, bad := range []string{"wheel:x:10\n", "wheel:x:ten:maint\n"} {
		if _, err := parseGroup([]byte(bad)); err == nil {
			t.Errorf("group %q was read", bad)
		}
	}
}
