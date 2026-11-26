package store

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
)

// validName reports whether name is an object name: 64 characters, each
// a digit or a lowercase letter from a to f. Every name inside objects is
// built from such a name and from nothing else.
func validName(name string) bool {
	return isLowerHex(name, 64)
}

// isLowerHex reports whether s has n characters, each 0 to 9 or a to f.
func isLowerHex(s string, n int) bool {
	if len(s) != n {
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

// tooLarge reports whether an object of size bytes is over the size limit.
func tooLarge(size int64) bool {
	return size > MaxObjectBytes
}

func hashOf(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// missing gives the error for an object that cannot be used as evidence.
func missing(name, why string) error {
	return fmt.Errorf("%w: object %s %s", ErrEvidenceMissing, name, why)
}

// Get reads an object by the five steps of section 2.3.
func (s *Store) Get(hash string) ([]byte, error) {
	if !validName(hash) {
		return nil, fmt.Errorf("%w: %q is not an object name", ErrEvidenceMissing, hash)
	}
	dir, err := s.openObjectDir(hash)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	return readObject(dir, s.user, hash)
}

// Has tells whether Get would succeed.
func (s *Store) Has(hash string) bool {
	_, err := s.Get(hash)
	return err == nil
}

// openObjectDir opens the directory of two digits for the object hash
// from the open directory objects, and tests it as step 2 of reading
// requires.
func (s *Store) openObjectDir(hash string) (*os.Root, error) {
	dir, fi, err := openDirEntry(s.objects, hash[:2])
	if err != nil {
		return nil, entryProblem(err, ErrEvidenceMissing, "directory "+hash[:2])
	}
	if !entrySafe(fi, s.user, noWrite) {
		dir.Close()
		return nil, fmt.Errorf("%w: directory %s is open to others", ErrEvidenceMissing, hash[:2])
	}
	return dir, nil
}

// readObject reads the object hash from its open directory of two digits.
// It uses exactly the bytes it read, and it reads at most one byte more
// than the size limit.
func readObject(dir *os.Root, user uint32, hash string) ([]byte, error) {
	f, fi, err := openFileEntry(dir, hash[2:], os.O_RDONLY)
	if err != nil {
		return nil, entryProblem(err, ErrEvidenceMissing, "object "+hash)
	}
	defer f.Close()
	if !entrySafe(fi, user, noWrite) {
		return nil, missing(hash, "is open to others")
	}
	data, err := io.ReadAll(io.LimitReader(f, MaxObjectBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read object %s: %w", hash, err)
	}
	if tooLarge(int64(len(data))) {
		return nil, missing(hash, "is too large")
	}
	if hashOf(data) != hash {
		return nil, missing(hash, "does not match its name")
	}
	return data, nil
}

// Put stores data as an object and gives its name. It needs the lock: without it the error wraps ErrNotLocked.
//
// Put never writes over an object. An object that is there already is
// read as Get reads it, and a failure of that read is the failure of Put.
func (s *Store) Put(data []byte) (hash string, err error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.lockFile == nil {
		return "", ErrNotLocked
	}
	if tooLarge(int64(len(data))) {
		return "", fmt.Errorf("%w: %d bytes", ErrTooLarge, len(data))
	}
	hash = hashOf(data)
	dd, rest := hash[:2], hash[2:]

	// Step 1: an object that is there already is read and not written.
	var dir *os.Root
	_, err = s.objects.Lstat(dd)
	switch {
	case err == nil:
		dir, err = s.openObjectDir(hash)
		if err != nil {
			return "", err
		}
		defer dir.Close()
		_, err = dir.Lstat(rest)
		if err == nil {
			if _, err := readObject(dir, s.user, hash); err != nil {
				return "", err
			}
			return hash, nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return "", fmt.Errorf("look at object %s: %w", hash, err)
		}
	case !errors.Is(err, fs.ErrNotExist):
		return "", fmt.Errorf("look at directory %s: %w", dd, err)
	}

	// Step 2: write the bytes to a new file in tmp and flush it.
	tmpName, tmpInfo, err := s.writeTemp(data)
	if err != nil {
		return "", err
	}
	removed := false
	defer func() {
		if !removed {
			s.tmp.Remove(tmpName)
		}
	}()

	// Step 3: make the directory of two digits if it is absent.
	madeDir := false
	if dir == nil {
		err := s.objects.Mkdir(dd, 0o700)
		if err != nil && !errors.Is(err, fs.ErrExist) {
			return "", fmt.Errorf("make directory %s: %w", dd, err)
		}
		madeDir = err == nil
		dir, err = s.openObjectDir(hash)
		if err != nil {
			return "", err
		}
		defer dir.Close()
		if madeDir {
			// The mode of a new entry depends on the umask. Set it exactly.
			if err := chmodRoot(dir, 0o700); err != nil {
				return "", err
			}
		}
	}

	// Step 4: put the file in place. Link fails when the name exists.
	err = s.root.Link("tmp/"+tmpName, "objects/"+dd+"/"+rest)
	if errors.Is(err, fs.ErrExist) {
		// Another writer put the same object in place first.
		if _, err := readObject(dir, s.user, hash); err != nil {
			return "", err
		}
		return hash, nil
	}
	if err != nil {
		return "", fmt.Errorf("put object %s in place: %w", hash, err)
	}
	// Link reaches both names from the store directory. Make sure that the
	// new name is in the directory that passed the test, and that it is
	// the file that was written.
	placed, err := dir.Lstat(rest)
	if err != nil {
		return "", fmt.Errorf("look at object %s: %w", hash, err)
	}
	if !os.SameFile(placed, tmpInfo) {
		return "", fmt.Errorf("object %s is not the file that was written", hash)
	}

	// Step 5: remove the file from tmp and flush the directories.
	removed = true
	if err := s.tmp.Remove(tmpName); err != nil {
		return "", fmt.Errorf("remove %s from tmp: %w", tmpName, err)
	}
	if err := syncRoot(dir); err != nil {
		return "", err
	}
	if madeDir {
		if err := syncRoot(s.objects); err != nil {
			return "", err
		}
	}
	if err := syncRoot(s.tmp); err != nil {
		return "", err
	}
	return hash, nil
}

// writeTemp writes data to a new file in tmp, flushes it, and gives its
// name and a description of the written file.
func (s *Store) writeTemp(data []byte) (string, fs.FileInfo, error) {
	var b [16]byte
	rand.Read(b[:])
	name := hex.EncodeToString(b[:])
	f, err := s.tmp.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", nil, fmt.Errorf("make a file in tmp: %w", err)
	}
	fail := func(what string, err error) (string, fs.FileInfo, error) {
		f.Close()
		s.tmp.Remove(name)
		return "", nil, fmt.Errorf("%s %s in tmp: %w", what, name, err)
	}
	if err := f.Chmod(0o600); err != nil {
		return fail("set the mode of", err)
	}
	if _, err := f.Write(data); err != nil {
		return fail("write", err)
	}
	if err := f.Sync(); err != nil {
		return fail("flush", err)
	}
	fi, err := f.Stat()
	if err != nil {
		return fail("look at", err)
	}
	if err := f.Close(); err != nil {
		s.tmp.Remove(name)
		return "", nil, fmt.Errorf("close %s in tmp: %w", name, err)
	}
	return name, fi, nil
}

// chmodRoot sets the mode of the open directory r.
func chmodRoot(r *os.Root, mode fs.FileMode) error {
	d, err := r.Open(".")
	if err != nil {
		return fmt.Errorf("open %s: %w", r.Name(), err)
	}
	defer d.Close()
	if err := d.Chmod(mode); err != nil {
		return fmt.Errorf("set the mode of %s: %w", r.Name(), err)
	}
	return nil
}
