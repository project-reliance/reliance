package judge

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"reliance/internal/format"
	"reliance/internal/scope"
)

// The documents of section 13.7, as the text shown there.
const (
	scopeText    = `{"filter":null,"format":1,"inputs":{"form":"bool"},"kind":"function","outcomes":{"form":"bool"},"type":"scope"}`
	tablesText   = `{"clauses":[{"about":"value","name":"gives the opposite","rows":["01","10"]}],"format":1,"scope":"33ae88504523cd95d9412763a72846085063f4e20a8ad291f4425d71dcc9b0c0","type":"function-tables"}`
	coverageText = `{"format":1,"open":"00","tables":"74728e57f1e72eb4920e016028bf5619b193432ea3ab86eff54882983e95c9be","type":"coverage"}`
	bothOpenText = `{"format":1,"open":"11","tables":"74728e57f1e72eb4920e016028bf5619b193432ea3ab86eff54882983e95c9be","type":"coverage"}`
	artifactP    = `{"format":1,"outcomes":[{"kind":"value","value":true},{"kind":"value","value":false}],"scope":"33ae88504523cd95d9412763a72846085063f4e20a8ad291f4425d71dcc9b0c0","type":"function-artifact-table"}`
	artifactQ    = `{"format":1,"outcomes":[{"kind":"value","value":true},{"kind":"value","value":true}],"scope":"33ae88504523cd95d9412763a72846085063f4e20a8ad291f4425d71dcc9b0c0","type":"function-artifact-table"}`
	artifactP2   = "7b20227479706522203a202266756e6374696f6e2d61727469666163742d7461626c65222c092273636f7065223a2233336165383835303435323363643935643934313237363361373238343630383530363366346532306138616432393166343432356437316463633962306330222c20226f7574636f6d6573223a5b207b2276616c7565223a747275652c226b696e64223a2276616c7565227d2c207b226b696e64223a2276616c7565222c2276616c7565223a66616c73657d205d2c2022666f726d6174223a31207d"

	acceptedP = `{"clauses":[{"name":"gives an outcome","status":"established"},{"name":"gives the opposite","status":"established"}],"covered":2,"table":"5b4c1f59e9685eeb3068bc014969223a4ae314688dd26f3e0d33117fac141c94","verdict":"accepted"}`
	rejectedQ = `{"clauses":[{"name":"gives an outcome","status":"established"},{"count":1,"first":1,"name":"gives the opposite","status":"refuted"}],"covered":2,"table":"83224afe3f4d1753123b50ce2c5b794f17ea21e8398afe3765081c62c475160f","verdict":"rejected"}`
	limitLine = `{"clauses":[{"count":1,"first":0,"name":"gives an outcome","status":"refuted"},{"name":"gives the opposite","status":"established"}],"covered":2,"table":"8fb4e2a1f3756a6b887ddcc26c657f4fffa17fccaabffc77b6fd50a8a484dde2","verdict":"rejected"}`

	malformedLine     = `{"verdict":"malformed"}`
	scopeUnusable     = `{"document":"scope","problem":"unusable"}`
	tablesUnusable    = `{"document":"tables","problem":"unusable"}`
	coverageUnusable  = `{"document":"coverage","problem":"unusable"}`
	doorScopeText     = `{"events":{"form":"values","values":["open","close"]},"format":1,"kind":"handler","monitor":{"states":["closed","open"],"steps":[[[1,1],null],[null,[0,0]]]},"outputs":{"form":"values","values":["light-on","light-off"]},"type":"scope"}`
	doorScopeHash     = "a003ad02f252e292066140f772d963736fbc2ce720c9d0e1902a0838681fe071"
	oppositeScopeHash = "33ae88504523cd95d9412763a72846085063f4e20a8ad291f4425d71dcc9b0c0"
)

// The large-length example: one input, the string of 3,000,000,000 times a.
const (
	longScope    = `{"filter":null,"format":1,"inputs":{"alphabet":"a","form":"string","max_len":3000000000,"min_len":3000000000},"kind":"function","outcomes":{"form":"bool"},"type":"scope"}`
	longTables   = `{"clauses":[{"about":"value","name":"gives true","rows":["01"]}],"format":1,"scope":"9ae8de9a9198d6634caff95a861c7480544553fa0a991009aa714b36b5a67c2e","type":"function-tables"}`
	longCoverage = `{"format":1,"open":"0","tables":"19b760f4dee9732c91d40e2b3c2cd410159f89a5e0756fdf3bad5c4c1a883510","type":"coverage"}`
	longInput    = `{"format":1,"outcomes":[{"kind":"value","value":true}],"scope":"9ae8de9a9198d6634caff95a861c7480544553fa0a991009aa714b36b5a67c2e","type":"function-artifact-table"}` + "\n" +
		`{"format":1,"outcomes":[{"kind":"value","value":false}],"scope":"9ae8de9a9198d6634caff95a861c7480544553fa0a991009aa714b36b5a67c2e","type":"function-artifact-table"}` + "\n"
)

func fromHex(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func sha(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func defaults() Options {
	return Options{Limits: format.DefaultLimits(), Sizes: scope.DefaultSizes()}
}

func withBytes(n int) Options      { o := defaults(); o.Limits.MaxBytes = n; return o }
func withValueBytes(n int) Options { o := defaults(); o.Sizes.MaxValueBytes = n; return o }

// files writes the three documents into a new directory and gives their
// paths.
func files(t *testing.T, scopeDoc, tablesDoc, coverageDoc string) [3]string {
	t.Helper()
	dir := t.TempDir()
	var paths [3]string
	for i, text := range []string{scopeDoc, tablesDoc, coverageDoc} {
		paths[i] = filepath.Join(dir, []string{"scope.json", "tables.json", "coverage.json"}[i])
		if err := os.WriteFile(paths[i], []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return paths
}

func oppositeFiles(t *testing.T) [3]string {
	return files(t, scopeText, tablesText, coverageText)
}

type result struct {
	out    string
	diag   string
	status int
}

func judge(paths [3]string, in io.Reader, opt Options) result {
	var out, diag bytes.Buffer
	status := Run(paths[0], paths[1], paths[2], in, &out, &diag, opt)
	return result{out.String(), diag.String(), status}
}

func expectResult(t *testing.T, name string, got result, out string, status int) {
	t.Helper()
	if got.out != out || got.status != status {
		t.Fatalf("%s: status %d, output\n%s\nwant status %d, output\n%s\ndiagnostics:\n%s", name, got.status, got.out, status, out, got.diag)
	}
}

// noRead is standard input that must not be read.
type noRead struct{ read bool }

func (r *noRead) Read([]byte) (int, error) {
	r.read = true
	return 0, io.EOF
}

func expectUnusable(t *testing.T, name string, paths [3]string, opt Options, want string) {
	t.Helper()
	in := &noRead{}
	got := judge(paths, in, opt)
	expectResult(t, name, got, want+"\n", 2)
	if in.read {
		t.Fatalf("%s: standard input was read", name)
	}
}

// stream builds the thirteen lines of section 13.7.
func stream(t *testing.T) []byte {
	t.Helper()
	p := artifactP
	withoutSecond := `{"format":1,"outcomes":[{"kind":"value","value":true}],"scope":"` + oppositeScopeHash + `","type":"function-artifact-table"}`
	limitFirst := `{"format":1,"outcomes":[{"kind":"limit"},{"kind":"value","value":false}],"scope":"` + oppositeScopeHash + `","type":"function-artifact-table"}`
	otherScope := strings.Replace(p, oppositeScopeHash, doorScopeHash, 1)
	if len(withoutSecond) != 163 || len(limitFirst) != 181 {
		t.Fatalf("lines of %d and %d bytes", len(withoutSecond), len(limitFirst))
	}
	lines := []string{
		p,
		p + strings.Repeat(" ", 10),
		p + strings.Repeat(" ", 11),
		artifactQ,
		"",
		p + "\r",
		string(fromHex(t, artifactP2)),
		withoutSecond,
		limitFirst,
		coverageText,
		otherScope,
		"{",
		artifactQ,
	}
	return []byte(strings.Join(lines, "\n"))
}

func TestStream(t *testing.T) {
	input := stream(t)
	if len(input) != 2057 || sha(input) != "badbc80e48fe0e11c1a7a231f6f5b157a44103a94013abf473b32d4e67d4c586" {
		t.Fatalf("input of %d bytes, SHA-256 %s", len(input), sha(input))
	}
	got := judge(oppositeFiles(t), bytes.NewReader(input), withBytes(204))
	if got.status != 0 || len(got.out) != 1774 || sha([]byte(got.out)) != "d80f6a6d79e2b772557abde29e5de32d2e637c5bcc978fddee84ec84d1167c6a" {
		t.Fatalf("status %d, output of %d bytes:\n%s", got.status, len(got.out), got.out)
	}
	lines := strings.Split(got.out, "\n")
	if lines[0] != acceptedP || lines[3] != rejectedQ || lines[8] != limitLine {
		t.Fatalf("lines 1, 4 and 9:\n%s\n%s\n%s", lines[0], lines[3], lines[8])
	}
	if !strings.Contains(got.diag, "line 3 ") || !strings.Contains(got.diag, "line 12 ") {
		t.Fatalf("diagnostics do not name the lines:\n%s", got.diag)
	}

	again := judge(oppositeFiles(t), bytes.NewReader(append(input, '\n')), withBytes(204))
	expectResult(t, "one more line feed", again, got.out, 0)
}

func TestEmptyInput(t *testing.T) {
	expectResult(t, "no bytes", judge(oppositeFiles(t), strings.NewReader(""), defaults()), "", 0)
	expectResult(t, "one line feed", judge(oppositeFiles(t), strings.NewReader("\n"), defaults()), malformedLine+"\n", 0)
}

func TestByteLimitOfFiles(t *testing.T) {
	expectUnusable(t, "188", oppositeFiles(t), withBytes(188), tablesUnusable)
	expectUnusable(t, "110", oppositeFiles(t), withBytes(110), scopeUnusable)
	got := judge(oppositeFiles(t), strings.NewReader(artifactP), withBytes(194))
	expectResult(t, "every file within 194 bytes", got, acceptedP+"\n", 0)
}

func TestValueSizeLimit(t *testing.T) {
	text := strings.Replace(artifactP, `"value":false`, `"value":"`+strings.Repeat("x", 20)+`"`, 1)
	rejected := `{"clauses":[{"count":1,"first":1,"name":"gives an outcome","status":"refuted"},{"name":"gives the opposite","status":"established"}],"covered":2,"table":"77192f261a5dff2fcda8115b747ae892b65bb7f363aae0cac68c2105eed132f2","verdict":"rejected"}`
	expectResult(t, "default", judge(oppositeFiles(t), strings.NewReader(text), defaults()), rejected+"\n", 0)
	expectResult(t, "22", judge(oppositeFiles(t), strings.NewReader(text), withValueBytes(22)), rejected+"\n", 0)
	expectResult(t, "21", judge(oppositeFiles(t), strings.NewReader(text), withValueBytes(21)), malformedLine+"\n", 0)
	expectUnusable(t, "4", oppositeFiles(t), withValueBytes(4), scopeUnusable)
}

func TestBothOpen(t *testing.T) {
	paths := files(t, scopeText, tablesText, bothOpenText)
	input := artifactP + "\n" + strings.Split(string(stream(t)), "\n")[7] + "\n"
	got := judge(paths, strings.NewReader(input), defaults())
	want := `{"covered":0,"table":"5b4c1f59e9685eeb3068bc014969223a4ae314688dd26f3e0d33117fac141c94","verdict":"nothing-covered"}` + "\n" + malformedLine + "\n"
	expectResult(t, "both cases open", got, want, 0)
	v, err := format.Decode([]byte(bothOpenText), format.DefaultLimits())
	if err != nil || format.Hash(v) != "a7fcab403ac092121bc1b1d691376095de401989a9e14d978832990159e918dc" {
		t.Fatalf("coverage hash %s, %v", format.Hash(v), err)
	}
}

func TestUnusableScope(t *testing.T) {
	dir := t.TempDir()
	missing := oppositeFiles(t)
	missing[0] = filepath.Join(dir, "absent.json")
	expectUnusable(t, "a missing file", missing, defaults(), scopeUnusable)
	expectUnusable(t, "not JSON", files(t, "{scope}", tablesText, coverageText), defaults(), scopeUnusable)
	badDesc := strings.Replace(scopeText, `"inputs":{"form":"bool"}`, `"inputs":{"form":"int","min":2,"max":1}`, 1)
	expectUnusable(t, "breaks section 5", files(t, badDesc, tablesText, coverageText), defaults(), scopeUnusable)
	directory := oppositeFiles(t)
	directory[0] = dir
	expectUnusable(t, "a directory", directory, defaults(), scopeUnusable)
}

func TestUnusableTablesAndCoverage(t *testing.T) {
	otherScope := strings.Replace(tablesText, oppositeScopeHash, doorScopeHash, 1)
	threeRows := strings.Replace(tablesText, `["01","10"]`, `["01","10","11"]`, 1)
	handlerTables := `{"clauses":["light follows the door"],"format":1,"rows":[[{"allowed":["10"],"next":[1,null]}],[{"allowed":["01"],"next":[null,0]}]],"scope":"` + oppositeScopeHash + `","states":[{"scope":0,"situation":null},{"scope":1,"situation":null}],"type":"handler-tables"}`
	for name, text := range map[string]string{"another scope": otherScope, "three rows": threeRows, "handler tables": handlerTables} {
		expectUnusable(t, name, files(t, scopeText, text, coverageText), defaults(), tablesUnusable)
	}
	otherTables := strings.Replace(coverageText, "74728e57", "74728e58", 1)
	threeBits := strings.Replace(coverageText, `"00"`, `"000"`, 1)
	for name, text := range map[string]string{"other tables": otherTables, "three bits": threeBits} {
		expectUnusable(t, name, files(t, scopeText, tablesText, text), defaults(), coverageUnusable)
	}
	expectUnusable(t, "a bad scope and bad tables", files(t, "[]", "[]", coverageText), defaults(), scopeUnusable)
}

func TestUnusableLineBytes(t *testing.T) {
	want := fromHex(t, "7b22646f63756d656e74223a2273636f7065222c2270726f626c656d223a22756e757361626c65227d0a")
	got := judge(files(t, "", tablesText, coverageText), &noRead{}, defaults())
	if got.out != string(want) || len(want) != 42 {
		t.Fatalf("line %q", got.out)
	}
}

func TestCaseLimit(t *testing.T) {
	d := dedup(t)
	opt := defaults()
	opt.Sizes.MaxCases = 100
	expectUnusable(t, "121 cases with a case limit of 100", files(t, d.scope, d.tables, d.coverage), opt, scopeUnusable)
}

func TestMalformedLines(t *testing.T) {
	lines := []string{
		strings.Replace(artifactP, `{"kind":"value","value":true}`, `{"kind":"crash"}`, 1),
		strings.Replace(artifactP, `{"kind":"value","value":true}`, `{"kind":"value","value":true,"x":1}`, 1),
		strings.Replace(artifactP, `"format":1`, `"format":2`, 1),
		strings.Replace(artifactP, `function-artifact-table`, `handler-artifact-table`, 1),
	}
	for _, text := range lines {
		expectResult(t, text, judge(oppositeFiles(t), strings.NewReader(text+"\n"), defaults()), malformedLine+"\n", 0)
	}
}

// failingReader gives its bytes and then an error.
type failingReader struct{ r io.Reader }

func (f *failingReader) Read(p []byte) (int, error) {
	n, err := f.r.Read(p)
	if err == io.EOF {
		return n, errors.New("the input broke")
	}
	return n, err
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("the output broke") }

func TestReadFailure(t *testing.T) {
	in := &failingReader{strings.NewReader(artifactP + "\n" + artifactQ + "\n" + artifactP[:20])}
	expectResult(t, "a reader that fails", judge(oppositeFiles(t), in, defaults()), acceptedP+"\n"+rejectedQ+"\n", 4)
}

func TestWriteFailure(t *testing.T) {
	paths := oppositeFiles(t)
	var diag bytes.Buffer
	if status := Run(paths[0], paths[1], paths[2], strings.NewReader(artifactP), failingWriter{}, &diag, defaults()); status != 4 {
		t.Fatalf("status %d", status)
	}
	if status := Run(paths[0], paths[1], paths[2], &noRead{}, failingWriter{}, &diag, withBytes(110)); status != 4 {
		t.Fatalf("status %d for an unusable scope", status)
	}
}

func TestLimitOfZero(t *testing.T) {
	for _, opt := range []Options{withBytes(0), withValueBytes(0), {Limits: format.DefaultLimits()}} {
		expectResult(t, "a limit of 0", judge(oppositeFiles(t), &noRead{}, opt), `{"problem":"usage"}`+"\n", 2)
	}
	got := judge(oppositeFiles(t), &noRead{}, withBytes(0))
	if got.out != string(fromHex(t, "7b2270726f626c656d223a227573616765227d0a")) {
		t.Fatalf("usage line %q", got.out)
	}
}

func TestLimitOutsideRange(t *testing.T) {
	deep := defaults()
	deep.Limits.MaxDepth = format.LargestDepth + 1
	for _, opt := range []Options{withBytes(0), withValueBytes(0), deep} {
		got := judge(oppositeFiles(t), &noRead{}, opt)
		expectResult(t, "a limit outside its range", got, `{"problem":"usage"}`+"\n", 2)
		if got.diag != "judge: a limit is outside its range\n" {
			t.Fatalf("diagnostics %q", got.diag)
		}
	}
}

func TestHandlerScope(t *testing.T) {
	got := judge(files(t, doorScopeText, "", ""), &noRead{}, defaults())
	expectResult(t, "a handler scope", got, `{"problem":"gate fault"}`+"\n", 5)
	if !strings.Contains(got.diag, "the handler check is not built yet") {
		t.Fatalf("diagnostics %q", got.diag)
	}
}

func TestManyLines(t *testing.T) {
	var in strings.Builder
	var want strings.Builder
	for i := range 5000 {
		if i%3 == 0 {
			in.WriteString(artifactQ + "\n")
			want.WriteString(rejectedQ + "\n")
		} else {
			in.WriteString(artifactP + "\n")
			want.WriteString(acceptedP + "\n")
		}
	}
	expectResult(t, "5000 lines", judge(oppositeFiles(t), strings.NewReader(in.String()), defaults()), want.String(), 0)
}

func TestLongInput(t *testing.T) {
	if len(longInput) != 329 || sha([]byte(longInput)) != "11453da60e0b41bb3a8b7f7b4df4d3f701c3d5af23b0145df3d1f4f2e6aa9b33" {
		t.Fatalf("input of %d bytes", len(longInput))
	}
	paths := files(t, longScope, longTables, longCoverage)
	start := time.Now()
	got := judge(paths, strings.NewReader(longInput), withValueBytes(4000000000))
	if took := time.Since(start); took > 2*time.Second {
		t.Fatalf("the run took %v", took)
	}
	if got.status != 0 || len(got.out) != 452 || sha([]byte(got.out)) != "523970716641dfaaa9a1dfa450ab9a3dd22b9a880773ccc498ad61daf9a1a6db" {
		t.Fatalf("status %d, output of %d bytes:\n%s%s", got.status, len(got.out), got.out, got.diag)
	}
	expectUnusable(t, "default sizes", paths, defaults(), scopeUnusable)
}

// countingReader gives a line of n spaces, a line feed, and then rest. It
// never holds the line, and it records the largest read it was asked for.
type countingReader struct {
	n        int
	rest     *strings.Reader
	given    int
	largest  int
	finished bool
}

func (c *countingReader) Read(p []byte) (int, error) {
	c.largest = max(c.largest, len(p))
	if c.given < c.n {
		k := min(len(p), c.n-c.given)
		for i := range k {
			p[i] = ' '
		}
		c.given += k
		return k, nil
	}
	if c.given == c.n {
		c.given++
		p[0] = '\n'
		return 1, nil
	}
	return c.rest.Read(p)
}

func TestLongLineIsNotHeld(t *testing.T) {
	in := &countingReader{n: 3000000, rest: strings.NewReader(artifactP)}
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	got := judge(oppositeFiles(t), in, withBytes(1000))
	runtime.ReadMemStats(&after)
	expectResult(t, "a line of 3,000,000 bytes", got, malformedLine+"\n"+acceptedP+"\n", 0)
	if in.largest > 2*1000+64 {
		t.Fatalf("a read of %d bytes was asked for", in.largest)
	}
	if grew := after.TotalAlloc - before.TotalAlloc; grew > 1000000 {
		t.Fatalf("the run allocated %d bytes", grew)
	}
}

func TestEscape(t *testing.T) {
	if got := escape("a\x1bb\\c\xc3\xa9 ~\x7f"); got != `a\x1bb\x5cc\xc3\xa9 ~\x7f` {
		t.Fatalf("escape gives %q", got)
	}
}

// The documents of section 13.3, built once for the test binary.
type dedupFiles struct {
	scope, tables, coverage string
	artifacts               []string
	verdicts                []string
}

var dedupOnce = sync.OnceValue(buildDedup)

func dedup(t *testing.T) *dedupFiles {
	t.Helper()
	return dedupOnce()
}

func buildDedup() *dedupFiles {
	const scopeHash = "6473ffcd362f0c0a609eff095fb2371c2bfb9a4901e86802d848f61a50da0a5a"
	d := &dedupFiles{scope: `{"filter":null,"format":1,"inputs":{"form":"list","item":{"form":"values","values":["A","B","C"]},"max_len":4,"min_len":0},"kind":"function","outcomes":{"form":"list","item":{"form":"values","values":["A","B","C"]},"max_len":4,"min_len":0},"type":"scope"}`}
	lists := [][]string{{}}
	level := [][]string{{}}
	for range 4 {
		var next [][]string
		for _, prefix := range level {
			for _, id := range []string{"A", "B", "C"} {
				next = append(next, append(slices.Clone(prefix), id))
			}
		}
		lists, level = append(lists, next...), next
	}
	first := func(x []string) []string {
		out := []string{}
		for _, id := range x {
			if !slices.Contains(out, id) {
				out = append(out, id)
			}
		}
		return out
	}
	last := func(x []string) []string {
		out := []string{}
		for i, id := range x {
			if !slices.Contains(x[i+1:], id) {
				out = append(out, id)
			}
		}
		return out
	}
	sorted := func(x []string) []string { out := first(x); slices.Sort(out); return out }
	set := func(x []string) string { return strings.Join(sorted(x), "") }
	listText := func(x []string) string {
		if len(x) == 0 {
			return "[]"
		}
		return `["` + strings.Join(x, `","`) + `"]`
	}

	clause := func(name string, allow func(x, y []string) bool) string {
		rows := make([]string, len(lists))
		for i, x := range lists {
			var b strings.Builder
			for _, y := range lists {
				if allow(x, y) {
					b.WriteByte('1')
				} else {
					b.WriteByte('0')
				}
			}
			rows[i] = `"` + b.String() + `"`
		}
		return `{"about":"value","name":"` + name + `","rows":[` + strings.Join(rows, ",") + `]}`
	}
	d.tables = `{"clauses":[` +
		clause("same IDs", func(x, y []string) bool { return set(x) == set(y) }) + "," +
		clause("no duplicates", func(_, y []string) bool { return len(first(y)) == len(y) }) + "," +
		clause("first-seen order", func(x, y []string) bool { return slices.Equal(y, first(x)) }) +
		`],"format":1,"scope":"` + scopeHash + `","type":"function-tables"}`
	d.coverage = `{"format":1,"open":"` + strings.Repeat("0", 121) + `","tables":"6be432c08fa35fda376861355c9ff41f42eb0c913c338e4f7699cd5c08cb82ec","type":"coverage"}`

	type refuted struct {
		name         string
		first, count int
	}
	add := func(hash string, refutes []refuted, outcome func(x []string) string) {
		outcomes := make([]string, len(lists))
		for i, x := range lists {
			outcomes[i] = outcome(x)
		}
		d.artifacts = append(d.artifacts, `{"format":1,"outcomes":[`+strings.Join(outcomes, ",")+`],"scope":"`+scopeHash+`","type":"function-artifact-table"}`)
		var parts []string
		for _, name := range []string{"gives an outcome", "same IDs", "no duplicates", "first-seen order"} {
			part := `{"name":"` + name + `","status":"established"}`
			for _, r := range refutes {
				if r.name == name {
					part = `{"count":` + strconv.Itoa(r.count) + `,"first":` + strconv.Itoa(r.first) + `,"name":"` + name + `","status":"refuted"}`
				}
			}
			parts = append(parts, part)
		}
		verdict := "accepted"
		if len(refutes) > 0 {
			verdict = "rejected"
		}
		d.verdicts = append(d.verdicts, `{"clauses":[`+strings.Join(parts, ",")+`],"covered":121,"table":"`+hash+`","verdict":"`+verdict+`"}`)
	}
	value := func(x []string) string { return `{"kind":"value","value":` + listText(x) + `}` }
	gives := func(x []string) string { return value(first(x)) }
	add("ef21d748df880e0b5a88876801299d36bb5267d53f1cf90c89ccb79f276da27e", nil, gives)
	add("77d9362958dfaf22b18194c6bbb84cb8ead4228b3ff5f587158302ff01cfb815", []refuted{{"first-seen order", 7, 68}},
		func(x []string) string { return value(sorted(x)) })
	add("42af8a02d0e320cbe2defa01b2e8057d3b55960f6b75629fe41f9fc76ece430c", []refuted{{"first-seen order", 16, 42}},
		func(x []string) string { return value(last(x)) })
	add("8a639148c682a6d0648a471d666b344156f763660ea22014d4c7f38fb76ac9bf", []refuted{{"same IDs", 1, 120}, {"first-seen order", 1, 120}},
		func([]string) string { return value(nil) })
	add("f038d543e802e03f2325400bebb5734516f8b2226f2af637f5c1dca53724ec4e", []refuted{{"gives an outcome", 0, 1}},
		func(x []string) string {
			if len(x) == 0 {
				return `{"kind":"error"}`
			}
			return gives(x)
		})
	add("25811e6acd1bd0e8fcbf5ee1f6b349f8bd21550a148c146af0b2d5d1657884ef", []refuted{{"gives an outcome", 40, 3}},
		func(x []string) string {
			if len(x) == 4 && len(first(x)) == 1 {
				return `{"kind":"fault"}`
			}
			return gives(x)
		})
	add("3f6ea62f82afc420f04809398bf0355c7939536c4886fec0d2ac16ddecf02c79", []refuted{{"gives an outcome", 0, 1}},
		func(x []string) string {
			if len(x) == 0 {
				return value([]string{"D"})
			}
			return gives(x)
		})
	return d
}

// A scope with 1 case and 9007199254740991 outcomes, at the largest pair
// limit.
const (
	wideScope     = `{"filter":null,"format":1,"inputs":{"form":"values","values":[0]},"kind":"function","outcomes":{"form":"int","max":9007199254740990,"min":0},"type":"scope"}`
	wideScopeHash = "e87b6bac02a50017f6534060071e8caecc6da6bffdb6f32563f76bd524ca57db"
	wideShortRow  = `{"clauses":[{"about":"value","name":"short row","rows":["01"]}],"format":1,"scope":"e87b6bac02a50017f6534060071e8caecc6da6bffdb6f32563f76bd524ca57db","type":"function-tables"}`
	wideErrorOnly = `{"clauses":[{"about":"error","cases":"0","name":"never an error"}],"format":1,"scope":"e87b6bac02a50017f6534060071e8caecc6da6bffdb6f32563f76bd524ca57db","type":"function-tables"}`
	wideCoverage  = `{"format":1,"open":"0","tables":"2cd9638c23b7438426b7d832d3730a897b6e18721cdaf3353eb5314058d6ecf2","type":"coverage"}`
	wideInputSHA  = "e5e3cac86af02801817a111e4243650bcfa381acc538ee32cfbd8593b95bda90"
	wideOutputSHA = "c4ea8eb304ff8c4cfdb81805890d57ff784fb74e565075d226cbed5f03a7d7f4"
)

func widePairs() Options {
	o := defaults()
	o.Sizes.MaxPairs = format.MaxInt
	return o
}

func TestWideScopeShortRow(t *testing.T) {
	v, err := format.Decode([]byte(wideShortRow), format.DefaultLimits())
	if err != nil {
		t.Fatal(err)
	}
	coverage := `{"format":1,"open":"0","tables":"` + format.Hash(v) + `","type":"coverage"}`
	expectUnusable(t, "a short row", files(t, wideScope, wideShortRow, coverage), widePairs(), tablesUnusable)
}

func TestWideScopeErrorClause(t *testing.T) {
	outcomes := []string{
		`{"kind":"value","value":5}`,
		`{"kind":"value","value":9007199254740990}`,
		`{"kind":"value","value":9007199254740991}`,
		`{"kind":"error"}`,
		`{"kind":"value","value":-1}`,
		`{"kind":"value","value":true}`,
	}
	var in strings.Builder
	for _, o := range outcomes {
		in.WriteString(`{"format":1,"outcomes":[` + o + `],"scope":"` + wideScopeHash + `","type":"function-artifact-table"}` + "\n")
	}
	input := in.String()
	if len(input) != 990 || sha([]byte(input)) != wideInputSHA {
		t.Fatalf("input of %d bytes, SHA-256 %s", len(input), sha([]byte(input)))
	}
	got := judge(files(t, wideScope, wideErrorOnly, wideCoverage), strings.NewReader(input), widePairs())
	if got.status != 0 || len(got.out) != 1396 || sha([]byte(got.out)) != wideOutputSHA {
		t.Fatalf("status %d, output of %d bytes:\n%s%s", got.status, len(got.out), got.out, got.diag)
	}
	lines := strings.Split(strings.TrimSuffix(got.out, "\n"), "\n")
	builtInRefuted := `{"count":1,"first":0,"name":"gives an outcome","status":"refuted"}`
	errorRefuted := `{"count":1,"first":0,"name":"never an error","status":"refuted"}`
	for i, l := range lines {
		accepted := strings.HasSuffix(l, `"verdict":"accepted"}`)
		switch i {
		case 0, 1:
			if !accepted {
				t.Fatalf("line %d: %s", i+1, l)
			}
		case 2, 4, 5:
			if accepted || !strings.Contains(l, builtInRefuted) {
				t.Fatalf("line %d: %s", i+1, l)
			}
		case 3:
			if accepted || !strings.Contains(l, errorRefuted) {
				t.Fatalf("line %d: %s", i+1, l)
			}
		}
	}
	if len(lines) != 6 {
		t.Fatalf("%d lines", len(lines))
	}
}

// wholeReader gives its whole text in the first read and counts the reads
// that gave bytes.
type wholeReader struct {
	text  []byte
	reads int
}

func (w *wholeReader) Read(p []byte) (int, error) {
	if len(w.text) == 0 {
		return 0, io.EOF
	}
	if len(p) < len(w.text) {
		return 0, errors.New("the read is too small for the whole text")
	}
	w.reads++
	n := copy(p, w.text)
	w.text = w.text[n:]
	return n, nil
}

// countingWriter keeps what it is given and counts its calls.
type countingWriter struct {
	buf   bytes.Buffer
	calls int
}

func (c *countingWriter) Write(p []byte) (int, error) {
	c.calls++
	return c.buf.Write(p)
}

func TestStreamInOneRead(t *testing.T) {
	paths := oppositeFiles(t)
	src := &wholeReader{text: stream(t)}
	// The read buffer of the judge holds one line at the byte limit 204,
	// so a buffer of this size in front of the source makes the source
	// give the whole stream in one read.
	in := bufio.NewReaderSize(src, 4096)
	var out, diag bytes.Buffer
	status := Run(paths[0], paths[1], paths[2], in, &out, &diag, withBytes(204))
	got := out.Bytes()
	if status != 0 || len(got) != 1774 || sha(got) != "d80f6a6d79e2b772557abde29e5de32d2e637c5bcc978fddee84ec84d1167c6a" {
		t.Fatalf("status %d, output of %d bytes:\n%s", status, len(got), got)
	}
	if src.reads != 1 {
		t.Fatalf("the stream came in %d reads", src.reads)
	}
}

// byteReader gives one byte for each read. Before each read it checks that
// every complete line given so far has its verdict on standard output and,
// when the line is malformed, its line on standard error.
type byteReader struct {
	t         *testing.T
	text      []byte
	lines     int
	malformed map[int]bool
	out       *countingWriter
	diag      *countingWriter
	failed    bool
	ended     bool
	lastWasLF bool
}

func (b *byteReader) Read(p []byte) (int, error) {
	if b.failed {
		return 0, errors.New("the reader stopped after a failed check")
	}
	if len(b.text) == 0 && !b.ended {
		// The end of the input completes the last line when no line feed
		// follows it.
		b.ended = true
		if !b.lastWasLF {
			b.lines++
		}
		return 0, io.EOF
	}
	if got := bytes.Count(b.out.buf.Bytes(), []byte("\n")); got != b.lines {
		b.failed = true
		b.t.Errorf("after %d lines, %d verdicts were written before the next read", b.lines, got)
	}
	explained := 0
	for k := range b.malformed {
		if k <= b.lines {
			explained++
		}
	}
	if got := bytes.Count(b.diag.buf.Bytes(), []byte("\n")); got != explained {
		b.failed = true
		b.t.Errorf("after %d lines, %d lines for people were written before the next read, want %d", b.lines, got, explained)
	}
	if len(b.text) == 0 {
		return 0, io.EOF
	}
	if len(p) == 0 {
		return 0, nil
	}
	p[0] = b.text[0]
	b.text = b.text[1:]
	b.lastWasLF = p[0] == '\n'
	if b.lastWasLF {
		b.lines++
	}
	return 1, nil
}

func TestStreamOneByteAtATime(t *testing.T) {
	paths := oppositeFiles(t)
	out, diag := &countingWriter{}, &countingWriter{}
	in := &byteReader{t: t, text: stream(t), out: out, diag: diag,
		malformed: map[int]bool{3: true, 5: true, 8: true, 10: true, 11: true, 12: true}}
	status := Run(paths[0], paths[1], paths[2], in, out, diag, withBytes(204))
	got := out.buf.Bytes()
	if status != 0 || len(got) != 1774 || sha(got) != "d80f6a6d79e2b772557abde29e5de32d2e637c5bcc978fddee84ec84d1167c6a" {
		t.Fatalf("status %d, output of %d bytes:\n%s", status, len(got), got)
	}
	if out.calls < 13 {
		t.Fatalf("the output went out in %d writes for 13 lines", out.calls)
	}
}

func TestDedupArtifacts(t *testing.T) {
	d := dedup(t)
	got := judge(files(t, d.scope, d.tables, d.coverage), strings.NewReader(strings.Join(d.artifacts, "\n")), defaults())
	expectResult(t, "the seven artifacts of section 13.3", got, strings.Join(d.verdicts, "\n")+"\n", 0)
}
