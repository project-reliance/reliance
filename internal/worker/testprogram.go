//go:build reliance_test_worker

package worker

import "reliance/internal/format"

// A program built with the tag reliance_test_worker is a test program. Its
// child takes the argument that selects trap and answers the test request.
// The program of the gate is never built with this tag.
func init() {
	testProgram = true
	answerProbe = probe
}

// probe runs the probes on this thread, on the two threads from before the
// restriction, and on new threads. It gives a list with one record for
// each thread: where the thread comes from and the error number of each
// probe, in the order of probeChecks.
func probe(parent int, before [2]*thread) format.Value {
	checks := probeChecks(parent)
	all := func() format.Value {
		errnos := make([]format.Value, len(checks))
		for i, c := range checks {
			errnos[i] = number(int64(c.run()))
		}
		return format.List(errnos)
	}
	result := func(where string, errnos format.Value) format.Value {
		return format.MustRecord(field("errors", errnos), field("thread", format.MustString(where)))
	}
	items := []format.Value{result("this", all())}
	for _, t := range before {
		var errnos format.Value
		t.run(func() { errnos = all() })
		items = append(items, result("before", errnos))
	}
	for _, errnos := range onNewThreads(all) {
		items = append(items, result("new", errnos))
	}
	return format.List(items)
}
