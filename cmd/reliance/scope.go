package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"
	"sync"
	"time"

	"reliance/internal/build"
	"reliance/internal/dialect"
	"reliance/internal/format"
	"reliance/internal/profile"
	"reliance/internal/scope"
	"reliance/internal/store"
	"reliance/internal/worker"
)

// lockWait is how long a command tries to take the lock of the store
// (docs/interface.md section 2.4).
const lockWait = 10 * time.Second

// The numbers of scope list (section 9.4).
const (
	maxFrom       = 9007199254740991
	maxCount      = 1000
	defaultCount  = 100
	maxPageValues = 1048576 // the most bytes of the values of one page
)

func runScopeBuild(args []string, stdout, stderr io.Writer) int {
	const command = "scope build"
	opts, ok := parseOptions(args, "--store", "--source", "--module", "--profile")
	if !ok {
		return usageProblem(stdout, stderr, command)
	}
	dir, hasDir := opts["--store"]
	sourcePath, hasSource := opts["--source"]
	if !hasDir || !hasSource {
		return usageProblem(stdout, stderr, command)
	}
	// An option that takes a file takes one path, and an empty path is a
	// wrong command line.
	for _, name := range []string{"--source", "--module", "--profile"} {
		if path, given := opts[name]; given && path == "" {
			return usageProblem(stdout, stderr, command)
		}
	}
	clean, ok := store.CleanPath(dir)
	if !ok {
		return emitProblem(stdout, stderr, command, errEmptyStorePath)
	}

	// Step 1: the test of section 2.2.
	s, err := store.Open(clean)
	if err != nil {
		return emitProblem(stdout, stderr, command, err)
	}
	defer s.Close()

	// Step 2: the profile.
	profilePath, hasProfile := opts["--profile"]
	p, err := commandProfile(profilePath, hasProfile)
	if err != nil {
		return emitProblem(stdout, stderr, command, err)
	}

	// Step 3: the scope source.
	data, err := readInput(sourcePath, format.DefaultLimits().MaxBytes)
	if err != nil {
		return emitProblem(stdout, stderr, command, inputFailure("--source", err))
	}
	v, err := format.Decode(data, format.DefaultLimits())
	if err != nil {
		return emitProblem(stdout, stderr, command, notValid("--source", err))
	}
	src, err := build.ParseSource(v)
	if err != nil {
		return emitProblem(stdout, stderr, command, notValid("--source", err))
	}

	// Step 4: the module, given exactly when the source names a filter.
	modulePath, hasModule := opts["--module"]
	if hasModule != (src.Filter() != "") {
		return emitProblem(stdout, stderr, command, &failure{record: problem("module mismatch"), status: exitInput,
			detail: "--module is given exactly when the scope source names a filter"})
	}
	var module []byte
	if hasModule {
		module, err = readInput(modulePath, p.SourceBytes())
		if errors.Is(err, errOverLimit) {
			return emitProblem(stdout, stderr, command, loadFailure("--module",
				&dialect.LoadError{Step: "size", Message: "the source has more bytes than the limit"}))
		}
		if err != nil {
			return emitProblem(stdout, stderr, command, inputFailure("--module", err))
		}
	}

	// Steps 5 to 9. No lock is held while workers run.
	res, prob, err := build.Build(context.Background(), build.Inputs{
		Source:  src,
		Module:  module,
		Profile: p,
		Gate:    build.Gate{Version: gateVersion, Revision: shownRevision(revision)},
		Start:   scopeWorkers(p, stderr),
	})
	if err != nil {
		say(stderr, "reliance "+command+": a fault inside the program: "+err.Error())
		return emit(stdout, stderr, problem("gate fault"), exitFault)
	}
	if prob != nil {
		return emitProblem(stdout, stderr, command, buildFailure(prob))
	}

	// The whole record is prepared before anything is stored.
	record := format.MustRecord(
		format.Field{Key: "base", Value: format.MustInt(int64(res.Base))},
		format.Field{Key: "build", Value: format.MustString(res.RecordHash)},
		format.Field{Key: "cases", Value: format.MustInt(int64(res.Cases))},
		format.Field{Key: "filtered", Value: format.Bool(res.Filtered)},
		format.Field{Key: "outcomes", Value: format.MustInt(int64(res.Outcomes))},
		format.Field{Key: "scope", Value: format.MustString(res.ScopeHash)},
	)

	// Step 10: the objects, under the lock, in the order of section 9.3.
	if err := storeBuild(s, res, module); err != nil {
		return emitProblem(stdout, stderr, command, err)
	}
	// Step 11.
	return emit(stdout, stderr, record, exitDone)
}

// storeBuild takes the lock and writes the objects of a build, each
// flushed: the scope source, the module if there is one, the profile, the
// scope document, and last the build record. An object that is there
// already is read and tested, and used only when it passes.
func storeBuild(s *store.Store, res *build.Result, module []byte) error {
	unlock, err := s.Lock(lockWait)
	if err != nil {
		return err
	}
	objects := [][]byte{res.Source}
	if module != nil {
		objects = append(objects, module)
	}
	objects = append(objects, res.Profile, res.Scope, res.Record)
	for _, object := range objects {
		if _, err := s.Put(object); err != nil {
			unlock()
			return err
		}
	}
	return unlock()
}

// buildFailure gives the record and exit status of a build that gave no
// scope (section 9.1).
func buildFailure(prob *build.Problem) error {
	at := format.Null()
	if prob.At >= 0 {
		at = format.MustInt(int64(prob.At))
	}
	field := func(key string, v format.Value) format.Field { return format.Field{Key: key, Value: v} }
	switch prob.Problem {
	case build.CannotBuild:
		return &failure{record: format.MustRecord(field("at", at), field("problem", format.MustString(build.CannotBuild)),
			field("reason", textValue(prob.Reason))), status: exitInput, detail: "the scope cannot be built: " + prob.Reason}
	case build.DoesNotLoad:
		if prob.Load != nil {
			return loadFailure("--module", prob.Load)
		}
	case build.NoResult:
		return &failure{record: format.MustRecord(field("at", at), field("problem", format.MustString(build.NoResult))),
			status: exitMachine, detail: "a call that the build needed had no result"}
	case build.TimeUp, build.Unavailable:
		return &failure{record: problem(prob.Problem), status: exitMachine, detail: prob.Problem}
	}
	return &failure{record: problem("gate fault"), status: exitFault, detail: "the build gave a problem that is not known"}
}

// loadFailure gives the record of a source that does not load. The message
// is escaped and cut already.
func loadFailure(option string, lerr *dialect.LoadError) error {
	place := func(n int) format.Value {
		if lerr.Line <= 0 {
			return format.Null()
		}
		return format.MustInt(int64(n))
	}
	field := func(key string, v format.Value) format.Field { return format.Field{Key: key, Value: v} }
	return &failure{record: format.MustRecord(
		field("column", place(lerr.Column)),
		field("line", place(lerr.Line)),
		field("message", textValue(lerr.Message)),
		field("option", format.MustString(option)),
		field("problem", format.MustString(build.DoesNotLoad)),
		field("step", textValue(lerr.Step)),
	), status: exitInput, detail: "the file of " + option + ": " + lerr.Error()}
}

// scopeWorkers gives the way to start the workers of a scope module under
// the profile. When a worker is stopped, what it wrote to its standard
// error is shown on the standard error of the gate.
func scopeWorkers(p *profile.Profile, stderr io.Writer) build.Start {
	lim := worker.Limits{Steps: p.Steps(), ValueBytes: p.ValueBytes(), WorkerBytes: p.WorkerBytes(), CallTime: p.CallTime()}
	var mu sync.Mutex // one line at a time on standard error
	return func(ctx context.Context) (build.Worker, error) {
		w, err := worker.Start(ctx, worker.RoleScopeModule, lim)
		if err != nil {
			return nil, err
		}
		return &shownWorker{Worker: w, mu: &mu, stderr: stderr}, nil
	}
}

// shownWorker is a worker whose standard error is shown when it is stopped.
type shownWorker struct {
	*worker.Worker
	mu     *sync.Mutex
	stderr io.Writer
	once   sync.Once
}

func (w *shownWorker) Stop() {
	w.Worker.Stop()
	w.once.Do(func() {
		if text := w.Stderr(); len(text) > 0 {
			w.mu.Lock()
			say(w.stderr, "reliance scope build: a worker wrote: "+string(text))
			w.mu.Unlock()
		}
	})
}

func runScopeList(args []string, stdout, stderr io.Writer) int {
	const command = "scope list"
	opts, ok := parseOptions(args, "--store", "--scope", "--part", "--from", "--count")
	if !ok {
		return usageProblem(stdout, stderr, command)
	}
	dir, hasDir := opts["--store"]
	hash, hasScope := opts["--scope"]
	part, hasPart := opts["--part"]
	if !hasDir || !hasScope || !hasPart || !format.IsHash(hash) || (part != "cases" && part != "base" && part != "outcomes") {
		return usageProblem(stdout, stderr, command)
	}
	from, count := 0, defaultCount
	if text, given := opts["--from"]; given {
		if from, ok = parseWhole(text, 0, maxFrom); !ok {
			return usageProblem(stdout, stderr, command)
		}
	}
	if text, given := opts["--count"]; given {
		if count, ok = parseWhole(text, 1, maxCount); !ok {
			return usageProblem(stdout, stderr, command)
		}
	}
	clean, ok := store.CleanPath(dir)
	if !ok {
		return emitProblem(stdout, stderr, command, errEmptyStorePath)
	}
	s, err := store.Open(clean)
	if err != nil {
		return emitProblem(stdout, stderr, command, err)
	}
	defer s.Close()

	data, err := s.Get(hash)
	if errors.Is(err, store.ErrUnknownObject) {
		return emitProblem(stdout, stderr, command, &failure{record: withOption("unknown object", "--scope"), status: exitInput,
			detail: "no object in the store has the name " + hash})
	}
	if err != nil {
		return emitProblem(stdout, stderr, command, err)
	}
	l, err := readScope(data, part)
	if err != nil {
		return emitProblem(stdout, stderr, command, &failure{record: withOption("wrong kind of object", "--scope"), status: exitInput,
			detail: "the object is not a scope of kind function: " + err.Error()})
	}
	if from > l.total {
		return emitProblem(stdout, stderr, command, &failure{record: problem("out of range"), status: exitInput,
			detail: fmt.Sprintf("--from is larger than the %d items", l.total)})
	}

	// The longest run of items from position from, with at most count
	// items and values of at most maxPageValues bytes together. The first
	// item is there also when it alone is over.
	var items []format.Value
	sum := 0
	for pos := from; pos < l.total && len(items) < count; pos++ {
		v := l.value(pos)
		size := len(format.Canonical(v))
		if len(items) > 0 && sum+size > maxPageValues {
			break
		}
		sum += size
		items = append(items, format.MustRecord(append(l.fields(pos), format.Field{Key: "value", Value: v})...))
	}
	next := format.Null()
	if end := from + len(items); end < l.total {
		next = format.MustInt(int64(end))
	}
	return emit(stdout, stderr, format.MustRecord(
		format.Field{Key: "from", Value: format.MustInt(int64(from))},
		format.Field{Key: "items", Value: format.List(items)},
		format.Field{Key: "next", Value: next},
		format.Field{Key: "part", Value: format.MustString(part)},
		format.Field{Key: "scope", Value: format.MustString(hash)},
		format.Field{Key: "total", Value: format.MustInt(int64(l.total))},
	), exitDone)
}

// parseWhole reads a whole number from lo to hi in decimal digits, with no
// sign and no leading zero.
func parseWhole(s string, lo, hi int) (int, bool) {
	if s == "" || len(s) > len(strconv.Itoa(hi)) || (s[0] == '0' && s != "0") {
		return 0, false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < lo || n > hi {
		return 0, false
	}
	return n, true
}

// listing is one part of a scope as scope list lists it.
type listing struct {
	total  int
	value  func(pos int) format.Value
	fields func(pos int) []format.Field // the fields of an item other than value
}

// readScope reads an object as a scope document of kind function, under
// the default limits of the format document, and gives the listing of the
// part. The object must be the canonical text of the document. The depth of
// 32 is not tested here: it is a rule for building a scope and for running
// code.
func readScope(data []byte, part string) (*listing, error) {
	v, err := format.Decode(data, format.DefaultLimits())
	if err != nil {
		return nil, err
	}
	if !bytes.Equal(format.Canonical(v), data) {
		return nil, errors.New("the object is not the canonical text of its document")
	}
	sc, err := scope.ParseFunction(v, scope.DefaultSizes())
	if err != nil {
		return nil, err
	}
	number := func(n int) format.Value { return format.MustInt(int64(n)) }
	if part == "outcomes" {
		return &listing{
			total:  sc.Outcomes(),
			value:  func(j int) format.Value { return sc.OutcomeScope().At(uint64(j)) },
			fields: func(j int) []format.Field { return []format.Field{{Key: "index", Value: number(j)}} },
		}, nil
	}
	inputsValue, _ := v.Get("inputs")
	inputs, err := scope.Parse(inputsValue, "inputs")
	if err != nil {
		return nil, err
	}
	base, over := inputs.Count(uint64(scope.DefaultSizes().MaxCases))
	if over {
		return nil, errors.New("the inputs have more values than the case limit")
	}
	// The base input of each case, and the case of each base input or -1.
	kept := make([]int, 0, sc.Cases())
	caseOf := make([]int, base)
	filter, _ := v.Get("filter")
	bits, hasFilter := filter.AsString()
	for i := range caseOf {
		caseOf[i] = -1
		if !hasFilter || bits[i] == '1' {
			caseOf[i] = len(kept)
			kept = append(kept, i)
		}
	}
	if part == "cases" {
		return &listing{
			total: len(kept),
			value: func(k int) format.Value { return inputs.At(uint64(kept[k])) },
			fields: func(k int) []format.Field {
				return []format.Field{{Key: "base", Value: number(kept[k])}, {Key: "case", Value: number(k)}}
			},
		}, nil
	}
	return &listing{
		total: int(base),
		value: func(i int) format.Value { return inputs.At(uint64(i)) },
		fields: func(i int) []format.Field {
			c := format.Null()
			if caseOf[i] >= 0 {
				c = number(caseOf[i])
			}
			return []format.Field{{Key: "base", Value: number(i)}, {Key: "case", Value: c}}
		},
	}, nil
}
