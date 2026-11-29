package build

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"
	"time"

	"reliance/internal/dialect"
	"reliance/internal/format"
	"reliance/internal/profile"
	"reliance/internal/scope"
)

// exampleGate is the gate of interface section 10.1.
var exampleGate = profile.Gate{
	Dialect:            "reliance-1",
	GoVersion:          "go1.26.10-X:nodwarf5",
	Platform:           "linux/amd64",
	WorkerPolicy:       "linux-amd64-1",
	InterpreterModule:  "go.starlark.net",
	InterpreterVersion: "v0.0.0-20261021141710-4f4267fb140d",
	InterpreterSum:     "h1:wmJ4xTYwnBup3nwA+3OtmpaCwd90YXVyyCHZQoiD0+0=",
}

// The gate of the build records of sections 10.5 and 10.6.
var exampleIdentity = Gate{Version: "0.2.0-dev", Revision: "d59e3c1c9774fd80242256ea9d79e14b626dc7db"}

const (
	exampleProfileHash = "c0a1bd23547c44becf319cc3656e484ef5f569630450feb992c2931fbbe5abcc"

	// Section 13.3 of the format document and section 10.5.
	plainScopeText  = `{"filter":null,"format":1,"inputs":{"form":"list","item":{"form":"values","values":["A","B","C"]},"max_len":4,"min_len":0},"kind":"function","outcomes":{"form":"list","item":{"form":"values","values":["A","B","C"]},"max_len":4,"min_len":0},"type":"scope"}`
	plainScopeHash  = "6473ffcd362f0c0a609eff095fb2371c2bfb9a4901e86802d848f61a50da0a5a"
	plainRecordText = `{"format":1,"gate":{"revision":"d59e3c1c9774fd80242256ea9d79e14b626dc7db","version":"0.2.0-dev"},"made":"scope","module":null,"profile":"c0a1bd23547c44becf319cc3656e484ef5f569630450feb992c2931fbbe5abcc","result":"6473ffcd362f0c0a609eff095fb2371c2bfb9a4901e86802d848f61a50da0a5a","source":"b38380608ac286b5fd19168328bb6e137e94a7e1f5ab9a2c51b5caa3fd5ea413","type":"build"}`
	plainRecordHash = "9645ffa2ef5a813eef8ce9ae69b327b34501d499f830c279c3c75008b4d7a513"

	// Section 10.6.
	distinctModule     = "def distinct(x):\n    seen = {}\n    for item in x:\n        if item in seen:\n            return False\n        seen[item] = True\n    return True\n"
	distinctModuleHash = "82a957f33d6b456f8974da1dc5d0b776a24800a6225dccd48f7d6618a41e82f9"
	distinctBits       = "1111011101110000001010001000100010100000000000000000000000000000000000000000000000000000000000000000000000000000000000000"
	filteredScopeText  = `{"filter":"` + distinctBits + `","format":1,"inputs":{"form":"list","item":{"form":"values","values":["A","B","C"]},"max_len":4,"min_len":0},"kind":"function","outcomes":{"form":"list","item":{"form":"values","values":["A","B","C"]},"max_len":4,"min_len":0},"type":"scope"}`
	filteredScopeHash  = "ad995ce585845dd4bffbc21f0369fb2fec6a6e2f4687029c327d15cb27506feb"
	filteredRecordText = `{"format":1,"gate":{"revision":"d59e3c1c9774fd80242256ea9d79e14b626dc7db","version":"0.2.0-dev"},"made":"scope","module":"82a957f33d6b456f8974da1dc5d0b776a24800a6225dccd48f7d6618a41e82f9","profile":"c0a1bd23547c44becf319cc3656e484ef5f569630450feb992c2931fbbe5abcc","result":"ad995ce585845dd4bffbc21f0369fb2fec6a6e2f4687029c327d15cb27506feb","source":"c26b94a45041e13d8a21c4e4de22d0cd105aa61a0c604f4dd4ad0fd078ea337d","type":"build"}`
	filteredRecordHash = "1cd9cc254fa61671eeaa4522e6e2b3865e470af4493e20bc76a874ef89dd7152"
)

// exampleProfile gives the default profile of the example gate with the
// replacements old, new, ... made in its canonical text.
func exampleProfile(t *testing.T, replacements ...string) *profile.Profile {
	t.Helper()
	text := string(format.Canonical(profile.Default(exampleGate).Value()))
	for i := 0; i+1 < len(replacements); i += 2 {
		if !strings.Contains(text, replacements[i]) {
			t.Fatalf("the profile has no %q", replacements[i])
		}
		text = strings.Replace(text, replacements[i], replacements[i+1], 1)
	}
	p, err := profile.Parse(decode(t, text))
	if err != nil {
		t.Fatalf("the profile %s: %v", text, err)
	}
	return p
}

// withWorkers gives the example profile with n workers.
func withWorkers(t *testing.T, n int) *profile.Profile {
	return exampleProfile(t, `"workers":2`, fmt.Sprintf(`"workers":%d`, n))
}

// listsIndex gives the index of a value in LISTS.
func listsIndex(t *testing.T) func(format.Value) int {
	t.Helper()
	d, err := scope.Parse(decode(t, listsText), "")
	if err != nil {
		t.Fatal(err)
	}
	return func(x format.Value) int {
		i, ok := d.Index(x)
		if !ok {
			return -1
		}
		return int(i)
	}
}

// intIndex gives the index of a whole number in an int description that
// starts at 0.
func intIndex(x format.Value) int {
	n, _ := x.AsInt()
	return int(n)
}

// distinctAt gives the reply of the filter of section 10.6 for the input
// with index i in LISTS.
func distinctAt(t *testing.T) func(i int) reply {
	t.Helper()
	d, err := scope.Parse(decode(t, listsText), "")
	if err != nil {
		t.Fatal(err)
	}
	return func(i int) reply {
		items, _ := d.At(uint64(i)).AsList()
		seen := map[string]bool{}
		for _, item := range items {
			s, _ := item.AsString()
			if seen[s] {
				return replyFalse
			}
			seen[s] = true
		}
		return replyTrue
	}
}

// instant gives an answer function with no delay.
func instant(f func(i int) reply) func(int) (reply, time.Duration) {
	return func(i int) (reply, time.Duration) { return f(i), 0 }
}

// build runs Build with the farm and tests that every worker it started is
// stopped and that no call still runs.
func build(t *testing.T, src *Source, module []byte, p *profile.Profile, f *farm) (*Result, *Problem) {
	t.Helper()
	res, prob, err := Build(context.Background(), Inputs{Source: src, Module: module, Profile: p, Gate: exampleIdentity, Start: f.start})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if (res == nil) == (prob == nil) {
		t.Fatalf("Build gave the result %v and the problem %v", res, prob)
	}
	if !f.allStopped() {
		t.Fatal("a worker was not stopped, or a call still runs")
	}
	return res, prob
}

func wantProblem(t *testing.T, name string, got *Problem, want Problem) {
	t.Helper()
	if got == nil {
		t.Fatalf("%s: no problem, want %+v", name, want)
	}
	same := got.Problem == want.Problem && got.Reason == want.Reason && got.At == want.At
	if want.Load != nil {
		same = same && got.Load != nil && *got.Load == *want.Load
	} else {
		same = same && got.Load == nil
	}
	if !same {
		t.Fatalf("%s: problem %+v (load %+v), want %+v (load %+v)", name, *got, got.Load, want, want.Load)
	}
}

func cannot(reason string, at int) Problem {
	return Problem{Problem: CannotBuild, Reason: reason, At: at}
}

func wantResult(t *testing.T, name string, res *Result, scopeText, recordText string, base, cases, outcomes int, filtered bool) {
	t.Helper()
	if res == nil {
		t.Fatalf("%s: no result", name)
	}
	if string(res.Scope) != scopeText || string(res.Record) != recordText {
		t.Fatalf("%s: scope\n%s\nrecord\n%s", name, res.Scope, res.Record)
	}
	if res.ScopeHash != format.HashBytes(res.Scope) || res.RecordHash != format.HashBytes(res.Record) {
		t.Fatalf("%s: hashes %s %s", name, res.ScopeHash, res.RecordHash)
	}
	if res.Base != base || res.Cases != cases || res.Outcomes != outcomes || res.Filtered != filtered {
		t.Fatalf("%s: base %d, cases %d, outcomes %d, filtered %v", name, res.Base, res.Cases, res.Outcomes, res.Filtered)
	}
}

func TestBuildWithoutFilter(t *testing.T) {
	f := &farm{index: listsIndex(t)}
	p := exampleProfile(t)
	if p.Hash() != exampleProfileHash {
		t.Fatalf("the example profile has the hash %s", p.Hash())
	}
	res, _ := build(t, mustSource(t, decode(t, plainSourceText)), nil, p, f)
	wantResult(t, "section 10.5", res, plainScopeText, plainRecordText, 121, 121, 121, false)
	if len(res.Record) != 370 || res.ScopeHash != plainScopeHash || res.RecordHash != plainRecordHash {
		t.Fatalf("record of %d bytes, hashes %s %s", len(res.Record), res.ScopeHash, res.RecordHash)
	}
	if string(res.Source) != plainSourceText || string(res.Profile) != string(format.Canonical(p.Value())) {
		t.Fatalf("source %s\nprofile %s", res.Source, res.Profile)
	}
	if f.starts.Load() != 0 {
		t.Fatalf("a scope source without a filter started %d workers", f.starts.Load())
	}
}

func TestBuildWithFilter(t *testing.T) {
	if format.HashBytes([]byte(distinctModule)) != distinctModuleHash || len(distinctModule) != 142 {
		t.Fatal("the module of section 10.6 is not copied right")
	}
	f := &farm{index: listsIndex(t), answer: instant(distinctAt(t))}
	res, _ := build(t, mustSource(t, decode(t, filteredSourceText)), []byte(distinctModule), exampleProfile(t), f)
	wantResult(t, "section 10.6", res, filteredScopeText, filteredRecordText, 121, 16, 121, true)
	if len(res.Scope) != 374 || len(res.Record) != 432 || res.ScopeHash != filteredScopeHash || res.RecordHash != filteredRecordHash {
		t.Fatalf("scope of %d bytes, record of %d bytes, hashes %s %s", len(res.Scope), len(res.Record), res.ScopeHash, res.RecordHash)
	}
	// Every worker loads the same module with the one needed function.
	if f.starts.Load() != 2 || len(f.sources) != 2 {
		t.Fatalf("%d starts and %d loads, want 2 of each", f.starts.Load(), len(f.sources))
	}
	for i, source := range f.sources {
		if string(source) != distinctModule || len(f.needs[i]) != 1 || f.needs[i][0] != (dialect.Need{Name: "distinct", Params: 1}) {
			t.Fatalf("load %d: source %q, needs %v", i, source, f.needs[i])
		}
	}
	if f.calls.Load() != 121 {
		t.Fatalf("%d calls, want 121", f.calls.Load())
	}
}

// The record does not depend on the order in which the workers answer, nor
// on their number (interface section 9.3, step 6).
func TestFilterOrder(t *testing.T) {
	distinct := distinctAt(t)
	scenarios := []struct {
		name   string
		answer func(i int) reply
		want   *Problem
	}{
		{"the filter of section 10.6", distinct, nil},
		{"could not decide at 4, then no result at 9", func(i int) reply {
			switch i {
			case 4:
				return value("1")
			case 9:
				return replyLost
			}
			return replyTrue
		}, &Problem{Problem: CannotBuild, Reason: FilterCouldNotDecide, At: 4}},
		{"no result at 3, then could not decide at 7", func(i int) reply {
			switch i {
			case 3:
				return replyLost
			case 7:
				return replyError
			}
			return distinct(i)
		}, &Problem{Problem: NoResult, At: 3}},
		{"false for every input", func(int) reply { return replyFalse }, &Problem{Problem: CannotBuild, Reason: FilterKeepsNothing, At: -1}},
		{"true for every input", func(int) reply { return replyTrue }, nil},
	}
	for _, sc := range scenarios {
		var first []byte
		for _, workers := range []int{1, 2, 7} {
			for seed := range uint64(2) {
				// The delay of each input comes from a shuffle, so later
				// inputs often answer before earlier ones.
				perm := rand.New(rand.NewPCG(seed, 7)).Perm(121)
				answer := func(i int) (reply, time.Duration) {
					return sc.answer(i), time.Duration(perm[i]%3) * time.Millisecond
				}
				f := &farm{index: listsIndex(t), answer: answer}
				name := fmt.Sprintf("%s, %d workers, seed %d", sc.name, workers, seed)
				res, prob := build(t, mustSource(t, decode(t, filteredSourceText)), []byte(distinctModule), withWorkers(t, workers), f)
				if int(f.starts.Load()) != workers {
					t.Fatalf("%s: %d starts", name, f.starts.Load())
				}
				if sc.want != nil {
					wantProblem(t, name, prob, *sc.want)
					continue
				}
				if res == nil {
					t.Fatalf("%s: problem %+v", name, *prob)
				}
				// The record names the profile, which names the number of
				// workers, so the scope is what must be the same.
				if first == nil {
					first = res.Scope
				}
				if string(res.Scope) != string(first) {
					t.Fatalf("%s: scope\n%s\nwant\n%s", name, res.Scope, first)
				}
				if sc.name == "the filter of section 10.6" && res.ScopeHash != filteredScopeHash {
					t.Fatalf("%s: scope hash %s", name, res.ScopeHash)
				}
			}
		}
	}
}

// A scope source whose filter keeps every input has no filter.
func TestFilterKeepsEverything(t *testing.T) {
	f := &farm{index: listsIndex(t), answer: instant(func(int) reply { return replyTrue })}
	res, _ := build(t, mustSource(t, decode(t, filteredSourceText)), []byte(distinctModule), exampleProfile(t), f)
	if res.Filtered || res.Cases != 121 || !strings.HasPrefix(string(res.Scope), `{"filter":null,`) {
		t.Fatalf("filtered %v, cases %d, scope %s", res.Filtered, res.Cases, res.Scope)
	}
	if !strings.Contains(string(res.Record), `"module":"`+distinctModuleHash+`"`) {
		t.Fatalf("the record does not name the module: %s", res.Record)
	}
}

// ofLength gives a string value of n times the letter a.
func ofLength(n int) string { return `"` + strings.Repeat("a", n) + `"` }

// The rows of interface section 10.8.
func TestScopesThatCannotBeBuilt(t *testing.T) {
	listsAnswer := func(f func(i int) reply) *farm { return &farm{index: listsIndex(t), answer: instant(f)} }
	tests := []struct {
		name   string
		source format.Value
		module string
		farm   *farm
		want   *Problem
		cases  int
		outs   int
	}{
		{"a filter that returns False for every input", decode(t, sourceText(listsText, `"p"`, listsText)), "m",
			listsAnswer(func(int) reply { return replyFalse }), &Problem{Problem: CannotBuild, Reason: FilterKeepsNothing, At: -1}, 0, 0},
		{"a filter that returns 1 for the input [\"A\",\"A\"]", decode(t, sourceText(listsText, `"p"`, listsText)), "m",
			listsAnswer(func(i int) reply {
				if i == 4 {
					return value("1")
				}
				return replyTrue
			}), &Problem{Problem: CannotBuild, Reason: FilterCouldNotDecide, At: 4}, 0, 0},
		{"a filter that stops with an error for the empty list", decode(t, sourceText(listsText, `"p"`, listsText)), "m",
			listsAnswer(func(i int) reply {
				if i < 4 {
					return reply{kind: format.OutcomeFault}
				}
				return replyTrue
			}), &Problem{Problem: CannotBuild, Reason: FilterCouldNotDecide, At: 0}, 0, 0},
		{"inputs from 0 to 100000", decode(t, sourceText(`{"form":"int","min":0,"max":100000}`, "null", `{"form":"bool"}`)), "",
			&farm{}, &Problem{Problem: CannotBuild, Reason: TooManyCases, At: -1}, 0, 0},
		{"inputs to 99999 and outcomes to 50", decode(t, sourceText(`{"form":"int","min":0,"max":99999}`, "null", `{"form":"int","min":0,"max":50}`)), "",
			&farm{}, &Problem{Problem: CannotBuild, Reason: TooManyPairs, At: -1}, 0, 0},
		{"inputs to 99999 and outcomes to 49", decode(t, sourceText(`{"form":"int","min":0,"max":99999}`, "null", `{"form":"int","min":0,"max":49}`)), "",
			&farm{}, nil, 100000, 50},
		{"an outcome of 65535 times a", decode(t, sourceText(`{"form":"bool"}`, "null", `{"form":"values","values":[`+ofLength(65535)+`]}`)), "",
			&farm{}, &Problem{Problem: CannotBuild, Reason: ValueTooLarge, At: -1}, 0, 0},
		{"an outcome of 65534 times a", decode(t, sourceText(`{"form":"bool"}`, "null", `{"form":"values","values":[`+ofLength(65534)+`]}`)), "",
			&farm{}, nil, 2, 1},
		{"bool inside 33 tuples", plainSourceWith(t, "outcomes", nestedTuples(33)), "",
			&farm{}, &Problem{Problem: CannotBuild, Reason: ValueTooDeep, At: -1}, 0, 0},
		// The value of 32 tuples is not too deep, but as a description it
		// makes a scope document 66 deep, which is over the depth limit of
		// the decoder. 31 tuples fit.
		{"bool inside 32 tuples", plainSourceWith(t, "outcomes", nestedTuples(32)), "",
			&farm{}, &Problem{Problem: CannotBuild, Reason: DocumentTooLarge, At: -1}, 0, 0},
		{"bool inside 31 tuples", plainSourceWith(t, "outcomes", nestedTuples(31)), "",
			&farm{}, nil, 121, 2},
	}
	for _, tt := range tests {
		var module []byte
		if tt.module != "" {
			module = []byte(tt.module)
		}
		res, prob := build(t, mustSource(t, tt.source), module, exampleProfile(t), tt.farm)
		if tt.want != nil {
			wantProblem(t, tt.name, prob, *tt.want)
			continue
		}
		if res == nil || res.Cases != tt.cases || res.Outcomes != tt.outs {
			t.Fatalf("%s: result %+v, problem %+v", tt.name, res, prob)
		}
	}
}

// nestedTuples gives the description of bool inside n tuples of one item
// each. It is built as a value, because the text of 33 such tuples is
// deeper than the default depth limit of the decoder.
func nestedTuples(n int) format.Value {
	d := format.MustRecord(format.Field{Key: "form", Value: format.MustString("bool")})
	for range n {
		d = format.MustRecord(
			format.Field{Key: "form", Value: format.MustString("tuple")},
			format.Field{Key: "items", Value: format.List([]format.Value{d})},
		)
	}
	return d
}

// nestedLists gives the description of lists of bool inside each other, n
// deep, each with max_len 1.
func nestedLists(n int) string {
	d := `{"form":"bool"}`
	for range n {
		d = `{"form":"list","item":` + d + `,"min_len":0,"max_len":1}`
	}
	return d
}

// plainSourceWith gives the scope source of section 10.5 with one field
// replaced.
func plainSourceWith(t *testing.T, key string, v format.Value) format.Value {
	t.Helper()
	fields, _ := decode(t, plainSourceText).AsRecord()
	for i := range fields {
		if fields[i].Key == key {
			fields[i].Value = v
		}
	}
	out, err := format.Record(fields)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// For every two neighbouring steps of section 9.3 from step 4 on, an input
// that fails both gives the problem of the earlier one.
func TestStepOrder(t *testing.T) {
	tooMany := `{"form":"int","min":0,"max":100000}`
	tooLarge := `{"form":"values","values":[` + ofLength(65535) + `]}`
	tooDeep := nestedLists(33)
	pairs := `{"form":"int","min":0,"max":50}`
	refuseAll := func() *farm { return &farm{refuse: 1, index: intIndex} }
	tests := []struct {
		name   string
		source string
		module []byte
		farm   *farm
		want   Problem
	}{
		{"a module over the source size limit, and too many cases", sourceText(tooMany, `"p"`, listsText),
			[]byte(strings.Repeat("#", 65537)), refuseAll(),
			Problem{Problem: DoesNotLoad, At: -1, Load: &dialect.LoadError{Step: "size", Message: "the source has more bytes than the limit"}}},
		{"a module over the limit that is not UTF-8", sourceText(listsText, `"p"`, listsText),
			append([]byte{0xff}, strings.Repeat("#", 65536)...), refuseAll(),
			Problem{Problem: DoesNotLoad, At: -1, Load: &dialect.LoadError{Step: "size", Message: "the source has more bytes than the limit"}}},
		{"a module that is not UTF-8, and too many cases", sourceText(tooMany, `"p"`, listsText),
			[]byte("def p(x):\n    return True\n\xff"), refuseAll(),
			Problem{Problem: DoesNotLoad, At: -1, Load: &dialect.LoadError{Step: "text", Message: "the source is not valid UTF-8"}}},
		{"too many cases, and a value too large", sourceText(tooMany, "null", tooLarge), nil, &farm{},
			cannot(TooManyCases, -1)},
		{"an input too large, and a value too deep", sourceText(tooLarge, "null", tooDeep), nil, &farm{},
			cannot(ValueTooLarge, -1)},
		{"an outcome too large, and an input too deep", sourceText(tooDeep, "null", tooLarge), nil, &farm{},
			cannot(ValueTooLarge, -1)},
		{"a value too deep, and a filter that cannot start", sourceText(tooDeep, `"p"`, listsText), []byte("m"), refuseAll(),
			cannot(ValueTooDeep, -1)},
		{"a filter that cannot decide, and too many pairs", sourceText(`{"form":"int","min":0,"max":99999}`, `"p"`, pairs), []byte("m"),
			&farm{index: intIndex, answer: instant(func(i int) reply {
				if i == 0 {
					return replyError
				}
				return replyTrue
			})},
			cannot(FilterCouldNotDecide, 0)},
		{"a filter that keeps nothing, and too many pairs", sourceText(`{"form":"int","min":0,"max":99999}`, `"p"`, pairs), []byte("m"),
			&farm{index: intIndex, answer: instant(func(int) reply { return replyFalse })},
			cannot(FilterKeepsNothing, -1)},
	}
	for _, tt := range tests {
		_, prob := build(t, mustSource(t, decode(t, tt.source)), tt.module, exampleProfile(t), tt.farm)
		wantProblem(t, tt.name, prob, tt.want)
		if tt.want.Problem != CannotBuild || tt.want.Reason != FilterCouldNotDecide && tt.want.Reason != FilterKeepsNothing {
			if tt.farm.starts.Load() != 0 {
				t.Fatalf("%s: %d workers were started", tt.name, tt.farm.starts.Load())
			}
		}
	}
}

// The test of step 9 is the strict decoder under the limits. A text at a
// limit fits, and one over a limit does not. The full size of the default
// byte limit is tested on the built program, where it costs less time.
func TestFitsLimits(t *testing.T) {
	lim := format.Limits{MaxBytes: 7, MaxDepth: 2, MaxElements: 4}
	tests := []struct {
		text string
		fits bool
	}{
		{`[1,2,3]`, true},
		{`[1,2,33]`, false},
		{`[[1,2]]`, true},
		{`[[[]]]`, false},
		{`[0,0,0]`, true},
		{`[[0,0]]`, true},
		{`[[[0]]]`, false},
		{`[0,[0,0]]`, false},
	}
	for _, tt := range tests {
		fits, err := fitsLimits([]byte(tt.text), lim)
		if err != nil || fits != tt.fits {
			t.Errorf("%s: fits %v, error %v, want %v", tt.text, fits, err, tt.fits)
		}
	}
	// Three values under an element limit of two.
	if fits, err := fitsLimits([]byte(`[0,0]`), format.Limits{MaxBytes: 7, MaxDepth: 2, MaxElements: 2}); err != nil || fits {
		t.Errorf("three values under an element limit of 2: fits %v, error %v", fits, err)
	}
	// A text that is not a value at all is a fault of the gate, not a size.
	if _, err := fitsLimits([]byte(`[1,`), lim); err == nil {
		t.Error("a text that is not a value fits or does not fit")
	}
}

// Step 7 comes before step 9. The outcomes are a tuple of a number and bool
// inside 31 tuples: 32 deep as a value, which step 5 allows, and 66 deep as
// a scope document, which step 9 does not.
func TestTooManyPairsBeforeDocumentTooLarge(t *testing.T) {
	deep := format.MustRecord(
		format.Field{Key: "form", Value: format.MustString("tuple")},
		format.Field{Key: "items", Value: format.List([]format.Value{decode(t, `{"form":"int","min":0,"max":99}`), nestedTuples(31)})},
	)
	inputs := decode(t, `{"form":"int","min":0,"max":99999}`)
	src := mustSource(t, plainSourceWith(t, "outcomes", deep))
	src = mustSource(t, sourceWithField(t, src.Value(), "inputs", inputs))
	_, prob := build(t, src, nil, exampleProfile(t), &farm{})
	wantProblem(t, "too many pairs and a document too deep", prob, cannot(TooManyPairs, -1))

	// With fewer inputs the pairs fit, and the depth of the document decides.
	src = mustSource(t, sourceWithField(t, src.Value(), "inputs", decode(t, `{"form":"bool"}`)))
	_, prob = build(t, src, nil, exampleProfile(t), &farm{})
	wantProblem(t, "a document too deep", prob, cannot(DocumentTooLarge, -1))
}

// sourceWithField gives a scope source with one field replaced.
func sourceWithField(t *testing.T, doc format.Value, key string, v format.Value) format.Value {
	t.Helper()
	fields, _ := doc.AsRecord()
	fields = append([]format.Field(nil), fields...)
	for i := range fields {
		if fields[i].Key == key {
			fields[i].Value = v
		}
	}
	out, err := format.Record(fields)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// The first workers are all ready before any source is sent (interface
// section 7.3).
func TestWorkersUnavailable(t *testing.T) {
	for _, tt := range []struct{ workers, refuse int }{{2, 2}, {2, 1}, {7, 5}} {
		f := &farm{index: listsIndex(t), answer: instant(distinctAt(t)), refuse: tt.refuse}
		_, prob := build(t, mustSource(t, decode(t, filteredSourceText)), []byte(distinctModule), withWorkers(t, tt.workers), f)
		wantProblem(t, fmt.Sprintf("%d workers, start %d refuses", tt.workers, tt.refuse), prob, Problem{Problem: Unavailable, At: -1})
		if f.loads.Load() != 0 || f.calls.Load() != 0 {
			t.Fatalf("%d loads and %d calls after a start was refused", f.loads.Load(), f.calls.Load())
		}
	}
}

// A command starts at most as many workers as it has inputs.
func TestNoMoreWorkersThanInputs(t *testing.T) {
	f := &farm{index: func(x format.Value) int {
		b, _ := x.AsBool()
		if b {
			return 1
		}
		return 0
	}, answer: instant(func(i int) reply {
		if i == 1 {
			return replyTrue
		}
		return replyFalse
	})}
	res, _ := build(t, mustSource(t, decode(t, sourceText(`{"form":"bool"}`, `"p"`, listsText))), []byte("m"), withWorkers(t, 7), f)
	if f.starts.Load() != 2 || res.Cases != 1 || !strings.Contains(string(res.Scope), `"filter":"01"`) {
		t.Fatalf("%d starts, scope %s", f.starts.Load(), res.Scope)
	}
}

func TestLoadProblems(t *testing.T) {
	syntax := &dialect.LoadError{Step: "functions", Message: "the function distinct is missing"}
	tests := []struct {
		name    string
		workers int
		load    func(worker int) error
		want    Problem
	}{
		{"the source does not load", 2, func(int) error { return syntax }, Problem{Problem: DoesNotLoad, At: -1, Load: syntax}},
		{"the source does not load in one worker", 7, func(n int) error {
			if n == 3 {
				return syntax
			}
			return nil
		}, Problem{Problem: DoesNotLoad, At: -1, Load: syntax}},
		{"the loading has no result", 2, func(int) error { return replyLost.err }, Problem{Problem: NoResult, At: -1}},
	}
	for _, tt := range tests {
		f := &farm{index: listsIndex(t), answer: func(int) (reply, time.Duration) { return replyTrue, time.Hour }, load: tt.load}
		_, prob := build(t, mustSource(t, decode(t, filteredSourceText)), []byte(distinctModule), withWorkers(t, tt.workers), f)
		wantProblem(t, tt.name, prob, tt.want)
	}
}

// The time of the work starts with the first worker, covers the start, the
// loading and the calls, and a result decided before it ends stands
// (interface section 7.4).
func TestTimeLimit(t *testing.T) {
	slow := func(d time.Duration) func(int) (reply, time.Duration) {
		return func(i int) (reply, time.Duration) { return replyTrue, d }
	}
	tests := []struct {
		name string
		farm *farm
		p    *profile.Profile
		want *Problem
	}{
		{"a start that takes longer than the build", &farm{index: listsIndex(t), answer: slow(0), startDelay: time.Hour},
			exampleProfile(t, `"build_ms":600000`, `"build_ms":100`), &Problem{Problem: TimeUp, At: -1}},
		{"a load that takes longer than the build", &farm{index: listsIndex(t), answer: slow(0), loadDelay: time.Hour},
			exampleProfile(t, `"build_ms":600000`, `"build_ms":100`), &Problem{Problem: TimeUp, At: -1}},
		{"121 calls of 50 milliseconds with one worker", &farm{index: listsIndex(t), answer: slow(50 * time.Millisecond)},
			exampleProfile(t, `"build_ms":600000`, `"build_ms":300`, `"workers":2`, `"workers":1`), &Problem{Problem: TimeUp, At: -1}},
		{"a failure at the first input while the others wait", &farm{index: listsIndex(t), answer: func(i int) (reply, time.Duration) {
			if i == 0 {
				return replyError, 0
			}
			return replyTrue, time.Hour
		}}, exampleProfile(t, `"build_ms":600000`, `"build_ms":2000`, `"workers":2`, `"workers":7`), &Problem{Problem: CannotBuild, Reason: FilterCouldNotDecide, At: 0}},
		{"a failure at 5 after the inputs before it", &farm{index: listsIndex(t), answer: func(i int) (reply, time.Duration) {
			switch {
			case i == 5:
				return replyLost, 0
			case i > 5:
				return replyTrue, time.Hour
			}
			return replyTrue, 0
		}}, exampleProfile(t, `"build_ms":600000`, `"build_ms":2000`), &Problem{Problem: NoResult, At: 5}},
		{"a failure at 5 while an input before it waits", &farm{index: listsIndex(t), answer: func(i int) (reply, time.Duration) {
			switch i {
			case 5:
				return replyLost, 0
			case 2:
				return replyTrue, time.Hour
			}
			return replyTrue, 0
		}}, exampleProfile(t, `"build_ms":600000`, `"build_ms":300`, `"workers":2`, `"workers":3`), &Problem{Problem: TimeUp, At: -1}},
	}
	for _, tt := range tests {
		begin := time.Now()
		_, prob := build(t, mustSource(t, decode(t, filteredSourceText)), []byte(distinctModule), tt.p, tt.farm)
		wantProblem(t, tt.name, prob, *tt.want)
		if elapsed := time.Since(begin); elapsed > 1500*time.Millisecond {
			t.Fatalf("%s: took %v", tt.name, elapsed)
		}
		if tt.farm.startDelay > 0 && tt.farm.loads.Load() != 0 {
			t.Fatalf("%s: %d loads", tt.name, tt.farm.loads.Load())
		}
	}
}

// The test of a reply of the filter (interface sections 5.5 and 7.5). Only
// the bytes true and false decide. Any other value could not decide. A
// reply that is not a value by the test of section 7.5 had no result.
func TestReadVerdict(t *testing.T) {
	deep := strings.Repeat("[", 32) + strings.Repeat("]", 32)
	tests := []struct {
		kind format.OutcomeKind
		text string
		want verdict
	}{
		{format.OutcomeValue, "true", keep},
		{format.OutcomeValue, "false", drop},
		{format.OutcomeValue, "1", undecided},
		{format.OutcomeValue, "0", undecided},
		{format.OutcomeValue, "null", undecided},
		{format.OutcomeValue, `"True"`, undecided},
		{format.OutcomeValue, "[true]", undecided},
		{format.OutcomeValue, deep, undecided},
		{format.OutcomeValue, "[" + deep + "]", lost},
		{format.OutcomeValue, ofLength(65534), undecided},
		{format.OutcomeValue, ofLength(65535), lost},
		{format.OutcomeValue, "tru", lost},
		{format.OutcomeValue, " true", lost},
		{format.OutcomeValue, "true ", lost},
		{format.OutcomeValue, `{"b":1,"a":2}`, lost},
		{format.OutcomeValue, "", lost},
		{format.OutcomeError, "", undecided},
		{format.OutcomeFault, "", undecided},
		{format.OutcomeLimit, "", undecided},
		{format.OutcomeError, "true", lost},
		{format.OutcomeKind(9), "", lost},
	}
	for _, tt := range tests {
		if got := readVerdict(tt.kind, []byte(tt.text), 65536); got != tt.want {
			t.Errorf("kind %d, %.40q: %v, want %v", tt.kind, tt.text, got, tt.want)
		}
	}
}

func TestBuildRefusesWrongInputs(t *testing.T) {
	plain := mustSource(t, decode(t, plainSourceText))
	filtered := mustSource(t, decode(t, filteredSourceText))
	p := exampleProfile(t)
	f := &farm{index: listsIndex(t), answer: instant(distinctAt(t))}
	tests := []struct {
		name string
		in   Inputs
	}{
		{"no source", Inputs{Profile: p, Gate: exampleIdentity, Start: f.start}},
		{"no profile", Inputs{Source: plain, Gate: exampleIdentity, Start: f.start}},
		{"a module without a filter", Inputs{Source: plain, Module: []byte("m"), Profile: p, Gate: exampleIdentity, Start: f.start}},
		{"a filter without a module", Inputs{Source: filtered, Profile: p, Gate: exampleIdentity, Start: f.start}},
		{"a filter without a way to start workers", Inputs{Source: filtered, Module: []byte(distinctModule), Profile: p, Gate: exampleIdentity}},
		{"a version that is not UTF-8", Inputs{Source: plain, Profile: p, Gate: Gate{Version: "\xff", Revision: "unknown"}, Start: f.start}},
	}
	for _, tt := range tests {
		res, prob, err := Build(context.Background(), tt.in)
		if err == nil || res != nil || prob != nil {
			t.Errorf("%s: result %v, problem %v, error %v", tt.name, res, prob, err)
		}
	}
	if f.starts.Load() != 0 {
		t.Fatalf("%d workers were started", f.starts.Load())
	}
}

// A context that ended before the build gives the time limit when workers
// are needed.
func TestEndedContext(t *testing.T) {
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	f := &farm{index: listsIndex(t), answer: instant(distinctAt(t))}
	_, prob, err := Build(ctx, Inputs{Source: mustSource(t, decode(t, filteredSourceText)), Module: []byte(distinctModule), Profile: exampleProfile(t), Gate: exampleIdentity, Start: f.start})
	if err != nil || prob == nil || prob.Problem != TimeUp || !f.allStopped() || f.loads.Load() != 0 {
		t.Fatalf("problem %+v, error %v, loads %d", prob, err, f.loads.Load())
	}
	if !errors.Is(ctx.Err(), context.DeadlineExceeded) {
		t.Fatal("the context did not end")
	}
}
