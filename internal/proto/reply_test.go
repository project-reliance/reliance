package proto

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"testing"

	"reliance/internal/format"
	"reliance/internal/wire"
)

const hashD = "dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd"

func deployInput(t *testing.T) format.Value {
	return mustDecode(t, `{"day":"Mon","freeze":false,"role":"engineer","time":"17:00"}`)
}

func question(t *testing.T) *Question {
	return &Question{Case: 82, Input: deployInput(t), Options: []Option{
		{Outcomes: []format.Outcome{outFalse}, Candidates: []int{1, 2}},
		{Outcomes: []format.Outcome{outTrue}, Candidates: []int{3, 4}},
	}}
}

func releaseDoc(t *testing.T) format.Value {
	return mustDecode(t, `{"adoption":"`+hashA+`","artifact_table":"`+hashB+`","check":"`+hashC+`","format":1,"project":"deploy","receipt":"`+hashD+`","revision":1,"task":"window","type":"release"}`)
}

func printout(t *testing.T) *Printout {
	uid := uint32(2001)
	return &Printout{
		Store: hashD, Agreement: hashB, FreezeEntry: hashA, Scope: hashC, ScopeCases: 2016,
		Coverage: "2016 of 2016 cases can be called, 0 are open and will be refused",
		Clauses: []PrintClause{{Name: "matches the reading", Statement: "Admins may deploy.", Rows: []Row{
			{Case: 0, Input: deployInput(t), Allowed: []format.Outcome{outTrue}},
			{Case: 1, Input: deployInput(t), Allowed: []format.Outcome{outTrue}},
		}}},
		Decisions: []PrintDecision{
			{Seq: 0, Kind: "accept", Case: 82, Outcome: &outFalse, RelayedBy: &uid},
			{Seq: 1, Kind: "reject", Case: 82, Outcome: &outTrue, RelayedBy: &uid},
			{Seq: 2, Kind: "later", Case: 7},
		},
	}
}

// everyReply gives one reply of each shape, with the op it answers.
func everyReply(t *testing.T) []struct {
	op    string
	reply any
} {
	release := releaseDoc(t)
	return []struct {
		op    string
		reply any
	}{
		{"propose", ProposeReply{Head: hashA, Candidates: 4, Alive: 4, Question: question(t)}},
		{"propose", ProposeReply{Head: hashA, Candidates: 1, Alive: 1, Ready: true}},
		{"propose", ProposeReply{Head: hashA, Candidates: 2, Alive: 0, Question: &Question{Case: 3, Input: format.MustInt(3), Options: []Option{
			{Outcomes: []format.Outcome{}, Candidates: []int{1}},
			{Outcomes: []format.Outcome{outError, outTrue}, Candidates: []int{2}},
		}}}},
		{"read", SummaryReply{Head: hashA, State: "in force", Adoption: hashA, KeyFingerprint: "SHA256:abcDEF+/0123", Agreement: hashB,
			Documents: []Document{{"agreement", hashB, 900}, {"scope", hashC, 400}, {"tables", hashD, 5000}, {"coverage", hashA, 2100}},
			Coverage:  "416 of 2016 cases can be called, 1600 are open and will be refused", Decisions: 3, Clauses: 1}},
		{"read", ChunkReply{Head: hashA, Data: []byte("{\"a\":1}"), Offset: 0, Length: 7, Total: 7, End: true}},
		{"read", RowsReply{Head: hashA, Rows: []Row{
			{Case: 80, Input: deployInput(t), Allowed: []format.Outcome{outTrue}},
			{Case: 81, Input: deployInput(t), Open: true, Allowed: []format.Outcome{}},
		}}},
		{"read", ReceiptsReply{Head: hashA, Receipts: []string{hashB, hashC}, Next: intp(1)}},
		{"read", ReceiptsReply{Head: hashA, Receipts: []string{}}},
		{"submit", SubmitReply{Head: hashA, Receipt: hashB, Source: hashC, Verdict: "accepted", Refuted: []Refuted{}}},
		{"submit", SubmitReply{Head: hashA, Receipt: hashB, Source: hashC, Verdict: "rejected", Refuted: []Refuted{
			{Clause: "matches the reading", Count: 80, First: 114, Input: deployInput(t), Outcome: outTrue, Allowed: []format.Outcome{outFalse}},
			{Clause: "gives an outcome", Count: 1, First: 3, Input: format.MustInt(3), Outcome: format.Outcome{Kind: format.OutcomeFault}, Allowed: []format.Outcome{}},
		}}},
		{"submit", SubmitReply{Head: hashA, Receipt: hashB, Source: hashC, Verdict: "nothing-covered", Refuted: []Refuted{}}},
		{"submit", SubmitReply{Head: hashA, Source: hashC, Verdict: "structural", Refuted: []Refuted{},
			Problem: mustDecode(t, `{"column":5,"line":2,"message":"undefined: print","problem":"source does not load","step":"parse"}`)}},
		{"accept", AcceptReply{Release: format.Hash(release), Document: release}},
		{"call", CallReply{Outcome: outFalse, Case: 82, Revision: 1, InputHash: format.Hash(deployInput(t)), OutcomeHash: format.Hash(outFalse.Record())}},
		{"review", ReviewReply{Head: hashA, State: "open", Request: "Engineers deploy 9 to 5.",
			Candidates: []ReviewCandidate{{Number: 1, Source: agreementSource(t), Alive: true}, {Number: 2, Source: agreementSource(t)}},
			// A relayed answer has the options of its case. A case on which
			// no candidate agrees with the decisions has none.
			Relayed: []Relayed{
				{Seq: 5, Account: 2001, Case: 82, Input: deployInput(t), Chosen: []format.Outcome{outFalse}, Options: []Option{
					{Outcomes: []format.Outcome{outFalse}, Candidates: []int{1}},
					{Outcomes: []format.Outcome{outTrue, outError}, Candidates: []int{2}},
				}},
				{Seq: 6, Account: 4294967295, Case: 0, Input: format.MustInt(0), Later: true, Options: []Option{}},
			},
			Question: &Question{Case: 82, Input: deployInput(t), Options: []Option{{Outcomes: []format.Outcome{outFalse}, Candidates: []int{1}}, {Outcomes: []format.Outcome{outTrue}, Candidates: []int{2}}}},
		}},
		{"review", ReviewReply{Head: hashA, State: "frozen", Request: "r", Candidates: []ReviewCandidate{{Number: 1, Source: agreementSource(t), Alive: true}}, Relayed: []Relayed{}, Printout: printout(t)}},
		{"review", ReviewReply{Head: hashA, State: "adopted", Request: "r", Candidates: []ReviewCandidate{}, Relayed: []Relayed{}}},
		{"decide", HeadReply{Head: hashB}},
		{"freeze", HeadReply{Head: hashB}},
		{"reopen", HeadReply{Head: hashB}},
		{"adopt", HeadReply{Head: hashB}},
		{"challenge", ChallengeReply{Head: hashA, Statement: []byte(`{"agreement":"` + hashB + `","challenge":"` + hashC + `","format":"reliance-adoption-1","frozen":"` + hashA + `","project":"deploy","revision":1,"store":"` + hashD + `","task":"window"}`)}},
	}
}

func TestReplyRoundTrip(t *testing.T) {
	seen := map[string]bool{}
	for i, tc := range everyReply(t) {
		v, err := EncodeReply(tc.reply)
		if err != nil {
			t.Fatalf("%d %s: encode: %v", i, tc.op, err)
		}
		got, refusal, err := DecodeReply(tc.op, v)
		if err != nil || refusal != nil {
			t.Fatalf("%d %s: decode %s: %v, refusal %v", i, tc.op, format.Canonical(v), err, refusal)
		}
		if fmt.Sprintf("%T", got) != fmt.Sprintf("%T", tc.reply) {
			t.Fatalf("%d: decoded as %T, want %T", i, got, tc.reply)
		}
		again, err := EncodeReply(got)
		if err != nil {
			t.Fatalf("%d %s: encode the decoded reply: %v", i, tc.op, err)
		}
		if a, b := format.Canonical(v), format.Canonical(again); string(a) != string(b) {
			t.Fatalf("%d %s: round trip changed the reply:\n%s\n%s", i, tc.op, a, b)
		}
		seen[tc.op] = true
	}
	for _, op := range Ops() {
		if !seen[op] {
			t.Errorf("no reply round trip for %q", op)
		}
	}
}

// The canonical text of two replies, written out byte for byte.
func TestReplyBytes(t *testing.T) {
	wantPropose := `{"alive":4,"candidates":4,"format":1,"head":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","ok":true,"question":{"case":82,"input":{"day":"Mon","freeze":false,"role":"engineer","time":"17:00"},"options":[{"candidates":[1,2],"outcomes":[{"kind":"value","value":false}]},{"candidates":[3,4],"outcomes":[{"kind":"value","value":true}]}]},"ready":false,"type":"reply"}`
	call := CallReply{Outcome: outFalse, Case: 82, Revision: 1,
		InputHash:   "435db9918658e9a0018dd77e981699ede82fedda884f9ec73ee112e53b940a27",
		OutcomeHash: "f0d464dae11c9c1e424ef15aab74b2a9fa5dd7fd1df3aa7faabd3e77f852c37c"}
	wantCall := `{"case":82,"format":1,"input_hash":"435db9918658e9a0018dd77e981699ede82fedda884f9ec73ee112e53b940a27","ok":true,"outcome":{"kind":"value","value":false},"outcome_hash":"f0d464dae11c9c1e424ef15aab74b2a9fa5dd7fd1df3aa7faabd3e77f852c37c","revision":1,"type":"reply"}`
	for _, tc := range []struct {
		reply any
		want  string
	}{
		{ProposeReply{Head: hashA, Candidates: 4, Alive: 4, Question: question(t)}, wantPropose},
		{call, wantCall},
	} {
		v, err := EncodeReply(tc.reply)
		if err != nil {
			t.Fatal(err)
		}
		if got := string(format.Canonical(v)); got != tc.want {
			t.Fatalf("got  %s\nwant %s", got, tc.want)
		}
	}
	if format.Hash(deployInput(t)) != call.InputHash || format.Hash(outFalse.Record()) != call.OutcomeHash {
		t.Fatal("the hashes written in the test are not the hashes of the values")
	}
}

// A chunk may end inside a character. The bytes are exact both ways.
func TestChunkEndsInsideACharacter(t *testing.T) {
	text := []byte(`"café"`) // the é is the two bytes C3 A9
	first := ChunkReply{Head: hashA, Data: text[:5], Offset: 0, Length: 5, Total: 7}
	second := ChunkReply{Head: hashA, Data: text[5:], Offset: 5, Length: 2, Total: 7, End: true}
	for _, tc := range []struct {
		chunk ChunkReply
		data  string
	}{{first, "ImNhZsM="}, {second, "qSI="}} {
		v, err := EncodeReply(tc.chunk)
		if err != nil {
			t.Fatal(err)
		}
		if d, _ := v.Get("data"); !format.Equal(d, format.MustString(tc.data)) {
			t.Fatalf("data %s, want %q", format.Canonical(d), tc.data)
		}
		got, _, err := DecodeReply("read", v)
		if err != nil {
			t.Fatal(err)
		}
		if c := got.(ChunkReply); string(c.Data) != string(tc.chunk.Data) {
			t.Fatalf("bytes % x, want % x", c.Data, tc.chunk.Data)
		}
	}
	joined := append(append([]byte{}, first.Data...), second.Data...)
	if string(joined) != string(text) {
		t.Fatalf("joined % x", joined)
	}
}

func TestRefusal(t *testing.T) {
	for _, tc := range []struct {
		text   string
		reason string
		detail *string
	}{
		{`{"detail":null,"format":1,"ok":false,"refusal":"stale state","type":"reply"}`, "stale state", nil},
		{`{"detail":"key not pinned","format":1,"ok":false,"refusal":"signature invalid","type":"reply"}`, "signature invalid", strp("key not pinned")},
	} {
		v := mustDecode(t, tc.text)
		reply, refusal, err := DecodeReply("adopt", v)
		if err != nil || reply != nil || refusal == nil {
			t.Fatalf("%s: %v, %v, %v", tc.text, reply, refusal, err)
		}
		if refusal.Reason != tc.reason || (refusal.Detail == nil) != (tc.detail == nil) || refusal.Detail != nil && *refusal.Detail != *tc.detail {
			t.Fatalf("%s: %+v", tc.text, refusal)
		}
		again, err := EncodeReply(*refusal)
		if err != nil || string(format.Canonical(again)) != tc.text {
			t.Fatalf("%s: encoded as %s, %v", tc.text, format.Canonical(again), err)
		}
		if string(format.Canonical(wire.Refusal(tc.reason, tc.detail))) != tc.text {
			t.Fatal("the refusal is not the one of package wire")
		}
	}
}

// setPath gives v with the value at path replaced by nv. A path is keys
// joined by "." with an optional "[i]" after a key. A nil nv removes the
// field.
func setPath(t *testing.T, v format.Value, path string, nv *format.Value) format.Value {
	t.Helper()
	key, rest, more := strings.Cut(path, ".")
	index := -1
	if open := strings.IndexByte(key, '['); open >= 0 {
		n, err := strconv.Atoi(strings.TrimSuffix(key[open+1:], "]"))
		if err != nil {
			t.Fatalf("path %q", path)
		}
		key, index = key[:open], n
	}
	fields, ok := v.AsRecord()
	if !ok {
		t.Fatalf("path %q does not lead to a record", path)
	}
	var out []format.Field
	for _, f := range fields {
		if f.Key != key {
			out = append(out, f)
			continue
		}
		switch {
		case index >= 0:
			items, _ := f.Value.AsList()
			items = append([]format.Value{}, items...)
			if more {
				items[index] = setPath(t, items[index], rest, nv)
			} else {
				items[index] = *nv
			}
			out = append(out, format.Field{Key: key, Value: format.List(items)})
		case more:
			out = append(out, format.Field{Key: key, Value: setPath(t, f.Value, rest, nv)})
		case nv != nil:
			out = append(out, format.Field{Key: key, Value: *nv})
		}
	}
	if _, present := v.Get(key); !present && nv != nil && !more {
		out = append(out, format.Field{Key: key, Value: *nv})
	}
	return format.MustRecord(out...)
}

func val(t *testing.T, text string) *format.Value {
	v := mustDecode(t, text)
	return &v
}

func TestReplyRefusals(t *testing.T) {
	encode := func(r any) format.Value {
		v, err := EncodeReply(r)
		if err != nil {
			t.Fatalf("encode %T: %v", r, err)
		}
		return v
	}
	replies := everyReply(t)
	propose := encode(replies[0].reply)
	summary := encode(replies[3].reply)
	chunk := encode(replies[4].reply)
	rows := encode(replies[5].reply)
	rejected := encode(replies[9].reply)
	structural := encode(replies[11].reply)
	accepted := encode(replies[8].reply)
	accept := encode(replies[12].reply)
	call := encode(replies[13].reply)
	open := encode(replies[14].reply)
	frozen := encode(replies[15].reply)
	head := encode(HeadReply{Head: hashA})
	tests := []struct {
		name       string
		op         string
		v          format.Value
		path       string
		nv         *format.Value
		rule, want string
	}{
		{"question and ready", "propose", propose, "ready", val(t, "true"), "S6", "ready"},
		{"no question and not ready", "propose", propose, "question", val(t, "null"), "S6", "ready"},
		{"candidate 0", "propose", propose, "question.options[0].candidates", val(t, "[0,1]"), "S6", "question.options[0].candidates[0]"},
		{"candidate past the count", "propose", propose, "question.options[1].candidates", val(t, "[3,5]"), "S6", "question.options[1].candidates[1]"},
		{"candidates out of order", "propose", propose, "question.options[0].candidates", val(t, "[2,1]"), "S6", "question.options[0].candidates[1]"},
		{"more alive than candidates", "propose", propose, "alive", val(t, "5"), "S6", "alive"},
		{"limit allowed", "propose", propose, "question.options[0].outcomes", val(t, `[{"kind":"limit"}]`), "S6", "question.options[0].outcomes[0]"},
		{"no head", "propose", propose, "head", nil, "S5", "head"},
		{"unknown field", "decide", head, "extra", val(t, "1"), "S4", "extra"},
		{"another part", "read", chunk, "part", val(t, `"all"`), "S6", "part"},
		{"length is not the data", "read", chunk, "length", val(t, "6"), "S6", "length"},
		{"wrong end", "read", chunk, "end", val(t, "false"), "S6", "end"},
		{"not base64", "read", chunk, "data", val(t, `"e30*"`), "S6", "data"},
		{"base64 with other padding bits", "read", chunk, "data", val(t, `"eyJhIjoxfR=="`), "S6", "data"},
		{"past the total", "read", chunk, "total", val(t, "6"), "S6", "total"},
		{"open with outcomes", "read", rows, "rows[1].allowed", val(t, `[{"kind":"error"}]`), "S6", "rows[1].allowed"},
		{"rows not in order", "read", rows, "rows[1].case", val(t, "79"), "S6", "rows[1].case"},
		{"documents in another order", "read", summary, "documents[0].name", val(t, `"scope"`), "S6", "documents[0].name"},
		{"agreement not the first document", "read", summary, "documents[0].hash", val(t, `"`+hashD+`"`), "S6", "documents[0].hash"},
		{"another state", "read", summary, "state", val(t, `"adopted"`), "S6", "state"},
		{"receipt for structural", "submit", structural, "receipt", val(t, `"`+hashB+`"`), "S6", "receipt"},
		{"no receipt for accepted", "submit", accepted, "receipt", val(t, "null"), "S6", "receipt"},
		{"rejected without refuted", "submit", rejected, "refuted", val(t, "[]"), "S6", "refuted"},
		{"problem for accepted", "submit", accepted, "problem", val(t, `{"problem":"source does not load"}`), "S6", "problem"},
		{"refuted for accepted", "submit", accepted, "refuted", val(t, `[{"allowed":[],"clause":"c","count":1,"first":0,"input":0,"outcome":{"kind":"fault"}}]`), "S6", "refuted"},
		{"refuted count 0", "submit", rejected, "refuted[0].count", val(t, "0"), "S6", "refuted[0].count"},
		{"another verdict", "submit", accepted, "verdict", val(t, `"passed"`), "S6", "verdict"},
		{"release is not the hash of the document", "accept", accept, "release", val(t, `"`+hashA+`"`), "S6", "release"},
		{"release of another type", "accept", accept, "document.type", val(t, `"receipt"`), "S3", "document.type"},
		{"outcome hash is not the hash of the outcome", "call", call, "outcome_hash", val(t, `"`+hashA+`"`), "S6", "outcome_hash"},
		{"printout of an open draft", "review", open, "printout", val(t, `{}`), "S6", "printout"},
		{"frozen without printout", "review", frozen, "printout", val(t, "null"), "S6", "printout"},
		{"question of a frozen draft", "review", frozen, "question", val(t, `{"case":0,"input":0,"options":[{"candidates":[1],"outcomes":[]}]}`), "S6", "question"},
		{"freeze entry is not the head", "review", frozen, "printout.freeze_entry", val(t, `"`+hashB+`"`), "S6", "printout.freeze_entry"},
		{"candidate numbers", "review", open, "candidates[1].number", val(t, "3"), "S6", "candidates[1].number"},
		{"relayed answer without options", "review", open, "relayed[0].options", nil, "S5", "relayed[0].options"},
		{"relayed options not a list", "review", open, "relayed[0].options", val(t, "{}"), "S6", "relayed[0].options"},
		{"relayed option candidate 0", "review", open, "relayed[0].options[0].candidates", val(t, "[0]"), "S6", "relayed[0].options[0].candidates[0]"},
		{"relayed option candidate past the count", "review", open, "relayed[0].options[1].candidates", val(t, "[3]"), "S6", "relayed[0].options[1].candidates[0]"},
		{"relayed option candidates out of order", "review", open, "relayed[0].options[0].candidates", val(t, "[2,1]"), "S6", "relayed[0].options[0].candidates[1]"},
		{"relayed option without candidates", "review", open, "relayed[0].options[0].candidates", val(t, "[]"), "S6", "relayed[0].options[0].candidates"},
		{"relayed option allows a limit", "review", open, "relayed[0].options[0].outcomes", val(t, `[{"kind":"limit"}]`), "S6", "relayed[0].options[0].outcomes[0]"},
		{"relayed option names an outcome twice", "review", open, "relayed[0].options[1].outcomes", val(t, `[{"kind":"error"},{"kind":"error"}]`), "S6", "relayed[0].options[1].outcomes[1]"},
		{"relayed option with an unknown field", "review", open, "relayed[0].options[0].extra", val(t, "1"), "S4", "relayed[0].options[0].extra"},
		{"six rows of a clause", "review", frozen, "printout.clauses[0].rows", val(t, `[`+strings.Repeat(`{"allowed":[],"case":0,"input":0,"open":false},`, 5)+`{"allowed":[],"case":0,"input":0,"open":false}]`), "S6", "printout.clauses[0].rows"},
		{"open row in a printout", "review", frozen, "printout.clauses[0].rows[0].open", val(t, "true"), "S6", "printout.clauses[0].rows[0].open"},
		{"decision out of order", "review", frozen, "printout.decisions[0].seq", val(t, "1"), "S6", "printout.decisions[0].seq"},
		{"later with an outcome", "review", frozen, "printout.decisions[2].outcome", val(t, `{"kind":"error"}`), "S6", "printout.decisions[2].outcome"},
		{"accept without an outcome", "review", frozen, "printout.decisions[0].outcome", val(t, "null"), "S6", "printout.decisions[0].outcome"},
		{"another kind of decision", "review", frozen, "printout.decisions[0].kind", val(t, `"maybe"`), "S6", "printout.decisions[0].kind"},
		{"relayed by uid past 32 bits", "review", frozen, "printout.decisions[0].relayed_by", val(t, "4294967296"), "S6", "printout.decisions[0].relayed_by"},
		{"request over 4096 bytes", "review", open, "request", val(t, `"`+strings.Repeat("x", 4097)+`"`), "S6", "request"},
		{"no ok", "decide", head, "ok", nil, "S5", "ok"},
		{"ok not a boolean", "decide", head, "ok", val(t, "1"), "S6", "ok"},
	}
	for _, tc := range tests {
		v := setPath(t, tc.v, tc.path, tc.nv)
		_, refusal, err := DecodeReply(tc.op, v)
		if refusal != nil {
			t.Fatalf("%s: a refusal", tc.name)
		}
		checkDocError(t, tc.name, err, tc.rule, tc.want)
	}
	if _, _, err := DecodeReply("delete", head); !errors.Is(err, ErrUnknownOp) {
		t.Fatalf("unknown op: %v", err)
	}
	extra := setPath(t, mustDecode(t, `{"detail":null,"format":1,"ok":false,"refusal":"stale state","type":"reply"}`), "head", val(t, `"`+hashA+`"`))
	if _, _, err := DecodeReply("decide", extra); err == nil {
		t.Fatal("a refusal with a head")
	}
}

func TestEncodeReplyRefuses(t *testing.T) {
	for _, tc := range []struct {
		name  string
		reply any
	}{
		{"chunk length is not the data", ChunkReply{Head: hashA, Data: []byte("ab"), Length: 3, Total: 3, End: true}},
		{"a pointer", &HeadReply{Head: hashA}},
		{"not a reply", 7},
		{"no head", HeadReply{}},
		{"structural without problem", SubmitReply{Head: hashA, Source: hashC, Verdict: "structural"}},
		{"refusal over 4096 bytes", Refusal{Reason: "x", Detail: strp(strings.Repeat("d", 4097))}},
		{"empty reason", Refusal{}},
		{"later with outcomes", ReviewReply{Head: hashA, State: "open", Relayed: []Relayed{{Later: true, Chosen: []format.Outcome{outTrue}, Input: format.MustInt(0)}}}},
	} {
		if v, err := EncodeReply(tc.reply); err == nil {
			t.Fatalf("%s: encoded as %s", tc.name, format.Canonical(v))
		}
	}
}
