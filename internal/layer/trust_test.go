package layer

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"reliance/internal/format"
)

// sshString gives the SSH wire form of one string: its length, then its bytes.
func sshString(b []byte) []byte {
	out := binary.BigEndian.AppendUint32(nil, uint32(len(b)))
	return append(out, b...)
}

// keyLine gives the public key line of an ed25519 key, without a comment.
func keyLine(pub ed25519.PublicKey) string {
	blob := append(sshString([]byte("ssh-ed25519")), sshString(pub)...)
	return "ssh-ed25519 " + base64.StdEncoding.EncodeToString(blob)
}

// testKey gives a fixed ed25519 key for the tests of this package.
func testKey() ed25519.PublicKey {
	seed := make([]byte, ed25519.SeedSize)
	for i := range seed {
		seed[i] = byte(i)
	}
	return ed25519.NewKeyFromSeed(seed).Public().(ed25519.PublicKey)
}

// rsaBlob gives the blob of a made-up RSA public key.
func rsaBlob() []byte {
	blob := sshString([]byte("ssh-rsa"))
	blob = append(blob, sshString([]byte{1, 0, 1})...)
	return append(blob, sshString(make([]byte, 64))...)
}

const testStoreID = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

// trustFields gives the fields of a valid trust file as raw JSON text.
// The service is uid 900; the maintainer is 1000, an assistant 1001 and a
// build account 1002.
func trustFields() map[string]string {
	return map[string]string{
		"format":    `1`,
		"type":      `"trust"`,
		"store":     `"` + testStoreID + `"`,
		"service":   `900`,
		"group":     `901`,
		"socket":    `"/var/lib/reliance/sock/service.sock"`,
		"key":       `"` + keyLine(testKey()) + `"`,
		"namespace": `"reliance-adopt-1"`,
		"accounts": `[{"uid":1000,"role":"maintainer","projects":[]},` +
			`{"uid":1001,"role":"assistant","projects":["billing","deploy"]},` +
			`{"uid":1002,"role":"build","projects":["billing"]}]`,
	}
}

// trustText assembles the fields into one record, in sorted key order.
func trustText(fields map[string]string) []byte {
	keys := make([]string, 0, len(fields))
	for k := range fields {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	parts := make([]string, len(keys))
	for i, k := range keys {
		parts[i] = `"` + k + `":` + fields[k]
	}
	return []byte("{" + strings.Join(parts, ",") + "}")
}

// trustWith gives a valid trust file with one field changed. An empty
// value removes the field.
func trustWith(key, value string) []byte {
	f := trustFields()
	if value == "" {
		delete(f, key)
	} else {
		f[key] = value
	}
	return trustText(f)
}

// reasonOf gives the rule of a format error or the reason of a trust error.
func reasonOf(err error) string {
	var de *format.DecodeError
	var doc *format.DocError
	var te *trustError
	switch {
	case errors.As(err, &de):
		return de.Rule
	case errors.As(err, &doc):
		return doc.Rule
	case errors.As(err, &te):
		return te.Reason
	case err == nil:
		return ""
	}
	return "other: " + err.Error()
}

func TestParseTrustRules(t *testing.T) {
	accounts := func(list string) []byte { return trustWith("accounts", "["+list+"]") }
	const (
		m = `{"uid":1000,"role":"maintainer","projects":[]}`
		a = `{"uid":1001,"role":"assistant","projects":["billing"]}`
	)
	rsa := base64.StdEncoding.EncodeToString(rsaBlob())
	tests := []struct {
		name string
		data []byte
		want string // "" for a valid file
	}{
		{"valid control", trustText(trustFields()), ""},
		{"two maintainers", accounts(m + `,{"uid":1003,"role":"maintainer","projects":[]}`), reasonMaintainers},
		{"no maintainer", accounts(a), reasonMaintainers},
		{"the service uid enrolled", accounts(m + `,{"uid":900,"role":"build","projects":[]}`), reasonServiceEnrolled},
		{"uid 0 enrolled", accounts(m + `,{"uid":0,"role":"assistant","projects":[]}`), reasonRootEnrolled},
		{"uid 0 as the maintainer", accounts(`{"uid":0,"role":"maintainer","projects":[]}`), reasonRootEnrolled},
		{"one uid enrolled twice", accounts(m + `,` + a + `,{"uid":1001,"role":"build","projects":[]}`), reasonTwice},
		{"a key that is not ed25519", trustWith("key", `"ssh-rsa `+rsa+`"`), reasonKey},
		{"an RSA blob under the ed25519 label", trustWith("key", `"ssh-ed25519 `+rsa+`"`), reasonKey},
		{"a key with a comment", trustWith("key", `"`+keyLine(testKey())+` me@host"`), reasonKey},
		{"a key with a line feed", trustWith("key", `"`+keyLine(testKey())+`\n"`), reasonKey},
		{"a key that is not a string", trustWith("key", `1`), "S6"},
		{"a bad project name", accounts(m + `,{"uid":1001,"role":"assistant","projects":["Billing"]}`), reasonProject},
		{"a project that is not a string", accounts(m + `,{"uid":1001,"role":"assistant","projects":[7]}`), reasonProject},
		{"a maintainer with projects", accounts(`{"uid":1000,"role":"maintainer","projects":["billing"]}`), reasonMaintainerProjects},
		{"an unknown field", trustWith("extra", `true`), "S4"},
		{"an unknown field of an account", accounts(m + `,{"uid":1001,"role":"assistant","projects":[],"admin":true}`), "S4"},
		{"a missing field", trustWith("namespace", ""), "S5"},
		{"a missing field of an account", accounts(m + `,{"uid":1001,"role":"assistant"}`), "S5"},
		{"another type", trustWith("type", `"registry"`), "S3"},
		{"another format", trustWith("format", `2`), "S2"},
		{"another namespace", trustWith("namespace", `"reliance-adopt-2"`), reasonNamespace},
		{"a store with capitals", trustWith("store", `"`+strings.ToUpper(testStoreID)+`"`), reasonStore},
		{"a short store", trustWith("store", `"`+testStoreID[:63]+`"`), reasonStore},
		{"a uid above the range", accounts(m + `,{"uid":4294967296,"role":"assistant","projects":[]}`), reasonUID},
		{"a negative uid", accounts(m + `,{"uid":-1,"role":"assistant","projects":[]}`), reasonUID},
		{"a service uid above the range", trustWith("service", `4294967296`), reasonUID},
		{"a group above the range", trustWith("group", `4294967296`), reasonUID},
		{"an unknown role", accounts(m + `,{"uid":1001,"role":"admin","projects":[]}`), reasonRole},
		{"a relative socket", trustWith("socket", `"sock/service.sock"`), reasonSocket},
		{"a socket path that is not clean", trustWith("socket", `"/var/lib/reliance/../sock"`), reasonSocket},
		{"a socket path that is too long", trustWith("socket", `"/`+strings.Repeat("s", 107)+`"`), reasonSocket},
		{"accounts that are not a list", trustWith("accounts", `{}`), "S6"},
		{"an account that is not a record", accounts(m + `,1`), "S1"},
		{"a repeated key", []byte(`{"format":1,"format":1}`), "D8"},
		{"not JSON", []byte(`{"format":1,`), "D4"},
		{"a byte-order mark", append([]byte("\xef\xbb\xbf"), trustText(trustFields())...), "D3"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tr, err := ParseTrust(tc.data)
			if got := reasonOf(err); got != tc.want {
				t.Fatalf("ParseTrust gave %q (%v); want %q", got, err, tc.want)
			}
			if tc.want != "" && tr != nil {
				t.Fatal("ParseTrust gave a trust file with its error")
			}
		})
	}
}

func TestParseTrustFields(t *testing.T) {
	tr, err := ParseTrust(trustText(trustFields()))
	if err != nil {
		t.Fatal(err)
	}
	if tr.Store != testStoreID || tr.Service != 900 || tr.Group != 901 ||
		tr.Socket != "/var/lib/reliance/sock/service.sock" || tr.Namespace != "reliance-adopt-1" {
		t.Errorf("ParseTrust = %+v", tr)
	}
	if !tr.Key.Equal(testKey()) {
		t.Errorf("Key = %x; want %x", tr.Key, testKey())
	}
	want := []Account{
		{UID: 1000, Role: Maintainer, Projects: []string{}},
		{UID: 1001, Role: Assistant, Projects: []string{"billing", "deploy"}},
		{UID: 1002, Role: Build, Projects: []string{"billing"}},
	}
	if len(tr.Accounts) != len(want) {
		t.Fatalf("Accounts = %+v", tr.Accounts)
	}
	for i, a := range tr.Accounts {
		if a.UID != want[i].UID || a.Role != want[i].Role || !slices.Equal(a.Projects, want[i].Projects) {
			t.Errorf("Accounts[%d] = %+v; want %+v", i, a, want[i])
		}
	}
}

func TestLookupAndMayUse(t *testing.T) {
	tr, err := ParseTrust(trustText(trustFields()))
	if err != nil {
		t.Fatal(err)
	}
	for _, uid := range []uint32{0, 900, 999, 1003} {
		if _, ok := tr.Lookup(uid); ok {
			t.Errorf("Lookup(%d) found an account", uid)
		}
	}
	maint, ok := tr.Lookup(1000)
	if !ok || maint.Role != Maintainer {
		t.Fatalf("Lookup(1000) = %+v, %v", maint, ok)
	}
	asst, ok := tr.Lookup(1001)
	if !ok || asst.Role != Assistant {
		t.Fatalf("Lookup(1001) = %+v, %v", asst, ok)
	}
	build, ok := tr.Lookup(1002)
	if !ok || build.Role != Build {
		t.Fatalf("Lookup(1002) = %+v, %v", build, ok)
	}
	tests := []struct {
		account Account
		project string
		want    bool
	}{
		{maint, "billing", true},
		{maint, "anything-else", true},
		{asst, "billing", true},
		{asst, "deploy", true},
		{asst, "other", false},
		{asst, "", false},
		{build, "billing", true},
		{build, "deploy", false},
	}
	for _, tc := range tests {
		if got := tc.account.MayUse(tc.project); got != tc.want {
			t.Errorf("uid %d MayUse(%q) = %v; want %v", tc.account.UID, tc.project, got, tc.want)
		}
	}
}

func TestReadTrust(t *testing.T) {
	dir := t.TempDir()
	good := filepath.Join(dir, "trust.json")
	if err := os.WriteFile(good, trustText(trustFields()), 0o644); err != nil {
		t.Fatal(err)
	}
	tr, err := ReadTrust(good)
	if err != nil || tr.Store != testStoreID {
		t.Fatalf("ReadTrust = %+v, %v", tr, err)
	}

	link := filepath.Join(dir, "link.json")
	if err := os.Symlink(good, link); err != nil {
		t.Fatal(err)
	}
	fifo := filepath.Join(dir, "fifo.json")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	bad := filepath.Join(dir, "bad.json")
	if err := os.WriteFile(bad, trustWith("extra", "1"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{filepath.Join(dir, "absent.json"), dir, link, fifo, bad} {
		done := make(chan error, 1)
		go func() {
			_, err := ReadTrust(path)
			done <- err
		}()
		select {
		case err := <-done:
			if err == nil {
				t.Errorf("ReadTrust(%s) gave no error", filepath.Base(path))
			}
		case <-time.After(10 * time.Second):
			t.Fatalf("ReadTrust(%s) did not return", filepath.Base(path))
		}
	}
}
