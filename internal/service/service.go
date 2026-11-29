// Package service is the service of the verification layer (stage 3,
// sections 19 to 21). It answers every operation of the socket for the
// account that the kernel names, and it keeps the tasks, receipts and
// releases of one store. It runs generated code only through the Start it
// is given, and it never holds the store lock while that code runs.
package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"reliance/internal/build"
	"reliance/internal/format"
	"reliance/internal/layer"
	"reliance/internal/profile"
	"reliance/internal/proto"
	"reliance/internal/store"
	"reliance/internal/tabulate"
	"reliance/internal/wire"
)

// lockWait is how long a transaction waits for the store lock.
const lockWait = 10 * time.Second

// Config is what one service works from.
type Config struct {
	Store     *store.Store
	TrustPath string
	Binary    string            // sha256 of the running executable, read once at start
	Profile   *profile.Profile  // the gate's default profile
	Gate      tabulate.Identity // version and revision
	Start     tabulate.Start    // the real workers in the command, a fake in tests
	Random    io.Reader
	Now       func() time.Time
}

// Service answers the requests of the socket. It is safe for use by
// several goroutines.
type Service struct {
	cfg         Config
	storeID     string
	profileHash string
	challenges  *layer.Challenges

	// txMu keeps two transactions of this process apart. The store lock
	// belongs to the open Store, which takes it once at a time.
	txMu sync.Mutex

	// workers holds one token while a request of this service runs
	// workers, so the service keeps the worker limit of its profile.
	workers chan struct{}
	// workerWait is how long a request waits for the workers. Tests make
	// it shorter.
	workerWait time.Duration
}

// New checks the configuration, reads the identity of the store, and
// stores the profile once, so every build record names a profile that is
// there.
func New(cfg Config) (*Service, error) {
	switch {
	case cfg.Store == nil:
		return nil, errors.New("service: no store")
	case cfg.Profile == nil:
		return nil, errors.New("service: no profile")
	case cfg.Start == nil:
		return nil, errors.New("service: no way to start a worker")
	case cfg.Random == nil || cfg.Now == nil:
		return nil, errors.New("service: no random source or no clock")
	case !format.IsHash(cfg.Binary):
		return nil, errors.New("service: the binary is not a hash")
	case !format.IsName(cfg.Gate.Version) || !utf8.ValidString(cfg.Gate.Revision):
		return nil, errors.New("service: the gate identity cannot be written")
	}
	id, err := layer.LayerID(cfg.Store)
	if err != nil {
		return nil, err
	}
	s := &Service{cfg: cfg, storeID: id, profileHash: cfg.Profile.Hash(), challenges: layer.NewChallenges(cfg.Random, cfg.Now),
		workers: make(chan struct{}, 1), workerWait: workerWait}
	unlock, err := cfg.Store.Lock(lockWait)
	if err != nil {
		return nil, err
	}
	_, err = cfg.Store.Put(format.Canonical(cfg.Profile.Value()))
	if uerr := unlock(); err == nil {
		err = uerr
	}
	if err != nil {
		return nil, err
	}
	return s, nil
}

// roles gives the operations of each role (section 21.2).
var roles = map[layer.Role][]string{
	layer.Assistant:  {"propose", "read", "submit"},
	layer.Maintainer: {"read", "review", "decide", "freeze", "reopen", "challenge", "adopt"},
	layer.Build:      {"accept", "call"},
}

// refusal is an answer of ok false. Every other error of an operation is
// a machine failure.
type refusal struct {
	reason string
	detail *string
}

func (r *refusal) Error() string { return r.reason }

func refuse(reason string) error { return &refusal{reason: reason} }

// refuseWith gives a refusal with a detail, cut to a text of at most 4,096
// bytes of valid UTF-8.
func refuseWith(reason, detail string) error {
	d := strings.ToValidUTF8(detail, "?")
	for len(d) > proto.MaxText {
		_, size := utf8.DecodeLastRuneInString(d)
		d = d[:len(d)-size]
	}
	return &refusal{reason: reason, detail: &d}
}

// machineFailure is the reply when the service cannot finish an operation.
// It names nothing of the task.
var machineFailure = wire.Refusal("machine failure", nil)

// Handle answers one request for the account peer. The rules of every
// request come first, in this order: the trust file, the caller, the
// operation and its role, the fields.
func (s *Service) Handle(peer uint32, request format.Value) (reply format.Value) {
	defer func() {
		// A fault of this package must never reach the socket as an
		// answer; it ends this request with a machine failure.
		if p := recover(); p != nil {
			reply = machineFailure
		}
	}()
	trust, err := layer.ReadTrust(s.cfg.TrustPath)
	if err != nil || trust.Store != s.storeID {
		return wire.Refusal("trust file invalid", nil)
	}
	acct, ok := trust.Lookup(peer)
	if !ok {
		return wire.Refusal("unknown caller", nil)
	}
	op, err := proto.RequestOp(request)
	if errors.Is(err, proto.ErrUnknownOp) {
		return wire.Refusal("unknown operation", nil)
	}
	if err != nil {
		return replyOf(nil, refuseWith("request invalid", err.Error()))
	}
	if !slices.Contains(roles[acct.Role], op) {
		return wire.Refusal("not allowed", nil)
	}
	_, req, err := proto.DecodeRequest(request, s.cfg.Profile.SourceBytes())
	if err != nil {
		return replyOf(nil, refuseWith("request invalid", err.Error()))
	}
	c := &call{s: s, trust: trust, acct: acct, peer: peer}
	return replyOf(c.dispatch(req))
}

// replyOf gives the reply document of a result or a refusal.
func replyOf(res any, err error) format.Value {
	var r *refusal
	if errors.As(err, &r) {
		return wire.Refusal(r.reason, r.detail)
	}
	if err != nil {
		return machineFailure
	}
	v, err := proto.EncodeReply(res)
	if err != nil {
		return machineFailure
	}
	return v
}

// call is one request of one account, with the trust file it was checked
// against.
type call struct {
	s     *Service
	trust *layer.Trust
	acct  layer.Account
	peer  uint32
}

func (c *call) dispatch(req any) (any, error) {
	switch r := req.(type) {
	case proto.Propose:
		return c.propose(r)
	case proto.Read:
		return c.read(r)
	case proto.Submit:
		return c.submit(r)
	case proto.Accept:
		return c.accept(r)
	case proto.Call:
		return c.callRelease(r)
	case proto.Review:
		return c.review(r)
	case proto.Decide:
		return c.decide(r)
	case proto.Freeze:
		return c.freeze(r)
	case proto.Reopen:
		return c.reopen(r)
	case proto.Challenge:
		return c.challenge(r)
	case proto.Adopt:
		return c.adopt(r)
	}
	return nil, fmt.Errorf("service: the request %T has no operation", req)
}

// txn is one transaction of the layer, held apart from the other
// transactions of this process.
type txn struct {
	s    *Service
	tx   *layer.Tx
	done bool
}

// begin takes the store lock and reads the registry.
func (s *Service) begin() (*txn, error) {
	s.txMu.Lock()
	tx, err := layer.Begin(s.cfg.Store, lockWait)
	if err != nil {
		s.txMu.Unlock()
		if errors.Is(err, layer.ErrNotInitialized) {
			return nil, refuse("store not initialized")
		}
		return nil, err
	}
	return &txn{s: s, tx: tx}, nil
}

// commit writes the registry. An error is a machine failure, also when
// the new registry stays in place.
func (t *txn) commit() error {
	if t.done {
		return errors.New("service: the transaction has ended")
	}
	t.done = true
	defer t.s.txMu.Unlock()
	return t.tx.Commit()
}

// abort ends the transaction without a change. It does nothing after
// commit or abort.
func (t *txn) abort() {
	if t.done {
		return
	}
	t.done = true
	t.tx.Abort()
	t.s.txMu.Unlock()
}

// put writes raw bytes, such as a module, as an object under the lock of
// the transaction.
func (t *txn) put(data []byte) error {
	_, err := t.s.cfg.Store.Put(data)
	return err
}

// damaged marks the task damaged, commits that, and gives the refusal. A
// damaged task stays damaged.
func (t *txn) damaged(project, task string) error {
	t.tx.MarkDamaged(project, task)
	if err := t.commit(); err != nil {
		return err
	}
	return refuse("task damaged")
}

// appendErr turns the error of an append into its refusal.
func appendErr(err error) error {
	switch {
	case errors.Is(err, layer.ErrStale):
		return refuse("stale state")
	case errors.Is(err, layer.ErrDamaged):
		return refuse("task damaged")
	}
	return err
}

// ctx is the context of the work of one request. The workers keep the
// time limits of the profile themselves.
func ctx() context.Context { return context.Background() }

// buildGate gives the identity of the gate as a scope build writes it.
func (s *Service) buildGate() build.Gate { return build.Gate(s.cfg.Gate) }
