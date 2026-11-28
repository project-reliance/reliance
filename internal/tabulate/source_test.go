package tabulate

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"reliance/internal/format"
)

func str(s string) format.Value { return format.MustString(s) }

func field(key string, v format.Value) format.Field { return format.Field{Key: key, Value: v} }

const (
	hashScope  = "1111111111111111111111111111111111111111111111111111111111111111"
	hashModule = "2222222222222222222222222222222222222222222222222222222222222222"
)

// sourceClause gives one clause record of an agreement source.
func sourceClause(name, about, predicate, statement string) format.Value {
	return format.MustRecord(
		field("name", str(name)),
		field("about", str(about)),
		field("predicate", str(predicate)),
		field("statement", str(statement)),
	)
}

// sourceDoc gives an agreement source document with the clauses, and
// with extra fields added to it when they are given.
func sourceDoc(clauses []format.Value, extra ...format.Field) format.Value {
	fields := []format.Field{
		field("format", format.MustInt(1)),
		field("type", str("agreement-source")),
		field("request", str("say yes to small numbers")),
		field("scope", str(hashScope)),
		field("module", str(hashModule)),
		field("clauses", format.List(clauses)),
		field("notes", str("")),
	}
	for _, f := range extra {
		replaced := false
		for k := range fields {
			if fields[k].Key == f.Key {
				fields[k], replaced = f, true
			}
		}
		if !replaced {
			fields = append(fields, f)
		}
	}
	v, err := format.Record(fields)
	if err != nil {
		panic(err)
	}
	return v
}

// manyClauses gives n value clauses with different names on one function.
func manyClauses(n int) []format.Value {
	clauses := make([]format.Value, n)
	for k := range clauses {
		clauses[k] = sourceClause(fmt.Sprintf("clause %d", k), "value", "p", "a statement")
	}
	return clauses
}

func TestParseAgreementSourceRefuses(t *testing.T) {
	name57 := strings.Repeat("n", 57)
	for _, c := range []struct {
		name string
		doc  format.Value
		rule string
		path string
	}{
		{"more than 64 clauses", sourceDoc(manyClauses(65)), "S6", "clauses"},
		{"a name of 57 characters", sourceDoc([]format.Value{sourceClause(name57, "value", "p", "s")}), "S6", "clauses[0].name"},
		{"two equal names", sourceDoc([]format.Value{
			sourceClause("same", "value", "p", "s"),
			sourceClause("same", "value", "q", "s"),
		}), "S6", "clauses[1].name"},
		{"the name gives an outcome", sourceDoc([]format.Value{sourceClause("gives an outcome", "value", "p", "s")}), "S6", "clauses[0].name"},
		{"an about that is neither", sourceDoc([]format.Value{sourceClause("c", "values", "p", "s")}), "S6", "clauses[0].about"},
		{"a predicate that is not a function name", sourceDoc([]format.Value{sourceClause("c", "value", "is-small", "s")}), "S6", "clauses[0].predicate"},
		{"a value and an error clause on one function", sourceDoc([]format.Value{
			sourceClause("v", "value", "p", "s"),
			sourceClause("e", "error", "p", "s"),
		}), "S6", "clauses[1].predicate"},
		{"a field too many", sourceDoc(nil, field("extra", str("x"))), "S4", "extra"},
		{"a field too many in a clause", sourceDoc([]format.Value{format.MustRecord(
			field("name", str("c")), field("about", str("value")), field("predicate", str("p")),
			field("statement", str("s")), field("extra", str("x")),
		)}), "S4", "clauses[0].extra"},
		{"a missing field", format.MustRecord(
			field("format", format.MustInt(1)), field("type", str("agreement-source")),
			field("request", str("r")), field("scope", str(hashScope)), field("module", str(hashModule)),
			field("clauses", format.List(nil)),
		), "S5", "notes"},
		{"another type", sourceDoc(nil, field("type", str("agreement"))), "S3", "type"},
		{"a scope that is not a hash", sourceDoc(nil, field("scope", str("abc"))), "S6", "scope"},
		{"a module that is not a hash", sourceDoc(nil, field("module", str(strings.Repeat("A", 64)))), "S6", "module"},
		{"a request of 4,097 bytes", sourceDoc(nil, field("request", str(strings.Repeat("r", 4097)))), "S6", "request"},
		{"notes that are not a string", sourceDoc(nil, field("notes", format.Null())), "S6", "notes"},
		{"a statement of 4,097 bytes", sourceDoc([]format.Value{sourceClause("c", "value", "p", strings.Repeat("s", 4097))}), "S6", "clauses[0].statement"},
		{"a clause that is not a record", sourceDoc([]format.Value{str("c")}), "S1", "clauses[0]"},
		{"clauses that are not a list", sourceDoc(nil, field("clauses", str("c"))), "S6", "clauses"},
	} {
		t.Run(c.name, func(t *testing.T) {
			src, err := ParseAgreementSource(c.doc)
			if src != nil {
				t.Fatalf("ParseAgreementSource gave a source, want an error")
			}
			var de *format.DocError
			if !errors.As(err, &de) {
				t.Fatalf("error %v (%T), want a *format.DocError", err, err)
			}
			if de.Rule != c.rule || de.Path != c.path {
				t.Fatalf("error %v, want rule %s at %q", err, c.rule, c.path)
			}
		})
	}
}

func TestParseAgreementSourceAccepts(t *testing.T) {
	name56 := strings.Repeat("n", 56)
	text4096 := strings.Repeat("é", 2048) // 4,096 bytes of UTF-8
	for _, c := range []struct {
		name string
		doc  format.Value
		want *AgreementSource
	}{
		{
			"a valid control",
			sourceDoc([]format.Value{
				sourceClause("small", "value", "is_small", "the value says whether x is small"),
				sourceClause("refuses big", "error", "too_big", "an error is allowed when x is big"),
				sourceClause("small again", "value", "is_small", "the same function twice"),
			}, field("notes", str("a note"))),
			&AgreementSource{
				Request: "say yes to small numbers", Notes: "a note", Scope: hashScope, Module: hashModule,
				Clauses: []Clause{
					{Name: "small", About: "value", Predicate: "is_small", Statement: "the value says whether x is small"},
					{Name: "refuses big", About: "error", Predicate: "too_big", Statement: "an error is allowed when x is big"},
					{Name: "small again", About: "value", Predicate: "is_small", Statement: "the same function twice"},
				},
			},
		},
		{
			"no clauses",
			sourceDoc(nil),
			&AgreementSource{Request: "say yes to small numbers", Scope: hashScope, Module: hashModule, Clauses: []Clause{}},
		},
		{
			"a name of 56 characters and texts of 4,096 bytes",
			sourceDoc([]format.Value{sourceClause(name56, "error", "_p1", text4096)}, field("request", str(text4096))),
			&AgreementSource{
				Request: text4096, Scope: hashScope, Module: hashModule,
				Clauses: []Clause{{Name: name56, About: "error", Predicate: "_p1", Statement: text4096}},
			},
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, err := ParseAgreementSource(c.doc)
			if err != nil {
				t.Fatalf("ParseAgreementSource: %v", err)
			}
			if !reflect.DeepEqual(got, c.want) {
				t.Fatalf("ParseAgreementSource = %+v, want %+v", got, c.want)
			}
		})
	}

	// Exactly 64 clauses is the most a source may hold.
	got, err := ParseAgreementSource(sourceDoc(manyClauses(64)))
	if err != nil || len(got.Clauses) != 64 {
		t.Fatalf("64 clauses: %v", err)
	}
}
