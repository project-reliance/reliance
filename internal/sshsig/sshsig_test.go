package sshsig

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const (
	testNamespace = "reliance-adopt-1"
	beginText     = "-----BEGIN SSH SIGNATURE-----\n"
	endText       = "-----END SSH SIGNATURE-----\n"
)

var testMessage = []byte("I approve this agreement.\n")

// The keys come from fixed seeds, so every hand-built input is the same on
// every run.
var (
	testKey  = ed25519.NewKeyFromSeed(bytes.Repeat([]byte{1}, ed25519.SeedSize))
	otherKey = ed25519.NewKeyFromSeed(bytes.Repeat([]byte{2}, ed25519.SeedSize))
)

func publicOf(key ed25519.PrivateKey) ed25519.PublicKey {
	return ed25519.PublicKey(key[ed25519.SeedSize:])
}

func u32(v uint32) []byte { return binary.BigEndian.AppendUint32(nil, v) }

// sshString encodes b as an SSH string: a 4-byte length, then the bytes.
func sshString(b []byte) []byte { return append(u32(uint32(len(b))), b...) }

func cat(parts ...[]byte) []byte { return bytes.Join(parts, nil) }

// typed builds the inside of a key or signature string: the algorithm name,
// the raw bytes, then any extra bytes.
func typed(name string, raw []byte, extra ...[]byte) []byte {
	return cat(append([][]byte{sshString([]byte(name)), sshString(raw)}, extra...)...)
}

func sum512(b []byte) []byte { d := sha512.Sum512(b); return d[:] }
func sum256(b []byte) []byte { d := sha256.Sum256(b); return d[:] }

// signedBytes are the bytes that rule 6 checks.
func signedBytes(namespace, reserved, hash string, digest []byte) []byte {
	return cat([]byte("SSHSIG"), sshString([]byte(namespace)), sshString([]byte(reserved)),
		sshString([]byte(hash)), sshString(digest))
}

func rawSignature(key ed25519.PrivateKey, namespace, reserved, hash string, digest []byte) []byte {
	return ed25519.Sign(key, signedBytes(namespace, reserved, hash, digest))
}

// fields are the five strings of a signature blob before they are encoded.
type fields struct {
	key, namespace, reserved, hash, sig []byte
}

func (f fields) blob() []byte {
	return cat([]byte("SSHSIG"), u32(1), sshString(f.key), sshString(f.namespace),
		sshString(f.reserved), sshString(f.hash), sshString(f.sig))
}

// validFields are the fields of a signature over message by key under
// namespace, as the profile wants them.
func validFields(key ed25519.PrivateKey, namespace string, message []byte) fields {
	return fields{
		key:       typed("ssh-ed25519", publicOf(key)),
		namespace: []byte(namespace),
		hash:      []byte("sha512"),
		sig:       typed("ssh-ed25519", rawSignature(key, namespace, "", "sha512", sum512(message))),
	}
}

// armorWidth armors a blob with the base64 in lines of width columns.
func armorWidth(blob []byte, width int) []byte {
	text := base64.StdEncoding.EncodeToString(blob)
	var b strings.Builder
	b.WriteString(beginText)
	for len(text) > width {
		b.WriteString(text[:width] + "\n")
		text = text[width:]
	}
	if text != "" {
		b.WriteString(text + "\n")
	}
	b.WriteString(endText)
	return []byte(b.String())
}

// armor armors a blob as ssh-keygen does, in lines of 70 columns.
func armor(blob []byte) []byte { return armorWidth(blob, 70) }

// armorText wraps base64 lines, given as they are, in the begin and end lines.
func armorText(lines string) []byte { return []byte(beginText + lines + endText) }

type verifyCase struct {
	name      string
	armored   []byte
	message   []byte
	pinned    ed25519.PublicKey
	namespace string
	want      Reason // empty when the signature must verify
}

// verifyCases are the hand-built inputs: one or more for every reason, and
// valid controls. The fuzz test uses them as seeds.
func verifyCases() []verifyCase {
	pinned := publicOf(testKey)
	validBlob := validFields(testKey, testNamespace, testMessage).blob()
	valid := armor(validBlob)

	edit := func(change func(f *fields)) []byte {
		f := validFields(testKey, testNamespace, testMessage)
		change(&f)
		return armor(f.blob())
	}
	head := cat([]byte("SSHSIG"), u32(1))
	empty := sshString(nil)

	changedMessage := bytes.Clone(testMessage)
	changedMessage[0] ^= 1
	flippedSig := rawSignature(testKey, testNamespace, "", "sha512", sum512(testMessage))
	flippedSig[10] ^= 0x40

	row := func(name string, armored []byte, want Reason) verifyCase {
		return verifyCase{name, armored, testMessage, pinned, testNamespace, want}
	}
	cases := []verifyCase{
		row("valid control", valid, ""),
		row("valid without a newline after the end line", valid[:len(valid)-1], ""),
		row("valid with the base64 on one line", armorWidth(validBlob, 1000), ""),
		row("valid with the base64 in lines of 4", armorWidth(validBlob, 4), ""),

		// Rule 1: the armor.
		row("empty input", nil, ArmorInvalid),
		row("one byte that is not armor", []byte("-"), ArmorInvalid),
		row("4,096 bytes is not too long", bytes.Repeat([]byte("A"), 4096), ArmorInvalid),
		row("too long", bytes.Repeat([]byte("A"), 4097), TooLong),
		row("too long with the shape of armor", edit(func(f *fields) { f.reserved = make([]byte, 4000) }), TooLong),
		row("line ends of \\r\\n", bytes.ReplaceAll(valid, []byte("\n"), []byte("\r\n")), ArmorInvalid),
		row("a second armored block", cat(valid, valid), ArmorInvalid),
		row("two newlines after the end line", cat(valid, []byte("\n")), ArmorInvalid),
		row("text before the begin line", cat([]byte("x"), valid), ArmorInvalid),
		row("a newline before the begin line", cat([]byte("\n"), valid), ArmorInvalid),
		row("begin line without its newline", []byte("-----BEGIN SSH SIGNATURE-----AAAA\n"+endText), ArmorInvalid),
		row("no base64 lines", armorText(""), ArmorInvalid),
		row("no end line", []byte(beginText+"AAAA\n"), ArmorInvalid),
		row("last base64 line without its newline", []byte(beginText+"AAAA"+endText), ArmorInvalid),
		row("an empty line among the base64", armorText("AAAA\n\nAAAA\n"), ArmorInvalid),
		row("a space at the end of a base64 line", armorText("AAAA \n"), ArmorInvalid),
		row("a space after the end line", cat(valid[:len(valid)-1], []byte(" ")), ArmorInvalid),
		row("padding in the middle", armorText("AA==\nAAAA\n"), ArmorInvalid),
		row("the URL alphabet", armorText("AA-_\n"), ArmorInvalid),
		row("base64 invalid", armorText("AAA\n"), Base64Invalid),
		row("base64 with padding bits that are not zero", armorText("AB==\n"), Base64Invalid),
		row("base64 with three padding characters", armorText("A===\n"), Base64Invalid),

		// Rule 2: the blob.
		row("magic invalid", armor([]byte("SSHSIX")), MagicInvalid),
		row("magic cut short", armor([]byte("SSH")), MagicInvalid),
		row("version invalid", armor(cat([]byte("SSHSIG"), u32(2))), VersionInvalid),
		row("version 0", armor(cat([]byte("SSHSIG"), u32(0))), VersionInvalid),
		row("version cut short", armor([]byte("SSHSIG\x00\x00\x01")), Truncated),
		row("truncated", armor(head), Truncated),
		row("a length of 0xFFFFFFFF", armor(cat(head, u32(0xFFFFFFFF))), Truncated),
		row("the last string cut short", armor(validBlob[:len(validBlob)-1]), Truncated),
		row("trailing data", armor(cat(head, empty, empty, empty, empty, empty, []byte("x"))), TrailingData),
		row("one byte after a valid blob", armor(cat(validBlob, []byte{0})), TrailingData),

		// Rule 3: the public key.
		row("key type invalid", armor(cat(head, sshString(empty), empty, empty, empty, empty)), KeyTypeInvalid),
		row("key type of a security key", edit(func(f *fields) { f.key = typed("sk-ssh-ed25519@openssh.com", pinned) }), KeyTypeInvalid),
		row("key type of a certificate", edit(func(f *fields) { f.key = typed("ssh-ed25519-cert-v01@openssh.com", pinned) }), KeyTypeInvalid),
		row("key type ssh-rsa", edit(func(f *fields) { f.key = typed("ssh-rsa", pinned) }), KeyTypeInvalid),
		row("empty key string", edit(func(f *fields) { f.key = nil }), Truncated),
		row("key string cut inside", edit(func(f *fields) { f.key = cat(sshString([]byte("ssh-ed25519")), u32(32), pinned[:10]) }), Truncated),
		row("key length 31", edit(func(f *fields) { f.key = typed("ssh-ed25519", pinned[:31]) }), KeyLengthInvalid),
		row("key length 33", edit(func(f *fields) { f.key = typed("ssh-ed25519", cat(pinned, []byte{0})) }), KeyLengthInvalid),
		row("key string with a third string", edit(func(f *fields) { f.key = typed("ssh-ed25519", pinned, sshString(nil)) }), TrailingData),
		row("key not pinned", armor(validFields(otherKey, testNamespace, testMessage).blob()), KeyNotPinned),
		{"pinned key of 31 bytes", valid, testMessage, pinned[:31], testNamespace, KeyLengthInvalid},
		{"pinned key of 33 bytes", valid, testMessage, cat(pinned, []byte{0}), testNamespace, KeyLengthInvalid},
		{"no pinned key, and no input", nil, testMessage, nil, testNamespace, KeyLengthInvalid},

		// Rule 4: the namespace, the reserved field and the hash.
		row("namespace file", armor(validFields(testKey, "file", testMessage).blob()), NamespaceInvalid),
		row("empty namespace", edit(func(f *fields) { f.namespace = nil }), NamespaceInvalid),
		row("namespace with a trailing byte", edit(func(f *fields) { f.namespace = []byte(testNamespace + "\x00") }), NamespaceInvalid),
		row("reserved invalid", edit(func(f *fields) {
			f.reserved = []byte("x")
			f.sig = typed("ssh-ed25519", rawSignature(testKey, testNamespace, "x", "sha512", sum512(testMessage)))
		}), ReservedInvalid),
		row("hash sha256", edit(func(f *fields) {
			f.hash = []byte("sha256")
			f.sig = typed("ssh-ed25519", rawSignature(testKey, testNamespace, "", "sha256", sum256(testMessage)))
		}), HashInvalid),
		row("hash in capitals", edit(func(f *fields) { f.hash = []byte("SHA512") }), HashInvalid),

		// Rule 5: the signature string.
		row("signature type invalid", edit(func(f *fields) { f.sig = typed("ssh-rsa", make([]byte, 64)) }), SigTypeInvalid),
		row("signature type of a security key", edit(func(f *fields) { f.sig = typed("sk-ssh-ed25519@openssh.com", make([]byte, 64)) }), SigTypeInvalid),
		row("empty signature string", edit(func(f *fields) { f.sig = nil }), Truncated),
		row("signature length 63", edit(func(f *fields) { f.sig = typed("ssh-ed25519", make([]byte, 63)) }), SigLengthInvalid),
		row("signature length 65", edit(func(f *fields) { f.sig = typed("ssh-ed25519", make([]byte, 65)) }), SigLengthInvalid),
		row("signature string with a third string", edit(func(f *fields) { f.sig = cat(f.sig, sshString(nil)) }), TrailingData),
		row("signature string cut inside", edit(func(f *fields) { f.sig = f.sig[:len(f.sig)-1] }), Truncated),

		// Rule 6: the signature itself.
		{"message changed by one byte", valid, changedMessage, pinned, testNamespace, SignatureInvalid},
		{"empty message", valid, nil, pinned, testNamespace, SignatureInvalid},
		row("signature changed by one bit", edit(func(f *fields) { f.sig = typed("ssh-ed25519", flippedSig) }), SignatureInvalid),
		row("signed under file, labeled with the right namespace", edit(func(f *fields) {
			f.sig = typed("ssh-ed25519", rawSignature(testKey, "file", "", "sha512", sum512(testMessage)))
		}), SignatureInvalid),
		row("signed over a SHA-256 digest, labeled sha512", edit(func(f *fields) {
			f.sig = typed("ssh-ed25519", rawSignature(testKey, testNamespace, "", "sha512", sum256(testMessage)))
		}), SignatureInvalid),
		row("signed over the message itself, not its digest", edit(func(f *fields) {
			f.sig = typed("ssh-ed25519", ed25519.Sign(testKey, cat([]byte("SSHSIG"), sshString([]byte(testNamespace)),
				sshString(nil), sshString([]byte("sha512")), sshString(testMessage))))
		}), SignatureInvalid),
		row("signature by another key under the pinned key", edit(func(f *fields) {
			f.sig = validFields(otherKey, testNamespace, testMessage).sig
		}), SignatureInvalid),

		// The rules are checked in order.
		row("trailing data before a wrong key type", armor(cat(head, sshString(typed("ssh-rsa", pinned)), empty, empty, empty, empty, []byte("x"))), TrailingData),
		row("a wrong key type before a wrong namespace", edit(func(f *fields) { f.key = typed("ssh-rsa", pinned); f.namespace = nil }), KeyTypeInvalid),
		row("a key not pinned before a wrong namespace", edit(func(f *fields) { f.key = typed("ssh-ed25519", publicOf(otherKey)); f.namespace = nil }), KeyNotPinned),
		row("a wrong namespace before a wrong reserved field", edit(func(f *fields) { f.namespace = nil; f.reserved = []byte("x") }), NamespaceInvalid),
		row("a wrong reserved field before a wrong hash", edit(func(f *fields) { f.reserved = []byte("x"); f.hash = nil }), ReservedInvalid),
		row("a wrong hash before a wrong signature type", edit(func(f *fields) { f.hash = nil; f.sig = typed("ssh-rsa", nil) }), HashInvalid),
		{"a short pinned key before bad armor", []byte("x"), testMessage, pinned[:1], testNamespace, KeyLengthInvalid},
	}
	return cases
}

// checkReason fails the test unless err is nil when want is empty, or an
// *Error with the reason want.
func checkReason(t *testing.T, err error, want Reason) {
	t.Helper()
	if want == "" {
		if err != nil {
			t.Fatalf("refused: %v", err)
		}
		return
	}
	if err == nil {
		t.Fatalf("accepted, want %q", want)
	}
	e, ok := err.(*Error)
	if !ok {
		t.Fatalf("error %T %v is not an *Error", err, err)
	}
	if e.Reason != want {
		t.Fatalf("reason %q, want %q", e.Reason, want)
	}
}

func TestVerify(t *testing.T) {
	for _, tc := range verifyCases() {
		t.Run(tc.name, func(t *testing.T) {
			checkReason(t, Verify(tc.armored, tc.message, tc.pinned, tc.namespace), tc.want)
		})
	}
}

func TestReasonText(t *testing.T) {
	want := map[Reason]string{
		ArmorInvalid:     "armor invalid",
		TooLong:          "too long",
		Base64Invalid:    "base64 invalid",
		MagicInvalid:     "magic invalid",
		VersionInvalid:   "version invalid",
		Truncated:        "truncated",
		TrailingData:     "trailing data",
		KeyTypeInvalid:   "key type invalid",
		KeyLengthInvalid: "key length invalid",
		KeyNotPinned:     "key not pinned",
		NamespaceInvalid: "namespace invalid",
		ReservedInvalid:  "reserved invalid",
		HashInvalid:      "hash invalid",
		SigTypeInvalid:   "signature type invalid",
		SigLengthInvalid: "signature length invalid",
		SignatureInvalid: "signature invalid",
	}
	if len(want) != 16 {
		t.Fatalf("%d distinct reasons, want 16", len(want))
	}
	for r, text := range want {
		if string(r) != text {
			t.Errorf("reason %q, want %q", r, text)
		}
	}
}

func TestErrorText(t *testing.T) {
	err := &Error{Reason: KeyNotPinned}
	if got := err.Error(); got != "sshsig: key not pinned" {
		t.Fatalf("Error() is %q", got)
	}
}

func TestEveryReasonHasACase(t *testing.T) {
	seen := map[Reason]bool{}
	for _, tc := range verifyCases() {
		seen[tc.want] = true
	}
	for _, r := range []Reason{ArmorInvalid, TooLong, Base64Invalid, MagicInvalid, VersionInvalid,
		Truncated, TrailingData, KeyTypeInvalid, KeyLengthInvalid, KeyNotPinned, NamespaceInvalid,
		ReservedInvalid, HashInvalid, SigTypeInvalid, SigLengthInvalid, SignatureInvalid, ""} {
		if !seen[r] {
			t.Errorf("no case for reason %q", r)
		}
	}
}

// keyLine is the public key line of key, as ssh-keygen writes it.
func keyLine(blob []byte, comment string) string {
	return "ssh-ed25519 " + base64.StdEncoding.EncodeToString(blob) + comment
}

func TestParsePublicKey(t *testing.T) {
	pinned := publicOf(testKey)
	blob := typed("ssh-ed25519", pinned)
	tests := []struct {
		name string
		line string
		want Reason
	}{
		{"with a comment and a newline", keyLine(blob, " test\n"), ""},
		{"with a comment, no newline", keyLine(blob, " test"), ""},
		{"no comment, with a newline", keyLine(blob, "\n"), ""},
		{"no comment, no newline", keyLine(blob, ""), ""},
		{"a comment with spaces", keyLine(blob, " my key\n"), ""},
		{"empty line", "", ArmorInvalid},
		{"the type alone", "ssh-ed25519", ArmorInvalid},
		{"two newlines", keyLine(blob, " test\n\n"), ArmorInvalid},
		{"line end of \\r\\n", keyLine(blob, " test\r\n"), ArmorInvalid},
		{"two spaces before the base64", "ssh-ed25519  " + base64.StdEncoding.EncodeToString(blob), ArmorInvalid},
		{"a space and no comment", keyLine(blob, " "), ArmorInvalid},
		{"a leading space", " " + keyLine(blob, ""), KeyTypeInvalid},
		{"type ssh-rsa", "ssh-rsa " + base64.StdEncoding.EncodeToString(blob), KeyTypeInvalid},
		{"type of a security key", "sk-ssh-ed25519@openssh.com " + base64.StdEncoding.EncodeToString(blob), KeyTypeInvalid},
		{"type of a certificate", "ssh-ed25519-cert-v01@openssh.com " + base64.StdEncoding.EncodeToString(blob), KeyTypeInvalid},
		{"an option before the type", "restrict " + keyLine(blob, ""), KeyTypeInvalid},
		{"base64 invalid", "ssh-ed25519 AAA", Base64Invalid},
		{"base64 with a tab before the comment", keyLine(blob, "\ttest"), Base64Invalid},
		{"blob type ssh-rsa", keyLine(typed("ssh-rsa", pinned), ""), KeyTypeInvalid},
		{"blob type of a certificate", keyLine(typed("ssh-ed25519-cert-v01@openssh.com", pinned), ""), KeyTypeInvalid},
		{"blob key of 31 bytes", keyLine(typed("ssh-ed25519", pinned[:31]), ""), KeyLengthInvalid},
		{"blob with a third string", keyLine(typed("ssh-ed25519", pinned, sshString(nil)), ""), TrailingData},
		{"blob cut short", keyLine(blob[:len(blob)-1], ""), Truncated},
		{"blob with a length of 0xFFFFFFFF", keyLine(u32(0xFFFFFFFF), ""), Truncated},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			key, err := ParsePublicKey([]byte(tt.line))
			checkReason(t, err, tt.want)
			if tt.want != "" {
				if key != nil {
					t.Fatalf("refused, but returned key %x", key)
				}
				return
			}
			if !bytes.Equal(key, pinned) {
				t.Fatalf("key %x, want %x", key, pinned)
			}
		})
	}
}

// The corpus in testdata was made by ssh-keygen with new keys. The genuine
// signature is genuine.sig over message by key.pub under reliance-adopt-1.

func readTestdata(t testing.TB, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func corpusKey(t testing.TB, name string) ed25519.PublicKey {
	t.Helper()
	key, err := ParsePublicKey(readTestdata(t, name))
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return key
}

// decodeArmor reads the blob out of armor that Verify accepted. It is a
// second reader, independent of the code under test.
func decodeArmor(armored []byte) ([]byte, bool) {
	text, ok := strings.CutPrefix(string(armored), beginText)
	if !ok {
		return nil, false
	}
	if text, ok = strings.CutSuffix(text, endText); !ok {
		if text, ok = strings.CutSuffix(text, strings.TrimSuffix(endText, "\n")); !ok {
			return nil, false
		}
	}
	blob, err := base64.StdEncoding.DecodeString(strings.ReplaceAll(text, "\n", ""))
	return blob, err == nil
}

func TestCorpus(t *testing.T) {
	tests := []struct {
		sig, message, key string
		want              Reason
	}{
		{"genuine.sig", "message", "key.pub", ""},
		{"namespace-file.sig", "message", "key.pub", NamespaceInvalid},
		{"sha256.sig", "message", "key.pub", HashInvalid},
		{"other-key.sig", "message", "key.pub", KeyNotPinned},
		{"other-message.sig", "message", "key.pub", SignatureInvalid},
		{"genuine.sig", "other-message", "key.pub", SignatureInvalid},
		{"genuine.sig", "message", "other-key.pub", KeyNotPinned},
		// Controls: each other signature is genuine for its own key and
		// message, so it is refused above for the reason named, not for a
		// broken file.
		{"other-message.sig", "other-message", "key.pub", ""},
		{"other-key.sig", "message", "other-key.pub", ""},
	}
	for _, tt := range tests {
		t.Run(tt.sig+" over "+tt.message+" by "+tt.key, func(t *testing.T) {
			err := Verify(readTestdata(t, tt.sig), readTestdata(t, tt.message), corpusKey(t, tt.key), testNamespace)
			checkReason(t, err, tt.want)
		})
	}
}

func TestCorpusDerived(t *testing.T) {
	genuine := readTestdata(t, "genuine.sig")
	message := readTestdata(t, "message")
	pinned := corpusKey(t, "key.pub")
	blob, ok := decodeArmor(genuine)
	if !ok {
		t.Fatal("genuine.sig does not decode")
	}
	// The armor helper of these tests writes what ssh-keygen writes, so the
	// derived inputs differ from the genuine file only where they are meant to.
	if !bytes.Equal(armor(blob), genuine) {
		t.Fatalf("armor of the genuine blob differs from genuine.sig:\n%s", armor(blob))
	}

	// refusal is empty when Verify refuses the blob with an *Error, and
	// says what went wrong otherwise.
	refusal := func(changed []byte) string {
		err := Verify(armor(changed), message, pinned, testNamespace)
		if err == nil {
			return "verifies"
		}
		if _, ok := err.(*Error); !ok {
			return "error " + err.Error() + " is not an *Error"
		}
		return ""
	}
	var cases atomic.Int64

	// Each position runs in parallel, because a change inside the signature
	// bytes reaches ed25519.Verify, which is slow under the race detector.
	t.Run("every single-byte change", func(t *testing.T) {
		for i := range blob {
			t.Run("byte "+strconv.Itoa(i), func(t *testing.T) {
				t.Parallel()
				changed := bytes.Clone(blob)
				for v := 0; v < 256; v++ {
					if byte(v) == blob[i] {
						continue
					}
					changed[i] = byte(v)
					if problem := refusal(changed); problem != "" {
						t.Fatalf("byte %d set to %#02x: %s", i, v, problem)
					}
					cases.Add(1)
				}
			})
		}
	})
	t.Run("every truncation", func(t *testing.T) {
		for n := 0; n < len(blob); n++ {
			if problem := refusal(blob[:n]); problem != "" {
				t.Fatalf("the first %d bytes: %s", n, problem)
			}
			cases.Add(1)
		}
	})
	t.Run("one extra byte", func(t *testing.T) {
		checkReason(t, Verify(armor(cat(blob, []byte{0})), message, pinned, testNamespace), TrailingData)
		cases.Add(1)
	})
	t.Run("rewrapped at 64 columns", func(t *testing.T) {
		checkReason(t, Verify(armorWidth(blob, 64), message, pinned, testNamespace), "")
		cases.Add(1)
	})
	t.Logf("%d derived cases from a blob of %d bytes", cases.Load(), len(blob))
}

// TestAgreesWithOpenSSH checks that OpenSSH and Verify accept and refuse the
// same corpus files. The sha256 signature is left out on purpose: OpenSSH
// accepts it, and the profile refuses it.
func TestAgreesWithOpenSSH(t *testing.T) {
	keygen, err := exec.LookPath("ssh-keygen")
	if err != nil {
		t.Skip("ssh-keygen is not on the PATH")
	}
	dir := t.TempDir()
	keyFields := strings.Fields(string(readTestdata(t, "key.pub")))
	if len(keyFields) < 2 {
		t.Fatal("key.pub has fewer than two fields")
	}
	// An allowed-signers line names the principal, then the key.
	allowed := filepath.Join(dir, "allowed_signers")
	if err := os.WriteFile(allowed, []byte("test "+keyFields[0]+" "+keyFields[1]+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	pinned := corpusKey(t, "key.pub")

	tests := []struct {
		sig, message string
		accept       bool
	}{
		{"genuine.sig", "message", true},
		{"namespace-file.sig", "message", false},
		{"other-key.sig", "message", false},
		{"other-message.sig", "message", false},
	}
	for _, tt := range tests {
		t.Run(tt.sig, func(t *testing.T) {
			sigPath, err := filepath.Abs(filepath.Join("testdata", tt.sig))
			if err != nil {
				t.Fatal(err)
			}
			message := readTestdata(t, tt.message)

			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, keygen, "-Y", "verify", "-f", allowed, "-I", "test",
				"-n", testNamespace, "-s", sigPath)
			cmd.Stdin = bytes.NewReader(message)
			cmd.Dir = dir
			// No agent socket and no home of the user reach ssh-keygen.
			cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + dir}
			out, err := cmd.CombinedOutput()
			if ctx.Err() != nil {
				t.Fatalf("ssh-keygen did not finish in 10 seconds: %s", out)
			}
			var exitErr *exec.ExitError
			if err != nil && !errors.As(err, &exitErr) {
				t.Fatalf("ssh-keygen did not run: %v", err)
			}
			openssh := err == nil
			ours := Verify(readTestdata(t, tt.sig), message, pinned, testNamespace)

			if openssh != (ours == nil) {
				t.Fatalf("OpenSSH accepts: %v, Verify gives %v\nssh-keygen: %s", openssh, ours, out)
			}
			if openssh != tt.accept {
				t.Fatalf("both accept: %v, want %v\nssh-keygen: %s", openssh, tt.accept, out)
			}
		})
	}
}
