package layer

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"reliance/internal/format"
	"reliance/internal/store"
)

// begin starts a transaction that the test must end.
func begin(t *testing.T, s *store.Store) *Tx {
	t.Helper()
	tx, err := Begin(s, 0)
	if err != nil {
		t.Fatalf("Begin: %v", err)
	}
	return tx
}

func readRegistryFile(t *testing.T, dir string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, "registry.json"))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// objectCount counts the objects of the store at dir.
func objectCount(t *testing.T, dir string) int {
	t.Helper()
	n := 0
	err := filepath.WalkDir(filepath.Join(dir, "objects"), func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			n++
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// objectPath gives the path of the object hash in the store at dir.
func objectPath(dir, hash string) string {
	return filepath.Join(dir, "objects", hash[:2], hash[2:])
}

// opening gives the first entry of a task.
func opening(project, task string) Entry {
	return Entry{Project: project, Task: task, Account: 1001, What: "draft-opened", Request: "r", Scope: hashA, Confirms: -1}
}

// next gives an entry of kind what that follows the entry with hash prev.
func next(project, task string, seq int, prev, what string) Entry {
	e := Entry{Project: project, Task: task, Seq: seq, Prev: prev, Account: 1000, What: what, Confirms: -1}
	switch what {
	case "draft-frozen":
		e.Agreement = hashC
	case "candidate-added":
		e.Account, e.Source, e.Tables, e.BuildRecord = 1001, hashA, hashB, hashC
	}
	return e
}

// appendChain appends n entries to a new task in one transaction and
// commits. It gives the hashes in seq order.
func appendChain(t *testing.T, s *store.Store, project, task string, n int) []string {
	t.Helper()
	tx := begin(t, s)
	defer tx.Abort()
	var hashes []string
	h, err := tx.Append(opening(project, task))
	if err != nil {
		t.Fatalf("Append seq 0: %v", err)
	}
	hashes = append(hashes, h)
	for seq := 1; seq < n; seq++ {
		what := "draft-frozen"
		if seq%2 == 0 {
			what = "draft-reopened"
		}
		h, err = tx.Append(next(project, task, seq, h, what))
		if err != nil {
			t.Fatalf("Append seq %d: %v", seq, err)
		}
		hashes = append(hashes, h)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	return hashes
}

func TestReadRegistryNotInitialized(t *testing.T) {
	good := `{"format":1,"receipts":[],"releases":[],"tasks":[],"type":"registry"}`
	task := func(p, tk string) string {
		return `{"damaged":false,"entries":1,"head":"` + hashA + `","project":"` + p + `","task":"` + tk + `"}`
	}
	tests := []struct {
		name    string
		content string // "" leaves the file absent
	}{
		{"absent", ""},
		{"empty", " "},
		{"not JSON", "{"},
		{"another type", `{"format":1,"receipts":[],"releases":[],"tasks":[],"type":"layer"}`},
		{"an unknown field", `{"extra":0,"format":1,"receipts":[],"releases":[],"tasks":[],"type":"registry"}`},
		{"a missing field", `{"format":1,"receipts":[],"tasks":[],"type":"registry"}`},
		{"tasks out of order", `{"format":1,"receipts":[],"releases":[],"tasks":[` + task("b", "a") + `,` + task("a", "z") + `],"type":"registry"}`},
		{"a task listed twice", `{"format":1,"receipts":[],"releases":[],"tasks":[` + task("a", "a") + `,` + task("a", "a") + `],"type":"registry"}`},
		{"a task with no entries", `{"format":1,"receipts":[],"releases":[],"tasks":[{"damaged":false,"entries":0,"head":"` + hashA + `","project":"a","task":"b"}],"type":"registry"}`},
		{"a receipt that is not a hash", `{"format":1,"receipts":["x"],"releases":[],"tasks":[],"type":"registry"}`},
		{"a release listed twice", `{"format":1,"receipts":[],"releases":["` + hashA + `","` + hashA + `"],"tasks":[],"type":"registry"}`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir, s := newBareStore(t)
			if tc.content != "" {
				if err := os.WriteFile(filepath.Join(dir, "registry.json"), []byte(tc.content), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := ReadRegistry(s); !errors.Is(err, ErrNotInitialized) {
				t.Fatalf("ReadRegistry = %v; want ErrNotInitialized", err)
			}
			if tx, err := Begin(s, 0); !errors.Is(err, ErrNotInitialized) {
				if err == nil {
					tx.Abort()
				}
				t.Fatalf("Begin = %v; want ErrNotInitialized", err)
			}
			// Begin gave the lock back.
			unlock, err := s.Lock(0)
			if err != nil {
				t.Fatalf("Lock after a refused Begin: %v", err)
			}
			unlock()
		})
	}
	dir, s := newBareStore(t)
	if err := os.WriteFile(filepath.Join(dir, "registry.json"), []byte(good), 0o600); err != nil {
		t.Fatal(err)
	}
	if r, err := ReadRegistry(s); err != nil || len(r.Tasks) != 0 {
		t.Fatalf("ReadRegistry = %+v, %v", r, err)
	}
}

// A registry with 50,000 receipts reads within five seconds, also under
// the race detector while other packages are tested. A check of each hash
// against all earlier ones takes about 40 seconds here. A hash listed
// twice among them is still refused at the place of its second listing.
func TestRegistryWithManyReceipts(t *testing.T) {
	const n = 50000
	hashes := make([]string, n)
	for i := range hashes {
		hashes[i] = fmt.Sprintf("%064x", i)
	}
	data := format.Canonical(registryDocument(&Registry{Receipts: hashes}))
	begin := time.Now()
	r, err := parseRegistry(data)
	took := time.Since(begin)
	if err != nil {
		t.Fatalf("parseRegistry: %v", err)
	}
	if !slices.Equal(r.Receipts, hashes) || len(r.Tasks) != 0 || len(r.Releases) != 0 {
		t.Fatalf("the registry read back with %d receipts, %d tasks and %d releases", len(r.Receipts), len(r.Tasks), len(r.Releases))
	}
	t.Logf("a registry with %d receipts read in %v", n, took)
	if took > 5*time.Second {
		t.Fatalf("a registry with %d receipts took %v to read", n, took)
	}

	twice := slices.Clone(hashes)
	twice[n-1] = twice[0]
	_, err = parseRegistry(format.Canonical(registryDocument(&Registry{Receipts: twice})))
	var de *format.DocError
	if !errors.As(err, &de) || de.Rule != "S6" || de.Path != "receipts[49999]" || de.Detail != "a hash is listed once" {
		t.Fatalf("a receipt listed twice: %v; want S6 at receipts[49999]: a hash is listed once", err)
	}
}

func TestBeginWaitsForTheLock(t *testing.T) {
	dir, s := newLayerStore(t)
	other, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	tx := begin(t, s)
	if _, err := Begin(other, 0); !errors.Is(err, store.ErrLocked) {
		t.Fatalf("Begin while locked = %v; want ErrLocked", err)
	}
	tx.Abort()
	tx2, err := Begin(other, 0)
	if err != nil {
		t.Fatalf("Begin after Abort = %v", err)
	}
	tx2.Abort()
}

func TestCommitReplacesTheRegistry(t *testing.T) {
	dir, s := newLayerStore(t)
	hashes := appendChain(t, s, "billing", "limits", 3)
	r, err := ReadRegistry(s)
	if err != nil {
		t.Fatal(err)
	}
	want := TaskRecord{Project: "billing", Task: "limits", Head: hashes[2], Entries: 3}
	if len(r.Tasks) != 1 || r.Tasks[0] != want {
		t.Fatalf("Tasks = %+v; want %+v", r.Tasks, want)
	}
	wantText := `{"format":1,"receipts":[],"releases":[],"tasks":[{"damaged":false,"entries":3,"head":"` + hashes[2] + `","project":"billing","task":"limits"}],"type":"registry"}`
	if got := readRegistryFile(t, dir); string(got) != wantText {
		t.Errorf("registry.json = %s", got)
	}

	// More tasks keep the order of project, then task.
	appendChain(t, s, "billing", "a-first", 1)
	appendChain(t, s, "aaa", "zzz", 1)
	tx := begin(t, s)
	tx.AddReceipt(hashD)
	tx.AddReceipt(hashD)
	tx.AddRelease(hashC)
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	r, err = ReadRegistry(s)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, rec := range r.Tasks {
		names = append(names, rec.Project+"/"+rec.Task)
	}
	if !equalStrings(names, []string{"aaa/zzz", "billing/a-first", "billing/limits"}) {
		t.Errorf("tasks = %v", names)
	}
	if !equalStrings(r.Receipts, []string{hashD}) || !equalStrings(r.Releases, []string{hashC}) {
		t.Errorf("receipts %v, releases %v", r.Receipts, r.Releases)
	}
}

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestAbortLeavesTheRegistry(t *testing.T) {
	dir, s := newLayerStore(t)
	appendChain(t, s, "billing", "limits", 2)
	before := readRegistryFile(t, dir)
	tx := begin(t, s)
	rec, _ := tx.Task("billing", "limits")
	if _, err := tx.Append(next("billing", "limits", 2, rec.Head, "draft-reopened")); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Append(opening("billing", "other")); err != nil {
		t.Fatal(err)
	}
	tx.AddReceipt(hashA)
	tx.Abort()
	if after := readRegistryFile(t, dir); !bytes.Equal(before, after) {
		t.Errorf("registry.json changed after Abort:\n%s\n%s", before, after)
	}
	// The lock is free again, and Commit after Abort does nothing.
	if err := tx.Commit(); err == nil {
		t.Error("Commit after Abort gave no error")
	}
	tx2 := begin(t, s)
	tx2.Abort()
}

func TestAppendWithStaleHead(t *testing.T) {
	dir, s := newLayerStore(t)
	hashes := appendChain(t, s, "billing", "limits", 2)
	before := readRegistryFile(t, dir)
	objects := objectCount(t, dir)

	stale := []Entry{
		next("billing", "limits", 1, hashes[0], "draft-reopened"), // the seq and prev before the head
		next("billing", "limits", 2, hashes[0], "draft-reopened"), // the right seq, an old prev
		next("billing", "limits", 3, hashes[1], "draft-reopened"), // the right prev, a seq too far
		opening("billing", "limits"),                              // a new draft on a used name
		next("billing", "absent", 1, hashes[1], "draft-reopened"), // a task that does not exist
	}
	tx := begin(t, s)
	for i, e := range stale {
		if _, err := tx.Append(e); !errors.Is(err, ErrStale) {
			t.Errorf("stale entry %d: Append = %v; want ErrStale", i, err)
		}
	}
	if rec, _ := tx.Task("billing", "limits"); rec.Head != hashes[1] || rec.Entries != 2 {
		t.Errorf("the task changed in the transaction: %+v", rec)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if after := readRegistryFile(t, dir); !bytes.Equal(before, after) {
		t.Errorf("registry.json changed:\n%s\n%s", before, after)
	}
	if n := objectCount(t, dir); n != objects {
		t.Errorf("%d objects after the refused appends; want %d", n, objects)
	}
}

func TestAppendRefusesAnInvalidEntry(t *testing.T) {
	_, s := newLayerStore(t)
	tx := begin(t, s)
	defer tx.Abort()
	bad := opening("billing", "limits")
	bad.Scope = "not a hash"
	if _, err := tx.Append(bad); err == nil || errors.Is(err, ErrStale) {
		t.Fatalf("Append = %v; want a refusal of the entry", err)
	}
	if _, ok := tx.Task("billing", "limits"); ok {
		t.Error("the refused entry made a task")
	}
}

func TestEntriesGivesTheChain(t *testing.T) {
	_, s := newLayerStore(t)
	hashes := appendChain(t, s, "billing", "limits", 4)
	tx := begin(t, s)
	defer tx.Abort()
	es, err := tx.Entries("billing", "limits")
	if err != nil {
		t.Fatal(err)
	}
	if len(es) != 4 {
		t.Fatalf("%d entries; want 4", len(es))
	}
	for i, e := range es {
		if e.Seq != i || format.Hash(e.Document()) != hashes[i] {
			t.Errorf("entry %d: seq %d, hash %s; want %s", i, e.Seq, format.Hash(e.Document()), hashes[i])
		}
	}
	if _, err := tx.Entries("billing", "absent"); err == nil || errors.Is(err, ErrDamaged) {
		t.Errorf("Entries of an absent task = %v", err)
	}
}

// putEntries writes entries as objects without the checks of Append and
// gives their hashes.
func putEntries(t *testing.T, s *store.Store, es ...Entry) []string {
	t.Helper()
	tx := begin(t, s)
	defer tx.Abort()
	var hashes []string
	for _, e := range es {
		h, err := tx.Put(e.Document())
		if err != nil {
			t.Fatal(err)
		}
		hashes = append(hashes, h)
	}
	return hashes
}

// writeTask writes a registry that holds one task record.
func writeTask(t *testing.T, s *store.Store, rec TaskRecord) {
	t.Helper()
	unlock, err := s.Lock(0)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	r := &Registry{Tasks: []TaskRecord{rec}}
	if err := s.ReplaceRoot("registry.json", format.Canonical(registryDocument(r))); err != nil {
		t.Fatal(err)
	}
}

func TestEntriesFindsADamagedChain(t *testing.T) {
	const p, tk = "billing", "limits"
	tests := []struct {
		name  string
		build func(t *testing.T, dir string, s *store.Store) TaskRecord
	}{
		{"a missing entry", func(t *testing.T, dir string, s *store.Store) TaskRecord {
			hashes := appendChain(t, s, p, tk, 3)
			if err := os.Remove(objectPath(dir, hashes[1])); err != nil {
				t.Fatal(err)
			}
			return TaskRecord{Project: p, Task: tk, Head: hashes[2], Entries: 3}
		}},
		{"an entry that does not match its name", func(t *testing.T, dir string, s *store.Store) TaskRecord {
			hashes := appendChain(t, s, p, tk, 3)
			path := objectPath(dir, hashes[1])
			if err := os.Chmod(path, 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte("{}"), 0o600); err != nil {
				t.Fatal(err)
			}
			return TaskRecord{Project: p, Task: tk, Head: hashes[2], Entries: 3}
		}},
		{"a missing head", func(t *testing.T, dir string, s *store.Store) TaskRecord {
			appendChain(t, s, p, tk, 2)
			return TaskRecord{Project: p, Task: tk, Head: hashD, Entries: 2}
		}},
		{"a wrong prev", func(t *testing.T, dir string, s *store.Store) TaskRecord {
			// The entry with seq 2 names the entry with seq 0 as prev.
			hashes := appendChain(t, s, p, tk, 2)
			bad := putEntries(t, s, next(p, tk, 2, hashes[0], "draft-reopened"))
			return TaskRecord{Project: p, Task: tk, Head: bad[0], Entries: 3}
		}},
		{"a wrong seq", func(t *testing.T, dir string, s *store.Store) TaskRecord {
			hashes := appendChain(t, s, p, tk, 2)
			bad := putEntries(t, s, next(p, tk, 5, hashes[1], "draft-reopened"))
			return TaskRecord{Project: p, Task: tk, Head: bad[0], Entries: 3}
		}},
		{"another task's entry", func(t *testing.T, dir string, s *store.Store) TaskRecord {
			hashes := appendChain(t, s, p, tk, 2)
			bad := putEntries(t, s, next(p, "other", 2, hashes[1], "draft-reopened"))
			return TaskRecord{Project: p, Task: tk, Head: bad[0], Entries: 3}
		}},
		{"another project's first entry", func(t *testing.T, dir string, s *store.Store) TaskRecord {
			hashes := putEntries(t, s, opening("other", tk))
			bad := putEntries(t, s, next(p, tk, 1, hashes[0], "draft-reopened"))
			return TaskRecord{Project: p, Task: tk, Head: bad[0], Entries: 2}
		}},
		{"a count that is too large", func(t *testing.T, dir string, s *store.Store) TaskRecord {
			hashes := appendChain(t, s, p, tk, 3)
			return TaskRecord{Project: p, Task: tk, Head: hashes[2], Entries: 4}
		}},
		{"a count that is too small", func(t *testing.T, dir string, s *store.Store) TaskRecord {
			hashes := appendChain(t, s, p, tk, 3)
			return TaskRecord{Project: p, Task: tk, Head: hashes[2], Entries: 2}
		}},
		{"a head that is not an entry", func(t *testing.T, dir string, s *store.Store) TaskRecord {
			tx := begin(t, s)
			h, err := tx.Put(format.MustRecord(format.Field{Key: "format", Value: format.MustInt(1)}))
			tx.Abort()
			if err != nil {
				t.Fatal(err)
			}
			return TaskRecord{Project: p, Task: tk, Head: h, Entries: 1}
		}},
		{"an entry that is not canonical text", func(t *testing.T, dir string, s *store.Store) TaskRecord {
			unlock, err := s.Lock(0)
			if err != nil {
				t.Fatal(err)
			}
			defer unlock()
			text := append(format.Canonical(opening(p, tk).Document()), ' ')
			h, err := s.Put(text)
			if err != nil {
				t.Fatal(err)
			}
			return TaskRecord{Project: p, Task: tk, Head: h, Entries: 1}
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir, s := newLayerStore(t)
			rec := tc.build(t, dir, s)
			writeTask(t, s, rec)
			tx := begin(t, s)
			if _, err := tx.Entries(p, tk); !errors.Is(err, ErrDamaged) {
				tx.Abort()
				t.Fatalf("Entries = %v; want ErrDamaged", err)
			}
			if got, _ := tx.Task(p, tk); !got.Damaged {
				t.Error("Entries did not mark the task damaged")
			}
			if err := tx.Commit(); err != nil {
				t.Fatal(err)
			}
			r, err := ReadRegistry(s)
			if err != nil {
				t.Fatal(err)
			}
			if !r.Tasks[0].Damaged {
				t.Error("the committed registry does not mark the task damaged")
			}
		})
	}
}

func TestDamagedTaskStaysDamaged(t *testing.T) {
	_, s := newLayerStore(t)
	hashes := appendChain(t, s, "billing", "limits", 2)

	tx := begin(t, s)
	tx.MarkDamaged("billing", "limits")
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}

	// The chain itself is intact, but the task stays damaged.
	tx = begin(t, s)
	defer tx.Abort()
	rec, ok := tx.Task("billing", "limits")
	if !ok || !rec.Damaged {
		t.Fatalf("Task = %+v, %v; want a damaged task", rec, ok)
	}
	if _, err := tx.Entries("billing", "limits"); !errors.Is(err, ErrDamaged) {
		t.Errorf("Entries = %v; want ErrDamaged", err)
	}
	if _, err := tx.Append(next("billing", "limits", 2, hashes[1], "draft-reopened")); !errors.Is(err, ErrDamaged) {
		t.Errorf("Append = %v; want ErrDamaged", err)
	}
	if _, err := tx.Append(opening("billing", "limits")); err == nil {
		t.Error("a damaged name was opened again")
	}
}

func TestTransactionAfterCommit(t *testing.T) {
	_, s := newLayerStore(t)
	tx := begin(t, s)
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err == nil {
		t.Error("a second Commit gave no error")
	}
	if _, err := tx.Append(opening("billing", "limits")); err == nil {
		t.Error("Append after Commit gave no error")
	}
	if _, err := tx.Put(format.Null()); err == nil {
		t.Error("Put after Commit gave no error")
	}
	tx.Abort()
	tx2 := begin(t, s)
	tx2.Abort()
}
