package main

import (
	"io"

	"reliance/internal/format"
	"reliance/internal/store"
)

// maxListedFaults is the most faults that the record of store check lists.
const maxListedFaults = 1000

func runStoreInit(args []string, stdout, stderr io.Writer) int {
	opts, ok := parseOptions(args, "--store", "--kind")
	if !ok {
		return usageProblem(stdout, stderr, "store init")
	}
	dir, hasDir := opts["--store"]
	kind, hasKind := opts["--kind"]
	if !hasDir || !hasKind || (kind != string(store.Experiment) && kind != string(store.Operator)) {
		return usageProblem(stdout, stderr, "store init")
	}
	clean, ok := store.CleanPath(dir)
	if !ok {
		return emitProblem(stdout, stderr, "store init", errEmptyStorePath)
	}
	now := clock()
	if err := store.Init(clean, store.Kind(kind), now); err != nil {
		return emitProblem(stdout, stderr, "store init", err)
	}
	return emit(stdout, stderr, format.MustRecord(
		format.Field{Key: "created", Value: format.MustString(store.FormatTime(now))},
		format.Field{Key: "kind", Value: format.MustString(kind)},
	), exitDone)
}

func runStoreCheck(args []string, stdout, stderr io.Writer) int {
	opts, ok := parseOptions(args, "--store")
	if !ok {
		return usageProblem(stdout, stderr, "store check")
	}
	dir, hasDir := opts["--store"]
	if !hasDir {
		return usageProblem(stdout, stderr, "store check")
	}
	clean, ok := store.CleanPath(dir)
	if !ok {
		return emitProblem(stdout, stderr, "store check", errEmptyStorePath)
	}
	s, err := store.Open(clean)
	if err != nil {
		return emitProblem(stdout, stderr, "store check", err)
	}
	defer s.Close()
	report, err := s.Check()
	if err != nil {
		return emitProblem(stdout, stderr, "store check", err)
	}
	return emitReport(stdout, stderr, report)
}

// emitReport writes the record of docs/interface.md section 3.3.
func emitReport(stdout, stderr io.Writer, report store.Report) int {
	listed := report.Faults[:min(len(report.Faults), maxListedFaults)]
	faults := make([]format.Value, len(listed))
	for i, f := range listed {
		faults[i] = format.MustRecord(
			format.Field{Key: "reason", Value: format.MustString(f.Reason)},
			format.Field{Key: "where", Value: textValue(f.Where)},
		)
	}
	fields := []format.Field{
		{Key: "fault_count", Value: format.MustInt(int64(len(report.Faults)))},
		{Key: "faults", Value: format.List(faults)},
		{Key: "objects", Value: format.MustInt(int64(report.Objects))},
	}
	status := exitDone
	if len(report.Faults) > 0 {
		say(stderr, "reliance store check: the store has faults")
		fields = append(fields, format.Field{Key: "problem", Value: format.MustString("store has faults")})
		status = exitStore
	}
	return emit(stdout, stderr, format.MustRecord(fields...), status)
}
