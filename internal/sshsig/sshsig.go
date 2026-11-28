// Package sshsig checks the signature that approves an agreement.
//
// A maintainer signs a short statement with "ssh-keygen -Y sign". This
// package checks that signature with the standard library only, by a profile
// that is narrower than what OpenSSH accepts: one key type (ed25519), one
// hash (SHA-512), no certificates and no security keys. The key must equal a
// pinned key. Every input outside the profile is refused with a named
// reason. Nothing is retried with a weaker check, and no input panics.
package sshsig

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha512"
	"encoding/base64"
	"encoding/binary"
)

// Reason names why a signature or a key is refused. Tests compare reasons.
type Reason string

const (
	ArmorInvalid     Reason = "armor invalid"            // rule 1, any breach of the armor shape
	TooLong          Reason = "too long"                 // rule 1, more than 4,096 bytes
	Base64Invalid    Reason = "base64 invalid"           // rule 1, the joined lines do not decode
	MagicInvalid     Reason = "magic invalid"            // rule 2, the first 6 bytes
	VersionInvalid   Reason = "version invalid"          // rule 2, version other than 1
	Truncated        Reason = "truncated"                // rule 2, a length runs past the end
	TrailingData     Reason = "trailing data"            // rule 2, bytes left over, or extra bytes inside a key or signature string
	KeyTypeInvalid   Reason = "key type invalid"         // rule 3, the key's algorithm name
	KeyLengthInvalid Reason = "key length invalid"       // rule 3, not 32 bytes
	KeyNotPinned     Reason = "key not pinned"           // rule 3, a different key
	NamespaceInvalid Reason = "namespace invalid"        // rule 4
	ReservedInvalid  Reason = "reserved invalid"         // rule 4
	HashInvalid      Reason = "hash invalid"             // rule 4
	SigTypeInvalid   Reason = "signature type invalid"   // rule 5, the algorithm name
	SigLengthInvalid Reason = "signature length invalid" // rule 5, not 64 bytes
	SignatureInvalid Reason = "signature invalid"        // rule 6, ed25519 does not verify
)

// Error is the only error type this package returns.
type Error struct{ Reason Reason }

func (e *Error) Error() string { return "sshsig: " + string(e.Reason) }

const (
	maxArmored = 4096
	beginLine  = "-----BEGIN SSH SIGNATURE-----\n"
	endLine    = "-----END SSH SIGNATURE-----"
	magic      = "SSHSIG"
	version    = 1
	keyType    = "ssh-ed25519"
	hashName   = "sha512"
)

// strictBase64 is standard padded base64 that also refuses padding bits
// that are not zero. OpenSSH refuses them too, so each blob has exactly one
// accepted text.
var strictBase64 = base64.StdEncoding.Strict()

// Verify checks an armored signature over message against the pinned key,
// under namespace, by the profile. It returns nil or an *Error.
//
// The rules are checked in order, and the first reason that applies is
// returned. A pinned key that is not 32 bytes long is the caller's mistake:
// it is refused with KeyLengthInvalid before the input is read.
func Verify(armored, message []byte, pinned ed25519.PublicKey, namespace string) error {
	if r := verify(armored, message, pinned, namespace); r != "" {
		return &Error{Reason: r}
	}
	return nil
}

func verify(armored, message []byte, pinned ed25519.PublicKey, namespace string) Reason {
	// ed25519.Verify panics on a key of the wrong length, so such a key
	// never gets near it.
	if len(pinned) != ed25519.PublicKeySize {
		return KeyLengthInvalid
	}
	blob, r := dearmor(armored)
	if r != "" {
		return r
	}
	sig, r := parseBlob(blob)
	if r != "" {
		return r
	}

	// Rule 3: an ed25519 key that equals the pinned key.
	key, r := parseTyped(sig.publicKey, ed25519.PublicKeySize, KeyTypeInvalid, KeyLengthInvalid)
	if r != "" {
		return r
	}
	if !bytes.Equal(key, pinned) {
		return KeyNotPinned
	}

	// Rule 4: the namespace, the reserved field and the hash.
	if string(sig.namespace) != namespace {
		return NamespaceInvalid
	}
	if len(sig.reserved) != 0 {
		return ReservedInvalid
	}
	if string(sig.hash) != hashName {
		return HashInvalid
	}

	// Rule 5: an ed25519 signature of 64 bytes.
	raw, r := parseTyped(sig.signature, ed25519.SignatureSize, SigTypeInvalid, SigLengthInvalid)
	if r != "" {
		return r
	}

	// Rule 6: every length is checked by now.
	digest := sha512.Sum512(message)
	if !ed25519.Verify(pinned, signedData(sig, digest[:]), raw) {
		return SignatureInvalid
	}
	return ""
}

// dearmor applies rule 1 and returns the decoded blob.
func dearmor(in []byte) ([]byte, Reason) {
	if len(in) > maxArmored {
		return nil, TooLong
	}
	rest, ok := bytes.CutPrefix(in, []byte(beginLine))
	if !ok {
		return nil, ArmorInvalid
	}
	// After the end line there is nothing, or exactly one "\n".
	body, ok := bytes.CutSuffix(rest, []byte(endLine+"\n"))
	if !ok {
		if body, ok = bytes.CutSuffix(rest, []byte(endLine)); !ok {
			return nil, ArmorInvalid
		}
	}

	// The body is one or more lines of base64. Each line is not empty and
	// ends in "\n". Any other byte, such as "\r", a space or a dash, breaks
	// the shape.
	if len(body) == 0 || body[len(body)-1] != '\n' {
		return nil, ArmorInvalid
	}
	text := make([]byte, 0, len(body))
	lineLen := 0
	for _, c := range body {
		switch {
		case c == '\n':
			if lineLen == 0 {
				return nil, ArmorInvalid
			}
			lineLen = 0
		case isBase64(c) || c == '=':
			text = append(text, c)
			lineLen++
		default:
			return nil, ArmorInvalid
		}
	}
	// Padding stands only at the end of the joined text.
	if i := bytes.IndexByte(text, '='); i >= 0 {
		for _, c := range text[i:] {
			if c != '=' {
				return nil, ArmorInvalid
			}
		}
	}

	blob := make([]byte, strictBase64.DecodedLen(len(text)))
	n, err := strictBase64.Decode(blob, text)
	if err != nil {
		return nil, Base64Invalid
	}
	return blob[:n], ""
}

// isBase64 reports whether c is in the standard base64 alphabet, padding
// not included.
func isBase64(c byte) bool {
	return 'A' <= c && c <= 'Z' || 'a' <= c && c <= 'z' || '0' <= c && c <= '9' || c == '+' || c == '/'
}

// signature holds the five strings of a decoded blob, not yet checked.
type signature struct {
	publicKey, namespace, reserved, hash, signature []byte
}

// parseBlob applies rule 2: the magic, the version, five strings, and
// nothing after them.
func parseBlob(blob []byte) (signature, Reason) {
	var sig signature
	rest, ok := bytes.CutPrefix(blob, []byte(magic))
	if !ok {
		return sig, MagicInvalid
	}
	r := reader{rest: rest}
	v, ok := r.uint32()
	if !ok {
		return sig, Truncated
	}
	if v != version {
		return sig, VersionInvalid
	}
	for _, field := range []*[]byte{&sig.publicKey, &sig.namespace, &sig.reserved, &sig.hash, &sig.signature} {
		if *field, ok = r.string(); !ok {
			return sig, Truncated
		}
	}
	if len(r.rest) != 0 {
		return sig, TrailingData
	}
	return sig, ""
}

// parseTyped reads the inside of a key or signature string. It holds
// exactly two strings: the name ssh-ed25519, then size raw bytes.
func parseTyped(data []byte, size int, typeReason, lengthReason Reason) ([]byte, Reason) {
	r := reader{rest: data}
	name, ok := r.string()
	if !ok {
		return nil, Truncated
	}
	if string(name) != keyType {
		return nil, typeReason
	}
	raw, ok := r.string()
	if !ok {
		return nil, Truncated
	}
	if len(raw) != size {
		return nil, lengthReason
	}
	if len(r.rest) != 0 {
		return nil, TrailingData
	}
	return raw, ""
}

// signedData builds the bytes that the signer signed: the magic, then the
// namespace, the reserved field, the hash name and the digest of the
// message, each as a string.
func signedData(sig signature, digest []byte) []byte {
	parts := [][]byte{sig.namespace, sig.reserved, sig.hash, digest}
	out := make([]byte, 0, len(magic)+4*len(parts)+len(sig.namespace)+len(sig.reserved)+len(sig.hash)+len(digest))
	out = append(out, magic...)
	for _, p := range parts {
		// Each part came from a string of a blob of at most 4,096 bytes,
		// or is a digest, so its length fits in 32 bits.
		out = binary.BigEndian.AppendUint32(out, uint32(len(p)))
		out = append(out, p...)
	}
	return out
}

// reader reads the fields of the SSH wire encoding. A read reports false
// when the field runs past the end of the data.
type reader struct{ rest []byte }

func (r *reader) uint32() (uint32, bool) {
	if len(r.rest) < 4 {
		return 0, false
	}
	v := binary.BigEndian.Uint32(r.rest)
	r.rest = r.rest[4:]
	return v, true
}

// string reads an SSH string: a 4-byte length, then that many bytes.
func (r *reader) string() ([]byte, bool) {
	n, ok := r.uint32()
	if !ok || uint64(n) > uint64(len(r.rest)) {
		return nil, false
	}
	s := r.rest[:n:n]
	r.rest = r.rest[n:]
	return s, true
}

// ParsePublicKey reads one line of an OpenSSH public key file:
// "ssh-ed25519 <base64> [comment]", with at most one trailing "\n".
// It accepts only an ed25519 key whose blob holds exactly the two strings
// of rule 3. It returns the 32-byte key or an *Error.
//
// A line of the wrong shape (no space after the type, an empty field, a
// second line, or a "\r") is refused with ArmorInvalid. The other reasons
// have the same meaning as for a signature.
func ParsePublicKey(line []byte) (ed25519.PublicKey, error) {
	key, r := parsePublicKey(line)
	if r != "" {
		return nil, &Error{Reason: r}
	}
	return key, nil
}

func parsePublicKey(line []byte) (ed25519.PublicKey, Reason) {
	text := bytes.TrimSuffix(line, []byte("\n"))
	if bytes.ContainsAny(text, "\r\n") {
		return nil, ArmorInvalid
	}
	name, rest, ok := bytes.Cut(text, []byte(" "))
	if !ok {
		return nil, ArmorInvalid
	}
	if string(name) != keyType {
		return nil, KeyTypeInvalid
	}
	encoded, comment, hasComment := bytes.Cut(rest, []byte(" "))
	if len(encoded) == 0 || hasComment && len(comment) == 0 {
		return nil, ArmorInvalid
	}
	blob := make([]byte, strictBase64.DecodedLen(len(encoded)))
	n, err := strictBase64.Decode(blob, encoded)
	if err != nil {
		return nil, Base64Invalid
	}
	key, r := parseTyped(blob[:n], ed25519.PublicKeySize, KeyTypeInvalid, KeyLengthInvalid)
	if r != "" {
		return nil, r
	}
	return ed25519.PublicKey(key), ""
}
