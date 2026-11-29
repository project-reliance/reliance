package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"reliance/internal/format"
	"reliance/internal/store"
)

// The values of docs/interface.md section 10, byte for byte.
const (
	exampleGo          = "go1.26.10-X:nodwarf5"
	exampleProfileHash = "c0a1bd23547c44becf319cc3656e484ef5f569630450feb992c2931fbbe5abcc"

	idsText   = `{"form":"values","values":["A","B","C"]}`
	listsText = `{"form":"list","item":` + idsText + `,"min_len":0,"max_len":4}`

	plainSourceText    = `{"format":1,"inputs":{"form":"list","item":{"form":"values","values":["A","B","C"]},"max_len":4,"min_len":0},"kind":"function","outcomes":{"form":"list","item":{"form":"values","values":["A","B","C"]},"max_len":4,"min_len":0},"type":"scope-source","where":null}`
	plainSourceHash    = "b38380608ac286b5fd19168328bb6e137e94a7e1f5ab9a2c51b5caa3fd5ea413"
	plainScopeText     = `{"filter":null,"format":1,"inputs":{"form":"list","item":{"form":"values","values":["A","B","C"]},"max_len":4,"min_len":0},"kind":"function","outcomes":{"form":"list","item":{"form":"values","values":["A","B","C"]},"max_len":4,"min_len":0},"type":"scope"}`
	plainScopeHash     = "6473ffcd362f0c0a609eff095fb2371c2bfb9a4901e86802d848f61a50da0a5a"
	plainBuildText     = `{"format":1,"gate":{"revision":"d59e3c1c9774fd80242256ea9d79e14b626dc7db","version":"0.2.0-dev"},"made":"scope","module":null,"profile":"c0a1bd23547c44becf319cc3656e484ef5f569630450feb992c2931fbbe5abcc","result":"6473ffcd362f0c0a609eff095fb2371c2bfb9a4901e86802d848f61a50da0a5a","source":"b38380608ac286b5fd19168328bb6e137e94a7e1f5ab9a2c51b5caa3fd5ea413","type":"build"}`
	plainBuildHash     = "9645ffa2ef5a813eef8ce9ae69b327b34501d499f830c279c3c75008b4d7a513"
	plainCommandRecord = `{"base":121,"build":"9645ffa2ef5a813eef8ce9ae69b327b34501d499f830c279c3c75008b4d7a513","cases":121,"filtered":false,"outcomes":121,"scope":"6473ffcd362f0c0a609eff095fb2371c2bfb9a4901e86802d848f61a50da0a5a"}`

	distinctModule        = "def distinct(x):\n    seen = {}\n    for item in x:\n        if item in seen:\n            return False\n        seen[item] = True\n    return True\n"
	distinctModuleHash    = "82a957f33d6b456f8974da1dc5d0b776a24800a6225dccd48f7d6618a41e82f9"
	filteredSourceText    = `{"format":1,"inputs":{"form":"list","item":{"form":"values","values":["A","B","C"]},"max_len":4,"min_len":0},"kind":"function","outcomes":{"form":"list","item":{"form":"values","values":["A","B","C"]},"max_len":4,"min_len":0},"type":"scope-source","where":"distinct"}`
	filteredSourceHash    = "c26b94a45041e13d8a21c4e4de22d0cd105aa61a0c604f4dd4ad0fd078ea337d"
	distinctBits          = "1111011101110000001010001000100010100000000000000000000000000000000000000000000000000000000000000000000000000000000000000"
	filteredScopeText     = `{"filter":"` + distinctBits + `","format":1,"inputs":{"form":"list","item":{"form":"values","values":["A","B","C"]},"max_len":4,"min_len":0},"kind":"function","outcomes":{"form":"list","item":{"form":"values","values":["A","B","C"]},"max_len":4,"min_len":0},"type":"scope"}`
	filteredScopeHash     = "ad995ce585845dd4bffbc21f0369fb2fec6a6e2f4687029c327d15cb27506feb"
	filteredBuildText     = `{"format":1,"gate":{"revision":"d59e3c1c9774fd80242256ea9d79e14b626dc7db","version":"0.2.0-dev"},"made":"scope","module":"82a957f33d6b456f8974da1dc5d0b776a24800a6225dccd48f7d6618a41e82f9","profile":"c0a1bd23547c44becf319cc3656e484ef5f569630450feb992c2931fbbe5abcc","result":"ad995ce585845dd4bffbc21f0369fb2fec6a6e2f4687029c327d15cb27506feb","source":"c26b94a45041e13d8a21c4e4de22d0cd105aa61a0c604f4dd4ad0fd078ea337d","type":"build"}`
	filteredBuildHash     = "1cd9cc254fa61671eeaa4522e6e2b3865e470af4493e20bc76a874ef89dd7152"
	filteredCommandRecord = `{"base":121,"build":"1cd9cc254fa61671eeaa4522e6e2b3865e470af4493e20bc76a874ef89dd7152","cases":16,"filtered":true,"outcomes":121,"scope":"ad995ce585845dd4bffbc21f0369fb2fec6a6e2f4687029c327d15cb27506feb"}`
)

// sourceDoc gives the text of a scope source of kind function, as a file
// may hold it: with its fields in another order than the canonical one.
func sourceDoc(inputs, where, outcomes string) string {
	return `{"format":1,"type":"scope-source","kind":"function","inputs":` + inputs + `,"where":` + where + `,"outcomes":` + outcomes + `}`
}

// procResult is one run of the built program.
type procResult struct {
	out    string
	errs   string
	status int
	took   time.Duration
}

// procRunFor runs the built program in a process group of its own, for at
// most limit. A worker is in the group of the program that started it, so
// a process of the group that is left after the program ended is a worker
// that was not stopped. The test fails then.
func procRunFor(t *testing.T, limit time.Duration, args ...string) procResult {
	t.Helper()
	path, err := builtProgram()
	if err != nil {
		t.Fatalf("build the program: %v", err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), limit)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	var out bytes.Buffer
	errs := &cappedBuffer{cap: 1 << 20}
	cmd.Stdout, cmd.Stderr = &out, errs
	begin := time.Now()
	err = cmd.Run()
	took := time.Since(begin)
	if ctx.Err() != nil {
		t.Fatalf("run %.300q: it did not end within %v", args, limit)
	}
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		t.Fatalf("run %.300q: %v", args, err)
	}
	if err := syscall.Kill(-cmd.Process.Pid, 0); !errors.Is(err, syscall.ESRCH) {
		syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		t.Fatalf("run %.300q: a process of the command is left after it ended (%v)", args, err)
	}
	return procResult{out: out.String(), errs: errs.buf.String(), status: cmd.ProcessState.ExitCode(), took: took}
}

func procRun(t *testing.T, args ...string) procResult {
	t.Helper()
	return procRunFor(t, 60*time.Second, args...)
}

// wantRecord tests the record and the exit status of a run.
func wantRecord(t *testing.T, name string, got procResult, record string, status int) {
	t.Helper()
	if got.out != record+"\n" || got.status != status {
		t.Fatalf("%s: status %d, output %.2000q, want status %d, output %.2000q; stderr %.2000q", name, got.status, got.out, status, record+"\n", got.errs)
	}
}

// procStore makes a store with the built program.
func procStore(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "store")
	procInit(t, dir)
	return dir
}

// procFile writes a file into a new directory and gives its path.
func procFile(t *testing.T, name, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// wantObjects tests that store check finds no fault and n objects.
func wantObjects(t *testing.T, dir string, n int) {
	t.Helper()
	wantRecord(t, "store check", procRun(t, "store", "check", "--store", dir), fmt.Sprintf(`{"fault_count":0,"faults":[],"objects":%d}`, n), 0)
}

// wantObject tests that the store holds exactly these bytes as an object.
func wantObject(t *testing.T, dir, text string) {
	t.Helper()
	hash := shaOf(text)
	got, err := os.ReadFile(filepath.Join(dir, "objects", hash[:2], hash[2:]))
	if err != nil || string(got) != text {
		t.Fatalf("object %s: %v, %.300q", hash, err, got)
	}
}

// gateFacts describes the gate under test: its default profile and its
// revision. Under the toolchain of the worked examples the default profile
// is the one of section 10.1. Under another toolchain it has another hash,
// so the build records that name it, and the records that name them,
// change with it.
type gateFacts struct {
	profileText, profileHash string
	revision                 string
}

var theGate = sync.OnceValues(func() (gateFacts, error) {
	path, err := builtProgram()
	if err != nil {
		return gateFacts{}, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, path, "profile", "default").Output()
	if err != nil {
		return gateFacts{}, fmt.Errorf("profile default: %v", err)
	}
	v, err := format.Decode(bytes.TrimSuffix(out, []byte("\n")), format.DefaultLimits())
	if err != nil {
		return gateFacts{}, err
	}
	f, err := format.ReadRecord(v, "", "hash", "profile")
	if err != nil {
		return gateFacts{}, err
	}
	hash, err := f.Hash("hash")
	if err != nil {
		return gateFacts{}, err
	}
	return gateFacts{profileText: string(format.Canonical(f.Value("profile"))), profileHash: hash, revision: exampleRevision}, nil
})

func gate(t *testing.T) gateFacts {
	t.Helper()
	g, err := theGate()
	if err != nil {
		t.Fatalf("the default profile of the built program: %v", err)
	}
	if runtime.Version() == exampleGo && g.profileHash != exampleProfileHash {
		t.Fatalf("under %s the default profile has the hash %s", exampleGo, g.profileHash)
	}
	return g
}

// adapt gives a value of section 10 for the gate under test. It is the text
// itself under the toolchain of the examples.
func (g gateFacts) adapt(text string) string {
	for _, build := range []struct{ text, hash string }{{plainBuildText, plainBuildHash}, {filteredBuildText, filteredBuildHash}} {
		text = strings.ReplaceAll(text, build.hash, shaOf(strings.ReplaceAll(build.text, exampleProfileHash, g.profileHash)))
	}
	return strings.ReplaceAll(text, exampleProfileHash, g.profileHash)
}

// buildRecords gives the build record and the record of the command for a
// scope source that the gate under test builds under its default profile.
func (g gateFacts) buildRecords(t *testing.T, source, module, scopeText string, base, cases, outcomes int) (string, string) {
	t.Helper()
	moduleField := "null"
	if module != "" {
		moduleField = `"` + shaOf(module) + `"`
	}
	build := `{"format":1,"gate":{"revision":"` + g.revision + `","version":"0.2.0-dev"},"made":"scope","module":` + moduleField +
		`,"profile":"` + g.profileHash + `","result":"` + shaOf(scopeText) + `","source":"` + shaOf(canonicalOf(t, source)) + `","type":"build"}`
	command := fmt.Sprintf(`{"base":%d,"build":"%s","cases":%d,"filtered":%v,"outcomes":%d,"scope":"%s"}`,
		base, shaOf(build), cases, cases < base, outcomes, shaOf(scopeText))
	return build, command
}

func canonicalOf(t *testing.T, text string) string {
	t.Helper()
	v, err := format.Decode([]byte(text), format.DefaultLimits())
	if err != nil {
		t.Fatalf("decode %.200q: %v", text, err)
	}
	return string(format.Canonical(v))
}

// scopeOf gives the canonical text of the scope without a filter that a
// scope source gives.
func scopeOf(t *testing.T, inputs, outcomes string) string {
	return `{"filter":null,"format":1,"inputs":` + canonicalOf(t, inputs) + `,"kind":"function","outcomes":` + canonicalOf(t, outcomes) + `,"type":"scope"}`
}

// Section 10.5.
func TestScopeBuildWithoutFilter(t *testing.T) {
	t.Parallel()
	g := gate(t)
	dir := procStore(t)
	src := procFile(t, "source.json", "\n"+sourceDoc(listsText, "null", listsText)+"\n")
	wantRecord(t, "scope build", procRun(t, "scope", "build", "--store", dir, "--source", src), g.adapt(plainCommandRecord), 0)
	wantObjects(t, dir, 4)
	for _, text := range []string{plainSourceText, g.profileText, plainScopeText, g.adapt(plainBuildText)} {
		wantObject(t, dir, text)
	}
	if len(plainSourceText) != 261 || shaOf(plainSourceText) != plainSourceHash || shaOf(plainScopeText) != plainScopeHash ||
		len(plainBuildText) != 370 || shaOf(plainBuildText) != plainBuildHash {
		t.Fatal("the values of section 10.5 are not copied right")
	}
}

// Section 10.6, and the same command a second time.
func TestScopeBuildWithFilter(t *testing.T) {
	t.Parallel()
	g := gate(t)
	dir := procStore(t)
	src := procFile(t, "source.json", sourceDoc(listsText, `"distinct"`, listsText))
	module := procFile(t, "module.star", distinctModule)
	for run := range 2 {
		got := procRun(t, "scope", "build", "--store", dir, "--source", src, "--module", module)
		wantRecord(t, fmt.Sprintf("run %d", run+1), got, g.adapt(filteredCommandRecord), 0)
		wantObjects(t, dir, 5)
	}
	for _, text := range []string{filteredSourceText, distinctModule, g.profileText, filteredScopeText, g.adapt(filteredBuildText)} {
		wantObject(t, dir, text)
	}
	if len(distinctModule) != 142 || shaOf(distinctModule) != distinctModuleHash || len(filteredSourceText) != 267 || shaOf(filteredSourceText) != filteredSourceHash ||
		len(filteredScopeText) != 374 || shaOf(filteredScopeText) != filteredScopeHash || len(filteredBuildText) != 432 || shaOf(filteredBuildText) != filteredBuildHash {
		t.Fatal("the values of section 10.6 are not copied right")
	}
}

// filteredStore gives a store that holds the scope of section 10.6.
func filteredStore(t *testing.T) string {
	t.Helper()
	dir := procStore(t)
	src := procFile(t, "source.json", sourceDoc(listsText, `"distinct"`, listsText))
	module := procFile(t, "module.star", distinctModule)
	wantRecord(t, "scope build", procRun(t, "scope", "build", "--store", dir, "--source", src, "--module", module), gate(t).adapt(filteredCommandRecord), 0)
	return dir
}

// Section 10.7.
func TestScopeList(t *testing.T) {
	t.Parallel()
	dir := filteredStore(t)
	tests := []struct {
		args   []string
		record string
		status int
	}{
		{[]string{"--part", "cases", "--count", "6"},
			`{"from":0,"items":[{"base":0,"case":0,"value":[]},{"base":1,"case":1,"value":["A"]},{"base":2,"case":2,"value":["B"]},{"base":3,"case":3,"value":["C"]},{"base":5,"case":4,"value":["A","B"]},{"base":6,"case":5,"value":["A","C"]}],"next":6,"part":"cases","scope":"SCOPE","total":16}`, 0},
		{[]string{"--part", "base", "--from", "3", "--count", "4"},
			`{"from":3,"items":[{"base":3,"case":3,"value":["C"]},{"base":4,"case":null,"value":["A","A"]},{"base":5,"case":4,"value":["A","B"]},{"base":6,"case":5,"value":["A","C"]}],"next":7,"part":"base","scope":"SCOPE","total":121}`, 0},
		{[]string{"--part", "outcomes", "--from", "119"},
			`{"from":119,"items":[{"index":119,"value":["C","C","C","B"]},{"index":120,"value":["C","C","C","C"]}],"next":null,"part":"outcomes","scope":"SCOPE","total":121}`, 0},
		{[]string{"--part", "cases", "--from", "14"},
			`{"from":14,"items":[{"base":32,"case":14,"value":["C","A","B"]},{"base":34,"case":15,"value":["C","B","A"]}],"next":null,"part":"cases","scope":"SCOPE","total":16}`, 0},
		{[]string{"--part", "cases", "--from", "16"}, `{"from":16,"items":[],"next":null,"part":"cases","scope":"SCOPE","total":16}`, 0},
		{[]string{"--part", "cases", "--from", "17"}, `{"problem":"out of range"}`, 2},
		{[]string{"--part", "cases", "--from", "9007199254740992"}, `{"problem":"usage"}`, 2},
		{[]string{"--part", "cases", "--from", "9007199254740991"}, `{"problem":"out of range"}`, 2},
		{[]string{"--part", "base", "--from", "121"}, `{"from":121,"items":[],"next":null,"part":"base","scope":"SCOPE","total":121}`, 0},
		{[]string{"--part", "base", "--from", "119"},
			`{"from":119,"items":[{"base":119,"case":null,"value":["C","C","C","B"]},{"base":120,"case":null,"value":["C","C","C","C"]}],"next":null,"part":"base","scope":"SCOPE","total":121}`, 0},
	}
	for _, tt := range tests {
		args := append([]string{"scope", "list", "--store", dir, "--scope", filteredScopeHash}, tt.args...)
		wantRecord(t, strings.Join(tt.args, " "), procRun(t, args...), strings.ReplaceAll(tt.record, "SCOPE", filteredScopeHash), tt.status)
	}
	// The default count is 100.
	got := procRun(t, "scope", "list", "--store", dir, "--scope", filteredScopeHash, "--part", "base")
	if got.status != 0 || !strings.Contains(got.out, `"next":100,`) || strings.Count(got.out, `"value":`) != 100 {
		t.Fatalf("the default count: status %d, output %.300q", got.status, got.out)
	}
}

// Section 10.7, where a page ends: 17 outcomes, each of 65,536 bytes.
func TestScopeListPages(t *testing.T) {
	t.Parallel()
	dir := procStore(t)
	strs := make([]string, 17)
	quoted := make([]string, 17)
	for j := range strs {
		strs[j] = strings.Repeat("a", 65533) + string(rune('A'+j))
		quoted[j] = `"` + strs[j] + `"`
	}
	outcomes := `{"form":"values","values":[` + strings.Join(quoted, ",") + `]}`
	src := procFile(t, "source.json", sourceDoc(`{"form":"bool"}`, "null", outcomes))
	got := procRun(t, "scope", "build", "--store", dir, "--source", src)
	if got.status != 0 {
		t.Fatalf("scope build: status %d, output %q", got.status, got.out)
	}
	hash := shaOf(scopeOf(t, `{"form":"bool"}`, outcomes))
	if 16*len(quoted[0]) != 1048576 {
		t.Fatal("sixteen outcomes are not 1,048,576 bytes")
	}
	page := func(from, n int, next string) string {
		items := make([]string, 0, n)
		for j := from; j < from+n; j++ {
			items = append(items, fmt.Sprintf(`{"index":%d,"value":%s}`, j, quoted[j]))
		}
		return fmt.Sprintf(`{"from":%d,"items":[%s],"next":%s,"part":"outcomes","scope":"%s","total":17}`, from, strings.Join(items, ","), next, hash)
	}
	tests := []struct {
		args   []string
		record string
		status int
	}{
		{[]string{"--count", "1000"}, page(0, 16, "16"), 0},
		{[]string{"--count", "16"}, page(0, 16, "16"), 0},
		{[]string{"--count", "15"}, page(0, 15, "15"), 0},
		{[]string{"--from", "1", "--count", "1000"}, page(1, 16, "null"), 0},
		{[]string{"--from", "16", "--count", "1000"}, page(16, 1, "null"), 0},
		{[]string{"--from", "17", "--count", "1000"}, page(17, 0, "null"), 0},
		{[]string{"--from", "18", "--count", "1000"}, `{"problem":"out of range"}`, 2},
	}
	for _, tt := range tests {
		args := append([]string{"scope", "list", "--store", dir, "--scope", hash, "--part", "outcomes"}, tt.args...)
		wantRecord(t, strings.Join(tt.args, " "), procRun(t, args...), tt.record, tt.status)
	}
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

// ofLength gives a string value of n times the letter a.
func ofLength(n int) string { return `"` + strings.Repeat("a", n) + `"` }

// Section 10.8. The row of bool inside 33 tuples is not here: the text of
// that scope source is 68 deep, so the strict decoder refuses the file under
// its default depth limit of 64 before the size rules run. A list of lists
// 33 deep reaches the same reason.
func TestScopesThatCannotBeBuilt(t *testing.T) {
	t.Parallel()
	g := gate(t)
	const (
		everyFalse = "def p(x):\n    return False\n"
		oneForAA   = "def p(x):\n    if x == [\"A\", \"A\"]:\n        return 1\n    return True\n"
		pairDiffer = "def p(x):\n    return x[0] != x[1]\n"
		ints100000 = `{"form":"int","min":0,"max":100000}`
		ints99999  = `{"form":"int","min":0,"max":99999}`
	)
	tests := []struct {
		name, inputs, where, outcomes, module string
		record                                string
		base, cases, outs                     int
	}{
		{"a filter that returns False", listsText, `"p"`, listsText, everyFalse,
			`{"at":null,"problem":"scope cannot be built","reason":"filter keeps nothing"}`, 0, 0, 0},
		{"a filter that returns 1 for [\"A\",\"A\"]", listsText, `"p"`, listsText, oneForAA,
			`{"at":4,"problem":"scope cannot be built","reason":"filter could not decide"}`, 0, 0, 0},
		{"a filter that stops with an error for the empty list", listsText, `"p"`, listsText, pairDiffer,
			`{"at":0,"problem":"scope cannot be built","reason":"filter could not decide"}`, 0, 0, 0},
		{"inputs from 0 to 100000", ints100000, "null", `{"form":"bool"}`, "",
			`{"at":null,"problem":"scope cannot be built","reason":"too many cases"}`, 0, 0, 0},
		{"inputs to 99999, outcomes to 50", ints99999, "null", `{"form":"int","min":0,"max":50}`, "",
			`{"at":null,"problem":"scope cannot be built","reason":"too many pairs"}`, 0, 0, 0},
		{"inputs to 99999, outcomes to 49", ints99999, "null", `{"form":"int","min":0,"max":49}`, "", "", 100000, 100000, 50},
		{"an outcome of 65535 times a", `{"form":"bool"}`, "null", `{"form":"values","values":[` + ofLength(65535) + `]}`, "",
			`{"at":null,"problem":"scope cannot be built","reason":"value too large"}`, 0, 0, 0},
		{"an outcome of 65534 times a", `{"form":"bool"}`, "null", `{"form":"values","values":[` + ofLength(65534) + `]}`, "", "", 2, 2, 1},
		{"an outcome of lists 33 deep", `{"form":"bool"}`, "null", nestedLists(33), "",
			`{"at":null,"problem":"scope cannot be built","reason":"value too deep"}`, 0, 0, 0},
		{"an outcome of lists 32 deep", `{"form":"bool"}`, "null", nestedLists(32), "", "", 2, 2, 34},
	}
	for _, tt := range tests {
		dir := procStore(t)
		args := []string{"scope", "build", "--store", dir, "--source", procFile(t, "source.json", sourceDoc(tt.inputs, tt.where, tt.outcomes))}
		if tt.module != "" {
			args = append(args, "--module", procFile(t, "module.star", tt.module))
		}
		got := procRun(t, args...)
		if tt.record != "" {
			wantRecord(t, tt.name, got, tt.record, 2)
			wantObjects(t, dir, 0)
			continue
		}
		scopeText := scopeOf(t, tt.inputs, tt.outcomes)
		build, command := g.buildRecords(t, sourceDoc(tt.inputs, tt.where, tt.outcomes), "", scopeText, tt.base, tt.cases, tt.outs)
		wantRecord(t, tt.name, got, command, 0)
		wantObject(t, dir, scopeText)
		wantObject(t, dir, build)
		wantObjects(t, dir, 4)
	}
}

// Section 10.9, the records that scope build and scope list give, each
// reached through the built program, with their sizes.
func TestProblemRecordsOfStage2(t *testing.T) {
	t.Parallel()
	dir := filteredStore(t)
	plain := procFile(t, "source.json", sourceDoc(listsText, "null", listsText))
	filtered := procFile(t, "filtered.json", sourceDoc(listsText, `"distinct"`, listsText))
	distinct := procFile(t, "module.star", distinctModule)
	noDistinct := procFile(t, "other.star", "def other(x):\n    return True\n")
	other := strings.Replace(gate(t).profileText, `"go":"`+runtime.Version()+`"`, `"go":"go1.26.11"`, 1)
	loose := strings.Replace(strings.Replace(gate(t).profileText, `"steps":1000000`, `"steps":9007199254740991`, 1), `"call_ms":3000`, `"call_ms":200`, 1)
	tight := strings.Replace(gate(t).profileText, `"worker_bytes":536870912`, `"worker_bytes":1`, 1)
	slow := strings.Replace(strings.Replace(strings.Replace(gate(t).profileText, `"steps":1000000`, `"steps":9007199254740991`, 1),
		`"build_ms":600000`, `"build_ms":300`, 1), `"workers":2`, `"workers":1`, 1)
	hangAt17 := "def distinct(x):\n    if x == [\"A\", \"B\", \"B\"]:\n        for i in range(1 << 60):\n            pass\n    return True\n"
	hangOnLoad := "def g():\n    for i in range(1 << 60):\n        pass\n    return 0\nb = g()\ndef distinct(x):\n    return True\n"
	busy := busyFilter
	tests := []struct {
		args   []string
		record string
		bytes  int
		status int
	}{
		{[]string{"scope", "build", "--store", dir, "--source", filepath.Join(t.TempDir(), "absent.json")},
			`{"option":"--source","problem":"input file cannot be used"}`, 60, 2},
		{[]string{"scope", "build", "--store", dir, "--source", procFile(t, "empty.json", "{}")},
			`{"option":"--source","problem":"document is not valid"}`, 56, 2},
		{[]string{"scope", "build", "--store", dir, "--source", plain, "--profile", procFile(t, "profile.json", other)},
			`{"problem":"profile does not fit this gate"}`, 45, 2},
		{[]string{"scope", "build", "--store", dir, "--source", plain, "--module", distinct},
			`{"problem":"module mismatch"}`, 30, 2},
		{[]string{"scope", "build", "--store", dir, "--source", filtered, "--module", noDistinct},
			`{"column":null,"line":null,"message":"the function distinct is missing","option":"--module","problem":"source does not load","step":"functions"}`, 145, 2},
		{[]string{"scope", "list", "--store", dir, "--scope", strings.Repeat("0", 64), "--part", "cases"},
			`{"option":"--scope","problem":"unknown object"}`, 48, 2},
		{[]string{"scope", "list", "--store", dir, "--scope", distinctModuleHash, "--part", "cases"},
			`{"option":"--scope","problem":"wrong kind of object"}`, 54, 2},
		{[]string{"scope", "list", "--store", dir, "--scope", filteredScopeHash, "--part", "cases", "--from", "17"},
			`{"problem":"out of range"}`, 27, 2},
		{[]string{"scope", "build", "--store", dir, "--source", filtered, "--module", distinct, "--profile", procFile(t, "tight.json", tight)},
			`{"problem":"workers unavailable"}`, 34, 4},
		{[]string{"scope", "build", "--store", dir, "--source", filtered, "--module", procFile(t, "hang17.star", hangAt17), "--profile", procFile(t, "loose.json", loose)},
			`{"at":17,"problem":"no result"}`, 32, 4},
		{[]string{"scope", "build", "--store", dir, "--source", filtered, "--module", procFile(t, "hangload.star", hangOnLoad), "--profile", procFile(t, "loose.json", loose)},
			`{"at":null,"problem":"no result"}`, 34, 4},
		{[]string{"scope", "build", "--store", dir, "--source", filtered, "--module", procFile(t, "busy.star", busy), "--profile", procFile(t, "slow.json", slow)},
			`{"problem":"time limit reached"}`, 33, 4},
	}
	for _, tt := range tests {
		got := procRun(t, tt.args...)
		wantRecord(t, tt.record, got, tt.record, tt.status)
		if len(got.out) != tt.bytes {
			t.Fatalf("%s: %d bytes, want %d", tt.record, len(got.out), tt.bytes)
		}
	}
	// None of these wrote an object.
	wantObjects(t, dir, 5)
}

// A filter that loops for ever ends with no result once the time of its
// call has passed, and leaves no process.
func TestFilterThatLoopsForEver(t *testing.T) {
	t.Parallel()
	dir := procStore(t)
	loose := strings.Replace(strings.Replace(gate(t).profileText, `"steps":1000000`, `"steps":9007199254740991`, 1), `"call_ms":3000`, `"call_ms":200`, 1)
	forEver := "def distinct(x):\n    for i in range(1 << 60):\n        pass\n    return True\n"
	got := procRunFor(t, 5*time.Second, "scope", "build", "--store", dir,
		"--source", procFile(t, "source.json", sourceDoc(listsText, `"distinct"`, listsText)),
		"--module", procFile(t, "module.star", forEver), "--profile", procFile(t, "profile.json", loose))
	wantRecord(t, "a filter that loops for ever", got, `{"at":0,"problem":"no result"}`, 4)
	wantObjects(t, dir, 0)
}

// A module whose top level reaches the default step limit does not load.
func TestModuleThatReachesTheStepLimit(t *testing.T) {
	t.Parallel()
	dir := procStore(t)
	module := "a = [i for i in range(10000000)]\n" + distinctModule
	got := procRun(t, "scope", "build", "--store", dir,
		"--source", procFile(t, "source.json", sourceDoc(listsText, `"distinct"`, listsText)), "--module", procFile(t, "module.star", module))
	wantRecord(t, "the step limit at the top level", got,
		`{"column":6,"line":1,"message":"the step limit was reached","option":"--module","problem":"source does not load","step":"run"}`, 2)
	// The record for the second row of section 10.2, for a module.
	module = "def distinct(x):\n    print(x)\n    return x\n"
	got = procRun(t, "scope", "build", "--store", dir,
		"--source", procFile(t, "source.json", sourceDoc(listsText, `"distinct"`, listsText)), "--module", procFile(t, "module.star", module))
	wantRecord(t, "print", got, `{"column":5,"line":2,"message":"undefined: print","option":"--module","problem":"source does not load","step":"parse"}`, 2)
	wantObjects(t, dir, 0)
}

// busyFilter takes about 50 milliseconds for each input on the machine of
// the tests, through a busy loop of 750,000 turns. It needs a higher step
// limit than the default.
const busyFilter = "def distinct(x):\n    for i in range(750000):\n        pass\n    return True\n"

// A filter that takes 50 milliseconds for each input, over 121 inputs, with
// one worker and 300 milliseconds for the build.
func TestBuildTimeLimit(t *testing.T) {
	t.Parallel()
	dir := procStore(t)
	slow := strings.Replace(strings.Replace(strings.Replace(gate(t).profileText, `"steps":1000000`, `"steps":9007199254740991`, 1),
		`"build_ms":600000`, `"build_ms":300`, 1), `"workers":2`, `"workers":1`, 1)
	busy := busyFilter
	got := procRunFor(t, 5*time.Second, "scope", "build", "--store", dir,
		"--source", procFile(t, "source.json", sourceDoc(listsText, `"distinct"`, listsText)),
		"--module", procFile(t, "module.star", busy), "--profile", procFile(t, "profile.json", slow))
	wantRecord(t, "the time of the build", got, `{"problem":"time limit reached"}`, 4)
	wantObjects(t, dir, 0)
}

// A store that another process keeps locked during step 10 gives store is
// locked after 10 seconds, and no object of the build.
func TestScopeBuildOnALockedStore(t *testing.T) {
	t.Parallel()
	dir := procStore(t)
	s, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	unlock, err := s.Lock(0)
	if err != nil {
		t.Fatal(err)
	}
	got := procRun(t, "scope", "build", "--store", dir, "--source", procFile(t, "source.json", sourceDoc(listsText, "null", listsText)))
	if err := unlock(); err != nil {
		t.Fatal(err)
	}
	wantRecord(t, "a locked store", got, fmt.Sprintf(`{"holder":%d,"problem":"store is locked"}`, os.Getpid()), 3)
	if got.took < 10*time.Second {
		t.Fatalf("the command gave up after %v", got.took)
	}
	wantObjects(t, dir, 0)
}

// When standard output is a closed pipe, the objects of the build are in
// the store all the same, and a second run gives the same hashes.
func TestScopeBuildToAClosedPipe(t *testing.T) {
	t.Parallel()
	dir := procStore(t)
	src := procFile(t, "source.json", sourceDoc(listsText, `"distinct"`, listsText))
	module := procFile(t, "module.star", distinctModule)
	_, status := runClosed(t, true, "", "scope", "build", "--store", dir, "--source", src, "--module", module)
	if status.Signaled() || status.ExitStatus() != 4 {
		t.Fatalf("signaled %v, exit status %d", status.Signaled(), status.ExitStatus())
	}
	wantObjects(t, dir, 5)
	wantRecord(t, "the second run", procRun(t, "scope", "build", "--store", dir, "--source", src, "--module", module), gate(t).adapt(filteredCommandRecord), 0)
	wantObjects(t, dir, 5)
}

func TestModuleMismatch(t *testing.T) {
	t.Parallel()
	dir := procStore(t)
	mismatch := `{"problem":"module mismatch"}`
	module := procFile(t, "module.star", distinctModule)
	wantRecord(t, "a module and where null", procRun(t, "scope", "build", "--store", dir,
		"--source", procFile(t, "source.json", sourceDoc(listsText, "null", listsText)), "--module", module), mismatch, 2)
	wantRecord(t, "no module and where set", procRun(t, "scope", "build", "--store", dir,
		"--source", procFile(t, "source.json", sourceDoc(listsText, `"distinct"`, listsText))), mismatch, 2)
	wantObjects(t, dir, 0)
}

// A hash on the command line (interface section 9.2).
func TestHashOnTheCommandLine(t *testing.T) {
	t.Parallel()
	dir := filteredStore(t)
	list := func(hash string) procResult {
		return procRun(t, "scope", "list", "--store", dir, "--scope", hash, "--part", "cases")
	}
	wantRecord(t, "63 digits", list(filteredScopeHash[:63]), `{"problem":"usage"}`, 2)
	wantRecord(t, "an uppercase digit", list(strings.ToUpper(filteredScopeHash[:1])+filteredScopeHash[1:]), `{"problem":"usage"}`, 2)
	wantRecord(t, "an absent object", list(plainScopeHash), `{"option":"--scope","problem":"unknown object"}`, 2)
	wantRecord(t, "an object that is not a document", list(distinctModuleHash), `{"option":"--scope","problem":"wrong kind of object"}`, 2)
	wantRecord(t, "a document that is a profile", list(gate(t).profileHash), `{"option":"--scope","problem":"wrong kind of object"}`, 2)
	wantRecord(t, "a document that is a build record", list(shaOf(gate(t).adapt(filteredBuildText))), `{"option":"--scope","problem":"wrong kind of object"}`, 2)
	wantRecord(t, "a document that is a scope source", list(filteredSourceHash), `{"option":"--scope","problem":"wrong kind of object"}`, 2)
	path := filepath.Join(dir, "objects", filteredScopeHash[:2], filteredScopeHash[2:])
	changed := strings.Replace(filteredScopeText, `"min_len":0`, `"min_len":1`, 1)
	if err := os.WriteFile(path, []byte(changed), 0o600); err != nil {
		t.Fatal(err)
	}
	wantRecord(t, "an object with a changed byte", list(filteredScopeHash), `{"problem":"evidence missing"}`, 3)
}

// An object that decodes to a scope but holds other bytes than its canonical
// text is not that scope (interface section 9.2).
func TestScopeListNeedsCanonicalText(t *testing.T) {
	t.Parallel()
	dir := procStore(t)
	s, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	unlock, err := s.Lock(0)
	if err != nil {
		t.Fatal(err)
	}
	spaced := strings.Replace(plainScopeText, `,"format"`, `, "format"`, 1)
	hash, err := s.Put([]byte(spaced))
	if err != nil {
		t.Fatal(err)
	}
	handler := `{"format":1,"kind":"handler","type":"scope"}`
	other, err := s.Put([]byte(handler))
	if err != nil {
		t.Fatal(err)
	}
	if err := unlock(); err != nil {
		t.Fatal(err)
	}
	for _, h := range []string{hash, other} {
		wantRecord(t, h, procRun(t, "scope", "list", "--store", dir, "--scope", h, "--part", "cases"), `{"option":"--scope","problem":"wrong kind of object"}`, 2)
	}
}

// The parts of a values description of padding strings.
const (
	padOpen  = `{"form":"values","values":[`
	padClose = `]}`
	padEach  = 65000 // the most bytes of one padding string
)

// padLength gives the length of the text of padValues for strings of total
// bytes together.
func padLength(total int) int {
	n := (total + padEach - 1) / padEach // the number of strings
	return len(padOpen) + total + 2*n + max(n-1, 0) + len(padClose)
}

// padSource gives the text of a scope source of kind function with LISTS
// as its inputs, the filter distinct, and outcomes of distinct strings of
// total bytes together, each string of at most padEach bytes and starting
// with its number. The text is canonical apart from the order of the
// fields, and it is built once, in one buffer.
func padSource(total int) []byte {
	head := `{"format":1,"type":"scope-source","kind":"function","inputs":` + listsText + `,"where":"distinct","outcomes":`
	b := make([]byte, 0, len(head)+padLength(total)+1)
	b = append(b, head...)
	b = append(b, padOpen...)
	run := bytes.Repeat([]byte("a"), padEach)
	for i := 0; total > 0; i++ {
		n := min(padEach, total)
		total -= n
		if i > 0 {
			b = append(b, ',')
		}
		s := append([]byte(fmt.Sprintf("%08d", i)), run[:max(n-8, 0)]...)
		b = append(b, '"')
		b = append(b, s[:n]...)
		b = append(b, '"')
	}
	b = append(b, padClose...)
	return append(b, '}')
}

// Step 9 on the built program. A scope with a filter is larger than its
// source. A scope of exactly the byte limit of the decoder fits. One byte
// more does not, and that comes before step 10, so a locked store makes no
// difference then.
func TestDocumentTooLarge(t *testing.T) {
	t.Parallel()
	const limit = 67108864
	scopeSize := func(pad int) int {
		return len(`{"filter":"`+distinctBits+`","format":1,"inputs":`) + len(canonicalOf(t, listsText)) +
			len(`,"kind":"function","outcomes":`) + padLength(pad) + len(`,"type":"scope"}`)
	}
	pad := limit - scopeSize(0)
	for range 5 {
		pad += limit - scopeSize(pad)
	}
	if scopeSize(pad) != limit {
		t.Fatalf("no padding gives a scope of %d bytes", limit)
	}
	if text := padSource(1000); len(text) != len(sourceDoc(listsText, `"distinct"`, ""))+padLength(1000) {
		t.Fatalf("the padding of 1000 bytes has %d bytes", len(text))
	}
	module := procFile(t, "module.star", distinctModule)
	bigFile := func(total int) string {
		path := filepath.Join(t.TempDir(), "source.json")
		if err := os.WriteFile(path, padSource(total), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}

	dir := procStore(t)
	src := bigFile(pad)
	got := procRun(t, "scope", "build", "--store", dir, "--source", src, "--module", module)
	_, scopeHash, found := strings.Cut(strings.TrimSuffix(got.out, "\"}\n"), `"scope":"`)
	if got.status != 0 || !strings.Contains(got.out, `"cases":16,"filtered":true,`) || !found || !format.IsHash(scopeHash) {
		t.Fatalf("a scope of %d bytes: status %d, output %q", limit, got.status, got.out)
	}
	fi, err := os.Stat(filepath.Join(dir, "objects", scopeHash[:2], scopeHash[2:]))
	if err != nil || fi.Size() != limit {
		t.Fatalf("the scope that was stored: %v, %v", fi, err)
	}
	wantObjects(t, dir, 5)

	dir = procStore(t)
	s, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	unlock, err := s.Lock(0)
	if err != nil {
		t.Fatal(err)
	}
	src = bigFile(pad + 1)
	got = procRun(t, "scope", "build", "--store", dir, "--source", src, "--module", module)
	if err := unlock(); err != nil {
		t.Fatal(err)
	}
	wantRecord(t, "one byte more", got, `{"at":null,"problem":"scope cannot be built","reason":"document too large"}`, 2)
	if got.took >= 10*time.Second {
		t.Fatalf("the command waited for the lock: %v", got.took)
	}
	wantObjects(t, dir, 0)
}
