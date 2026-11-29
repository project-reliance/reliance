package main

import (
	"bytes"
	"fmt"
	"slices"
	"strings"
	"time"
)

// isPrompt reports whether the text after the last line feed of the
// console is a whole prompt. Every prompt of the console starts with
// "Answer " and ends with ": ", and it is the only text the console
// writes without a line feed.
func isPrompt(tail []byte) bool {
	return bytes.HasPrefix(tail, []byte("Answer ")) && bytes.HasSuffix(tail, []byte(": "))
}

// screen reads the console until it asks with a prompt or its output
// ends. It gives the whole lines it wrote, and the prompt, or ended true.
func screen(o *output, deadline time.Duration) (lines []string, prompt string, ended bool, err error) {
	timer := time.NewTimer(deadline)
	defer timer.Stop()
	for {
		cut := bytes.LastIndexByte(o.buf, '\n') + 1
		tail := o.buf[cut:]
		if isPrompt(tail) || o.ended {
			if text := string(o.buf[:cut]); text != "" {
				lines = strings.Split(strings.TrimSuffix(text, "\n"), "\n")
			}
			if o.ended && len(tail) > 0 {
				lines = append(lines, string(tail))
			}
			if !o.ended {
				prompt = string(tail)
			}
			o.buf = nil
			return lines, prompt, o.ended, nil
		}
		if len(o.buf) > maxScreen {
			return nil, "", false, fmt.Errorf("the console wrote more than %d bytes without a prompt", maxScreen)
		}
		if _, err := o.more(timer.C); err != nil {
			return nil, "", false, err
		}
	}
}

// missing gives the first line of want that the console did not show.
func missing(lines, want []string) (string, bool) {
	for _, w := range want {
		if !slices.Contains(lines, w) {
			return w, true
		}
	}
	return "", false
}

// playConsole plays the maintainer: it starts the console, and at each
// prompt checks what the console showed and types the saved line.
func (d *driver) playConsole(c *consoleScript) error {
	d.console = true
	args := []string{"review", "--task", c.task, "--key", d.key}
	d.command(c.account, relianceProgram, args)
	proc, err := d.r.Start(c.account, relianceProgram, args)
	if err != nil {
		d.step++
		return d.stopAt(c.account, "the start of the console", err)
	}
	out := newOutput(proc.Stdout)
	fail := func(what string, err error) error {
		proc.Kill()
		out.drain()
		status, stderr, _ := waitWithin(proc, endTime)
		d.t.logLines(c.account, "stderr", stderr)
		d.t.log(c.account, "exit status", fmt.Sprint(status))
		return d.stopAt(c.account, what, err)
	}
	show := func() ([]string, string, bool, error) {
		lines, prompt, ended, err := screen(out, promptTime)
		for _, line := range lines {
			d.t.log(c.account, "console", line)
		}
		if prompt != "" {
			d.t.log(c.account, "console", prompt)
		}
		return lines, prompt, ended, err
	}
	for _, st := range c.steps {
		d.begin(c.account, st.note)
		lines, prompt, ended, err := show()
		switch {
		case err != nil:
			return fail("the console", fmt.Errorf("the console did not ask: %v", err))
		case ended:
			return fail("the console", fmt.Errorf("the console ended before it asked %q", st.prompt))
		case prompt != st.prompt:
			return fail("the console", differs("the console asks %q, the story expects %q", escapeLine(prompt), st.prompt))
		}
		if line, ok := missing(lines, st.screen); ok {
			return fail("the console", differs("the console did not show the line %q", line))
		}
		d.t.log(c.account, "input", savedInput+" "+st.input)
		if err := writeWithin(proc, []byte(st.input+"\n"), writeTime); err != nil {
			return fail("the console", fmt.Errorf("the console does not read: %v", err))
		}
	}
	d.begin(c.account, c.end.note)
	lines, prompt, ended, err := show()
	switch {
	case err != nil:
		return fail("the console", fmt.Errorf("the console did not end: %v", err))
	case !ended:
		return fail("the console", differs("the console asks again: %q", escapeLine(prompt)))
	}
	if line, ok := missing(lines, c.end.screen); ok {
		return fail("the console", differs("the console did not show the line %q", line))
	}
	proc.Stdin.Close()
	status, stderr, err := waitWithin(proc, endTime)
	d.t.logLines(c.account, "stderr", stderr)
	d.t.log(c.account, "exit status", fmt.Sprint(status))
	switch {
	case err != nil:
		return d.stopAt(c.account, "the console", fmt.Errorf("the console did not end: %v", err))
	case status != c.end.status:
		return d.stopAt(c.account, "the console", differs("the console ended with status %d, the story says %d", status, c.end.status))
	}
	return nil
}
