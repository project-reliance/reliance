package dialect

import (
	"errors"
	"fmt"
	"strings"

	"go.starlark.net/starlark"
	"go.starlark.net/syntax"
)

// Need names one function that a command needs, with its number of parameters.
type Need struct {
	Name   string
	Params int
}

// Limits are the limits of the profile that the dialect enforces itself.
type Limits struct {
	Steps      uint64 // the step limit of one call, and of loading
	ValueBytes int    // the value size limit
}

// The steps of a load that the dialect reports (interface section 9.1).
const (
	stepParse     = "parse"
	stepRun       = "run"
	stepFunctions = "functions"
)

// The messages of the steps that the gate writes itself.
const (
	messageFail        = "fail was called"
	messageSteps       = "the step limit was reached"
	messageInterpreter = "the interpreter failed"
)

// LoadError says why a source does not load. Its fields are the fields of
// the problem record of interface section 9.1, apart from option.
type LoadError struct {
	Step    string // "parse", "run" or "functions"
	Line    int    // 0 when there is no place
	Column  int
	Message string // escaped and cut, ready for the record
}

func (e *LoadError) Error() string {
	if e.Line > 0 {
		return fmt.Sprintf("source does not load: %s at %d:%d: %s", e.Step, e.Line, e.Column, e.Message)
	}
	return fmt.Sprintf("source does not load: %s: %s", e.Step, e.Message)
}

// Module is a loaded source. It is frozen. Its methods are safe to call one
// after the other; a caller must not call them from two goroutines at once.
type Module struct {
	funcs map[string]*starlark.Function // the needed functions by name
	lim   Limits
}

// Load runs the steps parse, run and functions of interface section 5.1.
// The caller has tested the size and the UTF-8 of the source before.
func Load(source []byte, needs []Need, lim Limits) (m *Module, lerr *LoadError) {
	// No panic of the interpreter leaves the package.
	defer func() {
		if recover() != nil {
			m, lerr = nil, &LoadError{Step: stepRun, Message: messageInterpreter}
		}
	}()
	s := dialectSettings()
	_, prog, err := starlark.SourceProgramOptions(s.options, s.filename, source, s.predeclared.Has)
	if err != nil {
		return nil, parseError(err)
	}
	r := newRun(lim.Steps)
	globals, err := prog.Init(r.thread, s.predeclared)
	if err != nil {
		return nil, r.loadError(err)
	}
	// Nothing that a call does can change what a later call sees.
	globals.Freeze()
	funcs, lerr := neededFunctions(globals, needs)
	if lerr != nil {
		return nil, lerr
	}
	return &Module{funcs: funcs, lim: lim}, nil
}

// parseError gives the error of the step parse: the first error that the
// reader or the resolver reports, with its place.
func parseError(err error) *LoadError {
	var line, column int
	var msg string
	var syntaxErr syntax.Error
	if errors.As(err, &syntaxErr) {
		line, column = place(syntaxErr.Pos)
		msg = syntaxErr.Msg
	} else {
		line, column, msg = splitPlace(err.Error())
	}
	return &LoadError{Step: stepParse, Line: line, Column: column, Message: Escape(msg)}
}

// splitPlace reads the place in front of the text of an error of the
// resolver. Its first error writes itself as the file name, the line and
// the column, each followed by a colon, then a space and the message. The
// file name is always sourceName. A text of another form keeps no place.
func splitPlace(text string) (line, column int, msg string) {
	rest, ok := strings.CutPrefix(text, sourceName+":")
	if !ok {
		return 0, 0, text
	}
	line, rest, ok = cutNumber(rest, ":")
	if !ok {
		return 0, 0, text
	}
	column, rest, ok = cutNumber(rest, ": ")
	if !ok {
		return 0, 0, text
	}
	return line, column, rest
}

// cutNumber reads a whole number of 1 to 9 digits from the start of s, which
// must be followed by sep, and gives the text after sep.
func cutNumber(s, sep string) (int, string, bool) {
	n, i := 0, 0
	for ; i < len(s) && i < 10 && s[i] >= '0' && s[i] <= '9'; i++ {
		n = n*10 + int(s[i]-'0')
	}
	if i == 0 || i > 9 || n < 1 || !strings.HasPrefix(s[i:], sep) {
		return 0, "", false
	}
	return n, s[i+len(sep):], true
}

// place gives the line and the column of a position, or 0 for both when the
// interpreter gives no place.
func place(pos syntax.Position) (line, column int) {
	if pos.Line < 1 || pos.Col < 1 {
		return 0, 0
	}
	return int(pos.Line), int(pos.Col)
}

// neededFunctions finds every needed function in the frozen globals. When
// several fail, the first in the order of needs is reported.
func neededFunctions(globals starlark.StringDict, needs []Need) (map[string]*starlark.Function, *LoadError) {
	funcs := make(map[string]*starlark.Function, len(needs))
	for _, need := range needs {
		name := need.Name
		v, ok := globals[name]
		if !ok {
			return nil, functionsError("the function %s is missing", name)
		}
		// A function of the source, made by def or lambda. A built-in
		// function under a global name does not count.
		fn, ok := v.(*starlark.Function)
		if !ok {
			return nil, functionsError("%s is not a function of the source", name)
		}
		if fn.NumParams() != need.Params || fn.HasVarargs() || fn.HasKwargs() || fn.NumKwonlyParams() != 0 {
			return nil, functionsError("the function %s does not take exactly %d parameters", name, need.Params)
		}
		funcs[name] = fn
	}
	return funcs, nil
}

func functionsError(format string, args ...any) *LoadError {
	return &LoadError{Step: stepFunctions, Message: Escape(fmt.Sprintf(format, args...))}
}

// run is one run of the interpreter on a new thread. The thread has no
// Print and no Load function.
type run struct {
	thread  *starlark.Thread
	reached bool // the run reached the step limit
}

// newRun gives a run under the step limit. The interpreter calls
// OnMaxSteps when its counter is at or above the limit, and that alone
// says that a run reached it. The interpreter takes a limit of 0 as no
// limit at all. Every run counts 10 steps before its first check, so a
// limit of 1 stops at that check, as a limit of 0 must.
func newRun(steps uint64) *run {
	r := &run{thread: &starlark.Thread{Name: sourceName}}
	r.thread.OnMaxSteps = func(t *starlark.Thread) {
		r.reached = true
		t.Cancel(messageSteps)
	}
	r.thread.SetMaxExecutionSteps(max(steps, 1))
	return r
}

// loadError gives the error of the step run for the error that ended the
// top level of a source.
func (r *run) loadError(err error) *LoadError {
	var evalErr *starlark.EvalError
	line, column, msg := 0, 0, err.Error()
	if errors.As(err, &evalErr) {
		line, column = innermostPlace(evalErr.CallStack)
		msg = evalErr.Msg
	}
	switch {
	case r.reached:
		msg = messageSteps
	case errors.Is(err, errFail):
		msg = messageFail
	}
	return &LoadError{Step: stepRun, Line: line, Column: column, Message: Escape(msg)}
}

// innermostPlace gives the place of the innermost frame of the call stack
// whose position has a line above 0. Frames of built-in functions have no
// line, so the place is in the source.
func innermostPlace(stack starlark.CallStack) (line, column int) {
	for i := len(stack) - 1; i >= 0; i-- {
		if pos := stack[i].Pos; pos.Line > 0 {
			return place(pos)
		}
	}
	return 0, 0
}
