package store

import "path/filepath"

// CleanPath cleans a store path by its spelling alone. Several slashes
// become one, a part "." is removed, a part ".." is removed with the
// part before it, and a ".." at the start of a rooted path is removed.
// These are the rules of filepath.Clean. ok is false for the empty path,
// because the empty path is a wrong command line and not the path ".".
func CleanPath(path string) (clean string, ok bool) {
	if path == "" {
		return "", false
	}
	return filepath.Clean(path), true
}
