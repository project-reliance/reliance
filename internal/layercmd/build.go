// Package layercmd holds the logic of the commands of the layer that run
// outside the service: the two build commands, reliance accept and
// reliance call, and the setup check, reliance layer check (stage 3,
// sections 22.1, 22.4 and 22.5). Each command gives a Result; the program
// writes its record and ends with its status.
package layercmd

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"syscall"
	"time"

	"reliance/internal/format"
	"reliance/internal/layer"
	"reliance/internal/proto"
	"reliance/internal/wire"
)

// The exit statuses of docs/interface.md section 1.3 that these commands
// use.
const (
	StatusDone    = 0
	StatusRefused = 1
	StatusInput   = 2
	StatusMachine = 4
)

// Result is the outcome of a command: the one record for standard output,
// the exit status, and a line for people, or "".
type Result struct {
	Record format.Value
	Status int
	Note   string
}

// exchangeTime is the deadline of one exchange of accept or call, from
// connect to the reply's final line feed (section 21.1). Tests make it
// shorter.
var exchangeTime = 30 * time.Second

// The limits of the files that the build commands read.
const (
	// maxSourceFile bounds the file that accept hashes: the default byte
	// limit of the strict decoder. No profile allows a larger source.
	maxSourceFile = 67108864
	// maxInputFile bounds the file that call reads. A larger value could
	// not fit in a request frame.
	maxInputFile = wire.MaxRequest
	// maxTrustBytes bounds the trust file.
	maxTrustBytes = 1 << 20
	maxUID        = 1<<32 - 1
)

func field(key string, v format.Value) format.Field { return format.Field{Key: key, Value: v} }

// problem gives the result {"problem":reason} with status.
func problem(reason string, status int, note string) Result {
	return Result{Record: format.MustRecord(field("problem", format.MustString(reason))), Status: status, Note: note}
}

// optionProblem gives the result {"option":option,"problem":reason} with
// status 2.
func optionProblem(option, reason, note string) Result {
	return Result{Record: format.MustRecord(
		field("option", format.MustString(option)),
		field("problem", format.MustString(reason)),
	), Status: StatusInput, Note: note}
}

// Accept is reliance accept: it hashes the bytes of the source file with
// SHA-256 and asks the service for a release of the task's revision for
// those bytes. Only the hash leaves the process.
func Accept(trustPath, project, task string, revision int, sourcePath string) Result {
	data, err := readInputFile(sourcePath, maxSourceFile)
	if err != nil {
		return inputProblem("--source", err)
	}
	request, err := proto.EncodeRequest(proto.Accept{Project: project, Task: task, Revision: revision, Source: format.HashBytes(data)})
	if err != nil {
		return problem("usage", StatusInput, "the task cannot be named in a request: "+err.Error())
	}
	reply, res, ok := exchange(trustPath, "accept", request)
	if !ok {
		return res
	}
	r, isAccept := reply.(proto.AcceptReply)
	if !isAccept {
		return problem("reply invalid", StatusMachine, "the reply is not an accept reply")
	}
	// The release must be of the revision that was asked for. Otherwise the
	// build would take a release of another task as its pass.
	rel, err := layer.ParseRelease(r.Document)
	if err != nil {
		return problem("reply invalid", StatusMachine, "the release does not read: "+err.Error())
	}
	if rel.Project != project || rel.Task != task || rel.Revision != revision {
		return problem("reply invalid", StatusMachine, "the release is of another task or revision")
	}
	return Result{Record: format.MustRecord(
		field("document", r.Document),
		field("release", format.MustString(r.Release)),
	), Status: StatusDone}
}

// Call is reliance call: it reads one value from the input file with the
// strict decoder and asks the service for the outcome of that value under
// the release.
func Call(trustPath, release, inputPath string) Result {
	if !format.IsHash(release) {
		return problem("usage", StatusInput, "the release is not a hash")
	}
	data, err := readInputFile(inputPath, maxInputFile)
	if err != nil {
		return inputProblem("--input", err)
	}
	lim := format.DefaultLimits()
	lim.MaxBytes = maxInputFile
	input, err := format.Decode(data, lim)
	if err != nil {
		return optionProblem("--input", "document is not valid", "the input does not read: "+err.Error())
	}
	request, err := proto.EncodeRequest(proto.Call{Release: release, Input: input})
	if err != nil {
		// The release is a hash and the input a value, so only the size of
		// the frame is left.
		return optionProblem("--input", "input file cannot be used", "the input does not fit in a request: "+err.Error())
	}
	reply, res, ok := exchange(trustPath, "call", request)
	if !ok {
		return res
	}
	r, isCall := reply.(proto.CallReply)
	if !isCall {
		return problem("reply invalid", StatusMachine, "the reply is not a call reply")
	}
	// The answer must be for the value that was sent.
	if r.InputHash != format.Hash(input) {
		return problem("reply invalid", StatusMachine, "the reply names the hash of another input")
	}
	caseValue, err1 := format.Int(int64(r.Case))
	revision, err2 := format.Int(int64(r.Revision))
	if err1 != nil || err2 != nil {
		return problem("reply invalid", StatusMachine, "the case or the revision is out of range")
	}
	return Result{Record: format.MustRecord(
		field("case", caseValue),
		field("input_hash", format.MustString(r.InputHash)),
		field("outcome", r.Outcome.Record()),
		field("outcome_hash", format.MustString(r.OutcomeHash)),
		field("release", format.MustString(release)),
		field("revision", revision),
	), Status: StatusDone}
}

// exchange reads the trust file, sends the request to the service it
// names and reads the reply to op. It gives the decoded reply and true, or
// the result of the failure and false. A refusal is a failure with status 1.
func exchange(trustPath, op string, request format.Value) (any, Result, bool) {
	t, err := readTrust(trustPath)
	if err != nil {
		return nil, problem("trust file invalid", StatusMachine, "the trust file does not read: "+err.Error()), false
	}
	v, err := wire.Call(t.socket, t.service, request, exchangeTime)
	switch {
	case err == nil:
	case errors.Is(err, wire.ErrWrongServer):
		return nil, problem("wrong server", StatusMachine, err.Error()), false
	case errors.Is(err, wire.ErrReplyInvalid):
		return nil, problem("reply invalid", StatusMachine, err.Error()), false
	default:
		return nil, problem("service unavailable", StatusMachine, err.Error()), false
	}
	reply, refusal, err := proto.DecodeReply(op, v)
	if err != nil {
		return nil, problem("reply invalid", StatusMachine, "the reply does not read: "+err.Error()), false
	}
	if refusal != nil {
		reason, err := format.String(refusal.Reason)
		if err != nil {
			return nil, problem("reply invalid", StatusMachine, "the refusal does not read"), false
		}
		note := "the service refused: " + refusal.Reason
		if refusal.Detail != nil {
			note += ": " + *refusal.Detail
		}
		return nil, Result{Record: format.MustRecord(
			field("problem", format.MustString("refused")),
			field("refusal", reason),
		), Status: StatusRefused, Note: note}, false
	}
	return reply, Result{}, true
}

// errNotUsable marks the cases of docs/interface.md section 9.2 that give
// "input file cannot be used". Any other error is a machine failure.
var errNotUsable = errors.New("input file cannot be used")

// readInputFile reads the file at path by section 9.2: it does not wait on
// an entry that is not a regular file, and it reads at most limit bytes and
// one more.
func readInputFile(path string, limit int) ([]byte, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		for _, errno := range []syscall.Errno{syscall.ENOENT, syscall.ENOTDIR, syscall.ELOOP, syscall.ENAMETOOLONG, syscall.EACCES} {
			if errors.Is(err, errno) {
				return nil, fmt.Errorf("%w: %v", errNotUsable, err)
			}
		}
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%w: %s is not a regular file", errNotUsable, path)
	}
	data, err := io.ReadAll(io.LimitReader(f, int64(limit)+1))
	if err != nil {
		return nil, err
	}
	if len(data) > limit {
		return nil, fmt.Errorf("%w: %s has more than %d bytes", errNotUsable, path, limit)
	}
	return data, nil
}

// inputProblem gives the result of a file that does not read.
func inputProblem(option string, err error) Result {
	if errors.Is(err, errNotUsable) {
		return optionProblem(option, "input file cannot be used", err.Error())
	}
	return problem("machine failure", StatusMachine, err.Error())
}

// buildTrust holds the two facts of the trust file that a build command
// needs.
type buildTrust struct {
	socket  string
	service uint32
}

// readTrust reads the trust file with the strict decoder. It checks every
// field name of the document, but only the fields it uses; the service
// checks the rest for every request. It does not wait on an entry that is
// not a regular file.
func readTrust(path string) (buildTrust, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return buildTrust{}, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return buildTrust{}, err
	}
	if !info.Mode().IsRegular() {
		return buildTrust{}, errors.New("the trust file is not a regular file")
	}
	data, err := io.ReadAll(io.LimitReader(f, maxTrustBytes+1))
	if err != nil {
		return buildTrust{}, err
	}
	if len(data) > maxTrustBytes {
		return buildTrust{}, fmt.Errorf("the trust file has more than %d bytes", maxTrustBytes)
	}
	lim := format.DefaultLimits()
	lim.MaxBytes = maxTrustBytes
	v, err := format.Decode(data, lim)
	if err != nil {
		return buildTrust{}, err
	}
	doc, err := format.ReadDocument(v, "trust", "accounts", "group", "key", "namespace", "service", "socket", "store")
	if err != nil {
		return buildTrust{}, err
	}
	service, err := doc.Int("service")
	if err != nil {
		return buildTrust{}, err
	}
	if service < 0 || service > maxUID {
		return buildTrust{}, errors.New("service is not a uid")
	}
	socket, err := doc.String("socket")
	if err != nil {
		return buildTrust{}, err
	}
	if !strings.HasPrefix(socket, "/") || strings.IndexByte(socket, 0) >= 0 {
		return buildTrust{}, errors.New("socket is not an absolute path")
	}
	return buildTrust{socket: socket, service: uint32(service)}, nil
}
