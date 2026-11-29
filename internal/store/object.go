package store

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"syscall"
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
	defer dir.close()
	data, file, err := s.readObject(dir, hash)
	if err != nil {
		return nil, err
	}
	file.close()
	return data, nil
}

// Has tells whether Get would succeed.
func (s *Store) Has(hash string) bool {
	_, err := s.Get(hash)
	return err == nil
}

// openObjectDir opens the handle of the directory of two digits for the
// object hash from the handle of objects, and tests it as step 2 of
// reading requires. An absent directory gives an error that wraps
// ErrEvidenceMissing, ErrUnknownObject and errAbsent.
func (s *Store) openObjectDir(hash string) (*entry, error) {
	dd := hash[:2]
	dir, err := openHandle(s.objects.fd, dd)
	switch {
	case errors.Is(err, errAbsent):
		return nil, fmt.Errorf("%w: %w: directory %w", ErrEvidenceMissing, ErrUnknownObject, err)
	case err != nil:
		return nil, err
	}
	if !dir.isDir() {
		dir.close()
		return nil, fmt.Errorf("%w: %s is not a directory", ErrEvidenceMissing, dd)
	}
	if !dir.safe(s.user, noWrite) {
		dir.close()
		return nil, fmt.Errorf("%w: directory %s is open to others", ErrEvidenceMissing, dd)
	}
	return dir, nil
}

// readObject reads the object hash from the handle of its directory of
// two digits. It tests the file on its handle, opens its content, tests
// it again, and reads at most one byte more than the size limit. It uses
// exactly the bytes it read. It gives the open file too, so that the
// caller can flush it. An absent file gives an error that wraps
// ErrEvidenceMissing, ErrUnknownObject and errAbsent. A file that goes away
// between its handle and its content changed while it was opened, so it is
// not an absent object.
func (s *Store) readObject(dir *entry, hash string) ([]byte, *entry, error) {
	rest := hash[2:]
	h, err := openHandle(dir.fd, rest)
	switch {
	case errors.Is(err, errAbsent):
		return nil, nil, fmt.Errorf("%w: %w: object %w", ErrEvidenceMissing, ErrUnknownObject, err)
	case err != nil:
		return nil, nil, err
	}
	defer h.close()
	if !h.isRegular() {
		return nil, nil, missing(hash, "is not a regular file")
	}
	if !h.safe(s.user, noWrite) {
		return nil, nil, missing(hash, "is open to others")
	}
	f, err := openFileContent(dir.fd, rest, h, syscall.O_RDONLY)
	switch {
	case errors.Is(err, errChanged):
		return nil, nil, missing(hash, err.Error())
	case err != nil:
		return nil, nil, err
	}
	fail := func(err error) ([]byte, *entry, error) {
		f.close()
		return nil, nil, err
	}
	if !f.safe(s.user, noWrite) {
		return fail(missing(hash, "is open to others"))
	}
	data, err := io.ReadAll(io.LimitReader(fdReader(f.fd), MaxObjectBytes+1))
	if err != nil {
		return fail(fmt.Errorf("read object %s: %w", hash, err))
	}
	if tooLarge(int64(len(data))) {
		return fail(missing(hash, "is too large"))
	}
	if hashOf(data) != hash {
		return fail(missing(hash, "does not match its name"))
	}
	return data, f, nil
}

// Put stores data as an object and gives its name. It needs the lock: without it the error wraps ErrNotLocked.
//
// Put never writes over an object. An object that is there already is
// read as Get reads it, and a failure of that read is the failure of Put.
// Put gives no error only after the bytes of the object, its directory of
// two digits and objects are flushed, also when the object was there.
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

	// Step 1: an object that is there already is read and not written.
	dir, err := s.openObjectDir(hash)
	switch {
	case errors.Is(err, errAbsent):
		dir = nil
	case err != nil:
		return "", err
	default:
		defer dir.close()
		_, file, err := s.readObject(dir, hash)
		if err == nil {
			// An earlier call may have stopped before it flushed this
			// object and its names. Flush them now, so that nothing can
			// name an object that a loss of power can still take away.
			defer file.close()
			if err := s.flushObject(file, dir, hash); err != nil {
				return "", err
			}
			return hash, nil
		}
		if !errors.Is(err, errAbsent) {
			return "", err
		}
	}

	// Step 2: write the bytes to a new file in tmp and flush it.
	tmpName, err := s.writeTemp(data)
	if err != nil {
		return "", err
	}
	inTmp := true
	defer func() {
		if inTmp {
			unlinkAt(s.tmp.fd, tmpName)
		}
	}()

	// Step 3: make the directory of two digits if it is absent.
	if dir == nil {
		dir, err = s.makeObjectDir(hash)
		if err != nil {
			return "", err
		}
		defer dir.close()
	}

	// Step 4: put the file in place in one step.
	err = placeFile(s.tmp.fd, tmpName, dir.fd, hash[2:])
	if errors.Is(err, syscall.EEXIST) {
		// Another writer put the same object in place first.
		inTmp = false
		if err := unlinkAt(s.tmp.fd, tmpName); err != nil {
			return "", err
		}
		_, file, err := s.readObject(dir, hash)
		if err != nil {
			return "", err
		}
		defer file.close()
		if err := s.flushObject(file, dir, hash); err != nil {
			return "", err
		}
		return hash, flushDir(s.tmp, "tmp")
	}
	if err != nil {
		return "", err
	}
	inTmp = false

	// Step 5: flush the names of the new object and tmp. The bytes were
	// flushed in tmp.
	if err := s.flushNames(dir, hash); err != nil {
		return "", err
	}
	return hash, flushDir(s.tmp, "tmp")
}

// flushObject flushes an object that is there through the descriptor it
// was read from, and then its names.
func (s *Store) flushObject(file, dir *entry, hash string) error {
	if err := flush(file.fd); err != nil {
		return fmt.Errorf("flush object %s: %w", hash, err)
	}
	return s.flushNames(dir, hash)
}

// flushNames flushes the directory of two digits of the object hash and
// objects, which hold its names.
func (s *Store) flushNames(dir *entry, hash string) error {
	if err := flushDir(dir, "directory "+hash[:2]); err != nil {
		return err
	}
	return flushDir(s.objects, "objects")
}

// makeObjectDir makes the directory of two digits for hash by rule 7, or
// opens it when another Put of this Store made it first.
func (s *Store) makeObjectDir(hash string) (*entry, error) {
	s.makeMu.Lock()
	defer s.makeMu.Unlock()
	dir, err := makeDirAt(s.objects.fd, hash[:2], s.user)
	if err == nil {
		return dir, nil
	}
	if !errors.Is(err, syscall.EEXIST) {
		return nil, err
	}
	return s.openObjectDir(hash)
}

// writeTemp writes data to a new file in tmp, flushes it, and gives its
// name.
func (s *Store) writeTemp(data []byte) (string, error) {
	var b [16]byte
	rand.Read(b[:])
	name := hex.EncodeToString(b[:])
	fd, err := createFile(s.tmp.fd, name)
	if err != nil {
		return "", fmt.Errorf("make a file in tmp: %w", err)
	}
	fail := func(what string, err error) (string, error) {
		syscall.Close(fd)
		unlinkAt(s.tmp.fd, name)
		return "", fmt.Errorf("%s %s in tmp: %w", what, name, err)
	}
	if err := writeAll(fd, data); err != nil {
		return fail("write", err)
	}
	if err := flush(fd); err != nil {
		return fail("flush", err)
	}
	if err := syscall.Close(fd); err != nil {
		unlinkAt(s.tmp.fd, name)
		return "", fmt.Errorf("close %s in tmp: %w", name, err)
	}
	return name, nil
}
