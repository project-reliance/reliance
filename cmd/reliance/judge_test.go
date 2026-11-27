package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// The documents and the stream of section 13.7.
const (
	scopeText    = `{"filter":null,"format":1,"inputs":{"form":"bool"},"kind":"function","outcomes":{"form":"bool"},"type":"scope"}`
	tablesText   = `{"clauses":[{"about":"value","name":"gives the opposite","rows":["01","10"]}],"format":1,"scope":"33ae88504523cd95d9412763a72846085063f4e20a8ad291f4425d71dcc9b0c0","type":"function-tables"}`
	coverageText = `{"format":1,"open":"00","tables":"74728e57f1e72eb4920e016028bf5619b193432ea3ab86eff54882983e95c9be","type":"coverage"}`
	artifactP    = `{"format":1,"outcomes":[{"kind":"value","value":true},{"kind":"value","value":false}],"scope":"33ae88504523cd95d9412763a72846085063f4e20a8ad291f4425d71dcc9b0c0","type":"function-artifact-table"}`
	artifactQ    = `{"format":1,"outcomes":[{"kind":"value","value":true},{"kind":"value","value":true}],"scope":"33ae88504523cd95d9412763a72846085063f4e20a8ad291f4425d71dcc9b0c0","type":"function-artifact-table"}`
	artifactP2   = "7b20227479706522203a202266756e6374696f6e2d61727469666163742d7461626c65222c092273636f7065223a2233336165383835303435323363643935643934313237363361373238343630383530363366346532306138616432393166343432356437316463633962306330222c20226f7574636f6d6573223a5b207b2276616c7565223a747275652c226b696e64223a2276616c7565227d2c207b226b696e64223a2276616c7565222c2276616c7565223a66616c73657d205d2c2022666f726d6174223a31207d"
	scopeHash    = "33ae88504523cd95d9412763a72846085063f4e20a8ad291f4425d71dcc9b0c0"

	streamSHA = "badbc80e48fe0e11c1a7a231f6f5b157a44103a94013abf473b32d4e67d4c586"
	outputSHA = "d80f6a6d79e2b772557abde29e5de32d2e637c5bcc978fddee84ec84d1167c6a"
)

// The large-length example.
const (
	longScope    = `{"filter":null,"format":1,"inputs":{"alphabet":"a","form":"string","max_len":3000000000,"min_len":3000000000},"kind":"function","outcomes":{"form":"bool"},"type":"scope"}`
	longTables   = `{"clauses":[{"about":"value","name":"gives true","rows":["01"]}],"format":1,"scope":"9ae8de9a9198d6634caff95a861c7480544553fa0a991009aa714b36b5a67c2e","type":"function-tables"}`
	longCoverage = `{"format":1,"open":"0","tables":"19b760f4dee9732c91d40e2b3c2cd410159f89a5e0756fdf3bad5c4c1a883510","type":"coverage"}`
	longInput    = `{"format":1,"outcomes":[{"kind":"value","value":true}],"scope":"9ae8de9a9198d6634caff95a861c7480544553fa0a991009aa714b36b5a67c2e","type":"function-artifact-table"}` + "\n" +
		`{"format":1,"outcomes":[{"kind":"value","value":false}],"scope":"9ae8de9a9198d6634caff95a861c7480544553fa0a991009aa714b36b5a67c2e","type":"function-artifact-table"}` + "\n"
	longOutputSHA = "523970716641dfaaa9a1dfa450ab9a3dd22b9a880773ccc498ad61daf9a1a6db"
)

func shaOf(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func writeDocs(t *testing.T, scopeDoc, tablesDoc, coverageDoc string) (string, string, string) {
	t.Helper()
	dir := t.TempDir()
	paths := make([]string, 3)
	for i, text := range []string{scopeDoc, tablesDoc, coverageDoc} {
		paths[i] = filepath.Join(dir, []string{"scope.json", "tables.json", "coverage.json"}[i])
		if err := os.WriteFile(paths[i], []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return paths[0], paths[1], paths[2]
}

func stream(t *testing.T) string {
	t.Helper()
	p2, err := hex.DecodeString(artifactP2)
	if err != nil {
		t.Fatal(err)
	}
	lines := []string{
		artifactP,
		artifactP + strings.Repeat(" ", 10),
		artifactP + strings.Repeat(" ", 11),
		artifactQ,
		"",
		artifactP + "\r",
		string(p2),
		`{"format":1,"outcomes":[{"kind":"value","value":true}],"scope":"` + scopeHash + `","type":"function-artifact-table"}`,
		`{"format":1,"outcomes":[{"kind":"limit"},{"kind":"value","value":false}],"scope":"` + scopeHash + `","type":"function-artifact-table"}`,
		coverageText,
		strings.Replace(artifactP, scopeHash, "a003ad02f252e292066140f772d963736fbc2ce720c9d0e1902a0838681fe071", 1),
		"{",
		artifactQ,
	}
	s := strings.Join(lines, "\n")
	if shaOf(s) != streamSHA {
		t.Fatal("the stream is not the one of section 13.7")
	}
	return s
}

func TestJudgeStream(t *testing.T) {
	sc, tb, cov := writeDocs(t, scopeText, tablesText, coverageText)
	input := stream(t)
	got := runArgs(strings.NewReader(input), "judge", "--scope", sc, "--tables", tb, "--coverage", cov, "--max-bytes", "204")
	if got.status != 0 || len(got.out) != 1774 || shaOf(got.out) != outputSHA {
		t.Fatalf("status %d, output of %d bytes:\n%s", got.status, len(got.out), got.out)
	}
	orders := [][]string{
		{"judge", "--max-bytes", "204", "--coverage", cov, "--tables", tb, "--scope", sc},
		{"judge", "--tables", tb, "--max-bytes", "204", "--scope", sc, "--coverage", cov},
		{"judge", "--scope", sc, "--tables", tb, "--coverage", cov, "--max-bytes", "204", "--max-cases", "9007199254740991"},
	}
	for _, args := range orders {
		expect(t, strings.Join(args, " "), runArgs(strings.NewReader(input), args...), got.out, 0)
	}
}

func TestJudgeUsage(t *testing.T) {
	sc, tb, cov := writeDocs(t, scopeText, tablesText, coverageText)
	base := []string{"judge", "--scope", sc, "--tables", tb, "--coverage", cov}
	with := func(extra ...string) []string { return append(append([]string{}, base...), extra...) }
	for _, args := range [][]string{
		{"judge", "--scope", sc, "--coverage", cov},
		with("--scope", sc),
		with("--max-cases", "0"),
		with("--max-cases", "01"),
		with("--max-cases", "-1"),
		with("--max-cases", "+1"),
		with("--max-cases", ""),
		with("--max-cases", "1x"),
		with("--max-cases=5"),
		with("--max-cases=5", "x"),
		with("--color", "yes"),
		with("--max-bytes"),
		with("--max-cases", "9007199254740992"),
		with("--max-bytes", "99999999999999999999"),
		with("--max-depth", "1", "--max-depth", "2"),
	} {
		in := &readCounter{}
		var out, errs bytes.Buffer
		got := run(args, in, &out, &errs)
		if got != 2 || out.String() != usage || in.reads != 0 {
			t.Fatalf("%q: status %d, output %q, %d reads", args, got, out.String(), in.reads)
		}
	}
}

// readCounter is standard input that counts its reads.
type readCounter struct{ reads int }

func (r *readCounter) Read([]byte) (int, error) {
	r.reads++
	return 0, nil
}

func TestJudgeEveryLimit(t *testing.T) {
	sc, tb, cov := writeDocs(t, scopeText, tablesText, coverageText)
	args := []string{"judge", "--scope", sc, "--tables", tb, "--coverage", cov,
		"--max-bytes", "204", "--max-depth", "64", "--max-elements", "8000000", "--max-value-bytes", "65536",
		"--max-cases", "100000", "--max-pairs", "5000000", "--max-monitor-states", "1000", "--max-combinations", "200000"}
	got := runArgs(strings.NewReader(stream(t)), args...)
	if got.status != 0 || shaOf(got.out) != outputSHA {
		t.Fatalf("status %d, output %q", got.status, got.out)
	}
	args[len(args)-1] = "1"
	expect(t, "a combination limit of 1", runArgs(strings.NewReader(""), args...), "", 0)
	got = runArgs(strings.NewReader(""), "judge", "--scope", sc, "--tables", tb, "--coverage", cov, "--max-bytes", "110")
	expect(t, "a byte limit of 110", got, `{"document":"scope","problem":"unusable"}`+"\n", 2)
}

const acceptedP = `{"clauses":[{"name":"gives an outcome","status":"established"},{"name":"gives the opposite","status":"established"}],"covered":2,"table":"5b4c1f59e9685eeb3068bc014969223a4ae314688dd26f3e0d33117fac141c94","verdict":"accepted"}` + "\n"

func TestJudgeLargestDepth(t *testing.T) {
	sc, tb, cov := writeDocs(t, scopeText, tablesText, coverageText)
	got := runArgs(strings.NewReader(artifactP), "judge", "--scope", sc, "--tables", tb, "--coverage", cov, "--max-depth", "10000")
	expect(t, "a depth limit of 10000", got, acceptedP, 0)

	missing := filepath.Join(t.TempDir(), "absent.json")
	in := &readCounter{}
	var out, errs bytes.Buffer
	status := run([]string{"judge", "--scope", missing, "--tables", tb, "--coverage", cov, "--max-depth", "10001"}, in, &out, &errs)
	if status != 2 || out.String() != usage || in.reads != 0 {
		t.Fatalf("a depth limit of 10001: status %d, output %q, %d reads", status, out.String(), in.reads)
	}
}

func TestJudgeLimitOutOfRange(t *testing.T) {
	_, tb, cov := writeDocs(t, scopeText, tablesText, coverageText)
	missing := filepath.Join(t.TempDir(), "absent.json")
	tests := []struct {
		name, value, line string
	}{
		{"--max-depth", "10001", "reliance judge: --max-depth takes a whole number from 1 to 10000"},
		{"--max-depth", "0", "reliance judge: --max-depth takes a whole number from 1 to 10000"},
		{"--max-bytes", "0", "reliance judge: --max-bytes takes a whole number from 1 to 9007199254740991"},
		{"--max-pairs", "9007199254740992", "reliance judge: --max-pairs takes a whole number from 1 to 9007199254740991"},
		{"--max-cases", "01", "reliance judge: --max-cases takes a whole number from 1 to 9007199254740991"},
		{"--max-elements", "abc", "reliance judge: --max-elements takes a whole number from 1 to 9007199254740991"},
	}
	for _, tt := range tests {
		args := []string{"judge", "--scope", missing, "--tables", tb, "--coverage", cov, tt.name, tt.value}
		in := &readCounter{}
		var out, errs bytes.Buffer
		status := run(args, in, &out, &errs)
		if status != 2 || out.String() != usage || errs.String() != tt.line+"\n" || in.reads != 0 {
			t.Fatalf("%s %s: status %d, output %q, stderr %q, %d reads", tt.name, tt.value, status, out.String(), errs.String(), in.reads)
		}
		if _, err := os.Lstat(missing); !os.IsNotExist(err) {
			t.Fatalf("%s %s: the scope file exists: %v", tt.name, tt.value, err)
		}
	}
}

// readLine reads one line from lines, or fails the test when none comes
// within 10 seconds.
func readLine(t *testing.T, lines <-chan string, what string) string {
	t.Helper()
	select {
	case l, ok := <-lines:
		if !ok {
			t.Fatalf("%s: the output ended", what)
		}
		return l
	case <-time.After(10 * time.Second):
		t.Fatalf("%s: no complete line within 10 seconds", what)
	}
	return ""
}

func TestJudgeAnswersEachLine(t *testing.T) {
	input := strings.SplitAfter(stream(t), "\n")
	expectAnswers(t, []string{input[0], input[1]})
}

// A complete line and the first bytes of the next one in one write must
// still get the verdict of the complete line before the program waits.
func TestJudgeAnswersALineFollowedByAPart(t *testing.T) {
	input := strings.SplitAfter(stream(t), "\n")
	expectAnswers(t, []string{input[0] + input[1][:10], input[1][10:]})
}

// expectAnswers runs judge on the files of section 13.7 with both streams
// as pipes. It writes each item of writes with one write call, keeps the
// input open, and then reads one verdict, which must be that of P. At the
// end it closes the input and expects no more output and exit status 0.
func expectAnswers(t *testing.T, writes []string) {
	t.Helper()
	path, err := builtProgram()
	if err != nil {
		t.Fatalf("build the program: %v", err)
	}
	sc, tb, cov := writeDocs(t, scopeText, tablesText, coverageText)
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "judge", "--scope", sc, "--tables", tb, "--coverage", cov, "--max-bytes", "204")
	cmd.Stderr = &cappedBuffer{cap: 1 << 20}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	// The buffer lets the reader end even when the test stops early.
	lines := make(chan string, 16)
	go func() {
		defer close(lines)
		r := bufio.NewReader(stdout)
		for {
			l, err := r.ReadString('\n')
			if err != nil {
				if l != "" {
					lines <- l
				}
				return
			}
			lines <- l
		}
	}()
	for i, w := range writes {
		if _, err := io.WriteString(stdin, w); err != nil {
			t.Fatal(err)
		}
		what := "the verdict after write " + strconv.Itoa(i+1)
		if got := readLine(t, lines, what); got != acceptedP {
			t.Fatalf("%s: %q", what, got)
		}
	}
	if err := stdin.Close(); err != nil {
		t.Fatal(err)
	}
	if l, ok := <-lines; ok {
		t.Fatalf("more output after the input ended: %q", l)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatalf("the program ended with %v", err)
	}
	if status := cmd.ProcessState.ExitCode(); status != 0 {
		t.Fatalf("exit status %d", status)
	}
}

// nestedP gives P with a list nested d deep in place of its second value.
func nestedP(d int) string {
	nested := strings.Repeat("[", d) + strings.Repeat("]", d)
	return `{"format":1,"outcomes":[{"kind":"value","value":true},{"kind":"value","value":` + nested + `}],"scope":"` + scopeHash + `","type":"function-artifact-table"}`
}

func TestJudgeDeepLines(t *testing.T) {
	sc, tb, cov := writeDocs(t, scopeText, tablesText, coverageText)
	line1, line2 := nestedP(9997), nestedP(9998)
	if len(line1) != 20183 || len(line2) != 20185 {
		t.Fatalf("lines of %d and %d bytes", len(line1), len(line2))
	}
	input := line1 + "\n" + line2 + "\n"
	if len(input) != 40370 || shaOf(input) != "613d99ddfa48fca462675e083edcd111ff80f6548439e288b4ea96d320063847" {
		t.Fatalf("input of %d bytes, SHA-256 %s", len(input), shaOf(input))
	}
	got := runArgs(strings.NewReader(input), "judge", "--scope", sc, "--tables", tb, "--coverage", cov, "--max-depth", "10000")
	want := `{"clauses":[{"count":1,"first":1,"name":"gives an outcome","status":"refuted"},{"name":"gives the opposite","status":"established"}],"covered":2,"table":"b4aef77192cc21593d1a7b45ab062096f4a27d1606b245e905c441308084f5c8","verdict":"rejected"}` + "\n" +
		`{"verdict":"malformed"}` + "\n"
	expect(t, "lines nested 9,997 and 9,998 deep", got, want, 0)
	if len(got.out) != 266 || shaOf(got.out) != "c48810d8024d61d214773de61d434d12b0b800dc8a8f593b28cbba0c6ce33d99" {
		t.Fatalf("output of %d bytes, SHA-256 %s", len(got.out), shaOf(got.out))
	}
}

func TestJudgeLongInput(t *testing.T) {
	sc, tb, cov := writeDocs(t, longScope, longTables, longCoverage)
	got := runArgs(strings.NewReader(longInput), "judge", "--scope", sc, "--tables", tb, "--coverage", cov, "--max-value-bytes", "4000000000")
	if got.status != 0 || len(got.out) != 452 || shaOf(got.out) != longOutputSHA {
		t.Fatalf("status %d, output of %d bytes:\n%s", got.status, len(got.out), got.out)
	}
}
