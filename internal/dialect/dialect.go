// Package dialect loads sources of the dialect reliance-1 and runs their
// functions (docs/interface.md section 5). It starts no process, opens no
// file, reads no clock and starts no goroutine.
package dialect

import (
	"errors"
	"strings"

	"go.starlark.net/starlark"
	"go.starlark.net/syntax"
)

// The name print has no built-in meaning in the dialect. The interpreter
// looks a universal name up in its universe while a program runs, so a
// name left out of the predeclared set would still be found there. It is
// removed from the universe once, before any source is read.
func init() {
	delete(starlark.Universe, "print")
}

// sourceName is the file name under which the interpreter reads a source.
// It appears in some messages, such as the one about a second assignment.
const sourceName = "source"

// errFail is returned by the gate's own fail. A call that ends with it has
// the outcome kind error.
var errFail = errors.New("fail was called")

// gateFail is the built-in fail of the dialect. It drops its arguments.
func gateFail(*starlark.Thread, *starlark.Builtin, starlark.Tuple, []starlark.Tuple) (starlark.Value, error) {
	return nil, errFail
}

// settings fix the dialect: the options of the interpreter, the file name
// and the predeclared names.
type settings struct {
	options     *syntax.FileOptions
	filename    string
	predeclared starlark.StringDict
}

// dialectSettings is the one place that builds the settings. Every optional
// feature of the interpreter is off. The predeclared set holds only the
// gate's fail. Every other built-in name comes from the universe, and the
// interpreter itself refuses the name set while the option for sets is off.
func dialectSettings() settings {
	return settings{
		options:     &syntax.FileOptions{},
		filename:    sourceName,
		predeclared: starlark.StringDict{"fail": starlark.NewBuiltin("fail", gateFail)},
	}
}

// Names gives the 31 built-in names of the dialect, in ascending order.
func Names() []string {
	var names []string
	for _, name := range starlark.Universe.Keys() {
		if name != "set" {
			names = append(names, name)
		}
	}
	return names
}

// IsFunctionName tells whether s is a function name of interface section
// 5.3: 1 to 64 characters, the first an ASCII letter or an underscore, each
// other one an ASCII letter, a digit or an underscore.
func IsFunctionName(s string) bool {
	if len(s) < 1 || len(s) > 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		letter := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_'
		digit := c >= '0' && c <= '9'
		if !letter && (i == 0 || !digit) {
			return false
		}
	}
	return true
}

// messageBytes is the most bytes a message of a problem record keeps.
const messageBytes = 256

const lowerHex = "0123456789abcdef"

// Escape gives the text of a message as section 9.1 defines it: every byte
// outside printable ASCII, and the backslash, as \x and two lowercase hex
// digits, then at most the first 256 bytes. The cut is made after the
// escapes are written, so it can fall inside one. The result is ASCII, so
// it is always safe to print.
func Escape(message string) string {
	var b strings.Builder
	for i := 0; i < len(message) && b.Len() < messageBytes; i++ {
		c := message[i]
		if c < 0x20 || c > 0x7e || c == '\\' {
			b.WriteString(`\x`)
			b.WriteByte(lowerHex[c>>4])
			b.WriteByte(lowerHex[c&0xf])
		} else {
			b.WriteByte(c)
		}
	}
	s := b.String()
	if len(s) > messageBytes {
		s = s[:messageBytes]
	}
	return s
}
