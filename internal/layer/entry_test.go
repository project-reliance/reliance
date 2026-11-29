package layer

import (
	"slices"
	"strings"
	"testing"

	"reliance/internal/agreement"
	"reliance/internal/format"
)

// Hashes for documents that the entries of a test name.
var (
	hashA = strings.Repeat("a", 64)
	hashB = strings.Repeat("b", 64)
	hashC = strings.Repeat("c", 64)
	hashD = strings.Repeat("d", 64)
)

func decode(t *testing.T, text string) format.Value {
	t.Helper()
	v, err := format.Decode([]byte(text), format.DefaultLimits())
	if err != nil {
		t.Fatalf("decode %s: %v", text, err)
	}
	return v
}

// sampleEntries gives one entry of every event, with every field of the
// event set.
func sampleEntries() []Entry {
	base := func(seq int, prev string, account uint32, what string) Entry {
		return Entry{Project: "billing", Task: "limits", Seq: seq, Prev: prev, Account: account, What: what, Confirms: -1}
	}
	opened := base(0, "", 1001, "draft-opened")
	opened.Request, opened.Scope = "Limit the size of an invoice.", hashA
	added := base(1, hashB, 1001, "candidate-added")
	added.Source, added.Tables, added.BuildRecord = hashA, hashB, hashC
	relayed := base(2, hashB, 1001, "answer-relayed")
	relayed.Case, relayed.Chosen = 3, []agreement.Outcome{{Index: 1}, {Error: true}}
	deferred := base(3, hashB, 1001, "answer-relayed")
	deferred.Case, deferred.Later = 4, true
	decided := base(4, hashB, 1000, "decided")
	decided.Decisions = []agreement.Decision{
		{Seq: 0, Kind: agreement.Accept, Case: 3, Outcome: agreement.Outcome{Index: 1}, Replaces: -1},
		{Seq: 1, Kind: agreement.Reject, Case: 3, Outcome: agreement.Outcome{Error: true}, Replaces: -1},
	}
	decided.Confirms, decided.RelayedBy = 2, 1001
	console := base(5, hashB, 1000, "decided")
	console.Decisions = []agreement.Decision{{Seq: 2, Kind: agreement.Later, Case: 0, Replaces: -1}}
	frozen := base(6, hashB, 1000, "draft-frozen")
	frozen.Agreement = hashC
	reopened := base(7, hashB, 1000, "draft-reopened")
	adopted := base(8, hashB, 1000, "revision-adopted")
	adopted.Revision, adopted.Agreement, adopted.Frozen, adopted.Challenge = 1, hashC, hashD, hashA
	adopted.Signature = "-----BEGIN SSH SIGNATURE-----\nU1NIU0lH\n-----END SSH SIGNATURE-----\n"
	return []Entry{opened, added, relayed, deferred, decided, console, frozen, reopened, adopted}
}

// sameEntry compares two entries field by field.
func sameEntry(a, b Entry) bool {
	return a.Project == b.Project && a.Task == b.Task && a.Seq == b.Seq && a.Prev == b.Prev &&
		a.Account == b.Account && a.What == b.What && a.Request == b.Request && a.Scope == b.Scope &&
		a.Source == b.Source && a.Tables == b.Tables && a.BuildRecord == b.BuildRecord &&
		a.Case == b.Case && slices.Equal(a.Chosen, b.Chosen) && (a.Chosen == nil) == (b.Chosen == nil) &&
		a.Later == b.Later && slices.Equal(a.Decisions, b.Decisions) && a.Confirms == b.Confirms &&
		a.RelayedBy == b.RelayedBy && a.Agreement == b.Agreement && a.Revision == b.Revision &&
		a.Frozen == b.Frozen && a.Challenge == b.Challenge && a.Signature == b.Signature
}

func TestEntryRoundTrip(t *testing.T) {
	for _, e := range sampleEntries() {
		t.Run(e.What, func(t *testing.T) {
			doc := e.Document()
			again := decode(t, string(format.Canonical(doc)))
			got, err := ParseEntry(again)
			if err != nil {
				t.Fatalf("ParseEntry: %v", err)
			}
			if !sameEntry(got, e) {
				t.Fatalf("ParseEntry gave %+v; want %+v", got, e)
			}
		})
	}
}

func TestEntryCanonicalText(t *testing.T) {
	es := sampleEntries()
	want := []string{
		`{"account":1001,"event":{"request":"Limit the size of an invoice.","scope":"` + hashA + `","what":"draft-opened"},"format":1,"prev":null,"project":"billing","seq":0,"task":"limits","type":"task-entry"}`,
		`{"account":1001,"event":{"build":"` + hashC + `","source":"` + hashA + `","tables":"` + hashB + `","what":"candidate-added"},"format":1,"prev":"` + hashB + `","project":"billing","seq":1,"task":"limits","type":"task-entry"}`,
		`{"account":1001,"event":{"case":3,"chosen":[{"index":1,"kind":"value"},{"kind":"error"}],"what":"answer-relayed"},"format":1,"prev":"` + hashB + `","project":"billing","seq":2,"task":"limits","type":"task-entry"}`,
		`{"account":1001,"event":{"case":4,"chosen":null,"what":"answer-relayed"},"format":1,"prev":"` + hashB + `","project":"billing","seq":3,"task":"limits","type":"task-entry"}`,
		`{"account":1000,"event":{"confirms":2,"decisions":[{"case":3,"kind":"accept","outcome":{"index":1,"kind":"value"},"relayed_by":1001,"replaces":null,"seq":0},{"case":3,"kind":"reject","outcome":{"kind":"error"},"relayed_by":1001,"replaces":null,"seq":1}],"what":"decided"},"format":1,"prev":"` + hashB + `","project":"billing","seq":4,"task":"limits","type":"task-entry"}`,
		`{"account":1000,"event":{"confirms":null,"decisions":[{"case":0,"kind":"later","outcome":null,"relayed_by":null,"replaces":null,"seq":2}],"what":"decided"},"format":1,"prev":"` + hashB + `","project":"billing","seq":5,"task":"limits","type":"task-entry"}`,
		`{"account":1000,"event":{"agreement":"` + hashC + `","what":"draft-frozen"},"format":1,"prev":"` + hashB + `","project":"billing","seq":6,"task":"limits","type":"task-entry"}`,
		`{"account":1000,"event":{"what":"draft-reopened"},"format":1,"prev":"` + hashB + `","project":"billing","seq":7,"task":"limits","type":"task-entry"}`,
		`{"account":1000,"event":{"agreement":"` + hashC + `","challenge":"` + hashA + `","frozen":"` + hashD + `","revision":1,"signature":"-----BEGIN SSH SIGNATURE-----\nU1NIU0lH\n-----END SSH SIGNATURE-----\n","what":"revision-adopted"},"format":1,"prev":"` + hashB + `","project":"billing","seq":8,"task":"limits","type":"task-entry"}`,
	}
	for i, e := range es {
		if got := string(format.Canonical(e.Document())); got != want[i] {
			t.Errorf("%s:\n got %s\nwant %s", e.What, got, want[i])
		}
	}
}

// entryText gives the text of an entry document with the event and the
// other fields given as raw JSON text.
func entryText(seq, prev, event string) string {
	return `{"account":1001,"event":` + event + `,"format":1,"prev":` + prev + `,"project":"billing","seq":` + seq + `,"task":"limits","type":"task-entry"}`
}

func TestParseEntryRefusals(t *testing.T) {
	h := `"` + hashA + `"`
	opened := `{"request":"r","scope":` + h + `,"what":"draft-opened"}`
	long := strings.Repeat("x", 4097)
	tests := []struct {
		name string
		text string
		want string
	}{
		{"another type", strings.Replace(entryText("0", "null", opened), `"task-entry"`, `"entry"`, 1), "S3"},
		{"an unknown field", strings.Replace(entryText("0", "null", opened), `"format":1`, `"format":1,"extra":1`, 1), "S4"},
		{"an unknown field of the event", entryText("0", "null", `{"request":"r","scope":`+h+`,"what":"draft-opened","x":1}`), "S4"},
		{"a missing field of the event", entryText("0", "null", `{"request":"r","what":"draft-opened"}`), "S5"},
		{"an unknown event", entryText("0", "null", `{"what":"draft-deleted"}`), "S6"},
		{"an event that is not a record", entryText("0", "null", `"draft-opened"`), "S1"},
		{"seq 0 with a prev", entryText("0", h, opened), "S6"},
		{"seq 1 without a prev", entryText("1", "null", `{"what":"draft-reopened"}`), "S6"},
		{"a negative seq", entryText("-1", "null", opened), "S6"},
		{"a prev that is not a hash", entryText("1", `"abc"`, `{"what":"draft-reopened"}`), "S6"},
		{"a bad project", strings.Replace(entryText("0", "null", opened), `"billing"`, `"Billing"`, 1), "S6"},
		{"a bad task", strings.Replace(entryText("0", "null", opened), `"limits"`, `"lim its"`, 1), "S6"},
		{"an account out of range", strings.Replace(entryText("0", "null", opened), `1001`, `4294967296`, 1), "S6"},
		{"a request over 4096 bytes", entryText("0", "null", `{"request":"`+long+`","scope":`+h+`,"what":"draft-opened"}`), "S6"},
		{"a scope that is not a hash", entryText("0", "null", `{"request":"r","scope":"x","what":"draft-opened"}`), "S6"},
		{"an empty choice", entryText("2", h, `{"case":0,"chosen":[],"what":"answer-relayed"}`), "S6"},
		{"an outcome of an unknown kind", entryText("2", h, `{"case":0,"chosen":[{"kind":"fault"}],"what":"answer-relayed"}`), "S6"},
		{"an error outcome with an index", entryText("2", h, `{"case":0,"chosen":[{"index":0,"kind":"error"}],"what":"answer-relayed"}`), "S4"},
		{"a value outcome without an index", entryText("2", h, `{"case":0,"chosen":[{"kind":"value"}],"what":"answer-relayed"}`), "S5"},
		{"a negative case", entryText("2", h, `{"case":-1,"chosen":null,"what":"answer-relayed"}`), "S6"},
		{"a decision of an unknown kind", entryText("2", h, `{"confirms":null,"decisions":[{"case":0,"kind":"maybe","outcome":null,"relayed_by":null,"replaces":null,"seq":0}],"what":"decided"}`), "S6"},
		{"a later decision with an outcome", entryText("2", h, `{"confirms":null,"decisions":[{"case":0,"kind":"later","outcome":{"kind":"error"},"relayed_by":null,"replaces":null,"seq":0}],"what":"decided"}`), "S6"},
		{"an accept without an outcome", entryText("2", h, `{"confirms":null,"decisions":[{"case":0,"kind":"accept","outcome":null,"relayed_by":null,"replaces":null,"seq":0}],"what":"decided"}`), "S6"},
		{"relayed_by without confirms", entryText("2", h, `{"confirms":null,"decisions":[{"case":0,"kind":"later","outcome":null,"relayed_by":1001,"replaces":null,"seq":0}],"what":"decided"}`), "S6"},
		{"confirms without relayed_by", entryText("2", h, `{"confirms":1,"decisions":[{"case":0,"kind":"later","outcome":null,"relayed_by":null,"replaces":null,"seq":0}],"what":"decided"}`), "S6"},
		{"two relayed_by", entryText("2", h, `{"confirms":1,"decisions":[{"case":0,"kind":"accept","outcome":{"kind":"error"},"relayed_by":1001,"replaces":null,"seq":0},{"case":0,"kind":"reject","outcome":{"index":0,"kind":"value"},"relayed_by":1002,"replaces":null,"seq":1}],"what":"decided"}`), "S6"},
		{"revision 2", entryText("8", h, `{"agreement":`+h+`,"challenge":`+h+`,"frozen":`+h+`,"revision":2,"signature":"s","what":"revision-adopted"}`), "S6"},
		{"a challenge that is not hex", entryText("8", h, `{"agreement":`+h+`,"challenge":"xyz","frozen":`+h+`,"revision":1,"signature":"s","what":"revision-adopted"}`), "S6"},
		{"a signature over 4096 bytes", entryText("8", h, `{"agreement":`+h+`,"challenge":`+h+`,"frozen":`+h+`,"revision":1,"signature":"`+long+`","what":"revision-adopted"}`), "S6"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseEntry(decode(t, tc.text))
			if got := reasonOf(err); got != tc.want {
				t.Fatalf("ParseEntry gave %q (%v); want %q", got, err, tc.want)
			}
		})
	}
}

// Document never panics, also for an entry that ParseEntry refuses.
func TestDocumentOfBrokenEntries(t *testing.T) {
	broken := []Entry{
		{},
		{Project: "a", Task: "b", What: "unknown"},
		{Project: "\xff", Task: "b", What: "draft-opened", Request: "\xfe"},
		{Project: "a", Task: "b", Seq: -5, Prev: "x", What: "decided", Confirms: -7,
			Decisions: []agreement.Decision{{Kind: 9, Replaces: -3}}},
		{Project: "a", Task: "b", Seq: 1 << 60, What: "answer-relayed", Case: -1},
	}
	for i, e := range broken {
		doc := e.Document()
		if _, err := ParseEntry(doc); err == nil {
			t.Errorf("entry %d: ParseEntry accepted %s", i, format.Canonical(doc))
		}
	}
}
