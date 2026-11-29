package layer

import (
	"strings"
	"testing"

	"reliance/internal/format"
	"reliance/internal/scope"
	"reliance/internal/table"
)

// realVerdict runs the function check of one candidate of the small scope
// against an artifact that gives the outcomes, with every case covered.
func realVerdict(t *testing.T, outcomes ...bool) (format.Value, string) {
	t.Helper()
	sc := smallScope(t)
	cand := rowsCandidate(t, sc, "01", "01", "10", "01", "10")
	str := format.MustString
	cov, err := table.ParseCoverage(format.MustRecord(
		field("format", format.MustInt(1)),
		field("type", str("coverage")),
		field("tables", str(cand.Tables.Hash())),
		field("open", str("00000")),
	), cand.Tables.Hash(), sc.Cases())
	if err != nil {
		t.Fatal(err)
	}
	items := make([]format.Value, len(outcomes))
	for i, b := range outcomes {
		items[i] = format.Outcome{Kind: format.OutcomeValue, Value: format.Bool(b)}.Record()
	}
	a, err := table.ParseFunctionArtifact(format.MustRecord(
		field("format", format.MustInt(1)),
		field("type", str("function-artifact-table")),
		field("scope", str(sc.Hash())),
		field("outcomes", format.List(items)),
	), sc, scope.DefaultSizes())
	if err != nil {
		t.Fatal(err)
	}
	return table.CheckFunction(sc, cand.Tables, cov, a), a.Hash()
}

const testRevision = "0123456789abcdef0123456789abcdef01234567"

func sampleCheck(t *testing.T, outcomes ...bool) Check {
	t.Helper()
	verdict, tableHash := realVerdict(t, outcomes...)
	return Check{Agreement: hashA, Source: hashB, ArtifactTable: tableHash, Profile: hashC,
		Version: "0.3.0", Revision: testRevision, Binary: hashD, Verdict: verdict}
}

func sampleReceipt() Receipt {
	return Receipt{Project: "billing", Task: "limits", Revision: 1, Adoption: hashA, Source: hashB,
		ArtifactTable: hashC, Check: hashD, Binary: hashA, Profile: hashB, Account: 1001, Verdict: "accepted"}
}

func sampleRelease() Release {
	return Release{Project: "billing", Task: "limits", Revision: 1, Adoption: hashA, Receipt: hashB, Check: hashC, ArtifactTable: hashD}
}

// edit gives the record v with the field key set to val, or removed when
// val is nil.
func edit(t *testing.T, v format.Value, key string, val *format.Value) format.Value {
	t.Helper()
	fields, ok := v.AsRecord()
	if !ok {
		t.Fatal("not a record")
	}
	var out []format.Field
	for _, f := range fields {
		if f.Key != key {
			out = append(out, f)
		}
	}
	if val != nil {
		out = append(out, format.Field{Key: key, Value: *val})
	}
	r, err := format.Record(out)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func ptr(v format.Value) *format.Value { return &v }

func reread(t *testing.T, v format.Value) format.Value {
	t.Helper()
	return decode(t, string(format.Canonical(v)))
}

func TestCheckRoundTrip(t *testing.T) {
	for _, outcomes := range [][]bool{
		{true, true, false, true, false},  // accepted
		{true, false, false, false, true}, // rejected
	} {
		c := sampleCheck(t, outcomes...)
		got, err := ParseCheck(reread(t, c.Document()))
		if err != nil {
			t.Fatalf("ParseCheck: %v", err)
		}
		if got.Agreement != c.Agreement || got.Source != c.Source || got.ArtifactTable != c.ArtifactTable ||
			got.Profile != c.Profile || got.Version != c.Version || got.Revision != c.Revision ||
			got.Binary != c.Binary || !format.Equal(got.Verdict, c.Verdict) {
			t.Errorf("ParseCheck = %+v; want %+v", got, c)
		}
	}
	for _, rev := range []string{testRevision + "+dirty", "unknown"} {
		c := sampleCheck(t, true, true, false, true, false)
		c.Revision = rev
		if _, err := ParseCheck(reread(t, c.Document())); err != nil {
			t.Errorf("revision %q: %v", rev, err)
		}
	}
}

func TestCheckCanonicalText(t *testing.T) {
	c := Check{Agreement: hashA, Source: hashB, ArtifactTable: hashC, Profile: hashD, Version: "0.3.0",
		Revision: "unknown", Binary: hashA, Verdict: decode(t, `{"verdict":"malformed"}`)}
	want := `{"agreement":"` + hashA + `","artifact_table":"` + hashC + `","format":1,` +
		`"gate":{"binary":"` + hashA + `","revision":"unknown","version":"0.3.0"},` +
		`"profile":"` + hashD + `","source":"` + hashB + `","type":"check","verdict":{"verdict":"malformed"}}`
	if got := string(format.Canonical(c.Document())); got != want {
		t.Errorf("check =\n%s\nwant\n%s", got, want)
	}
}

func TestParseCheckRefusals(t *testing.T) {
	c := sampleCheck(t, true, true, false, true, false)
	doc := reread(t, c.Document())
	gate, _ := doc.Get("gate")
	verdict, _ := doc.Get("verdict")
	refuted := sampleCheck(t, true, false, false, false, true)
	refutedVerdict, _ := reread(t, refuted.Document()).Get("verdict")
	accepted := func(v format.Value) format.Value { return edit(t, v, "verdict", ptr(format.MustString("accepted"))) }
	tests := []struct {
		name string
		doc  format.Value
		want string
	}{
		{"a missing field", edit(t, doc, "profile", nil), "S5"},
		{"an unknown field", edit(t, doc, "time", ptr(format.MustInt(1))), "S4"},
		{"another type", edit(t, doc, "type", ptr(format.MustString("receipt"))), "S3"},
		{"a missing field of the gate", edit(t, doc, "gate", ptr(edit(t, gate, "binary", nil))), "S5"},
		{"an unknown field of the gate", edit(t, doc, "gate", ptr(edit(t, gate, "go", ptr(format.MustString("1.26"))))), "S4"},
		{"a version that is not a name", edit(t, doc, "gate", ptr(edit(t, gate, "version", ptr(format.MustString(" 1"))))), "S6"},
		{"a revision of the wrong form", edit(t, doc, "gate", ptr(edit(t, gate, "revision", ptr(format.MustString("abc"))))), "S6"},
		{"a binary that is not a hash", edit(t, doc, "gate", ptr(edit(t, gate, "binary", ptr(format.MustString("x"))))), "S6"},
		{"a source that is not a hash", edit(t, doc, "source", ptr(format.MustInt(1))), "S6"},
		{"an unknown verdict", edit(t, doc, "verdict", ptr(edit(t, verdict, "verdict", ptr(format.MustString("passed"))))), "S6"},
		{"a verdict that is not a record", edit(t, doc, "verdict", ptr(format.MustString("accepted"))), "S1"},
		{"an unknown field of the verdict", edit(t, doc, "verdict", ptr(edit(t, verdict, "note", ptr(format.MustString("x"))))), "S4"},
		{"a verdict of another table", edit(t, doc, "verdict", ptr(edit(t, verdict, "table", ptr(format.MustString(hashD))))), "S6"},
		{"an accepted verdict with a refuted clause", edit(t, doc, "verdict", ptr(accepted(refutedVerdict))), "S6"},
		{"a rejected verdict without a refuted clause", edit(t, doc, "verdict", ptr(edit(t, verdict, "verdict", ptr(format.MustString("rejected"))))), "S6"},
		{"a verdict without the built-in clause", edit(t, doc, "verdict", ptr(edit(t, verdict, "clauses", ptr(format.List(nil))))), "S6"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseCheck(tc.doc)
			if got := reasonOf(err); got != tc.want {
				t.Fatalf("ParseCheck gave %q (%v); want %q", got, err, tc.want)
			}
		})
	}
}

func TestReceiptRoundTripAndText(t *testing.T) {
	for _, verdict := range []string{"accepted", "rejected"} {
		r := sampleReceipt()
		r.Verdict = verdict
		got, err := ParseReceipt(reread(t, r.Document()))
		if err != nil {
			t.Fatalf("ParseReceipt: %v", err)
		}
		if got != r {
			t.Errorf("ParseReceipt = %+v; want %+v", got, r)
		}
	}
	want := `{"account":1001,"adoption":"` + hashA + `","artifact_table":"` + hashC + `","binary":"` + hashA +
		`","check":"` + hashD + `","format":1,"profile":"` + hashB + `","project":"billing","revision":1,` +
		`"source":"` + hashB + `","task":"limits","type":"receipt","verdict":"accepted"}`
	if got := string(format.Canonical(sampleReceipt().Document())); got != want {
		t.Errorf("receipt =\n%s\nwant\n%s", got, want)
	}
}

func TestParseReceiptRefusals(t *testing.T) {
	doc := reread(t, sampleReceipt().Document())
	tests := []struct {
		name string
		doc  format.Value
		want string
	}{
		{"a missing field", edit(t, doc, "check", nil), "S5"},
		{"an unknown field", edit(t, doc, "time", ptr(format.MustInt(1))), "S4"},
		{"another type", edit(t, doc, "type", ptr(format.MustString("release"))), "S3"},
		{"revision 2", edit(t, doc, "revision", ptr(format.MustInt(2))), "S6"},
		{"a verdict of another kind", edit(t, doc, "verdict", ptr(format.MustString("nothing-covered"))), "S6"},
		{"an account out of range", edit(t, doc, "account", ptr(format.MustInt(4294967296))), "S6"},
		{"a bad project", edit(t, doc, "project", ptr(format.MustString("Billing"))), "S6"},
		{"an adoption that is not a hash", edit(t, doc, "adoption", ptr(format.MustString(strings.ToUpper(hashA)))), "S6"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseReceipt(tc.doc)
			if got := reasonOf(err); got != tc.want {
				t.Fatalf("ParseReceipt gave %q (%v); want %q", got, err, tc.want)
			}
		})
	}
}

func TestReleaseRoundTripAndText(t *testing.T) {
	r := sampleRelease()
	got, err := ParseRelease(reread(t, r.Document()))
	if err != nil {
		t.Fatalf("ParseRelease: %v", err)
	}
	if got != r {
		t.Errorf("ParseRelease = %+v; want %+v", got, r)
	}
	want := `{"adoption":"` + hashA + `","artifact_table":"` + hashD + `","check":"` + hashC + `","format":1,` +
		`"project":"billing","receipt":"` + hashB + `","revision":1,"task":"limits","type":"release"}`
	if got := string(format.Canonical(r.Document())); got != want {
		t.Errorf("release =\n%s\nwant\n%s", got, want)
	}
}

func TestParseReleaseRefusals(t *testing.T) {
	doc := reread(t, sampleRelease().Document())
	tests := []struct {
		name string
		doc  format.Value
		want string
	}{
		{"a missing field", edit(t, doc, "receipt", nil), "S5"},
		{"an unknown field", edit(t, doc, "time", ptr(format.MustInt(1))), "S4"},
		{"another type", edit(t, doc, "type", ptr(format.MustString("receipt"))), "S3"},
		{"revision 0", edit(t, doc, "revision", ptr(format.MustInt(0))), "S6"},
		{"a bad task", edit(t, doc, "task", ptr(format.MustString("-x"))), "S6"},
		{"a check that is not a hash", edit(t, doc, "check", ptr(format.Null())), "S6"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseRelease(tc.doc)
			if got := reasonOf(err); got != tc.want {
				t.Fatalf("ParseRelease gave %q (%v); want %q", got, err, tc.want)
			}
		})
	}
}
