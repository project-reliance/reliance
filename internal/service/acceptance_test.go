package service

import (
	"os"
	"path/filepath"
	"testing"

	"reliance/internal/format"
	"reliance/internal/proto"
)

// objectPath is the file of an object in the store of the fixture.
func (f *fixture) objectPath(hash string) string {
	return filepath.Join(f.dir, "store", "objects", hash[:2], hash[2:])
}

// takeObject removes an object and gives its bytes, so the test can put it
// back.
func (f *fixture) takeObject(hash string) []byte {
	f.t.Helper()
	data, err := os.ReadFile(f.objectPath(hash))
	if err != nil {
		f.t.Fatal(err)
	}
	f.removeObject(hash)
	return data
}

// restoreObject puts an object back with the mode the store gives it.
func (f *fixture) restoreObject(hash string, data []byte) {
	f.t.Helper()
	path := f.objectPath(hash)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		f.t.Fatal(err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		f.t.Fatal(err)
	}
}

func TestAcceptance(t *testing.T) {
	f := newFixture(t, true)

	// Before the adoption no revision is in force.
	f.openDraft()
	f.refused(buildUID, f.acceptRequest("a.star"), "no revision in force")
	f = newFixture(t, true)
	f.adopted()
	f.submit(assistant1, "a.star")
	f.submit(assistant2, "b.star")

	// Bytes never submitted, and a source that did not load, have no
	// receipt.
	f.refused(buildUID, proto.Accept{Project: project, Task: taskName, Revision: 1, Source: format.HashBytes([]byte("def run(x):\n    return False\n"))}, "no receipt for these bytes")
	structural := f.ok(assistant1, proto.Submit{Project: project, Task: taskName, Revision: 1, Source: "def run(x):\n    return (\n"}).(proto.SubmitReply)
	if structural.Verdict != "structural" || structural.Receipt != "" {
		t.Fatalf("a source that does not load: %+v", structural)
	}
	f.refused(buildUID, proto.Accept{Project: project, Task: taskName, Revision: 1, Source: structural.Source}, "no receipt for these bytes")
	// b.star has a receipt, but its check refuted a clause.
	f.refused(buildUID, f.acceptRequest("b.star"), "check refuted")
	// The revision must be revision 1.
	req := f.acceptRequest("a.star")
	req.Revision = 2
	f.refused(buildUID, req, "revision replaced")

	acc := f.ok(buildUID, f.acceptRequest("a.star")).(proto.AcceptReply)
	at, _ := acc.Document.Get("artifact_table")
	atHash, _ := at.AsString()
	sum := f.ok(assistant1, proto.Read{Project: project, Task: taskName, Revision: 1, Summary: true}).(proto.SummaryReply)
	coverageHash := sum.Documents[3].Hash
	if sum.Documents[3].Name != "coverage" {
		t.Fatalf("the fourth document is %s", sum.Documents[3].Name)
	}
	call := proto.Call{Release: acc.Release, Input: deployInput("Sat", true, "admin", "12:00")}
	callOK := func() {
		t.Helper()
		got := f.ok(buildUID, call).(proto.CallReply)
		if !format.Equal(got.Outcome.Record(), valueFalse.Record()) {
			t.Fatalf("the call gives %s", format.Canonical(got.Outcome.Record()))
		}
	}

	// Without the artifact table, acceptance and the call that succeeded
	// just before both give evidence missing.
	callOK()
	atData := f.takeObject(atHash)
	f.refused(buildUID, f.acceptRequest("a.star"), "evidence missing")
	f.refused(buildUID, call, "evidence missing")
	f.restoreObject(atHash, atData)
	callOK()

	// The same for the coverage of the agreement.
	coverageData := f.takeObject(coverageHash)
	f.refused(buildUID, call, "evidence missing")
	f.refused(buildUID, f.acceptRequest("a.star"), "evidence missing")
	f.restoreObject(coverageHash, coverageData)
	callOK()

	// An object that is there but does not match its name is missing too.
	if err := os.WriteFile(f.objectPath(atHash), append(atData, ' '), 0o600); err != nil {
		t.Fatal(err)
	}
	f.refused(buildUID, call, "evidence missing")

	// A release the registry does not list is unknown.
	f.refused(buildUID, proto.Call{Release: atHash, Input: call.Input}, "unknown release")
}
