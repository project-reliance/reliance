package scope

import (
	"errors"
	"testing"

	"reliance/internal/format"
)

const (
	idsText    = `{"form":"values","values":["A","B","C"]}`
	listsText  = `{"form":"list","item":` + idsText + `,"min_len":0,"max_len":4}`
	stringText = `{"form":"string","alphabet":"ba","min_len":1,"max_len":3}`
	recordText = `{"form":"record","fields":{"people":{"form":"int","min":1,"max":3},"cents":{"form":"int","min":0,"max":2},"tip":{"form":"bool"}}}`
	tupleText  = `{"form":"tuple","items":[{"form":"int","min":-1,"max":1},` + idsText + `]}`
	bigText    = `{"form":"list","item":{"form":"int","min":1,"max":2000},"min_len":0,"max_len":1000}`
	wideText   = `{"form":"int","min":-9007199254740991,"max":9007199254740991}`
)

func decode(t *testing.T, text string) format.Value {
	t.Helper()
	v, err := format.Decode([]byte(text), format.DefaultLimits())
	if err != nil {
		t.Fatalf("decode %q: %v", text, err)
	}
	return v
}

func mustParse(t *testing.T, text string) *Desc {
	t.Helper()
	d, err := Parse(decode(t, text), "")
	if err != nil {
		t.Fatalf("parse %q: %v", text, err)
	}
	return d
}

func TestParseAccepts(t *testing.T) {
	for _, text := range []string{
		idsText, listsText, stringText, recordText, tupleText, bigText, wideText,
		`{"form":"bool"}`,
		`{"form":"values","values":[[1,"a"],{"k":null},true]}`,
		`{"form":"values","values":[true,1,"1"]}`,
		`{"form":"string","alphabet":"a\"","min_len":0,"max_len":3}`,
		`{"form":"record","fields":{"same IDs":{"form":"bool"}}}`,
	} {
		d := mustParse(t, text)
		if !format.Equal(d.Value(), decode(t, text)) {
			t.Errorf("Value of %s is %s", text, format.Canonical(d.Value()))
		}
	}
}

func TestParseRejects(t *testing.T) {
	tests := []struct {
		name string
		text string
		rule string
		path string // "-" when any path will do
	}{
		{"no values", `{"form":"values","values":[]}`, "S6", "values"},
		{"a repeated value", `{"form":"values","values":["A","A"]}`, "S6", "values[1]"},
		{"a value with U+00E9", `{"form":"values","values":["` + "\xc3\xa9" + `"]}`, "S6", "-"},
		{"values not a list", `{"form":"values","values":"A"}`, "S6", "values"},
		{"min above max", `{"form":"int","min":3,"max":2}`, "S6", "-"},
		{"max missing", `{"form":"int","min":1}`, "S5", "max"},
		{"an extra field step", `{"form":"int","min":1,"max":2,"step":1}`, "S4", "step"},
		{"min not a whole number", `{"form":"int","min":true,"max":2}`, "S6", "min"},
		{"an empty alphabet", `{"form":"string","alphabet":"","min_len":0,"max_len":1}`, "S6", "alphabet"},
		{"a repeated character", `{"form":"string","alphabet":"aa","min_len":0,"max_len":1}`, "S6", "alphabet"},
		{"an alphabet with U+00E9", `{"form":"string","alphabet":"a` + "\xc3\xa9" + `","min_len":0,"max_len":1}`, "S6", "-"},
		{"min_len above max_len", `{"form":"string","alphabet":"ab","min_len":2,"max_len":1}`, "S6", "-"},
		{"a negative min_len", `{"form":"list","item":{"form":"bool"},"min_len":-1,"max_len":1}`, "S6", "min_len"},
		{"no items", `{"form":"tuple","items":[]}`, "S6", "items"},
		{"no fields", `{"form":"record","fields":{}}`, "S6", "fields"},
		{"a key that is not a name", `{"form":"record","fields":{" a":{"form":"bool"}}}`, "S6", "-"},
		{"an unknown form", `{"form":"set"}`, "S6", "form"},
		{"an extra field", `{"form":"bool","extra":1}`, "S4", "extra"},
		{"a string in place of a description", `"bool"`, "S1", ""},
		{"form missing", `{"min":1}`, "S5", "form"},
		{"form not a string", `{"form":1}`, "S6", "form"},
		{"fields not a record", `{"form":"record","fields":[]}`, "S6", "fields"},
		{"an alphabet of 96 characters", `{"form":"string","alphabet":"` + printable96() + `","min_len":0,"max_len":1}`, "S6", "alphabet"},
		{"a nested description missing max", `{"form":"list","item":{"form":"int","min":1},"min_len":0,"max_len":1}`, "S5", "item.max"},
		{"a nested description with min above max", `{"form":"tuple","items":[{"form":"bool"},{"form":"int","min":3,"max":2}]}`, "S6", "-"},
		{"a nested description with an extra field", `{"form":"record","fields":{"a":{"form":"bool","extra":1}}}`, "S4", "fields.a.extra"},
		{"a nested string in place of a description", `{"form":"list","item":"bool","min_len":0,"max_len":1}`, "S1", "item"},
		{"a nested unknown form", `{"form":"tuple","items":[{"form":"set"}]}`, "S6", "items[0].form"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Parse(decode(t, tt.text), "")
			var de *format.DocError
			if !errors.As(err, &de) {
				t.Fatalf("error %v is not a DocError", err)
			}
			if de.Rule != tt.rule {
				t.Fatalf("rule %s (%v), want %s", de.Rule, err, tt.rule)
			}
			if tt.path != "-" && de.Path != tt.path {
				t.Fatalf("path %q (%v), want %q", de.Path, err, tt.path)
			}
		})
	}
}

func TestParseNestedPath(t *testing.T) {
	_, err := Parse(decode(t, `{"form":"list","item":{"form":"int","min":1,"max":"2"},"min_len":0,"max_len":1}`), "scope")
	var de *format.DocError
	if !errors.As(err, &de) || de.Rule != "S6" || de.Path != "scope.item.max" {
		t.Fatalf("got %v", err)
	}
	_, err = Parse(decode(t, `{"form":"tuple","items":[{"form":"bool"},{"form":"int","min":3,"max":2}]}`), "")
	if !errors.As(err, &de) || de.Path != "items[1].max" && de.Path != "items[1].min" {
		t.Fatalf("got %v", err)
	}
}

// printable96 gives 96 characters: every printable ASCII character, and one
// of them again.
func printable96() string {
	b := []byte{}
	for c := byte(0x20); c <= 0x7E; c++ {
		if c == '"' || c == '\\' {
			b = append(b, '\\')
		}
		b = append(b, c)
	}
	return string(b) + "a"
}

func TestParseFullAlphabet(t *testing.T) {
	text := printable96()
	text = text[:len(text)-1]
	d := mustParse(t, `{"form":"string","alphabet":"`+text+`","min_len":0,"max_len":1}`)
	if n, over := d.Count(1 << 53); over || n != 96 {
		t.Fatalf("count %d, %v", n, over)
	}
}
