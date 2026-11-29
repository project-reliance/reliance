package layer

import (
	"strings"

	"reliance/internal/format"
)

// isLayerName reports whether s is a project or task name: 1 to 64
// characters from a-z, 0-9 and "-", starting with a letter. The names are
// narrow so that they are safe to show and to compare byte for byte.
func isLayerName(s string) bool {
	if len(s) < 1 || len(s) > 64 || s[0] < 'a' || s[0] > 'z' {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' {
			return false
		}
	}
	return true
}

// IsProjectName reports whether s is a project name.
func IsProjectName(s string) bool { return isLayerName(s) }

// IsTaskName reports whether s is a task name.
func IsTaskName(s string) bool { return isLayerName(s) }

// ParseRef reads a task reference "PROJECT/TASK@N". N is a whole number
// from 1 to the largest whole number of the format, written without a
// sign and without a leading zero, so that one revision has one spelling.
func ParseRef(s string) (project, task string, revision int, ok bool) {
	names, number, found := strings.Cut(s, "@")
	if !found {
		return "", "", 0, false
	}
	p, t, found := strings.Cut(names, "/")
	if !found || !IsProjectName(p) || !IsTaskName(t) {
		return "", "", 0, false
	}
	n, ok := parseRevision(number)
	if !ok {
		return "", "", 0, false
	}
	return p, t, n, true
}

// parseRevision reads a revision number: digits only, no leading zero,
// from 1 to format.MaxInt.
func parseRevision(s string) (int, bool) {
	if len(s) < 1 || len(s) > 16 || s[0] == '0' {
		return 0, false
	}
	n := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < '0' || c > '9' {
			return 0, false
		}
		n = n*10 + int(c-'0')
	}
	if n > format.MaxInt {
		return 0, false
	}
	return n, true
}
