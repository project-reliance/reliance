package layer

import (
	"bytes"
	"errors"
	"fmt"
	"slices"
	"time"

	"reliance/internal/format"
	"reliance/internal/store"
)

var (
	// ErrStale is the refusal of an append whose seq and prev do not
	// follow the head that the registry holds: "stale state".
	ErrStale = errors.New("stale state")

	// ErrDamaged is given for a task whose chain fails its check, and for
	// every later use of it: "task damaged".
	ErrDamaged = errors.New("task damaged")
)

// errTxDone is given for any use of a transaction after Commit or Abort.
var errTxDone = errors.New("the transaction has ended")

// TaskRecord is the record of one task in the registry.
type TaskRecord struct {
	Project, Task, Head string
	Entries             int
	Damaged             bool
}

// Registry is the content of registry.json (section 20.3).
type Registry struct {
	Tasks              []TaskRecord // ascending project, then task
	Receipts, Releases []string
}

// before reports whether the task a comes before b: by project, then task.
func before(a, b TaskRecord) bool {
	if a.Project != b.Project {
		return a.Project < b.Project
	}
	return a.Task < b.Task
}

// registryDocument gives the registry document of r.
func registryDocument(r *Registry) format.Value {
	tasks := make([]format.Value, len(r.Tasks))
	for i, rec := range r.Tasks {
		tasks[i] = format.MustRecord(
			field("project", text(rec.Project)),
			field("task", text(rec.Task)),
			field("head", text(rec.Head)),
			field("entries", number(int64(rec.Entries))),
			field("damaged", format.Bool(rec.Damaged)),
		)
	}
	return document("registry",
		field("tasks", format.List(tasks)),
		field("receipts", hashList(r.Receipts)),
		field("releases", hashList(r.Releases)),
	)
}

func hashList(hashes []string) format.Value {
	items := make([]format.Value, len(hashes))
	for i, h := range hashes {
		items[i] = text(h)
	}
	return format.List(items)
}

// parseRegistry reads a registry document. Tasks must be in ascending
// order, each once, with at least one entry; every receipt and release is
// listed once.
func parseRegistry(data []byte) (*Registry, error) {
	v, err := format.Decode(data, format.DefaultLimits())
	if err != nil {
		return nil, err
	}
	f, err := format.ReadDocument(v, "registry", "tasks", "receipts", "releases")
	if err != nil {
		return nil, err
	}
	items, err := f.List("tasks")
	if err != nil {
		return nil, err
	}
	r := &Registry{Tasks: make([]TaskRecord, 0, len(items))}
	for i, item := range items {
		path := fmt.Sprintf("tasks[%d]", i)
		tf, err := format.ReadRecord(item, path, "project", "task", "head", "entries", "damaged")
		if err != nil {
			return nil, err
		}
		var rec TaskRecord
		if rec.Project, err = readLayerName(tf, "project"); err != nil {
			return nil, err
		}
		if rec.Task, err = readLayerName(tf, "task"); err != nil {
			return nil, err
		}
		if rec.Head, err = tf.Hash("head"); err != nil {
			return nil, err
		}
		if rec.Entries, err = tf.Count("entries"); err != nil {
			return nil, err
		}
		if rec.Entries < 1 {
			return nil, badField(tf.Path("entries"), "a task has at least one entry")
		}
		damaged, ok := tf.Value("damaged").AsBool()
		if !ok {
			return nil, badField(tf.Path("damaged"), "damaged is true or false")
		}
		rec.Damaged = damaged
		if i > 0 && !before(r.Tasks[i-1], rec) {
			return nil, badField(path, "tasks are in ascending order of project, then task, each once")
		}
		r.Tasks = append(r.Tasks, rec)
	}
	if r.Receipts, err = readHashSet(f, "receipts"); err != nil {
		return nil, err
	}
	if r.Releases, err = readHashSet(f, "releases"); err != nil {
		return nil, err
	}
	return r, nil
}

// readHashSet reads a list of hashes in which each is listed once. The
// hashes seen so far are kept in a map, so the time of a read grows with
// the length of the list, not with its square: the registry is read under
// the store lock for every transaction.
func readHashSet(f *format.Fields, name string) ([]string, error) {
	items, err := f.List(name)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(items))
	seen := make(map[string]bool, len(items))
	for i, item := range items {
		h, ok := item.AsString()
		if !ok || !format.IsHash(h) {
			return nil, badField(fmt.Sprintf("%s[%d]", f.Path(name), i), "a hash is expected")
		}
		if seen[h] {
			return nil, badField(fmt.Sprintf("%s[%d]", f.Path(name), i), "a hash is listed once")
		}
		seen[h] = true
		out = append(out, h)
	}
	return out, nil
}

// ReadRegistry reads registry.json. A file that is absent or does not
// read gives ErrNotInitialized.
func ReadRegistry(s *store.Store) (*Registry, error) {
	data, err := s.ReadRoot("registry.json")
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrNotInitialized, err)
	}
	r, err := parseRegistry(data)
	if err != nil {
		return nil, fmt.Errorf("%w: registry.json: %v", ErrNotInitialized, err)
	}
	return r, nil
}

// Tx is one transaction of section 20.3: it takes the store lock, reads the
// registry once, and on Commit writes the registry and releases the lock.
//
// Every change goes into a copy of the registry in memory. Objects are
// written at once, but no committed registry reaches them before Commit,
// so they are ignored when the transaction does not commit.
type Tx struct {
	s      *store.Store
	unlock func() error
	reg    *Registry
	done   bool
}

// Begin takes the store lock, waiting up to wait, and reads the registry.
// When the registry does not read, it gives the lock back and the error
// wraps ErrNotInitialized.
func Begin(s *store.Store, wait time.Duration) (*Tx, error) {
	unlock, err := s.Lock(wait)
	if err != nil {
		return nil, err
	}
	reg, err := ReadRegistry(s)
	if err != nil {
		unlock()
		return nil, err
	}
	return &Tx{s: s, unlock: unlock, reg: reg}, nil
}

// Registry gives the registry of the transaction, with its changes so
// far. The caller must not change it.
func (tx *Tx) Registry() *Registry { return tx.reg }

// find gives the position of the task in the registry, and whether it is
// there. When it is not, the position is where it belongs.
func (tx *Tx) find(project, task string) (int, bool) {
	key := TaskRecord{Project: project, Task: task}
	i, _ := slices.BinarySearchFunc(tx.reg.Tasks, key, func(a, b TaskRecord) int {
		switch {
		case before(a, b):
			return -1
		case before(b, a):
			return 1
		}
		return 0
	})
	ok := i < len(tx.reg.Tasks) && tx.reg.Tasks[i].Project == project && tx.reg.Tasks[i].Task == task
	return i, ok
}

// Task gives the record of a task.
func (tx *Tx) Task(project, task string) (TaskRecord, bool) {
	i, ok := tx.find(project, task)
	if !ok {
		return TaskRecord{}, false
	}
	return tx.reg.Tasks[i], true
}

// Entries checks the chain of a task from its head back to seq 0 and gives
// its entries in seq order. Every entry must be there and match its name,
// be the canonical text of an entry of this task, and link up by seq and
// prev; the count must equal the record. A task that fails is marked
// damaged in the transaction, and the error wraps ErrDamaged. A task that
// is damaged already gives ErrDamaged without a check.
//
// The hash of each entry is the hash of its Document.
func (tx *Tx) Entries(project, task string) ([]Entry, error) {
	if tx.done {
		return nil, errTxDone
	}
	rec, ok := tx.Task(project, task)
	if !ok {
		return nil, fmt.Errorf("the task %s/%s is not in the registry", project, task)
	}
	if rec.Damaged {
		return nil, fmt.Errorf("%w: %s/%s", ErrDamaged, project, task)
	}
	entries, err := tx.walk(rec)
	if errors.Is(err, ErrDamaged) {
		tx.MarkDamaged(project, task)
	}
	return entries, err
}

// walk reads the chain of rec. A failure of the chain wraps ErrDamaged;
// any other error is a machine failure.
func (tx *Tx) walk(rec TaskRecord) ([]Entry, error) {
	damaged := func(seq int, why string) error {
		return fmt.Errorf("%w: %s/%s at seq %d: %s", ErrDamaged, rec.Project, rec.Task, seq, why)
	}
	// The entries are gathered from the head down and turned around at
	// the end, so a count in the registry never sizes memory by itself.
	var entries []Entry
	h := rec.Head
	for seq := rec.Entries - 1; seq >= 0; seq-- {
		data, err := tx.s.Get(h)
		if errors.Is(err, store.ErrEvidenceMissing) {
			return nil, damaged(seq, err.Error())
		}
		if err != nil {
			return nil, err
		}
		v, err := format.Decode(data, format.DefaultLimits())
		if err != nil {
			return nil, damaged(seq, err.Error())
		}
		if !bytes.Equal(format.Canonical(v), data) {
			return nil, damaged(seq, "the entry is not canonical text")
		}
		e, err := ParseEntry(v)
		switch {
		case err != nil:
			return nil, damaged(seq, err.Error())
		case e.Project != rec.Project || e.Task != rec.Task:
			return nil, damaged(seq, "the entry belongs to another task")
		case e.Seq != seq:
			return nil, damaged(seq, fmt.Sprintf("the entry has seq %d", e.Seq))
		case !format.Equal(e.Document(), v):
			return nil, damaged(seq, "the entry does not read back to its own text")
		}
		entries = append(entries, e)
		h = e.Prev
	}
	slices.Reverse(entries)
	return entries, nil
}

// Append adds an entry to its task. Its seq and prev must follow the head
// in the transaction: seq 0 with no prev opens a task whose name was never
// used, and any other entry follows the head of a task that exists. Any
// other entry is refused with ErrStale, and nothing is written. An entry
// of a damaged task is refused with ErrDamaged. An entry that ParseEntry
// would refuse is refused too.
func (tx *Tx) Append(e Entry) (hash string, err error) {
	if tx.done {
		return "", errTxDone
	}
	doc := e.Document()
	if _, err := ParseEntry(doc); err != nil {
		return "", fmt.Errorf("the entry is not valid: %w", err)
	}
	i, exists := tx.find(e.Project, e.Task)
	switch {
	case exists && tx.reg.Tasks[i].Damaged:
		return "", fmt.Errorf("%w: %s/%s", ErrDamaged, e.Project, e.Task)
	case exists && (e.Seq != tx.reg.Tasks[i].Entries || e.Prev != tx.reg.Tasks[i].Head):
		return "", fmt.Errorf("%w: the head of %s/%s is seq %d", ErrStale, e.Project, e.Task, tx.reg.Tasks[i].Entries-1)
	case !exists && e.Seq != 0:
		return "", fmt.Errorf("%w: %s/%s does not exist", ErrStale, e.Project, e.Task)
	}
	hash, err = tx.s.Put(format.Canonical(doc))
	if err != nil {
		return "", err
	}
	if exists {
		tx.reg.Tasks[i].Head = hash
		tx.reg.Tasks[i].Entries++
	} else {
		rec := TaskRecord{Project: e.Project, Task: e.Task, Head: hash, Entries: 1}
		tx.reg.Tasks = slices.Insert(tx.reg.Tasks, i, rec)
	}
	return hash, nil
}

// Put writes any other document as an object and gives its hash.
func (tx *Tx) Put(doc format.Value) (hash string, err error) {
	if tx.done {
		return "", errTxDone
	}
	return tx.s.Put(format.Canonical(doc))
}

// AddReceipt lists a receipt in the registry, once.
func (tx *Tx) AddReceipt(hash string) {
	if !tx.done && !slices.Contains(tx.reg.Receipts, hash) {
		tx.reg.Receipts = append(tx.reg.Receipts, hash)
	}
}

// AddRelease lists a release in the registry, once.
func (tx *Tx) AddRelease(hash string) {
	if !tx.done && !slices.Contains(tx.reg.Releases, hash) {
		tx.reg.Releases = append(tx.reg.Releases, hash)
	}
}

// MarkDamaged marks a task damaged. A damaged task stays damaged.
func (tx *Tx) MarkDamaged(project, task string) {
	if i, ok := tx.find(project, task); ok && !tx.done {
		tx.reg.Tasks[i].Damaged = true
	}
}

// Commit writes the registry and gives the lock back. The rename of the
// new registry over the old one is the point of commit: an error before it
// commits nothing. An error after it, when the store directory is flushed,
// can leave the new registry in place; the caller reads the state again
// before it retries. The transaction ends either way.
func (tx *Tx) Commit() error {
	if tx.done {
		return errTxDone
	}
	tx.done = true
	err := tx.s.ReplaceRoot("registry.json", format.Canonical(registryDocument(tx.reg)))
	// The lock ends with its open file in any case. A failure to give it
	// back after the registry was replaced is not reported, because the
	// caller would take it for a change that did not commit.
	tx.unlock()
	return err
}

// Abort ends the transaction without writing the registry and gives the
// lock back. It does nothing after Commit or Abort.
func (tx *Tx) Abort() {
	if tx.done {
		return
	}
	tx.done = true
	tx.unlock()
}
