// Package console is the maintainer's console of the layer (stage 3,
// section 22.2). It is a loop of one review request and one prompt, and it
// reads one line of input for each answer, so a test can script it.
//
// The console talks to the service only through the Client it is given,
// and it signs only through the Signer it is given. Every mutation it
// sends names as expects the head of the review reply it follows. Every
// text that an assistant wrote (the request, the notes, clause names and
// statements) is printed escaped by section 9.1, with runs of spaces
// escaped too, on lines of at most 78 columns that each carry the label
// "[model text] ". Counts, cases, outcomes, hashes and the coverage line
// carry no label, and every byte the console prints is printable ASCII.
//
// Before it signs, the console checks that the statement it got is the
// canonical text of a record whose fields equal what it printed: the
// store, the project, the task, revision 1, the agreement and the freeze
// entry. Any difference stops it, and nothing is signed.
//
// Exit statuses:
//
//	0  after an adoption, after "quit", or for a task already adopted
//	1  the adoption stopped: the statement differs from the printout or
//	   could not be signed; or the review itself was refused, or the task
//	   is damaged
//	2  the project or task name is not a name, or the input ended
//	4  service unavailable, wrong server or reply invalid
package console

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"

	"reliance/internal/dialect"
	"reliance/internal/format"
	"reliance/internal/proto"
	"reliance/internal/wire"
)

// Client sends one request and gives the reply document. The deadline
// covers the whole exchange.
type Client func(request format.Value, deadline time.Duration) (format.Value, error)

// Signer signs the statement with the key at keyPath and gives the armored
// signature.
type Signer func(statement []byte, keyPath string) (signature string, err error)

// exchangeTime is the deadline of every operation of the maintainer
// (section 21.1).
const exchangeTime = 30 * time.Second

// The exit statuses.
const (
	statusDone    = 0
	statusStopped = 1
	statusInput   = 2
	statusService = 4
)

// maxLine is the most bytes of one line of input. A longer line ends the
// input.
const maxLine = 4096

// turn says how one step of the loop ended: the console reviews again, or
// it stops with a status.
type turn struct {
	status int
	done   bool
}

func stop(status int) turn { return turn{status: status, done: true} }

type console struct {
	project, task, key string
	in                 *bufio.Scanner
	out                io.Writer
	call               Client
	sign               Signer
}

// Run runs the console for the task until the maintainer quits, the task
// is adopted, or it must stop. It gives the exit status.
func Run(project, task, keyPath string, in io.Reader, out io.Writer, call Client, sign Signer) int {
	scanner := bufio.NewScanner(in)
	scanner.Buffer(make([]byte, 0, 1024), maxLine)
	c := &console{project: project, task: task, key: keyPath, in: scanner, out: out, call: call, sign: sign}
	if _, err := proto.EncodeRequest(proto.Review{Project: project, Task: task}); err != nil {
		c.say("Problem: usage")
		return statusInput
	}
	for {
		reply, refusal, t := c.exchange("review", proto.Review{Project: project, Task: task})
		if t.done {
			return t.status
		}
		if refusal != nil {
			c.refused(refusal)
			return statusStopped
		}
		r := reply.(proto.ReviewReply)
		switch r.State {
		case "adopted":
			c.say("The task is adopted.")
			return statusDone
		case "damaged":
			c.say("The task is damaged.")
			return statusStopped
		case "open":
			t = c.open(r)
		default:
			t = c.frozen(r)
		}
		if t.done {
			return t.status
		}
	}
}

// exchange sends one request and reads its reply. A problem of the
// connection or of the reply stops the console.
func (c *console) exchange(op string, req any) (any, *proto.Refusal, turn) {
	v, err := proto.EncodeRequest(req)
	if err != nil {
		c.say("Problem: the request cannot be written: " + plain(err.Error()))
		return nil, nil, stop(statusStopped)
	}
	replyDoc, err := c.call(v, exchangeTime)
	if err != nil {
		problem := "service unavailable"
		switch {
		case errors.Is(err, wire.ErrWrongServer):
			problem = "wrong server"
		case errors.Is(err, wire.ErrReplyInvalid):
			problem = "reply invalid"
		}
		c.say("Problem: " + problem + ": " + plain(err.Error()))
		return nil, nil, stop(statusService)
	}
	reply, refusal, err := proto.DecodeReply(op, replyDoc)
	if err != nil {
		c.say("Problem: reply invalid: " + plain(err.Error()))
		return nil, nil, stop(statusService)
	}
	return reply, refusal, turn{}
}

// mutate sends a request that changes the draft. A refusal is printed, and
// the loop reviews again either way.
func (c *console) mutate(op string, req any, done string) turn {
	_, refusal, t := c.exchange(op, req)
	switch {
	case t.done:
		return t
	case refusal != nil:
		c.refused(refusal)
	default:
		c.say(done)
	}
	return turn{}
}

func (c *console) refused(r *proto.Refusal) {
	line := "Refused: " + plain(r.Reason)
	switch {
	case r.Reason == "stale state":
		line += ". The draft changed; reviewing again."
	case r.Detail != nil:
		line += " (" + plain(*r.Detail) + ")"
	}
	c.say(line)
}

// say writes one line. The caller has escaped every part that did not
// come from the console itself.
func (c *console) say(line string) {
	io.WriteString(c.out, line+"\n")
}

// ask writes the prompt and reads one line. It gives false when the input
// ended.
func (c *console) ask(prompt string) (string, bool) {
	io.WriteString(c.out, prompt)
	if !c.in.Scan() {
		c.say("")
		c.say("The input ended.")
		return "", false
	}
	return strings.TrimSpace(c.in.Text()), true
}

// choose asks until the answer is one of words.
func (c *console) choose(prompt string, words ...string) (string, bool) {
	for {
		answer, ok := c.ask(prompt)
		if !ok {
			return "", false
		}
		if slices.Contains(words, answer) {
			return answer, true
		}
		c.say("That answer does not read.")
	}
}

// showDraft prints the request and the candidates of the draft.
func (c *console) showDraft(r proto.ReviewReply) {
	c.say(fmt.Sprintf("Task %s/%s: %s, head %s", c.project, c.task, r.State, r.Head))
	c.sayModel("Request: ", r.Request)
	for _, cand := range r.Candidates {
		alive := "not alive"
		if cand.Alive {
			alive = "alive"
		}
		c.sayModel(fmt.Sprintf("Candidate %d, %s: ", cand.Number, alive), stringField(cand.Source, "notes"))
		clauses, _ := mustGet(cand.Source, "clauses").AsList()
		for _, clause := range clauses {
			c.sayModel("  Clause: ", stringField(clause, "name"))
			c.sayModel("  Statement: ", stringField(clause, "statement"))
		}
	}
}

func (c *console) open(r proto.ReviewReply) turn {
	c.showDraft(r)
	for _, x := range r.Relayed {
		c.say(fmt.Sprintf("Relayed answer %d from uid %d: case %d", x.Seq, x.Account, x.Case))
		c.say("  input: " + showValue(x.Input))
		if x.Later {
			c.say("  chosen: decide later")
		} else {
			c.say("  chosen: " + showOutcomes(x.Chosen))
		}
		c.showOptions(x.Options)
		if t, skipped := c.relayed(r.Head, x); !skipped {
			return t
		}
	}
	if q := r.Question; q != nil {
		return c.question(r.Head, q)
	}
	c.say("No question is left.")
	word, ok := c.choose("Answer freeze or quit: ", "freeze", "quit")
	switch {
	case !ok:
		return stop(statusInput)
	case word == "quit":
		return stop(statusDone)
	}
	return c.mutate("freeze", proto.Freeze{Project: c.project, Task: c.task, Expects: r.Head}, "Frozen.")
}

// relayed asks what to do with one relayed answer: confirm it as relayed,
// confirm it with the outcome of one option, or confirm it as decide
// later. It gives true when the maintainer skips it.
func (c *console) relayed(head string, x proto.Relayed) (turn, bool) {
	seq := x.Seq
	decide := proto.Decide{Project: c.project, Task: c.task, Expects: head, Case: x.Case, Confirms: &seq}
	for {
		answer, ok := c.ask("Answer confirm, an option number, later, skip or quit: ")
		switch {
		case !ok:
			return stop(statusInput), false
		case answer == "quit":
			return stop(statusDone), false
		case answer == "skip":
			return turn{}, true
		case answer == "confirm":
			decide.Chosen, decide.Later = x.Chosen, x.Later
		case answer == "later":
			decide.Later = true
		default:
			chosen, problem := pickOption(answer, x.Options)
			if problem != "" {
				c.say(problem)
				continue
			}
			decide.Chosen = chosen
		}
		return c.mutate("decide", decide, "Decided."), false
	}
}

func (c *console) question(head string, q *proto.Question) turn {
	c.say(fmt.Sprintf("Question: case %d", q.Case))
	c.say("  input: " + showValue(q.Input))
	c.showOptions(q.Options)
	for {
		answer, ok := c.ask("Answer with one option number, or later, or quit: ")
		if !ok {
			return stop(statusInput)
		}
		decide := proto.Decide{Project: c.project, Task: c.task, Expects: head, Case: q.Case}
		switch answer {
		case "quit":
			return stop(statusDone)
		case "later":
			decide.Later = true
			return c.mutate("decide", decide, "Decided.")
		}
		chosen, problem := pickOption(answer, q.Options)
		if problem != "" {
			c.say(problem)
			continue
		}
		decide.Chosen = chosen
		return c.mutate("decide", decide, "Decided.")
	}
}

// showOptions prints the options of a case as rows of outcomes and
// candidates.
func (c *console) showOptions(options []proto.Option) {
	for i, o := range options {
		line := fmt.Sprintf("  %d: %s (candidates %s)", i+1, showOutcomes(o.Outcomes), joinNumbers(o.Candidates))
		if len(o.Outcomes) > 1 {
			line += " (more than one outcome, cannot be adopted in this stage)"
		}
		c.say(line)
	}
}

// pickOption reads an answer of option numbers. It gives the outcome of
// the one option named, or the sentence to say when the answer is not
// sent.
func pickOption(answer string, options []proto.Option) ([]format.Outcome, string) {
	picked, ok := parseNumbers(answer, len(options))
	if !ok {
		return nil, "That answer does not read."
	}
	// A case with more than one allowed outcome cannot be adopted in this
	// stage, and a decision cannot be replaced, so such an answer is not
	// sent.
	chosen := options[picked[0]-1].Outcomes
	if len(picked) > 1 || len(chosen) > 1 {
		return nil, "This stage allows one outcome per case. Choose one option with one outcome, or later."
	}
	if len(chosen) == 0 {
		return nil, "Those options allow no outcome. Choose an option with an outcome, or later."
	}
	return chosen, ""
}

func (c *console) frozen(r proto.ReviewReply) turn {
	c.showDraft(r)
	p := r.Printout
	c.say(fmt.Sprintf("Frozen draft of %s/%s", c.project, c.task))
	c.say("Store: " + p.Store)
	c.say("Agreement: " + p.Agreement)
	c.say("Freeze entry: " + p.FreezeEntry)
	c.say(fmt.Sprintf("Scope: %s with %d cases", p.Scope, p.ScopeCases))
	c.say("Coverage: " + plain(p.Coverage))
	// The maintainer signs the whole table but sees a few rows of it, so
	// the view says which rows they are, and warns when no question
	// compared readings against each other.
	c.say(fmt.Sprintf("Shown: up to %d rows of each clause, spread from its first to its last covered case.", proto.PrintRows))
	if len(r.Candidates) == 1 {
		c.say("Warning: only one candidate reading was proposed, so no question compared readings.")
	}
	if len(p.Decisions) == 0 {
		c.say("Warning: no question was asked.")
	}
	for i, clause := range p.Clauses {
		c.sayModel(fmt.Sprintf("Clause %d: ", i+1), clause.Name)
		c.sayModel("  Statement: ", clause.Statement)
		for _, row := range clause.Rows {
			c.say(fmt.Sprintf("  case %d: input %s allows %s", row.Case, showValue(row.Input), showOutcomes(row.Allowed)))
		}
	}
	c.say("Decisions:")
	if len(p.Decisions) == 0 {
		c.say("  none")
	}
	for _, d := range p.Decisions {
		line := fmt.Sprintf("  %d: %s", d.Seq, d.Kind)
		if d.Outcome != nil {
			line += " " + showOutcome(*d.Outcome)
		}
		line += fmt.Sprintf(" for case %d", d.Case)
		if d.RelayedBy != nil {
			line += fmt.Sprintf(", relayed by uid %d", *d.RelayedBy)
		}
		c.say(line)
	}
	word, ok := c.choose("Answer adopt, reopen or quit: ", "adopt", "reopen", "quit")
	switch {
	case !ok:
		return stop(statusInput)
	case word == "quit":
		return stop(statusDone)
	case word == "reopen":
		return c.mutate("reopen", proto.Reopen{Project: c.project, Task: c.task, Expects: r.Head}, "Reopened.")
	}
	return c.adopt(r)
}

// adopt asks for the challenge of what was printed, checks the statement,
// signs it and sends adopt.
func (c *console) adopt(r proto.ReviewReply) turn {
	p := r.Printout
	reply, refusal, t := c.exchange("challenge", proto.Challenge{Project: c.project, Task: c.task, Expects: p.FreezeEntry, Agreement: p.Agreement})
	if t.done {
		return t
	}
	if refusal != nil {
		c.refused(refusal)
		return turn{}
	}
	ch := reply.(proto.ChallengeReply)
	challenge, diffs := checkStatement(ch, p, c.project, c.task)
	if len(diffs) > 0 {
		c.say("The statement differs from the printout:")
		for _, d := range diffs {
			c.say("  " + d)
		}
		c.say("Nothing was signed. Review the draft again.")
		return stop(statusStopped)
	}
	signature, err := c.sign(ch.Statement, c.key)
	if err != nil {
		c.say("Problem: the statement could not be signed: " + plain(err.Error()))
		return stop(statusStopped)
	}
	_, refusal, t = c.exchange("adopt", proto.Adopt{Project: c.project, Task: c.task, Expects: r.Head, Challenge: challenge, Signature: signature})
	if t.done {
		return t
	}
	if refusal != nil {
		c.refused(refusal)
		return turn{}
	}
	c.say("Adopted.")
	return stop(statusDone)
}

// checkStatement compares the statement with the printout. It gives the
// challenge of the statement and every difference, each as one line.
func checkStatement(ch proto.ChallengeReply, p *proto.Printout, project, task string) (string, []string) {
	var diffs []string
	if ch.Head != p.FreezeEntry {
		diffs = append(diffs, fmt.Sprintf("head: the reply has %s, the printout has %s", ch.Head, p.FreezeEntry))
	}
	lim := format.DefaultLimits()
	lim.MaxBytes = proto.MaxText
	v, err := format.Decode(ch.Statement, lim)
	if err != nil {
		return "", append(diffs, "statement: it does not read: "+plain(err.Error()))
	}
	if !bytes.Equal(format.Canonical(v), ch.Statement) {
		diffs = append(diffs, "statement: it is not canonical text")
	}
	fields, isRecord := v.AsRecord()
	if !isRecord {
		return "", append(diffs, "statement: it is not a record")
	}
	want := []format.Field{
		{Key: "format", Value: format.MustString("reliance-adoption-1")},
		{Key: "store", Value: format.MustString(p.Store)},
		{Key: "project", Value: format.MustString(project)},
		{Key: "task", Value: format.MustString(task)},
		{Key: "revision", Value: format.MustInt(1)},
		{Key: "agreement", Value: format.MustString(p.Agreement)},
		{Key: "frozen", Value: format.MustString(p.FreezeEntry)},
	}
	for _, w := range want {
		got, present := v.Get(w.Key)
		switch {
		case !present:
			diffs = append(diffs, fmt.Sprintf("%s: the statement has none, the printout has %s", w.Key, showValue(w.Value)))
		case !format.Equal(got, w.Value):
			diffs = append(diffs, fmt.Sprintf("%s: the statement has %s, the printout has %s", w.Key, showValue(got), showValue(w.Value)))
		}
	}
	for _, f := range fields {
		known := f.Key == "challenge"
		for _, w := range want {
			known = known || w.Key == f.Key
		}
		if !known {
			diffs = append(diffs, fmt.Sprintf("%s: the statement has this field, the printout has none", plain(f.Key)))
		}
	}
	got, _ := v.Get("challenge")
	challenge, isString := got.AsString()
	if !isString || !format.IsHash(challenge) {
		diffs = append(diffs, fmt.Sprintf("challenge: the statement has %s, not 64 lowercase hex digits", showValue(got)))
	}
	return challenge, diffs
}

// escapeAll escapes the whole of s by section 9.1. dialect.Escape keeps
// at most 256 bytes, so it is given pieces of 64 bytes, whose escapes never
// pass that size. Nothing of a model text is cut from what the maintainer
// sees.
func escapeAll(s string) string {
	var b strings.Builder
	for len(s) > 0 {
		n := min(len(s), 64)
		b.WriteString(dialect.Escape(s[:n]))
		s = s[n:]
	}
	return b.String()
}

// modelLabel starts every line that holds a part of a model text.
const modelLabel = "[model text] "

// maxColumns is the widest line of model text. A terminal of 80 columns
// shows such a line whole, so a text cannot wrap into a line of the
// terminal that looks like a line of the console.
const maxColumns = 78

// modelText gives the lines of a text that an assistant wrote, escaped and
// labeled. The first line is prefix, the label and the first piece of the
// text. Each later piece is on a line of its own that starts with the
// indent of prefix and the label. Pieces are cut only between escapes, and
// no line is longer than maxColumns. A run of two or more spaces shows as
// escapes, so that padding is visible.
func modelText(prefix, s string) []string {
	indent := prefix[:len(prefix)-len(strings.TrimLeft(prefix, " "))]
	var lines []string
	var line strings.Builder
	line.WriteString(prefix + modelLabel)
	empty := true // the line holds no piece of the text yet
	for i := 0; i < len(s); i++ {
		token := dialect.Escape(s[i : i+1])
		if s[i] == ' ' && (i > 0 && s[i-1] == ' ' || i+1 < len(s) && s[i+1] == ' ') {
			token = `\x20`
		}
		if !empty && line.Len()+len(token) > maxColumns {
			lines = append(lines, line.String())
			line.Reset()
			line.WriteString(indent + modelLabel)
		}
		line.WriteString(token)
		empty = false
	}
	return append(lines, line.String())
}

// sayModel writes a text that an assistant wrote after prefix, as the
// lines of modelText.
func (c *console) sayModel(prefix, s string) {
	for _, line := range modelText(prefix, s) {
		c.say(line)
	}
}

// plain gives a text of the service or the system, escaped, without a
// label.
func plain(s string) string { return escapeAll(s) }

func showValue(v format.Value) string { return plain(string(format.Canonical(v))) }

func showOutcome(o format.Outcome) string {
	switch o.Kind {
	case format.OutcomeValue:
		return showValue(o.Value)
	case format.OutcomeError:
		return "error"
	case format.OutcomeFault:
		return "fault"
	}
	return "limit"
}

func showOutcomes(list []format.Outcome) string {
	if len(list) == 0 {
		return "nothing"
	}
	parts := make([]string, len(list))
	for i, o := range list {
		parts[i] = showOutcome(o)
	}
	return strings.Join(parts, ", ")
}

func joinNumbers(numbers []int) string {
	parts := make([]string, len(numbers))
	for i, n := range numbers {
		parts[i] = strconv.Itoa(n)
	}
	return strings.Join(parts, ", ")
}

// mustGet gives the field of a record, or null.
func mustGet(v format.Value, key string) format.Value {
	got, _ := v.Get(key)
	return got
}

// stringField gives a string field of a record, or "" when there is none.
func stringField(v format.Value, key string) string {
	s, _ := mustGet(v, key).AsString()
	return s
}

// parseNumbers reads option numbers such as "1" or "1,2": each from 1 to
// most, none twice. It gives them in ascending order. It reads a list so
// that an answer with several options is told why it is not sent.
func parseNumbers(answer string, most int) ([]int, bool) {
	var picked []int
	for _, part := range strings.Split(answer, ",") {
		part = strings.TrimSpace(part)
		if part == "" || strings.TrimLeft(part, "0123456789") != "" || len(part) > 4 {
			return nil, false
		}
		n, err := strconv.Atoi(part)
		if err != nil || n < 1 || n > most || slices.Contains(picked, n) {
			return nil, false
		}
		picked = append(picked, n)
	}
	slices.Sort(picked)
	return picked, true
}
