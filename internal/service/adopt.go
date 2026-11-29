package service

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"

	"reliance/internal/agreement"
	"reliance/internal/layer"
	"reliance/internal/proto"
	"reliance/internal/sshsig"
)

// challenge makes the challenge of a frozen draft that passes the
// adoption rules, and gives the statement to sign.
func (c *call) challenge(r proto.Challenge) (any, error) {
	st, err := c.loadTask(r.Project, r.Task)
	if err != nil {
		return nil, err
	}
	if st.draft.Adopted {
		return nil, refuse("task adopted")
	}
	if !st.draft.Frozen || st.head != r.Expects || st.draft.FreezeEntry != r.Expects || st.draft.Agreement != r.Agreement {
		return nil, refuse("stale state")
	}
	ag, err := c.s.loadAgreement(st.draft.Agreement, st.sc)
	if err != nil {
		return nil, err
	}
	inForce, err := st.draft.InForce(st.sc)
	if err != nil {
		return nil, err
	}
	if rule := agreement.CheckAdoption(ag.tables, ag.cov, st.sc, inForce); rule.Rule != 0 {
		return nil, refuse(fmt.Sprintf("adoption rule %d", rule.Rule))
	}
	value := c.s.challenges.Issue(st.project, st.task, st.draft.FreezeEntry)
	if value == "" {
		return nil, errors.New("service: no challenge could be made")
	}
	statement := layer.Statement(c.s.storeID, st.project, st.task, 1, st.draft.Agreement, st.draft.FreezeEntry, value)
	return proto.ChallengeReply{Head: st.head, Statement: statement}, nil
}

// adopt appends revision-adopted when the challenge is open and bound to
// the freeze entry that is still the head, and the signature verifies over
// the statement that the service rebuilds. The challenge is consumed only
// after the commit and dropped when the transaction fails.
func (c *call) adopt(r proto.Adopt) (any, error) {
	st, err := c.loadTask(r.Project, r.Task)
	if err != nil {
		return nil, err
	}
	switch {
	case st.draft.Adopted:
		return nil, refuse("task adopted")
	case !st.draft.Frozen || st.head != r.Expects:
		return nil, refuse("stale state")
	}
	if err := c.s.challenges.Check(st.project, st.task, st.draft.FreezeEntry, r.Challenge); err != nil {
		return nil, refuse("challenge invalid")
	}
	statement := layer.Statement(c.s.storeID, st.project, st.task, 1, st.draft.Agreement, st.draft.FreezeEntry, r.Challenge)
	if err := layer.VerifyAdoption(statement, []byte(r.Signature), c.trust); err != nil {
		var se *sshsig.Error
		if errors.As(err, &se) {
			return nil, refuseWith("signature invalid", string(se.Reason))
		}
		return nil, refuse("signature invalid")
	}

	t, err := c.s.begin()
	if err != nil {
		c.s.challenges.Drop(st.project, st.task)
		return nil, err
	}
	defer t.abort()
	// The challenge is checked again under the lock, so one that expired
	// while the signature was checked is not used.
	if err := c.s.challenges.Check(st.project, st.task, st.draft.FreezeEntry, r.Challenge); err != nil {
		return nil, refuse("challenge invalid")
	}
	seq, prev := st.next()
	head, err := t.tx.Append(layer.Entry{Project: st.project, Task: st.task, Seq: seq, Prev: prev, Account: c.peer, Confirms: -1,
		What: layer.RevisionAdopted, Revision: 1, Agreement: st.draft.Agreement, Frozen: st.draft.FreezeEntry,
		Challenge: r.Challenge, Signature: r.Signature})
	if err != nil {
		c.s.challenges.Drop(st.project, st.task)
		return nil, appendErr(err)
	}
	if err := t.commit(); err != nil {
		c.s.challenges.Drop(st.project, st.task)
		return nil, err
	}
	c.s.challenges.Consume(st.project, st.task)
	return proto.HeadReply{Head: head}, nil
}

// fingerprint gives the fingerprint of an ed25519 key as OpenSSH shows it:
// "SHA256:" and the base64 of the digest of the key blob, without padding.
func fingerprint(t *layer.Trust) string {
	sshString := func(b []byte) []byte { return append(binary.BigEndian.AppendUint32(nil, uint32(len(b))), b...) }
	blob := append(sshString([]byte("ssh-ed25519")), sshString(t.Key)...)
	sum := sha256.Sum256(blob)
	return "SHA256:" + base64.RawStdEncoding.EncodeToString(sum[:])
}
