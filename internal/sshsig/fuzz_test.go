package sshsig

import (
	"bytes"
	"testing"
)

// knownReasons are the only reasons Verify may give.
var knownReasons = map[Reason]bool{
	ArmorInvalid: true, TooLong: true, Base64Invalid: true, MagicInvalid: true,
	VersionInvalid: true, Truncated: true, TrailingData: true, KeyTypeInvalid: true,
	KeyLengthInvalid: true, KeyNotPinned: true, NamespaceInvalid: true, ReservedInvalid: true,
	HashInvalid: true, SigTypeInvalid: true, SigLengthInvalid: true, SignatureInvalid: true,
}

// FuzzVerify checks any input against the pinned key and the message of
// the corpus. No input may panic, every refusal is an *Error with a known
// reason, and the only input that verifies is the genuine signature, in
// whatever line width rule 1 allows.
func FuzzVerify(f *testing.F) {
	message := readTestdata(f, "message")
	pinned := corpusKey(f, "key.pub")
	genuine, ok := decodeArmor(readTestdata(f, "genuine.sig"))
	if !ok {
		f.Fatal("genuine.sig does not decode")
	}

	for _, name := range []string{"genuine.sig", "namespace-file.sig", "sha256.sig", "other-key.sig", "other-message.sig"} {
		f.Add(readTestdata(f, name))
	}
	for _, tc := range verifyCases() {
		f.Add(tc.armored)
	}

	f.Fuzz(func(t *testing.T, armored []byte) {
		err := Verify(armored, message, pinned, testNamespace)
		if err != nil {
			e, ok := err.(*Error)
			if !ok {
				t.Fatalf("error %T %v is not an *Error", err, err)
			}
			if !knownReasons[e.Reason] {
				t.Fatalf("unknown reason %q", e.Reason)
			}
			return
		}
		blob, ok := decodeArmor(armored)
		if !ok {
			t.Fatalf("verifies, but is not armor:\n%q", armored)
		}
		if !bytes.Equal(blob, genuine) {
			t.Fatalf("a blob other than the genuine one verifies:\n%q", armored)
		}
	})
}
