package store

import (
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
)

// requireNotRoot ends a test of permissions that would run as root. Root
// passes every test of permission, so such a test would prove nothing.
func requireNotRoot(t *testing.T) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Fatal("this test of permissions needs a user other than root")
	}
}

// setAfterLook sets the hook afterLook for one test.
func setAfterLook(t *testing.T, hook func(name string)) {
	t.Helper()
	afterLook = hook
	t.Cleanup(func() { afterLook = nil })
}

// wrapPlaceFile replaces the function of rule 6 for one test. wrap gets
// the real function.
func wrapPlaceFile(t *testing.T, wrap func(real func(int, string, int, string) error, oldDir int, oldName string, newDir int, newName string) error) {
	t.Helper()
	real := placeFile
	placeFile = func(oldDir int, oldName string, newDir int, newName string) error {
		return wrap(real, oldDir, oldName, newDir, newName)
	}
	t.Cleanup(func() { placeFile = real })
}

// sameAsPath reports whether the open descriptor fd is the entry at path.
func sameAsPath(t *testing.T, fd int, path string) bool {
	t.Helper()
	var st syscall.Stat_t
	if err := syscall.Fstat(fd, &st); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	ps := fi.Sys().(*syscall.Stat_t)
	return st.Dev == ps.Dev && st.Ino == ps.Ino
}

// exactMode gives the twelve permission bits of the entry at path.
func exactMode(t *testing.T, path string) uint32 {
	t.Helper()
	var st syscall.Stat_t
	if err := syscall.Lstat(path, &st); err != nil {
		t.Fatal(err)
	}
	return st.Mode & 0o7777
}

// The object of three bytes that the tables of this file use.
var (
	abcData = []byte("abc")
	abcName = hashOf(abcData)
	abcDir  = "objects/" + abcName[:2]
	abcFile = abcDir + "/" + abcName[2:]
)

// storedABC makes a store with the object abc and opens it. The lock is
// given back.
func storedABC(t *testing.T) (string, *Store) {
	t.Helper()
	dir := newStore(t)
	s := openStore(t, dir)
	unlock := lockStore(t, s, 0)
	name, err := s.Put(abcData)
	if err != nil {
		t.Fatal(err)
	}
	if err := unlock(); err != nil {
		t.Fatal(err)
	}
	if name != abcName {
		t.Fatalf("Put gave %s; want %s", name, abcName)
	}
	return dir, s
}

func TestNameHelpersRefuseBadNames(t *testing.T) {
	base := t.TempDir()
	if err := os.WriteFile(filepath.Join(base, "f"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	dir, err := syscall.Open(base, syscall.O_RDONLY|syscall.O_DIRECTORY|syscall.O_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer syscall.Close(dir)
	h, err := openHandle(dir, "f")
	if err != nil {
		t.Fatal(err)
	}
	defer h.close()
	calledHook := false
	setAfterLook(t, func(string) { calledHook = true })

	helpers := map[string]func(name string) error{
		"openHandle": func(name string) error {
			e, err := openHandle(dir, name)
			e.close()
			return err
		},
		"openFileContent": func(name string) error {
			e, err := openFileContent(dir, name, h, syscall.O_RDONLY)
			e.close()
			return err
		},
		"mkdirAt": func(name string) error { return mkdirAt(dir, name) },
		"makeDirAt": func(name string) error {
			e, err := makeDirAt(dir, name, uint32(os.Geteuid()))
			e.close()
			return err
		},
		"createFile": func(name string) error {
			fd, err := createFile(dir, name)
			if fd >= 0 {
				syscall.Close(fd)
			}
			return err
		},
		"unlinkAt":                 func(name string) error { return unlinkAt(dir, name) },
		"renameNoReplace old name": func(name string) error { return renameNoReplace(dir, name, dir, "g") },
		"renameNoReplace new name": func(name string) error { return renameNoReplace(dir, "f", dir, name) },
		"placeFile old name":       func(name string) error { return placeFile(dir, name, dir, "g") },
		"placeFile new name":       func(name string) error { return placeFile(dir, "f", dir, name) },
	}
	for helper, call := range helpers {
		for _, name := range []string{"a/b", "", ".", ".."} {
			if err := call(name); !errors.Is(err, errBadName) {
				t.Errorf("%s(%q) = %v; want an error for the name", helper, name, err)
			}
		}
	}
	if calledHook {
		t.Errorf("openFileContent called afterLook for a bad name")
	}
	if got := entryNames(t, base); !equalStrings(got, []string{"f"}) {
		t.Errorf("the directory holds %q; want only f", got)
	}
}

// The package reaches no entry by a path through the functions of os.
func TestNoPathCallsOfOs(t *testing.T) {
	banned := map[string]bool{
		"Root": true, "OpenRoot": true, "Open": true, "OpenFile": true,
		"Lstat": true, "Stat": true, "Mkdir": true, "Remove": true,
		"RemoveAll": true, "Rename": true, "Link": true, "ReadFile": true,
		"WriteFile": true,
	}
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	scanned := 0
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		scanned++
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, file, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		osName := ""
		for _, imp := range f.Imports {
			if path, _ := strconv.Unquote(imp.Path.Value); path == "os" {
				osName = "os"
				if imp.Name != nil {
					osName = imp.Name.Name
				}
			}
		}
		if osName == "" {
			continue
		}
		ast.Inspect(f, func(n ast.Node) bool {
			sel, ok := n.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			if x, ok := sel.X.(*ast.Ident); ok && x.Name == osName && banned[sel.Sel.Name] {
				t.Errorf("%s: os.%s is used", fset.Position(sel.Pos()), sel.Sel.Name)
			}
			return true
		})
	}
	if scanned < 5 {
		t.Fatalf("only %d files were scanned", scanned)
	}
}

// The test of section 2.2 refuses a symbolic link in place of an entry,
// also when it points at a good entry inside the store.
func TestOpenSymbolicLinkInPlace(t *testing.T) {
	// The store directory itself: the link points at the store, moved.
	dir := newStore(t)
	if err := os.Rename(dir, dir+".moved"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Base(dir)+".moved", dir); err != nil {
		t.Fatal(err)
	}
	wantOpenError(t, dir, ErrUnsafe)

	for _, name := range []string{"store.json", "lock", "objects", "lines", "counts", "cache", "tmp"} {
		dir := newStore(t)
		aside := "cache/moved"
		if name == "cache" {
			aside = "tmp/moved"
		}
		if err := os.Rename(filepath.Join(dir, name), filepath.Join(dir, aside)); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(aside, filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
		s, err := Open(dir)
		if err == nil {
			s.Close()
		}
		if !errors.Is(err, ErrUnsafe) {
			t.Errorf("a link in place of %s: Open = %v; want ErrUnsafe", name, err)
		}
	}
}

func TestObjectSymbolicLinkInPlace(t *testing.T) {
	cases := []struct {
		entry, aside, target string
	}{
		{abcDir, "cache/" + abcName[:2], "../cache/" + abcName[:2]},
		{abcFile, "cache/" + abcName[2:], "../../cache/" + abcName[2:]},
	}
	for _, c := range cases {
		dir, s := storedABC(t)
		if err := os.Rename(filepath.Join(dir, c.entry), filepath.Join(dir, c.aside)); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(c.target, filepath.Join(dir, c.entry)); err != nil {
			t.Fatal(err)
		}
		if data, err := os.ReadFile(filepath.Join(dir, abcFile)); err != nil || string(data) != "abc" {
			t.Fatalf("the link does not reach the object: %q, %v", data, err)
		}
		wantMissing(t, s, abcName)
		wantReport(t, check(t, s), 0, []Fault{{c.entry, wrongKind}})
	}
}

// replaceWithCopy puts another regular file with the same bytes in place
// of path.
func replaceWithCopy(t *testing.T, dir, path string) {
	data, err := os.ReadFile(path)
	if err != nil {
		t.Error(err)
		return
	}
	other := filepath.Join(dir, "cache", "copy")
	if err := os.WriteFile(other, data, 0o600); err != nil {
		t.Error(err)
		return
	}
	if err := os.Rename(other, path); err != nil {
		t.Error(err)
	}
}

// replaceWithLink moves path aside inside the store and puts a symbolic
// link to it in its place.
func replaceWithLink(t *testing.T, dir, path string) {
	aside := filepath.Join(dir, "cache", "aside")
	if err := os.Rename(path, aside); err != nil {
		t.Error(err)
		return
	}
	if err := os.Symlink(aside, path); err != nil {
		t.Error(err)
	}
}

// onceFor gives a hook that calls change once, for the name name.
func onceFor(name string, change func()) func(string) {
	done := false
	return func(n string) {
		if n == name && !done {
			done = true
			change()
		}
	}
}

func TestEntryChangesAfterLook(t *testing.T) {
	replacements := []struct {
		name    string
		replace func(t *testing.T, dir, path string)
	}{
		{"another regular file", replaceWithCopy},
		{"a symbolic link", replaceWithLink},
	}
	for _, r := range replacements {
		dir := newStore(t)
		setAfterLook(t, onceFor("store.json", func() { r.replace(t, dir, filepath.Join(dir, "store.json")) }))
		s, err := Open(dir)
		if err == nil {
			s.Close()
		}
		if !errors.Is(err, ErrUnsafe) {
			t.Errorf("store.json replaced by %s: Open = %v; want ErrUnsafe", r.name, err)
		}
		afterLook = nil

		dir = newStore(t)
		s = openStore(t, dir)
		setAfterLook(t, onceFor("lock", func() { r.replace(t, dir, filepath.Join(dir, "lock")) }))
		unlock, err := s.Lock(0)
		if err == nil {
			unlock()
		}
		if !errors.Is(err, ErrUnsafe) {
			t.Errorf("lock replaced by %s: Lock = %v; want ErrUnsafe", r.name, err)
		}
		afterLook = nil

		dir, s = storedABC(t)
		setAfterLook(t, onceFor(abcName[2:], func() { r.replace(t, dir, filepath.Join(dir, abcFile)) }))
		if _, err := s.Get(abcName); !errors.Is(err, ErrEvidenceMissing) {
			t.Errorf("the object file replaced by %s: Get = %v; want ErrEvidenceMissing", r.name, err)
		}
		afterLook = nil
	}
}

func TestObjectModes(t *testing.T) {
	requireNotRoot(t)
	type result int
	const (
		missingResult result = iota // wraps ErrEvidenceMissing
		failure                     // wraps none of the fixed problems
		report                      // a report with the faults of the row
	)
	cases := []struct {
		entry   string
		mode    os.FileMode
		get     result
		check   result
		faults  []Fault
		objects int
	}{
		{abcFile, 0o020, missingResult, failure, nil, 0},
		{abcFile, 0o620, missingResult, report, []Fault{{abcFile, open}}, 1},
		{abcFile, 0o200, failure, failure, nil, 0},
		{abcDir, 0o020, missingResult, failure, nil, 0},
		{abcDir, 0o720, missingResult, report, []Fault{{abcDir, open}}, 1},
	}
	for _, c := range cases {
		dir, s := storedABC(t)
		path := filepath.Join(dir, c.entry)
		back := os.FileMode(0o600)
		if c.entry == abcDir {
			back = 0o700
		}
		t.Cleanup(func() { os.Chmod(path, back) })
		if err := os.Chmod(path, c.mode); err != nil {
			t.Fatal(err)
		}
		_, err := s.Get(abcName)
		switch c.get {
		case missingResult:
			if !errors.Is(err, ErrEvidenceMissing) {
				t.Errorf("%s %o: Get = %v; want ErrEvidenceMissing", c.entry, c.mode, err)
			}
		case failure:
			if err == nil || isProblem(err) {
				t.Errorf("%s %o: Get = %v; want an error that is none of the problems", c.entry, c.mode, err)
			}
		}
		r, err := s.Check()
		switch c.check {
		case failure:
			if err == nil || isProblem(err) {
				t.Errorf("%s %o: Check = %+v, %v; want an error that is none of the problems", c.entry, c.mode, r, err)
			}
		case report:
			if err != nil {
				t.Errorf("%s %o: Check = %v", c.entry, c.mode, err)
				continue
			}
			wantReport(t, r, c.objects, c.faults)
		}
	}
}

func TestInitLeavesTmpEmpty(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "s")
	if err := Init(dir, Experiment, storeTime); err != nil {
		t.Fatal(err)
	}
	if got := entryNames(t, filepath.Join(dir, "tmp")); len(got) != 0 {
		t.Errorf("tmp holds %q", got)
	}
	if fi, err := os.Lstat(filepath.Join(dir, "store.json")); err != nil || !fi.Mode().IsRegular() {
		t.Errorf("store.json: %v, %v", fi, err)
	}
	if fi, err := os.Lstat(filepath.Join(dir, "lock")); err != nil || fi.Size() != 0 {
		t.Errorf("lock: %v, %v; want 0 bytes", fi, err)
	}
}

func TestInitPutsStoreDocumentInOneStep(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "s")
	inTmp := filepath.Join(dir, "tmp", "store.json")
	final := filepath.Join(dir, "store.json")
	exists := func(path string) bool {
		_, err := os.Lstat(path)
		return err == nil
	}
	calls := 0
	wrapPlaceFile(t, func(real func(int, string, int, string) error, oldDir int, oldName string, newDir int, newName string) error {
		calls++
		if !exists(inTmp) || exists(final) {
			t.Errorf("at the call: tmp/store.json there %v, store.json there %v; want true, false", exists(inTmp), exists(final))
		}
		err := real(oldDir, oldName, newDir, newName)
		if exists(inTmp) || !exists(final) {
			t.Errorf("after the call: tmp/store.json there %v, store.json there %v; want false, true", exists(inTmp), exists(final))
		}
		return err
	})
	if err := Init(dir, Experiment, storeTime); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Errorf("the function of rule 6 was called %d times; want 1", calls)
	}
}

func TestInitSixteenAtOnce(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "s")
	const n = 16
	errs := make([]error, n)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			errs[i] = Init(dir, Experiment, storeTime)
		}()
	}
	close(start)
	wg.Wait()
	worked := 0
	for _, err := range errs {
		switch {
		case err == nil:
			worked++
		case !errors.Is(err, ErrCannotMake):
			t.Errorf("Init = %v; want ErrCannotMake", err)
		}
	}
	if worked != 1 {
		t.Fatalf("%d calls of Init worked; want 1", worked)
	}
	s := openStore(t, dir)
	wantReport(t, check(t, s), 0, nil)
	if got := entryNames(t, filepath.Join(dir, "tmp")); len(got) != 0 {
		t.Errorf("tmp holds %q", got)
	}
}

func TestPutPlacesFromTmp(t *testing.T) {
	dir, s := lockedStore(t)
	calls := 0
	wrapPlaceFile(t, func(real func(int, string, int, string) error, oldDir int, oldName string, newDir int, newName string) error {
		calls++
		if !sameAsPath(t, oldDir, filepath.Join(dir, "tmp")) {
			t.Errorf("the file is not put in place from tmp")
		}
		if !sameAsPath(t, newDir, filepath.Join(dir, abcDir)) || newName != abcName[2:] {
			t.Errorf("the file is not put in place in the directory of two digits as %s", abcName[2:])
		}
		return real(oldDir, oldName, newDir, newName)
	})
	if _, err := s.Put(abcData); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Errorf("the function of rule 6 was called %d times; want 1", calls)
	}
	if got := entryNames(t, filepath.Join(dir, "tmp")); len(got) != 0 {
		t.Errorf("tmp holds %q", got)
	}
	wantBytes(t, s, abcName, abcData)
}

func TestPutFindsNameTaken(t *testing.T) {
	dir, s := lockedStore(t)
	wrapPlaceFile(t, func(real func(int, string, int, string) error, oldDir int, oldName string, newDir int, newName string) error {
		// Another writer puts the same bytes in place first.
		if err := os.WriteFile(filepath.Join(dir, abcFile), abcData, 0o600); err != nil {
			t.Error(err)
		}
		return syscall.EEXIST
	})
	name, err := s.Put(abcData)
	if err != nil || name != abcName {
		t.Fatalf("Put = %s, %v; want %s, nil", name, err, abcName)
	}
	if got := entryNames(t, filepath.Join(dir, "tmp")); len(got) != 0 {
		t.Errorf("tmp holds %q", got)
	}
}

// setAfterMake sets the hook afterMake for one test.
func setAfterMake(t *testing.T, hook func()) {
	t.Helper()
	afterMake = hook
	t.Cleanup(func() { afterMake = nil })
}

func TestStoreDirectoryChangesAfterMake(t *testing.T) {
	// Another directory of the user with one file takes the place.
	base := t.TempDir()
	dir := filepath.Join(base, "s")
	setAfterMake(t, func() {
		if err := os.Rename(dir, filepath.Join(base, "away")); err != nil {
			t.Error(err)
		}
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Error(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "keep"), []byte("keep me"), 0o600); err != nil {
			t.Error(err)
		}
	})
	if err := Init(dir, Experiment, storeTime); !errors.Is(err, ErrCannotMake) {
		t.Errorf("a full directory in place: Init = %v; want ErrCannotMake", err)
	}
	if got := entryNames(t, dir); !equalStrings(got, []string{"keep"}) {
		t.Errorf("the directory holds %q; want only keep", got)
	}
	if data, err := os.ReadFile(filepath.Join(dir, "keep")); err != nil || string(data) != "keep me" {
		t.Errorf("the file was changed: %q, %v", data, err)
	}

	// A symbolic link to an empty directory takes the place.
	base = t.TempDir()
	dir = filepath.Join(base, "s")
	target := filepath.Join(base, "target")
	if err := os.Mkdir(target, 0o700); err != nil {
		t.Fatal(err)
	}
	setAfterMake(t, func() {
		if err := os.Rename(dir, filepath.Join(base, "away")); err != nil {
			t.Error(err)
		}
		if err := os.Symlink(target, dir); err != nil {
			t.Error(err)
		}
	})
	if err := Init(dir, Experiment, storeTime); !errors.Is(err, ErrCannotMake) {
		t.Errorf("a link in place: Init = %v; want ErrCannotMake", err)
	}
	if got := entryNames(t, target); len(got) != 0 {
		t.Errorf("the target directory holds %q", got)
	}

	// An empty directory of the user takes the place. That is harmless.
	base = t.TempDir()
	dir = filepath.Join(base, "s")
	setAfterMake(t, func() {
		if err := os.Rename(dir, filepath.Join(base, "away")); err != nil {
			t.Error(err)
		}
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Error(err)
		}
		if err := os.Chmod(dir, 0o755); err != nil {
			t.Error(err)
		}
	})
	if err := Init(dir, Experiment, storeTime); err != nil {
		t.Errorf("an empty directory in place: Init = %v", err)
	}
	wantLayout(t, dir, Experiment, experimentDocument, experimentHash)
	if got := entryNames(t, filepath.Join(base, "away")); len(got) != 0 {
		t.Errorf("the directory that Init made holds %q", got)
	}

	// The hook does nothing.
	dir = filepath.Join(t.TempDir(), "s")
	called := 0
	setAfterMake(t, func() { called++ })
	if err := Init(dir, Experiment, storeTime); err != nil {
		t.Errorf("Init = %v", err)
	}
	if called != 1 {
		t.Errorf("the hook was called %d times; want 1", called)
	}
	wantLayout(t, dir, Experiment, experimentDocument, experimentHash)
}

// The 28 bytes of a default access control list that gives the owner, the
// group and others nothing.
var noAccessACL = []byte{
	0x02, 0x00, 0x00, 0x00,
	0x01, 0x00, 0x00, 0x00, 0xff, 0xff, 0xff, 0xff,
	0x04, 0x00, 0x00, 0x00, 0xff, 0xff, 0xff, 0xff,
	0x20, 0x00, 0x00, 0x00, 0xff, 0xff, 0xff, 0xff,
}

// openEverything gives every directory below base the mode 0700 at the
// end of a test, so that the temporary directory can be removed.
func openEverything(t *testing.T, base string) {
	t.Cleanup(func() {
		filepath.WalkDir(base, func(path string, d fs.DirEntry, err error) error {
			if d != nil && d.IsDir() {
				os.Chmod(path, 0o700)
			}
			return nil
		})
	})
}

// wantExactModes runs Init, Open, Lock, Put and Get on a new store at dir
// and tests the exact modes of what they made.
func wantExactModes(t *testing.T, dir string) {
	t.Helper()
	if err := Init(dir, Experiment, storeTime); err != nil {
		t.Fatalf("Init = %v", err)
	}
	s, err := Open(dir)
	if err != nil {
		t.Fatalf("Open = %v", err)
	}
	defer s.Close()
	unlock, err := s.Lock(0)
	if err != nil {
		t.Fatalf("Lock = %v", err)
	}
	defer unlock()
	if _, err := s.Put(abcData); err != nil {
		t.Fatalf("Put = %v", err)
	}
	if got, err := s.Get(abcName); err != nil || string(got) != "abc" {
		t.Fatalf("Get = %q, %v; want %q", got, err, "abc")
	}
	for _, d := range []string{"", "objects", "lines", "counts", "cache", "tmp", abcDir} {
		if m := exactMode(t, filepath.Join(dir, d)); m != 0o700 {
			t.Errorf("%q: mode %o; want exactly 700", d, m)
		}
	}
	for _, f := range []string{"store.json", "lock", abcFile} {
		if m := exactMode(t, filepath.Join(dir, f)); m != 0o600 {
			t.Errorf("%s: mode %o; want exactly 600", f, m)
		}
	}
}

// aclParent makes a directory with the default access control list
// noAccessACL.
func aclParent(t *testing.T) string {
	t.Helper()
	parent := filepath.Join(t.TempDir(), "acl")
	if err := os.Mkdir(parent, 0o700); err != nil {
		t.Fatal(err)
	}
	openEverything(t, parent)
	if err := syscall.Setxattr(parent, "system.posix_acl_default", noAccessACL, 0); err != nil {
		t.Fatalf("set the default access control list: %v", err)
	}
	return parent
}

// setgidParent makes a directory with the mode 02700.
func setgidParent(t *testing.T) string {
	t.Helper()
	parent := filepath.Join(t.TempDir(), "setgid")
	if err := os.Mkdir(parent, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(parent, 0o700|os.ModeSetgid); err != nil {
		t.Fatal(err)
	}
	if m := exactMode(t, parent); m != 0o2700 {
		t.Fatalf("the parent has mode %o; want 2700", m)
	}
	return parent
}

func TestDefaultACLParent(t *testing.T) {
	wantExactModes(t, filepath.Join(aclParent(t), "s"))
}

func TestSetGroupIDParent(t *testing.T) {
	wantExactModes(t, filepath.Join(setgidParent(t), "s"))
}

func TestInitExistingDirectoryModes(t *testing.T) {
	requireNotRoot(t)

	closed := filepath.Join(t.TempDir(), "closed")
	if err := os.Mkdir(closed, 0o700); err != nil {
		t.Fatal(err)
	}
	restoreMode(t, closed)
	if err := os.Chmod(closed, 0); err != nil {
		t.Fatal(err)
	}
	if err := Init(closed, Experiment, storeTime); err == nil || isProblem(err) {
		t.Errorf("Init on an empty directory of mode 0000 = %v; want an error that is none of the problems", err)
	}
	if m := exactMode(t, closed); m != 0 {
		t.Errorf("the directory of mode 0000 has mode %o now", m)
	}

	full := filepath.Join(t.TempDir(), "full")
	if err := os.Mkdir(full, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(full, "keep"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(full, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := Init(full, Experiment, storeTime); !errors.Is(err, ErrCannotMake) {
		t.Errorf("Init on a directory that holds a file = %v; want ErrCannotMake", err)
	}
	if m := exactMode(t, full); m != 0o755 {
		t.Errorf("the directory that holds a file has mode %o now; want 755", m)
	}

	empty := filepath.Join(t.TempDir(), "empty")
	if err := os.Mkdir(empty, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(empty, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := Init(empty, Experiment, storeTime); err != nil {
		t.Errorf("Init on an empty directory of mode 0755 = %v", err)
	}
	if m := exactMode(t, empty); m != 0o700 {
		t.Errorf("the empty directory has mode %o now; want 700", m)
	}
}
