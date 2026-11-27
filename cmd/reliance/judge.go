package main

import (
	"io"
	"strconv"

	"reliance/internal/format"
	"reliance/internal/judge"
	"reliance/internal/scope"
)

// The eight limit options of section 11.1 of docs/format.md, each with its
// largest value and the place in the options that it sets. The depth limit
// is capped, because a deeper value could overflow the stack.
var limitOptions = []struct {
	name    string
	largest int
	set     func(*judge.Options, int)
}{
	{"--max-bytes", format.MaxInt, func(o *judge.Options, n int) { o.Limits.MaxBytes = n }},
	{"--max-depth", format.LargestDepth, func(o *judge.Options, n int) { o.Limits.MaxDepth = n }},
	{"--max-elements", format.MaxInt, func(o *judge.Options, n int) { o.Limits.MaxElements = n }},
	{"--max-value-bytes", format.MaxInt, func(o *judge.Options, n int) { o.Sizes.MaxValueBytes = n }},
	{"--max-cases", format.MaxInt, func(o *judge.Options, n int) { o.Sizes.MaxCases = n }},
	{"--max-pairs", format.MaxInt, func(o *judge.Options, n int) { o.Sizes.MaxPairs = n }},
	{"--max-monitor-states", format.MaxInt, func(o *judge.Options, n int) { o.Sizes.MaxMonitorStates = n }},
	{"--max-combinations", format.MaxInt, func(o *judge.Options, n int) { o.Sizes.MaxCombinations = n }},
}

func runJudge(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	names := []string{"--scope", "--tables", "--coverage"}
	for _, l := range limitOptions {
		names = append(names, l.name)
	}
	opts, ok := parseOptions(args, names...)
	if !ok {
		return usageProblem(stdout, stderr, "judge")
	}
	for _, required := range names[:3] {
		if _, ok := opts[required]; !ok {
			return usageProblem(stdout, stderr, "judge")
		}
	}
	opt := judge.Options{Limits: format.DefaultLimits(), Sizes: scope.DefaultSizes()}
	for _, l := range limitOptions {
		text, given := opts[l.name]
		if !given {
			continue
		}
		n, ok := parseLimit(text, l.largest)
		if !ok {
			say(stderr, "reliance judge: "+l.name+" takes a whole number from 1 to "+strconv.Itoa(l.largest))
			return emit(stdout, stderr, problem("usage"), exitInput)
		}
		l.set(&opt, n)
	}
	return judge.Run(opts["--scope"], opts["--tables"], opts["--coverage"], stdin, stdout, stderr, opt)
}

// parseLimit reads the value of a limit: a whole number from 1 to largest,
// in decimal digits with no sign and no leading zero.
func parseLimit(s string, largest int) (int, bool) {
	if s == "" || s[0] == '0' || len(s) > len(strconv.Itoa(format.MaxInt)) {
		return 0, false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, false
		}
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n < 1 || n > int64(largest) {
		return 0, false
	}
	return int(n), true
}
