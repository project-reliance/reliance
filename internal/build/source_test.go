package build

import (
	"errors"
	"strings"
	"testing"

	"reliance/internal/format"
)

const (
	idsText   = `{"form":"values","values":["A","B","C"]}`
	listsText = `{"form":"list","item":` + idsText + `,"min_len":0,"max_len":4}`

	// The scope sources of interface sections 10.5 and 10.6, byte for byte.
	plainSourceText    = `{"format":1,"inputs":{"form":"list","item":{"form":"values","values":["A","B","C"]},"max_len":4,"min_len":0},"kind":"function","outcomes":{"form":"list","item":{"form":"values","values":["A","B","C"]},"max_len":4,"min_len":0},"type":"scope-source","where":null}`
	plainSourceHash    = "b38380608ac286b5fd19168328bb6e137e94a7e1f5ab9a2c51b5caa3fd5ea413"
	filteredSourceText = `{"format":1,"inputs":{"form":"list","item":{"form":"values","values":["A","B","C"]},"max_len":4,"min_len":0},"kind":"function","outcomes":{"form":"list","item":{"form":"values","values":["A","B","C"]},"max_len":4,"min_len":0},"type":"scope-source","where":"distinct"}`
	filteredSourceHash = "c26b94a45041e13d8a21c4e4de22d0cd105aa61a0c604f4dd4ad0fd078ea337d"
)

func decode(t *testing.T, text string) format.Value {
	t.Helper()
	v, err := format.Decode([]byte(text), format.DefaultLimits())
	if err != nil {
		t.Fatalf("decode %.200q: %v", text, err)
	}
	return v
}

func mustSource(t *testing.T, v format.Value) *Source {
	t.Helper()
	src, err := ParseSource(v)
	if err != nil {
		t.Fatalf("parse the scope source: %v", err)
	}
	return src
}

// sourceText gives the text of a scope source of kind function.
func sourceText(inputs, where, outcomes string) string {
	return `{"format":1,"type":"scope-source","kind":"function","inputs":` + inputs + `,"where":` + where + `,"outcomes":` + outcomes + `}`
}

func TestSourcesOfTheExamples(t *testing.T) {
	tests := []struct {
		name, text, want, hash, filter string
		size                           int
	}{
		{"section 10.5", sourceText(listsText, "null", listsText), plainSourceText, plainSourceHash, "", 261},
		{"section 10.6", sourceText(listsText, `"distinct"`, listsText), filteredSourceText, filteredSourceHash, "distinct", 267},
		// A file may hold white space, and its fields may be in any order.
		{"with white space", "\n{ \"where\" : \"distinct\",\t\"outcomes\":" + listsText + ",\r\n\"kind\":\"function\", \"inputs\":" + listsText + `,"type":"scope-source","format":1 }` + "\n",
			filteredSourceText, filteredSourceHash, "distinct", 267},
	}
	for _, tt := range tests {
		src := mustSource(t, decode(t, tt.text))
		got := string(format.Canonical(src.Value()))
		if got != tt.want || len(got) != tt.size || format.HashBytes([]byte(got)) != tt.hash {
			t.Errorf("%s: %d bytes, hash %s:\n%s", tt.name, len(got), format.HashBytes([]byte(got)), got)
		}
		if src.Filter() != tt.filter {
			t.Errorf("%s: filter %q, want %q", tt.name, src.Filter(), tt.filter)
		}
	}
}

func TestParseSourceRefuses(t *testing.T) {
	good := sourceText(listsText, `"distinct"`, listsText)
	tests := []struct {
		name, text, rule string
	}{
		{"a list", `[1]`, "S1"},
		{"format 2", strings.Replace(good, `"format":1`, `"format":2`, 1), "S2"},
		{"no format", strings.Replace(good, `"format":1,`, ``, 1), "S2"},
		{"the type scope", strings.Replace(good, `"scope-source"`, `"scope"`, 1), "S3"},
		{"a field too many", strings.Replace(good, `"kind"`, `"notes":"x","kind"`, 1), "S4"},
		{"a filter field", strings.Replace(good, `"kind"`, `"filter":null,"kind"`, 1), "S4"},
		{"no field where", `{"format":1,"type":"scope-source","kind":"function","inputs":` + listsText + `,"outcomes":` + listsText + `}`, "S5"},
		{"no field outcomes", `{"format":1,"type":"scope-source","kind":"function","inputs":` + listsText + `,"where":null}`, "S5"},
		{"the kind handler", strings.Replace(good, `"function"`, `"handler"`, 1), "S6"},
		{"the kind as a number", strings.Replace(good, `"function"`, `1`, 1), "S6"},
		{"where as a number", sourceText(listsText, `1`, listsText), "S6"},
		{"where as true", sourceText(listsText, `true`, listsText), "S6"},
		{"where as the empty string", sourceText(listsText, `""`, listsText), "S6"},
		{"where starting with a digit", sourceText(listsText, `"1a"`, listsText), "S6"},
		{"where with a hyphen", sourceText(listsText, `"a-b"`, listsText), "S6"},
		{"where of 65 characters", sourceText(listsText, `"`+strings.Repeat("x", 65)+`"`, listsText), "S6"},
		{"inputs that are not a description", sourceText(`{"form":"other"}`, "null", listsText), "S6"},
		{"outcomes with a value that is not a task value", sourceText(listsText, "null", `{"form":"values","values":["\u00e9"]}`), "S6"},
		{"inputs with min above max", sourceText(`{"form":"int","min":2,"max":1}`, "null", listsText), "S6"},
	}
	for _, tt := range tests {
		_, err := ParseSource(decode(t, tt.text))
		var derr *format.DocError
		if !errors.As(err, &derr) || derr.Rule != tt.rule {
			t.Errorf("%s: %v, want rule %s", tt.name, err, tt.rule)
		}
	}
	// A function name of 64 characters, and the names of section 10.4.
	for _, name := range []string{"distinct", "_", "a1", "A_b", "fail", strings.Repeat("x", 64)} {
		src := mustSource(t, decode(t, sourceText(listsText, `"`+name+`"`, listsText)))
		if src.Filter() != name {
			t.Errorf("the filter %q gives %q", name, src.Filter())
		}
	}
}
