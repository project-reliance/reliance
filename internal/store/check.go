package store

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"sort"
	"strings"
	"syscall"
)

// The five reasons of a fault.
const (
	reasonUnexpected = "unexpected entry"
	reasonWrongKind  = "wrong kind of entry"
	reasonTooLarge   = "too large"
	reasonNoMatch    = "does not match its name"
	reasonOpen       = "open to others"
)

// Fault is one fault that Check found.
type Fault struct {
	Where  string // section 3.3
	Reason string // one of the five reasons of section 3.3
}

// Report is the result of a complete walk of a store.
type Report struct {
	Objects int
	Faults  []Fault // every fault, in the order of section 3.3
}

// The seven entries of the layout, and the two root files that the layer
// of the service keeps beside them.
var layoutNames = map[string]bool{
	"store.json": true, "lock": true, "objects": true, "lines": true,
	"counts": true, "cache": true, "tmp": true,
	"layer.json": true, "registry.json": true,
}

// Check walks the whole store (section 3.3). An error means the walk could not be completed.
//
// The walk starts from the directories that Open tested, and it looks at
// every entry without following a symbolic link. It never opens lock,
// cache or tmp. It takes no lock and changes nothing.
func (s *Store) Check() (Report, error) {
	r := Report{Faults: []Fault{}}

	names, err := listNames(s.top, "the store directory")
	if err != nil {
		return Report{}, err
	}
	for _, name := range names {
		if !layoutNames[name] {
			r.add(escapeName(name), reasonUnexpected)
		}
	}

	for _, d := range []struct {
		name string
		dir  *entry
	}{{"lines", s.lines}, {"counts", s.counts}} {
		names, err := listNames(d.dir, d.name)
		if err != nil {
			return Report{}, err
		}
		for _, name := range names {
			r.add(d.name+"/"+escapeName(name), reasonUnexpected)
		}
	}

	names, err = listNames(s.objects, "objects")
	if err != nil {
		return Report{}, err
	}
	for _, name := range names {
		if err := s.checkObjectDir(&r, name); err != nil {
			return Report{}, err
		}
	}

	sortFaults(r.Faults)
	return r, nil
}

func (r *Report) add(where, reason string) {
	r.Faults = append(r.Faults, Fault{Where: where, Reason: reason})
}

// checkObjectDir checks the entry name of objects and, when it is a
// directory of two digits, every entry in it.
func (s *Store) checkObjectDir(r *Report, name string) error {
	where := "objects/" + escapeName(name)
	if !isLowerHex(name, 2) {
		r.add(where, reasonUnexpected)
		return nil
	}
	dir, err := openHandle(s.objects.fd, name)
	if err != nil {
		return fmt.Errorf("look at %s: %w", where, err)
	}
	defer dir.close()
	if !dir.isDir() {
		r.add(where, reasonWrongKind)
		return nil
	}
	if !dir.safe(s.user, noWrite) {
		r.add(where, reasonOpen)
	}

	names, err := listNames(dir, where)
	if err != nil {
		return err
	}
	for _, rest := range names {
		fileWhere := where + "/" + escapeName(rest)
		if !isLowerHex(rest, 62) {
			r.add(fileWhere, reasonUnexpected)
			continue
		}
		if err := s.checkObjectFile(r, dir, name+rest, fileWhere); err != nil {
			return err
		}
	}
	return nil
}

// checkObjectFile checks the entry of the object hash in the handle dir of
// its directory of two digits.
func (s *Store) checkObjectFile(r *Report, dir *entry, hash, where string) error {
	rest := hash[2:]
	h, err := openHandle(dir.fd, rest)
	if err != nil {
		return fmt.Errorf("look at %s: %w", where, err)
	}
	defer h.close()
	if !h.isRegular() {
		r.add(where, reasonWrongKind)
		return nil
	}
	r.Objects++
	f, err := openFileContent(dir.fd, rest, h, syscall.O_RDONLY)
	if err != nil {
		return fmt.Errorf("open %s: %w", where, err)
	}
	defer f.close()
	faults, err := objectFaults(fdReader(f.fd), hash, where, f.st.Size, f.safe(s.user, noWrite))
	if err != nil {
		return err
	}
	r.Faults = append(r.Faults, faults...)
	return nil
}

// objectFaults gives the faults of one object file. f is the opened file,
// size its size and safe the result of its test of owner and mode. A file
// over the size limit is not read. Otherwise the file is hashed as it is
// read, so it is never held in memory as a whole.
func objectFaults(f io.Reader, hash, where string, size int64, safe bool) ([]Fault, error) {
	var faults []Fault
	if !safe {
		faults = append(faults, Fault{where, reasonOpen})
	}
	if tooLarge(size) {
		return append(faults, Fault{where, reasonTooLarge}), nil
	}
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(f, MaxObjectBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", where, err)
	}
	switch {
	case tooLarge(n):
		// The file grew while it was read.
		faults = append(faults, Fault{where, reasonTooLarge})
	case hex.EncodeToString(h.Sum(nil)) != hash:
		faults = append(faults, Fault{where, reasonNoMatch})
	}
	return faults, nil
}

// listNames lists the names in the directory handle h through its content.
func listNames(h *entry, what string) ([]string, error) {
	fd, err := openDirContent(h)
	if err != nil {
		return nil, fmt.Errorf("list %s: %w", what, err)
	}
	defer syscall.Close(fd)
	names, err := readNames(fd)
	if err != nil {
		return nil, fmt.Errorf("list %s: %w", what, err)
	}
	return names, nil
}

// escapeName writes every byte of name that is not an ASCII letter, a
// digit, ".", "_" or "-" as "%" and two lowercase hex digits.
func escapeName(name string) string {
	const hexDigits = "0123456789abcdef"
	var b strings.Builder
	for i := 0; i < len(name); i++ {
		c := name[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9',
			c == '.', c == '_', c == '-':
			b.WriteByte(c)
		default:
			b.WriteByte('%')
			b.WriteByte(hexDigits[c>>4])
			b.WriteByte(hexDigits[c&0xf])
		}
	}
	return b.String()
}

// sortFaults sorts faults by Where, then by Reason, as byte strings.
func sortFaults(faults []Fault) {
	sort.Slice(faults, func(i, j int) bool {
		if faults[i].Where != faults[j].Where {
			return faults[i].Where < faults[j].Where
		}
		return faults[i].Reason < faults[j].Reason
	})
}
