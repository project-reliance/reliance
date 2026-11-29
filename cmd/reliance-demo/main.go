// Command reliance-demo plays the saved demonstration of the deploy
// window. The administrator runs it inside demo/run.sh, after setup and
// with the service running:
//
//	reliance-demo run --data DIR --examples DIR --out DIR --key PATH
//
// It plays each assistant session by starting reliance-mcp as the
// assistant's account and speaking MCP to it, the maintainer by starting
// reliance review as the maintainer's account with the saved console
// lines, and the build by running reliance accept and reliance call as the
// build account, each through "sudo -n -u ACCOUNT". It stops at the first
// step whose result differs from the story and says which. It writes
// transcript.txt and, when the story ran as told, summary.json into the
// out folder, and the files that the build reads into out/build.
//
// Exit statuses: 0 the story ran as told; 1 it stopped at a step; 2 the
// command line or the saved story is wrong; 4 the files cannot be written.
//
// The command also holds the two programs of the attack checks, send and
// fake-server; probe.go describes them.
package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"reliance/internal/format"
)

const (
	exitDone    = 0
	exitStopped = 1
	exitUsage   = 2
	exitMachine = 4
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr, sudoRunner{}))
}

// run is the program without the process around it.
func run(args []string, stdout, stderr io.Writer, r Runner) int {
	switch {
	case len(args) >= 1 && args[0] == "run":
		return runStory(args[1:], stdout, stderr, r)
	case len(args) >= 1 && args[0] == "send":
		return runSend(args[1:], stdout, stderr)
	case len(args) >= 1 && args[0] == "fake-server":
		return runFakeServer(args[1:], stdout, stderr)
	}
	fmt.Fprintln(stderr, "usage: reliance-demo run|send|fake-server OPTIONS")
	return exitUsage
}

// parseOptions reads pairs of an option name and its value. Every name of
// names must be given once, and no other.
func parseOptions(args []string, names ...string) (map[string]string, bool) {
	if len(args) != 2*len(names) {
		return nil, false
	}
	opts := map[string]string{}
	for i := 0; i < len(args); i += 2 {
		name, value := args[i], args[i+1]
		known := false
		for _, n := range names {
			known = known || n == name
		}
		if _, twice := opts[name]; !known || twice || value == "" {
			return nil, false
		}
		opts[name] = value
	}
	return opts, true
}

// createFile makes a new file for people to read; it never writes over a
// file of an earlier run.
func createFile(path string) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return nil, err
	}
	if err := f.Chmod(0o644); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

func runStory(args []string, stdout, stderr io.Writer, r Runner) int {
	opts, ok := parseOptions(args, "--data", "--examples", "--out", "--key")
	if !ok {
		fmt.Fprintln(stderr, "usage: reliance-demo run --data DIR --examples DIR --out DIR --key PATH")
		return exitUsage
	}
	say := func(text string) { fmt.Fprintln(stdout, escapeLine(text)) }
	data := opts["--data"]
	a, err := readSession(filepath.Join(data, "assistant-a.json"))
	var b *session
	var c *consoleScript
	var build *buildScript
	if err == nil {
		b, err = readSession(filepath.Join(data, "assistant-b.json"))
	}
	if err == nil {
		c, err = readConsole(filepath.Join(data, "maintainer.json"))
	}
	if err == nil {
		build, err = readBuild(filepath.Join(data, "build.json"))
	}
	if err != nil {
		say("The saved story does not read: " + err.Error())
		return exitUsage
	}

	out := opts["--out"]
	work := filepath.Join(out, "build")
	if err := os.Mkdir(work, 0o755); err == nil {
		err = os.Chmod(work, 0o755)
	}
	if err != nil {
		say("The work folder cannot be made: " + err.Error())
		return exitMachine
	}
	transcriptPath := filepath.Join(out, "transcript.txt")
	f, err := createFile(transcriptPath)
	if err != nil {
		say("The transcript cannot be made: " + err.Error())
		return exitMachine
	}
	defer f.Close()
	t := &transcript{f: f}
	d := &driver{r: r, key: opts["--key"], work: work, p: &places{examples: opts["--examples"]}, t: t}
	t.log("driver", "story", "the saved deploy window story of "+build.task+"; every assistant output in it is hand-written")
	playErr := d.play(a, b, c, build)
	for _, l := range limits {
		t.log("driver", "limit of this stage", l)
	}
	if t.err != nil {
		say("The transcript cannot be written: " + t.err.Error())
		return exitMachine
	}
	var st *stop
	if errors.As(playErr, &st) {
		say(fmt.Sprintf("The story stopped at step %d (%s, %s): %v", st.step, st.who, st.what, st.cause))
		say("Transcript: " + transcriptPath)
		return exitStopped
	}
	if playErr != nil {
		say("The story stopped: " + playErr.Error())
		say("Transcript: " + transcriptPath)
		return exitStopped
	}

	summaryPath := filepath.Join(out, "summary.json")
	if err := d.writeSummary(summaryPath, build.task); err != nil {
		say("The summary cannot be written: " + err.Error())
		return exitMachine
	}
	say("The story ran as told.")
	say("Agreement: " + d.agreement)
	say("Coverage: " + d.coverage)
	for _, s := range d.submissions {
		account, _ := s.Get("account")
		source, _ := s.Get("source")
		verdict, _ := s.Get("verdict")
		receipt, _ := s.Get("receipt")
		say(fmt.Sprintf("Submission of %s by %s: %s, receipt %s", show(source), show(account), show(verdict), show(receipt)))
	}
	release, _ := d.build.Get("release")
	sourceHash, _ := d.build.Get("source_hash")
	say(fmt.Sprintf("Release %s of the source %s", show(release), show(sourceHash)))
	for _, call := range d.calls {
		input, _ := call.Get("input")
		record, _ := call.Get("record")
		say(fmt.Sprintf("Call %s: %s", show(input), show(record)))
	}
	say("Limits of this stage:")
	for _, l := range limits {
		say("  " + l)
	}
	say("Transcript: " + transcriptPath)
	say("Summary: " + summaryPath)
	return exitDone
}

// writeSummary writes the summary of a story that ran as told.
func (d *driver) writeSummary(path, task string) error {
	texts := make([]format.Value, len(limits))
	for i, l := range limits {
		texts[i] = format.MustString(l)
	}
	optional := func(s string) format.Value {
		if s == "" {
			return format.Null()
		}
		return format.MustString(s)
	}
	summary, err := format.Record([]format.Field{
		{Key: "format", Value: format.MustInt(1)},
		{Key: "type", Value: format.MustString("demo-summary")},
		{Key: "task", Value: format.MustString(task)},
		{Key: "mode", Value: format.MustString("saved: every assistant output is hand-written")},
		{Key: "agreement", Value: optional(d.agreement)},
		{Key: "coverage", Value: optional(d.coverage)},
		{Key: "submissions", Value: format.List(d.submissions)},
		{Key: "build", Value: d.build},
		{Key: "calls", Value: format.List(d.calls)},
		{Key: "limits", Value: format.List(texts)},
	})
	if err != nil {
		return err
	}
	f, err := createFile(path)
	if err != nil {
		return err
	}
	if _, err := f.Write(append(format.Canonical(summary), '\n')); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}
