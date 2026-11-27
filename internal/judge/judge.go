// Package judge is the judge command of section 11 of the data format,
// without its command line. It reads a scope, tables and a coverage, then
// gives one verdict line for each artifact table on standard input.
package judge

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"

	"reliance/internal/format"
	"reliance/internal/scope"
	"reliance/internal/table"
)

// Options holds the limits of one run.
type Options struct {
	Limits format.Limits
	Sizes  scope.Sizes
}

// The exit statuses of section 11.4.
const (
	exitDone     = 0
	exitInput    = 2
	exitMachine  = 4
	exitInternal = 5
)

// The size of the buffers for standard output and for standard input. The
// input buffer is smaller when the byte limit is small, so that a run never
// holds much more than one line.
const (
	outBufferSize = 64 << 10
	maxReadBuffer = 64 << 10
	minReadBuffer = 16
)

var (
	usageLine     = line(record(format.Field{Key: "problem", Value: format.MustString("usage")}))
	gateFaultLine = line(record(format.Field{Key: "problem", Value: format.MustString("gate fault")}))
	malformed     = record(format.Field{Key: "verdict", Value: format.MustString("malformed")})
)

func record(fields ...format.Field) format.Value { return format.MustRecord(fields...) }

func line(v format.Value) []byte { return append(format.Canonical(v), '\n') }

func unusableLine(document string) []byte {
	return line(record(
		format.Field{Key: "document", Value: format.MustString(document)},
		format.Field{Key: "problem", Value: format.MustString("unusable")},
	))
}

// run holds the state of one run of the command.
type run struct {
	opt  Options
	out  *bufio.Writer
	diag *bufio.Writer

	sc  *scope.Function
	tb  *table.FunctionTables
	cov *table.Coverage
}

// Run is the judge command. It returns the exit status.
func Run(scopeFile, tablesFile, coverageFile string, in io.Reader, out, diag io.Writer, opt Options) (status int) {
	r := &run{opt: opt, out: bufio.NewWriterSize(out, outBufferSize), diag: bufio.NewWriter(diag)}
	defer r.diag.Flush()
	defer func() {
		if p := recover(); p != nil {
			r.say("judge: a fault inside the program")
			r.out.Flush()
			status = exitInternal
		}
	}()

	// The command line tests the range of each limit. This test stays for
	// every other caller.
	if opt.Limits.Check() != nil || opt.Sizes.Check() != nil {
		r.say("judge: a limit is outside its range")
		return r.finish(usageLine, exitInput)
	}
	if status, ok := r.readDocuments(scopeFile, tablesFile, coverageFile); !ok {
		return status
	}
	return r.judgeLines(in)
}

// finish writes one line and ends with the status, or with exit status 4
// when standard output cannot be written.
func (r *run) finish(text []byte, status int) int {
	if _, err := r.out.Write(text); err != nil {
		return r.outputFailed()
	}
	if err := r.out.Flush(); err != nil {
		return r.outputFailed()
	}
	return status
}

func (r *run) outputFailed() int {
	r.say("judge: standard output cannot be written")
	return exitMachine
}

// say writes one line for people. Every byte that is not printable ASCII
// is shown as an escape.
func (r *run) say(text string) {
	r.diag.WriteString(escape(text))
	r.diag.WriteByte('\n')
}

// escape keeps printable ASCII and writes every other byte, and the
// backslash, as \x and two hex digits.
func escape(s string) string {
	const hexDigits = "0123456789abcdef"
	out := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 0x20 && c <= 0x7e && c != '\\' {
			out = append(out, c)
			continue
		}
		out = append(out, '\\', 'x', hexDigits[c>>4], hexDigits[c&0xf])
	}
	return string(out)
}

// readDocuments reads the scope, the tables and the coverage, in this
// order. For the first unusable one it writes its line and gives false.
func (r *run) readDocuments(scopeFile, tablesFile, coverageFile string) (int, bool) {
	v, err := r.readFile(scopeFile)
	if err != nil {
		return r.unusable("scope", err), false
	}
	kind, err := scope.DocumentKind(v)
	if err != nil {
		return r.unusable("scope", err), false
	}
	if kind == "handler" {
		r.say("judge: the handler check is not built yet")
		return r.finish(gateFaultLine, exitInternal), false
	}
	if r.sc, err = scope.ParseFunction(v, r.opt.Sizes); err != nil {
		return r.unusable("scope", err), false
	}

	if v, err = r.readFile(tablesFile); err != nil {
		return r.unusable("tables", err), false
	}
	if r.tb, err = table.ParseFunctionTables(v, r.sc); err != nil {
		return r.unusable("tables", err), false
	}

	if v, err = r.readFile(coverageFile); err != nil {
		return r.unusable("coverage", err), false
	}
	if r.cov, err = table.ParseCoverage(v, r.tb.Hash(), r.sc.Cases()); err != nil {
		return r.unusable("coverage", err), false
	}
	return 0, true
}

// fileError is a file that cannot be read.
type fileError struct{ err error }

func (e *fileError) Error() string { return e.err.Error() }

// readFile reads at most one byte more than the byte limit and decodes the
// bytes with the strict decoder.
func (r *run) readFile(path string) (format.Value, error) {
	f, err := os.Open(path)
	if err != nil {
		return format.Value{}, &fileError{err}
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, int64(r.opt.Limits.MaxBytes)+1))
	if err != nil {
		return format.Value{}, &fileError{err}
	}
	return format.Decode(data, r.opt.Limits)
}

func (r *run) unusable(document string, err error) int {
	r.say("judge: the " + document + " document is unusable: " + reason(err))
	return r.finish(unusableLine(document), exitInput)
}

// reason names the rule that an error reports. It never copies bytes of a
// document, because a document comes from outside.
func reason(err error) string {
	var de *format.DecodeError
	var se *format.DocError
	var fe *fileError
	switch {
	case errors.As(err, &de):
		return "rule " + de.Rule + " at byte " + strconv.Itoa(de.Offset)
	case errors.As(err, &se):
		return "rule " + se.Rule
	case errors.Is(err, scope.ErrTooLarge):
		return err.Error()
	case errors.As(err, &fe):
		return "the file cannot be read: " + fe.Error()
	}
	return "an unknown problem"
}

// errOutputFlush stands for a failed flush of standard output before a
// read of standard input.
var errOutputFlush = errors.New("standard output cannot be flushed")

// flushingReader flushes the verdicts and the lines for people before every
// read of the input. A read of the input is where the program can wait for
// its caller, and the caller may wait for the verdicts of the lines it has
// sent. The buffered reader takes many lines with one read, so a file of
// many lines still goes out in large writes.
type flushingReader struct {
	in io.Reader
	r  *run
}

func (f *flushingReader) Read(p []byte) (int, error) {
	if err := f.r.out.Flush(); err != nil {
		return 0, errOutputFlush
	}
	// Nothing depends on the lines for people, so a failed flush of them
	// is dropped.
	f.r.diag.Flush()
	return f.in.Read(p)
}

// judgeLines gives one verdict for each line of standard input.
func (r *run) judgeLines(in io.Reader) int {
	lines := newLineReader(&flushingReader{in: in, r: r}, r.opt.Limits.MaxBytes)
	var text []byte
	for number := 1; ; number++ {
		data, over, err := lines.next()
		if err == io.EOF {
			break
		}
		if errors.Is(err, errOutputFlush) {
			return r.outputFailed()
		}
		if err != nil {
			r.say("judge: standard input cannot be read to its end")
			r.out.Flush()
			return exitMachine
		}
		verdict, why := r.verdict(data, over)
		if why != "" {
			r.say(fmt.Sprintf("judge: line %d is malformed: %s", number, why))
		}
		text = append(format.AppendCanonical(text[:0], verdict), '\n')
		if _, err := r.out.Write(text); err != nil {
			return r.outputFailed()
		}
	}
	if err := r.out.Flush(); err != nil {
		return r.outputFailed()
	}
	return exitDone
}

// verdict gives the verdict of one line, and for a malformed line the
// reason.
func (r *run) verdict(data []byte, over bool) (format.Value, string) {
	if over {
		return malformed, "the line has more bytes than the byte limit"
	}
	v, err := format.Decode(data, r.opt.Limits)
	if err != nil {
		return malformed, reason(err)
	}
	a, err := table.ParseFunctionArtifact(v, r.sc, r.opt.Sizes)
	if err != nil {
		return malformed, reason(err)
	}
	return table.CheckFunction(r.sc, r.tb, r.cov, a), ""
}

// lineReader splits standard input into lines (section 11.3). It holds at
// most the byte limit of one line, and a line that is longer is dropped up
// to its line feed without being kept.
type lineReader struct {
	r     *bufio.Reader
	limit int
	buf   []byte
}

func newLineReader(in io.Reader, limit int) *lineReader {
	size := min(max(limit+1, minReadBuffer), maxReadBuffer)
	return &lineReader{r: bufio.NewReaderSize(in, size), limit: limit}
}

// next gives the next line without its line feed, and true when the line
// has more bytes than the limit. At the end of the input it gives io.EOF.
// Any other error means the input could not be read to its end.
func (l *lineReader) next() ([]byte, bool, error) {
	l.buf = l.buf[:0]
	over, sawByte := false, false
	for {
		chunk, err := l.r.ReadSlice('\n')
		if len(chunk) > 0 {
			sawByte = true
		}
		ended := err == nil
		if ended {
			chunk = chunk[:len(chunk)-1]
		}
		if !over {
			if len(l.buf)+len(chunk) > l.limit {
				over = true
				l.buf = l.buf[:0]
			} else {
				l.buf = append(l.buf, chunk...)
			}
		}
		switch {
		case ended:
			return l.buf, over, nil
		case err == bufio.ErrBufferFull:
			continue
		case err == io.EOF:
			if !sawByte {
				return nil, false, io.EOF
			}
			// The last line has no line feed.
			return l.buf, over, nil
		default:
			return nil, false, err
		}
	}
}
