package format

import (
	"crypto/sha256"
	"encoding/hex"
	"strconv"
)

// Canonical gives the canonical text of v (section 2).
func Canonical(v Value) []byte {
	return AppendCanonical(nil, v)
}

// AppendCanonical appends the canonical text of v to dst.
func AppendCanonical(dst []byte, v Value) []byte {
	switch v.kind {
	case KindNull:
		return append(dst, "null"...)
	case KindBool:
		if v.num == 1 {
			return append(dst, "true"...)
		}
		return append(dst, "false"...)
	case KindInt:
		return strconv.AppendInt(dst, v.num, 10)
	case KindString:
		return appendString(dst, v.str)
	case KindList:
		dst = append(dst, '[')
		for i, item := range v.comp.items {
			if i > 0 {
				dst = append(dst, ',')
			}
			dst = AppendCanonical(dst, item)
		}
		return append(dst, ']')
	case KindRecord:
		dst = append(dst, '{')
		for i, f := range v.comp.fields {
			if i > 0 {
				dst = append(dst, ',')
			}
			dst = appendString(dst, f.Key)
			dst = append(dst, ':')
			dst = AppendCanonical(dst, f.Value)
		}
		return append(dst, '}')
	}
	return dst
}

const lowerHex = "0123456789abcdef"

// appendString writes a string in canonical form. Only code points below
// U+0020, the double quote and the backslash are escaped. Every other code
// point, U+007F included, keeps its UTF-8 bytes.
func appendString(dst []byte, s string) []byte {
	dst = append(dst, '"')
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '"':
			dst = append(dst, '\\', '"')
		case c == '\\':
			dst = append(dst, '\\', '\\')
		case c == '\b':
			dst = append(dst, '\\', 'b')
		case c == '\t':
			dst = append(dst, '\\', 't')
		case c == '\n':
			dst = append(dst, '\\', 'n')
		case c == '\f':
			dst = append(dst, '\\', 'f')
		case c == '\r':
			dst = append(dst, '\\', 'r')
		case c < 0x20:
			dst = append(dst, '\\', 'u', '0', '0', lowerHex[c>>4], lowerHex[c&0xf])
		default:
			dst = append(dst, c)
		}
	}
	return append(dst, '"')
}

// Hash gives the SHA-256 of the canonical text of v, as 64 lowercase hex
// digits.
func Hash(v Value) string {
	return HashBytes(Canonical(v))
}

// HashBytes gives the SHA-256 of data, as 64 lowercase hex digits.
func HashBytes(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// IsHash reports whether s has the form of a hash: exactly 64 characters,
// each one of 0 to 9 or a to f.
func IsHash(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}
