package worker

import (
	"io"
	"os"

	"reliance/internal/dialect"
	"reliance/internal/format"
)

// answerProbe answers the test request. It is set only in a test program.
var answerProbe func(parent int, before [2]*thread) format.Value

// end writes one line for people and ends the child without a reply.
func end(why string) {
	os.Stderr.Write([]byte("reliance worker: " + why + "\n"))
	os.Exit(exitRefused)
}

// serve is the loop of a ready child. One goroutine reads the standard
// input all the time and hands each request to this goroutine, which runs
// the interpreter. When the input ends, the reading goroutine ends the
// child at once, also in the middle of a call.
func serve(cfg childConfig, parent int, before [2]*thread) {
	requests := make(chan []byte, 1)
	go readRequests(os.Stdin, requests)
	c := &child{cfg: cfg, parent: parent, before: before}
	for body := range requests {
		reply := c.answer(body)
		if _, err := os.Stdout.Write(appendFrame(nil, format.Canonical(reply))); err != nil {
			end("the reply cannot be written: " + err.Error())
		}
		if c.refused {
			end("a second load request was refused")
		}
	}
}

// readRequests reads the frames of the standard input. The parent sends a
// request only after the reply to the one before is complete, so the hand
// over never waits. A request that comes too early ends the child.
func readRequests(in io.Reader, requests chan<- []byte) {
	for {
		body, err := readFrame(in, maxRequestBytes)
		if err == io.EOF {
			os.Exit(0)
		}
		if err != nil {
			end("a request cannot be read: " + err.Error())
		}
		select {
		case requests <- body:
		default:
			end("a request came before the reply to the one before")
		}
	}
}

// child is the state of a ready child: its one source, once loaded.
type child struct {
	cfg    childConfig
	parent int
	before [2]*thread

	loaded  bool            // a load request was answered
	refused bool            // a second load request was refused
	module  *dialect.Module // the source, when it loaded
	needs   map[string]int  // the needed functions and their numbers of parameters
}

// answer gives the reply to one request. A request that the child cannot
// answer ends it without a reply.
func (c *child) answer(body []byte) format.Value {
	req, err := parseRequest(body)
	if err != nil {
		end("a request cannot be read: " + err.Error())
	}
	switch req.op {
	case opLoad:
		// A worker loads exactly one source. The reply to a second load
		// cannot be used, and the child ends after it.
		if c.loaded {
			c.refused = true
			return refusalReply(req.id)
		}
		c.loaded = true
		m, lerr := dialect.Load(req.source, req.needs, dialect.Limits{Steps: c.cfg.steps, ValueBytes: c.cfg.valueBytes})
		if lerr != nil {
			return loadReply(req.id, lerr)
		}
		c.module, c.needs = m, make(map[string]int, len(req.needs))
		for _, n := range req.needs {
			c.needs[n.Name] = n.Params
		}
		return loadReply(req.id, nil)
	case opCall, opPair:
		if c.module == nil {
			end("a call came without a loaded source")
		}
		if params, ok := c.needs[req.name]; !ok || params != len(req.args) {
			end("a call names no needed function with that number of parameters")
		}
		if req.op == opCall {
			return callReply(req.id, c.module.Call(req.name, req.args...))
		}
		kind, first, second := c.module.CallPair(req.name, req.args...)
		return pairReply(req.id, kind, first, second)
	}
	if answerProbe == nil {
		end("a test request came to a program that is not a test program")
	}
	return format.MustRecord(field("id", number(req.id)), field("probes", valueText(answerProbe(c.parent, c.before))))
}
