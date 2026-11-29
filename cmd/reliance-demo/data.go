package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"unicode/utf8"

	"reliance/internal/format"
)

// The saved story is a folder of four documents, read with the strict
// decoder:
//
//	assistant-a.json, assistant-b.json  {"format":1,"type":"demo-session","account":A,"steps":[STEP, ...]}
//	maintainer.json  {"format":1,"type":"demo-console","account":A,"task":"P/T","steps":[LINE, ...],"end":END}
//	build.json       {"format":1,"type":"demo-build","account":A,"task":"P/T@N","steps":[COMMAND, ...]}
//	                 the first COMMAND is the one accept, and at least one call follows
//
// with
//
//	STEP     {"note":TEXT,"tool":"propose"|"read"|"submit","arguments":REC,"expect":EXPECT}
//	         or {"wait":"maintainer"}, the point where the maintainer's
//	         console runs while the session stays open
//	LINE     {"note":TEXT,"screen":[TEXT, ...],"prompt":TEXT,"input":TEXT}: the
//	         console must show each line of screen, then ask with prompt;
//	         the maintainer types input
//	END      {"note":TEXT,"screen":[TEXT, ...],"status":N}
//	COMMAND  {"note":TEXT,"command":"accept","source":NAME,"status":N,"expect":EXPECT}
//	         or {"note":TEXT,"command":"call","input":V,"status":N,"expect":EXPECT}
//	EXPECT   a record from paths to values. A path is keys and list indexes
//	         joined by ".", such as "question.options.0.candidates"; a path
//	         that ends with "#" names the length of a list.
//
// An argument or an expected value may hold a placeholder, a record with
// one field that starts with "$":
//
//	{"$from":"head"}     the head of the last reply of the session
//	{"$from":"release"}  the release of the last accept
//	{"$text":NAME}       the text of the file NAME of the examples folder
//	{"$doc":NAME,"drop":[KEY, ...]}  the document in that file without the
//	                     fields KEY ("drop" may be left out)

// maxDataFile bounds a file of the saved story or of the examples.
const maxDataFile = 4 << 20

type session struct {
	file    string
	account string
	steps   []sessionStep
}

type sessionStep struct {
	wait      bool
	note      string
	tool      string
	arguments format.Value
	expect    format.Value
}

type consoleScript struct {
	account string
	task    string
	steps   []consoleStep
	end     consoleEnd
}

type consoleStep struct {
	note, prompt, input string
	screen              []string
}

type consoleEnd struct {
	note   string
	screen []string
	status int
}

type buildScript struct {
	account string
	task    string
	steps   []buildStep
}

type buildStep struct {
	note    string
	command string
	source  string       // accept: a file of the examples folder
	input   format.Value // call: the input value
	status  int
	expect  format.Value
}

// readFile reads a regular file of at most maxDataFile bytes without
// waiting on an entry that is not one.
func readFile(path string) ([]byte, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", path)
	}
	data, err := io.ReadAll(io.LimitReader(f, maxDataFile+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxDataFile {
		return nil, fmt.Errorf("%s has more than %d bytes", path, maxDataFile)
	}
	return data, nil
}

func readDocument(path, typ string, names ...string) (*format.Fields, error) {
	data, err := readFile(path)
	if err != nil {
		return nil, err
	}
	v, err := format.Decode(data, format.DefaultLimits())
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	f, err := format.ReadDocument(v, typ, names...)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return f, nil
}

func readAccount(f *format.Fields) (string, error) {
	account, err := f.String("account")
	if err != nil {
		return "", err
	}
	if !isAccountName(account) {
		return "", fmt.Errorf("%q is not an account name", account)
	}
	return account, nil
}

func readStrings(f *format.Fields, key string) ([]string, error) {
	items, err := f.List(key)
	if err != nil {
		return nil, err
	}
	out := make([]string, len(items))
	for i, item := range items {
		s, ok := item.AsString()
		if !ok {
			return nil, fmt.Errorf("%s[%d] is not a string", f.Path(key), i)
		}
		out[i] = s
	}
	return out, nil
}

func readRecordField(f *format.Fields, key string) (format.Value, error) {
	v := f.Value(key)
	if v.Kind() != format.KindRecord {
		return format.Value{}, fmt.Errorf("%s is not a record", f.Path(key))
	}
	return v, nil
}

func readSession(path string) (*session, error) {
	f, err := readDocument(path, "demo-session", "account", "steps")
	if err != nil {
		return nil, err
	}
	s := &session{file: filepath.Base(path)}
	if s.account, err = readAccount(f); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	items, err := f.List("steps")
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	for i, item := range items {
		at := fmt.Sprintf("steps[%d]", i)
		if _, isWait := item.Get("wait"); isWait {
			w, err := format.ReadRecord(item, at, "wait")
			if err != nil {
				return nil, fmt.Errorf("%s: %w", path, err)
			}
			if what, _ := w.String("wait"); what != "maintainer" {
				return nil, fmt.Errorf("%s: %s waits for %q, not the maintainer", path, at, what)
			}
			s.steps = append(s.steps, sessionStep{wait: true})
			continue
		}
		r, err := format.ReadRecord(item, at, "note", "tool", "arguments", "expect")
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		var st sessionStep
		if st.note, err = r.String("note"); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		if st.tool, err = r.String("tool"); err != nil || !slices.Contains([]string{"propose", "read", "submit"}, st.tool) {
			return nil, fmt.Errorf("%s: %s names no tool of the adapter", path, at)
		}
		if st.arguments, err = readRecordField(r, "arguments"); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		if st.expect, err = readRecordField(r, "expect"); err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		s.steps = append(s.steps, st)
	}
	return s, nil
}

func readConsole(path string) (*consoleScript, error) {
	f, err := readDocument(path, "demo-console", "account", "task", "steps", "end")
	if err != nil {
		return nil, err
	}
	c := &consoleScript{}
	if c.account, err = readAccount(f); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if c.task, err = f.String("task"); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	items, err := f.List("steps")
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	for i, item := range items {
		r, err := format.ReadRecord(item, fmt.Sprintf("steps[%d]", i), "note", "screen", "prompt", "input")
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		var st consoleStep
		if st.note, err = r.String("note"); err == nil {
			if st.prompt, err = r.String("prompt"); err == nil {
				if st.input, err = r.String("input"); err == nil {
					st.screen, err = readStrings(r, "screen")
				}
			}
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		if strings.ContainsAny(st.input, "\r\n") {
			return nil, fmt.Errorf("%s: the input of steps[%d] is not one line", path, i)
		}
		c.steps = append(c.steps, st)
	}
	end, err := format.ReadRecord(f.Value("end"), "end", "note", "screen", "status")
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if c.end.note, err = end.String("note"); err == nil {
		if c.end.screen, err = readStrings(end, "screen"); err == nil {
			c.end.status, err = end.Count("status")
		}
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return c, nil
}

func readBuild(path string) (*buildScript, error) {
	f, err := readDocument(path, "demo-build", "account", "task", "steps")
	if err != nil {
		return nil, err
	}
	b := &buildScript{}
	if b.account, err = readAccount(f); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if b.task, err = f.String("task"); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	items, err := f.List("steps")
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	for i, item := range items {
		at := fmt.Sprintf("steps[%d]", i)
		command, _ := item.Get("command")
		name, _ := command.AsString()
		var r *format.Fields
		switch name {
		case "accept":
			r, err = format.ReadRecord(item, at, "note", "command", "source", "status", "expect")
		case "call":
			r, err = format.ReadRecord(item, at, "note", "command", "input", "status", "expect")
		default:
			err = fmt.Errorf("%s names no build command", at)
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		st := buildStep{command: name, input: r.Value("input")}
		if st.note, err = r.String("note"); err == nil {
			if st.status, err = r.Count("status"); err == nil {
				st.expect, err = readRecordField(r, "expect")
			}
		}
		if err == nil && name == "accept" {
			if st.source, err = r.String("source"); err == nil && !isPlainName(st.source) {
				err = fmt.Errorf("%s.source is not a file name", at)
			}
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
		b.steps = append(b.steps, st)
	}
	// The build accepts once, first, and calls what it accepted, so the
	// story cannot end as told without a release and a call of it.
	accepts, calls := 0, 0
	for _, st := range b.steps {
		switch st.command {
		case "accept":
			accepts++
		case "call":
			calls++
		}
	}
	switch {
	case len(b.steps) == 0 || b.steps[0].command != "accept":
		return nil, fmt.Errorf("%s: the build script does not start with an accept", path)
	case accepts > 1:
		return nil, fmt.Errorf("%s: the build script has more than one accept", path)
	case calls == 0:
		return nil, fmt.Errorf("%s: the build script has no call step", path)
	}
	return b, nil
}

// places holds what a placeholder can name: the examples folder and the
// values of the replies so far.
type places struct {
	examples string
	head     string
	release  string
}

// isPlainName reports whether s names a file in a folder and nothing
// outside it.
func isPlainName(s string) bool {
	return s != "" && s != "." && s != ".." && !strings.ContainsAny(s, "/\x00") && format.IsPrintableASCII(s)
}

// example reads a file of the examples folder.
func (p *places) example(name string) ([]byte, error) {
	if !isPlainName(name) {
		return nil, fmt.Errorf("%q is not a file name", name)
	}
	return readFile(filepath.Join(p.examples, name))
}

// fill gives v with every placeholder replaced.
func fill(v format.Value, p *places) (format.Value, error) {
	switch v.Kind() {
	case format.KindList:
		items, _ := v.AsList()
		out := make([]format.Value, len(items))
		for i, item := range items {
			filled, err := fill(item, p)
			if err != nil {
				return format.Value{}, err
			}
			out[i] = filled
		}
		return format.List(out), nil
	case format.KindRecord:
		fields, _ := v.AsRecord()
		if slices.ContainsFunc(fields, func(f format.Field) bool { return strings.HasPrefix(f.Key, "$") }) {
			return placeholder(v, p)
		}
		out := make([]format.Field, len(fields))
		for i, f := range fields {
			filled, err := fill(f.Value, p)
			if err != nil {
				return format.Value{}, err
			}
			out[i] = format.Field{Key: f.Key, Value: filled}
		}
		return format.Record(out)
	}
	return v, nil
}

func placeholder(v format.Value, p *places) (format.Value, error) {
	shown := string(format.Canonical(v))
	if from, ok := v.Get("$from"); ok {
		if _, err := format.ReadRecord(v, "", "$from"); err != nil {
			return format.Value{}, fmt.Errorf("the placeholder %s: %w", shown, err)
		}
		name, _ := from.AsString()
		var got string
		switch name {
		case "head":
			got = p.head
		case "release":
			got = p.release
		default:
			return format.Value{}, fmt.Errorf("the placeholder %s names no value of a reply", shown)
		}
		if got == "" {
			return format.Value{}, fmt.Errorf("the placeholder %s: no reply has given it yet", shown)
		}
		return format.String(got)
	}
	if text, ok := v.Get("$text"); ok {
		if _, err := format.ReadRecord(v, "", "$text"); err != nil {
			return format.Value{}, fmt.Errorf("the placeholder %s: %w", shown, err)
		}
		name, _ := text.AsString()
		data, err := p.example(name)
		if err != nil {
			return format.Value{}, fmt.Errorf("the placeholder %s: %w", shown, err)
		}
		if !utf8.Valid(data) {
			return format.Value{}, fmt.Errorf("the placeholder %s: the file is not UTF-8", shown)
		}
		return format.String(string(data))
	}
	if doc, ok := v.Get("$doc"); ok {
		names := []string{"$doc"}
		if _, hasDrop := v.Get("drop"); hasDrop {
			names = append(names, "drop")
		}
		r, err := format.ReadRecord(v, "", names...)
		if err != nil {
			return format.Value{}, fmt.Errorf("the placeholder %s: %w", shown, err)
		}
		var drop []string
		if len(names) == 2 {
			if drop, err = readStrings(r, "drop"); err != nil {
				return format.Value{}, fmt.Errorf("the placeholder %s: %w", shown, err)
			}
		}
		name, _ := doc.AsString()
		data, err := p.example(name)
		if err != nil {
			return format.Value{}, fmt.Errorf("the placeholder %s: %w", shown, err)
		}
		d, err := format.Decode(data, format.DefaultLimits())
		if err != nil {
			return format.Value{}, fmt.Errorf("the placeholder %s: %w", shown, err)
		}
		fields, isRecord := d.AsRecord()
		if !isRecord {
			return format.Value{}, fmt.Errorf("the placeholder %s: the file is not a record", shown)
		}
		var kept []format.Field
		for _, f := range fields {
			if !slices.Contains(drop, f.Key) {
				kept = append(kept, f)
			}
		}
		for _, key := range drop {
			if _, ok := d.Get(key); !ok {
				return format.Value{}, fmt.Errorf("the placeholder %s: the document has no field %s", shown, key)
			}
		}
		return format.Record(kept)
	}
	return format.Value{}, fmt.Errorf("%s is not a placeholder", shown)
}

// lookup gives the value at a path of keys and list indexes joined by ".".
func lookup(v format.Value, path string) (format.Value, bool) {
	for _, seg := range strings.Split(path, ".") {
		switch v.Kind() {
		case format.KindRecord:
			next, ok := v.Get(seg)
			if !ok {
				return format.Value{}, false
			}
			v = next
		case format.KindList:
			items, _ := v.AsList()
			i, err := strconv.Atoi(seg)
			if err != nil || i < 0 || i >= len(items) || strconv.Itoa(i) != seg {
				return format.Value{}, false
			}
			v = items[i]
		default:
			return format.Value{}, false
		}
	}
	return v, true
}

// show gives a value as a short printable text for a message.
func show(v format.Value) string {
	text := escapeLine(string(format.Canonical(v)))
	if len(text) > 300 {
		text = text[:300] + "..."
	}
	return text
}

// errDiffers marks a result that differs from the story.
var errDiffers = errors.New("the result differs from the story")

func differs(text string, args ...any) error {
	return fmt.Errorf("%w: %s", errDiffers, fmt.Sprintf(text, args...))
}

// check compares a reply or a record with what the story expects. It
// gives the first difference.
func check(got, expect format.Value, p *places) error {
	fields, _ := expect.AsRecord()
	// A refusal where the story expects a reply is named as a refusal.
	if want, ok := expect.Get("ok"); ok && format.Equal(want, format.Bool(true)) {
		if ok, _ := got.Get("ok"); format.Equal(ok, format.Bool(false)) {
			reason, _ := got.Get("refusal")
			text := "the service refused it with " + show(reason)
			if detail, _ := got.Get("detail"); detail.Kind() == format.KindString {
				d, _ := detail.AsString()
				text += " (" + escapeLine(d) + ")"
			}
			return differs("%s; the story expects a reply with ok true", text)
		}
	}
	for _, f := range fields {
		want, err := fill(f.Value, p)
		if err != nil {
			return err
		}
		path, isLength := strings.CutSuffix(f.Key, "#")
		at, ok := lookup(got, path)
		if !ok {
			return differs("the reply has no field %s; the story expects %s", escapeLine(path), show(want))
		}
		if isLength {
			items, isList := at.AsList()
			if !isList {
				return differs("the field %s is not a list", escapeLine(path))
			}
			at = format.MustInt(int64(len(items)))
		}
		if !format.Equal(at, want) {
			what := "the field " + escapeLine(path)
			if isLength {
				what = "the length of " + escapeLine(path)
			}
			return differs("%s is %s, the story says %s", what, show(at), show(want))
		}
	}
	return nil
}
