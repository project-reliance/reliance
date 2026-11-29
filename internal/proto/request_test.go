package proto

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"reliance/internal/format"
)

const (
	hashA = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	hashB = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	hashC = "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc"
)

func mustDecode(t *testing.T, text string) format.Value {
	t.Helper()
	v, err := format.Decode([]byte(text), format.DefaultLimits())
	if err != nil {
		t.Fatalf("decode %s: %v", text, err)
	}
	return v
}

func valueOutcome(v format.Value) format.Outcome {
	return format.Outcome{Kind: format.OutcomeValue, Value: v}
}

var (
	outFalse = valueOutcome(format.Bool(false))
	outTrue  = valueOutcome(format.Bool(true))
	outError = format.Outcome{Kind: format.OutcomeError}
)

func intp(n int) *int { return &n }

func strp(s string) *string { return &s }

// scopeSource is a small scope source document of section 9.2.
func scopeSource(t *testing.T) format.Value {
	return mustDecode(t, `{"format":1,"inputs":{"form":"bool"},"kind":"function","outcomes":{"form":"bool"},"type":"scope-source","where":null}`)
}

// agreementSource is an agreement source without scope and module.
func agreementSource(t *testing.T) format.Value {
	return mustDecode(t, `{"clauses":[{"about":"value","name":"same","predicate":"same","statement":"The outcome is the input."}],"format":1,"notes":"One reading.","request":"Give the input back.","type":"agreement-source"}`)
}

// everyRequest gives one request of each op, and the variants of the ops
// whose fields have more than one form.
func everyRequest(t *testing.T) []struct {
	op  string
	req any
} {
	return []struct {
		op  string
		req any
	}{
		{"propose", Propose{Project: "deploy", Task: "window", Open: &Open{Request: "Say whether a deploy is allowed.", ScopeSource: scopeSource(t)}}},
		{"propose", Propose{Project: "deploy", Task: "window", Open: &Open{Request: "", ScopeSource: scopeSource(t), ScopeModule: strp("def f(x):\n    return x\n")}}},
		{"propose", Propose{Project: "deploy", Task: "window", Expects: hashA, Candidate: &Candidate{Source: agreementSource(t), Module: "def same(x, y):\n    return x == y\n"}}},
		{"propose", Propose{Project: "deploy", Task: "window", Expects: hashA, Answer: &Answer{Case: 82, Chosen: []format.Outcome{outFalse}}}},
		{"propose", Propose{Project: "deploy", Task: "window", Expects: hashA, Answer: &Answer{Case: 82, Chosen: []format.Outcome{outFalse, outError}}}},
		{"propose", Propose{Project: "deploy", Task: "window", Expects: hashA, Answer: &Answer{Case: 0, Later: true}}},
		{"read", Read{Project: "deploy", Task: "window", Revision: 1, Summary: true}},
		{"read", Read{Project: "deploy", Task: "window", Revision: 1, Chunk: &Chunk{Hash: hashB, Offset: 262144}}},
		{"read", Read{Project: "deploy", Task: "window", Revision: 1, Rows: &Rows{From: 80, Count: 256}}},
		{"read", Read{Project: "deploy", Task: "window", Revision: 1, Receipts: intp(0)}},
		{"submit", Submit{Project: "deploy", Task: "window", Revision: 1, Source: "def run(x):\n    return x\n"}},
		{"accept", Accept{Project: "deploy", Task: "window", Revision: 2, Source: hashC}},
		{"call", Call{Release: hashA, Input: mustDecode(t, `{"day":"Mon","freeze":false,"role":"engineer","time":"17:00"}`)}},
		{"review", Review{Project: "deploy", Task: "window"}},
		{"decide", Decide{Project: "deploy", Task: "window", Expects: hashA, Case: 82, Chosen: []format.Outcome{outFalse}, Confirms: intp(5)}},
		{"decide", Decide{Project: "deploy", Task: "window", Expects: hashA, Case: 144, Chosen: []format.Outcome{outTrue, outError}}},
		{"decide", Decide{Project: "deploy", Task: "window", Expects: hashA, Case: 7, Later: true}},
		{"freeze", Freeze{Project: "deploy", Task: "window", Expects: hashA}},
		{"reopen", Reopen{Project: "deploy", Task: "window", Expects: hashA}},
		{"challenge", Challenge{Project: "deploy", Task: "window", Expects: hashA, Agreement: hashB}},
		{"adopt", Adopt{Project: "deploy", Task: "window", Expects: hashA, Challenge: hashC, Signature: "-----BEGIN SSH SIGNATURE-----\nU1NIU0lH\n-----END SSH SIGNATURE-----\n"}},
	}
}

func TestRequestRoundTrip(t *testing.T) {
	seen := map[string]bool{}
	for i, tc := range everyRequest(t) {
		v, err := EncodeRequest(tc.req)
		if err != nil {
			t.Fatalf("%d %s: encode: %v", i, tc.op, err)
		}
		op, err := RequestOp(v)
		if err != nil || op != tc.op {
			t.Fatalf("%d: op %q, %v; want %q", i, op, err, tc.op)
		}
		op, got, err := DecodeRequest(v, 65536)
		if err != nil {
			t.Fatalf("%d %s: decode %s: %v", i, tc.op, format.Canonical(v), err)
		}
		if op != tc.op || fmt.Sprintf("%T", got) != fmt.Sprintf("%T", tc.req) {
			t.Fatalf("%d: decoded %q as %T, want %q as %T", i, op, got, tc.op, tc.req)
		}
		again, err := EncodeRequest(got)
		if err != nil {
			t.Fatalf("%d %s: encode the decoded request: %v", i, tc.op, err)
		}
		if a, b := format.Canonical(v), format.Canonical(again); string(a) != string(b) {
			t.Fatalf("%d %s: round trip changed the request:\n%s\n%s", i, tc.op, a, b)
		}
		seen[tc.op] = true
	}
	for _, op := range Ops() {
		if !seen[op] {
			t.Errorf("no round trip for %q", op)
		}
	}
	if len(Ops()) != 11 {
		t.Errorf("%d ops, want the 11 of section 21.2", len(Ops()))
	}
}

func TestRequestDecodedFields(t *testing.T) {
	v := mustDecode(t, `{"case":82,"chosen":[{"kind":"value","value":false}],"confirms":5,"expects":"`+hashA+`","format":1,"op":"decide","project":"deploy","task":"window","type":"request"}`)
	op, req, err := DecodeRequest(v, 10)
	if err != nil || op != "decide" {
		t.Fatalf("decide: %q, %v", op, err)
	}
	d := req.(Decide)
	if d.Project != "deploy" || d.Task != "window" || d.Expects != hashA || d.Case != 82 || d.Later ||
		len(d.Chosen) != 1 || !format.Equal(d.Chosen[0].Record(), outFalse.Record()) || d.Confirms == nil || *d.Confirms != 5 {
		t.Fatalf("decide: %+v", d)
	}
	v = mustDecode(t, `{"answer":{"case":3,"chosen":null},"expects":"`+hashA+`","format":1,"op":"propose","project":"p","task":"t","type":"request"}`)
	_, req, err = DecodeRequest(v, 10)
	if err != nil {
		t.Fatal(err)
	}
	p := req.(Propose)
	if p.Answer == nil || p.Open != nil || p.Candidate != nil || p.Answer.Case != 3 || !p.Answer.Later || p.Answer.Chosen != nil {
		t.Fatalf("propose: %+v", p)
	}
	v = mustDecode(t, `{"expects":null,"format":1,"op":"propose","open":{"request":"r","scope_module":null,"scope_source":{"format":1,"type":"scope-source"}},"project":"p","task":"t","type":"request"}`)
	_, req, err = DecodeRequest(v, 10)
	if err != nil {
		t.Fatal(err)
	}
	p = req.(Propose)
	if p.Expects != "" || p.Open == nil || p.Open.ScopeModule != nil || p.Open.Request != "r" {
		t.Fatalf("propose open: %+v", p)
	}
}

// The canonical text of two requests, written out byte for byte.
func TestRequestBytes(t *testing.T) {
	open := Propose{Project: "deploy", Task: "window", Open: &Open{Request: "Say whether a deploy is allowed.", ScopeSource: scopeSource(t)}}
	wantOpen := `{"expects":null,"format":1,"op":"propose","open":{"request":"Say whether a deploy is allowed.","scope_module":null,"scope_source":{"format":1,"inputs":{"form":"bool"},"kind":"function","outcomes":{"form":"bool"},"type":"scope-source","where":null}},"project":"deploy","task":"window","type":"request"}`
	adopt := Adopt{Project: "deploy", Task: "window", Expects: hashA, Challenge: hashC, Signature: "-----BEGIN SSH SIGNATURE-----\nU1NIU0lH\n-----END SSH SIGNATURE-----\n"}
	wantAdopt := `{"challenge":"cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc","expects":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","format":1,"op":"adopt","project":"deploy","signature":"-----BEGIN SSH SIGNATURE-----\nU1NIU0lH\n-----END SSH SIGNATURE-----\n","task":"window","type":"request"}`
	for _, tc := range []struct {
		req  any
		want string
	}{{open, wantOpen}, {adopt, wantAdopt}} {
		v, err := EncodeRequest(tc.req)
		if err != nil {
			t.Fatal(err)
		}
		if got := string(format.Canonical(v)); got != tc.want {
			t.Fatalf("got  %s\nwant %s", got, tc.want)
		}
	}
}

// checkDocError checks that err is a *format.DocError of the rule at the
// path.
func checkDocError(t *testing.T, name string, err error, rule, path string) {
	t.Helper()
	var de *format.DocError
	if !errors.As(err, &de) {
		t.Fatalf("%s: error %v, want %s at %q", name, err, rule, path)
	}
	if de.Rule != rule || de.Path != path {
		t.Fatalf("%s: %s at %q (%v), want %s at %q", name, de.Rule, de.Path, err, rule, path)
	}
}

func TestRequestRefusals(t *testing.T) {
	long := strings.Repeat("a", 4097)
	tests := []struct {
		name       string
		text       string
		rule, path string
	}{
		{"missing field", `{"format":1,"op":"review","project":"deploy","type":"request"}`, "S5", "task"},
		{"unknown field", `{"extra":1,"format":1,"op":"review","project":"deploy","task":"window","type":"request"}`, "S4", "extra"},
		{"wrong type of field", `{"format":1,"op":"read","part":"summary","project":"deploy","revision":"1","task":"window","type":"request"}`, "S6", "revision"},
		{"revision 0", `{"format":1,"op":"read","part":"summary","project":"deploy","revision":0,"task":"window","type":"request"}`, "S6", "revision"},
		{"not a reply", `{"format":1,"op":"review","project":"deploy","task":"window","type":"reply"}`, "S3", "type"},
		{"no op", `{"format":1,"project":"deploy","task":"window","type":"request"}`, "S5", "op"},
		{"bad project name", `{"format":1,"op":"review","project":"Deploy","task":"window","type":"request"}`, "S6", "project"},
		{"two parts in one read", `{"format":1,"op":"read","part":{"chunk":"` + hashA + `","count":1,"offset":0,"rows":0},"project":"deploy","revision":1,"task":"window","type":"request"}`, "S4", "part"},
		{"no part in a read", `{"format":1,"op":"read","part":{"offset":0},"project":"deploy","revision":1,"task":"window","type":"request"}`, "S6", "part"},
		{"another word as part", `{"format":1,"op":"read","part":"all","project":"deploy","revision":1,"task":"window","type":"request"}`, "S6", "part"},
		{"rows count over 256", `{"format":1,"op":"read","part":{"count":257,"rows":0},"project":"deploy","revision":1,"task":"window","type":"request"}`, "S6", "part.count"},
		{"chunk without offset", `{"format":1,"op":"read","part":{"chunk":"` + hashA + `"},"project":"deploy","revision":1,"task":"window","type":"request"}`, "S5", "part.offset"},
		{"propose with no part", `{"expects":null,"format":1,"op":"propose","project":"deploy","task":"window","type":"request"}`, "S5", "open"},
		{"propose with two parts", `{"answer":{"case":0,"chosen":null},"expects":null,"format":1,"op":"propose","open":{"request":"r","scope_module":null,"scope_source":{"format":1,"type":"scope-source"}},"project":"deploy","task":"window","type":"request"}`, "S4", "answer"},
		{"source over the limit", `{"format":1,"op":"submit","project":"deploy","revision":1,"source":"12345678901","task":"window","type":"request"}`, "S6", "source"},
		{"module over the limit", `{"candidate":{"module":"12345678901","source":{"format":1,"type":"agreement-source"}},"expects":"` + hashA + `","format":1,"op":"propose","project":"deploy","task":"window","type":"request"}`, "S6", "candidate.module"},
		{"scope module over the limit", `{"expects":null,"format":1,"op":"propose","open":{"request":"r","scope_module":"12345678901","scope_source":{"format":1,"type":"scope-source"}},"project":"deploy","task":"window","type":"request"}`, "S6", "open.scope_module"},
		{"text over 4096 bytes", `{"expects":null,"format":1,"op":"propose","open":{"request":"` + long + `","scope_module":null,"scope_source":{"format":1,"type":"scope-source"}},"project":"deploy","task":"window","type":"request"}`, "S6", "open.request"},
		{"candidate with a scope", `{"candidate":{"module":"m","source":{"format":1,"scope":"` + hashA + `","type":"agreement-source"}},"expects":"` + hashA + `","format":1,"op":"propose","project":"deploy","task":"window","type":"request"}`, "S4", "candidate.source.scope"},
		{"candidate not an agreement source", `{"candidate":{"module":"m","source":{"format":1,"type":"scope-source"}},"expects":"` + hashA + `","format":1,"op":"propose","project":"deploy","task":"window","type":"request"}`, "S3", "candidate.source.type"},
		{"empty answer", `{"answer":{"case":0,"chosen":[]},"expects":"` + hashA + `","format":1,"op":"propose","project":"deploy","task":"window","type":"request"}`, "S6", "answer.chosen"},
		{"fault as an answer", `{"answer":{"case":0,"chosen":[{"kind":"fault"}]},"expects":"` + hashA + `","format":1,"op":"propose","project":"deploy","task":"window","type":"request"}`, "S6", "answer.chosen[0]"},
		{"outcome twice", `{"case":1,"chosen":[{"kind":"error"},{"kind":"error"}],"confirms":null,"expects":"` + hashA + `","format":1,"op":"decide","project":"deploy","task":"window","type":"request"}`, "S6", "chosen[1]"},
		{"decide without expects", `{"case":1,"chosen":null,"confirms":null,"expects":null,"format":1,"op":"decide","project":"deploy","task":"window","type":"request"}`, "S6", "expects"},
		{"negative case", `{"case":-1,"chosen":null,"confirms":null,"expects":"` + hashA + `","format":1,"op":"decide","project":"deploy","task":"window","type":"request"}`, "S6", "case"},
		{"short hash", `{"expects":"abc","format":1,"op":"freeze","project":"deploy","task":"window","type":"request"}`, "S6", "expects"},
		{"upper case challenge", `{"challenge":"` + strings.ToUpper(hashC) + `","expects":"` + hashA + `","format":1,"op":"adopt","project":"deploy","signature":"s","task":"window","type":"request"}`, "S6", "challenge"},
		{"signature over 4096 bytes", `{"challenge":"` + hashC + `","expects":"` + hashA + `","format":1,"op":"adopt","project":"deploy","signature":"` + long + `","task":"window","type":"request"}`, "S6", "signature"},
	}
	for _, tc := range tests {
		_, _, err := DecodeRequest(mustDecode(t, tc.text), 10)
		checkDocError(t, tc.name, err, tc.rule, tc.path)
	}
}

func TestUnknownOp(t *testing.T) {
	for _, text := range []string{
		`{"format":1,"op":"delete","type":"request"}`,
		`{"format":1,"op":"Review","project":"deploy","task":"window","type":"request"}`,
		`{"format":1,"op":7,"type":"request"}`,
	} {
		v := mustDecode(t, text)
		if _, err := RequestOp(v); !errors.Is(err, ErrUnknownOp) {
			t.Fatalf("%s: RequestOp gives %v", text, err)
		}
		if _, _, err := DecodeRequest(v, 10); !errors.Is(err, ErrUnknownOp) {
			t.Fatalf("%s: DecodeRequest gives %v", text, err)
		}
	}
}

func TestLimitsAtTheEdge(t *testing.T) {
	text := strings.Repeat("a", 4096)
	v := mustDecode(t, `{"expects":null,"format":1,"op":"propose","open":{"request":"`+text+`","scope_module":"1234567890","scope_source":{"format":1,"type":"scope-source"}},"project":"deploy","task":"window","type":"request"}`)
	if _, _, err := DecodeRequest(v, 10); err != nil {
		t.Fatalf("a text of 4096 bytes and a source at the limit: %v", err)
	}
	long := strings.Repeat("a", 64)
	v = mustDecode(t, `{"format":1,"op":"review","project":"`+long+`","task":"a-1","type":"request"}`)
	if _, _, err := DecodeRequest(v, 10); err != nil {
		t.Fatalf("a name of 64 characters: %v", err)
	}
}

func TestEncodeRequestRefuses(t *testing.T) {
	tests := []struct {
		name string
		req  any
	}{
		{"propose with no part", Propose{Project: "deploy", Task: "window"}},
		{"propose with two parts", Propose{Project: "deploy", Task: "window", Expects: hashA, Answer: &Answer{Later: true}, Candidate: &Candidate{Source: agreementSource(t), Module: "m"}}},
		{"text over 4096 bytes", Propose{Project: "deploy", Task: "window", Open: &Open{Request: strings.Repeat("a", 4097), ScopeSource: scopeSource(t)}}},
		{"invalid UTF-8", Submit{Project: "deploy", Task: "window", Revision: 1, Source: "\xff"}},
		{"later with outcomes", Decide{Project: "deploy", Task: "window", Expects: hashA, Later: true, Chosen: []format.Outcome{outTrue}}},
		{"no outcomes", Decide{Project: "deploy", Task: "window", Expects: hashA}},
		{"no expects", Freeze{Project: "deploy", Task: "window"}},
		{"two parts in one read", Read{Project: "deploy", Task: "window", Revision: 1, Summary: true, Receipts: intp(0)}},
		{"no part in a read", Read{Project: "deploy", Task: "window", Revision: 1}},
		{"a pointer", &Review{Project: "deploy", Task: "window"}},
		{"not a request", "review"},
		{"a case out of the format", Decide{Project: "deploy", Task: "window", Expects: hashA, Case: 1 << 60, Later: true}},
	}
	for _, tc := range tests {
		if v, err := EncodeRequest(tc.req); err == nil {
			t.Fatalf("%s: encoded as %s", tc.name, format.Canonical(v))
		}
	}
}
