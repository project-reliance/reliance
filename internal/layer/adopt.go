package layer

import (
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"io"
	"sync"
	"time"

	"reliance/internal/format"
	"reliance/internal/sshsig"
)

// challengeLife is how long a challenge stays open (section 20.4).
const challengeLife = 600 * time.Second

// errChallenge is the error of every check of a challenge that fails:
// "challenge invalid". The reason is in the message only, so a caller
// learns nothing more from it.
var errChallenge = errors.New("challenge invalid")

// Statement gives the adoption statement: the canonical text of the
// record of section 20.4. The service rebuilds it from its own state, and
// the maintainer signs exactly these bytes.
func Statement(store, project, task string, revision int, agreementHash, frozen, challenge string) []byte {
	return format.Canonical(format.MustRecord(
		field("format", text("reliance-adoption-1")),
		field("store", text(store)),
		field("project", text(project)),
		field("task", text(task)),
		field("revision", number(int64(revision))),
		field("agreement", text(agreementHash)),
		field("frozen", text(frozen)),
		field("challenge", text(challenge)),
	))
}

// taskKey names one task.
type taskKey struct{ project, task string }

// openChallenge is the one open challenge of a task.
type openChallenge struct {
	value  string
	frozen string
	issued time.Time
}

// Challenges holds the open challenges of one store, in memory only. A
// new Challenges, as after a restart, knows none. It is safe for use by
// several goroutines.
type Challenges struct {
	mu     sync.Mutex
	random io.Reader
	now    func() time.Time
	open   map[taskKey]openChallenge
}

// NewChallenges gives an empty set of challenges that draws its bytes from
// random and reads the time from now.
func NewChallenges(random io.Reader, now func() time.Time) *Challenges {
	return &Challenges{random: random, now: now, open: map[taskKey]openChallenge{}}
}

// Issue makes a challenge of 32 random bytes, as 64 hex digits, for the
// task and its freeze entry. It replaces an open one. When no random bytes
// can be read it gives "", which never passes Check, and the task has no
// open challenge.
func (c *Challenges) Issue(project, task, frozen string) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	key := taskKey{project, task}
	delete(c.open, key)
	var b [32]byte
	if _, err := io.ReadFull(c.random, b[:]); err != nil {
		return ""
	}
	value := hex.EncodeToString(b[:])
	c.open[key] = openChallenge{value: value, frozen: frozen, issued: c.now()}
	return value
}

// Check tells whether challenge is the open challenge of the task, bound
// to the freeze entry frozen, and not expired. It does not consume it.
func (c *Challenges) Check(project, task, frozen, challenge string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	open, ok := c.open[taskKey{project, task}]
	switch {
	case !ok:
		return errors.Join(errChallenge, errors.New("the task has no open challenge"))
	case len(challenge) != len(open.value) || subtle.ConstantTimeCompare([]byte(challenge), []byte(open.value)) != 1:
		return errors.Join(errChallenge, errors.New("the challenge is not the open one"))
	case open.frozen != frozen:
		return errors.Join(errChallenge, errors.New("the challenge is bound to another freeze entry"))
	}
	age := c.now().Sub(open.issued)
	if age < 0 || age >= challengeLife {
		return errors.Join(errChallenge, errors.New("the challenge expired"))
	}
	return nil
}

// Consume ends the open challenge of the task. The service calls it when
// the registry that names the adoption entry has committed.
func (c *Challenges) Consume(project, task string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.open, taskKey{project, task})
}

// Drop ends the open challenge of the task when the adoption failed, so
// that the console asks for a new one.
func (c *Challenges) Drop(project, task string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.open, taskKey{project, task})
}

// VerifyAdoption checks the signature over the statement with the key and
// the namespace of the trust file, by the profile of package sshsig. The
// error is an *sshsig.Error with the reason of the profile.
func VerifyAdoption(statement, signature []byte, t *Trust) error {
	if t == nil {
		return errors.New("no trust file")
	}
	return sshsig.Verify(signature, statement, t.Key, t.Namespace)
}
