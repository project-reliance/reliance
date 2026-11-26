package scope

import (
	"strings"
	"testing"

	"reliance/internal/format"
)

// expectAt checks the canonical texts of the first values of d.
func expectAt(t *testing.T, d *Desc, want []string) {
	t.Helper()
	for i, w := range want {
		if got := string(format.Canonical(d.At(uint64(i)))); got != w {
			t.Errorf("value %d is %s, want %s", i, got, w)
		}
	}
}

// expectIndex checks the index of the value with the canonical text text.
func expectIndex(t *testing.T, d *Desc, text string, want uint64) {
	t.Helper()
	i, ok := d.Index(decode(t, text))
	if !ok || i != want {
		t.Errorf("index of %s is %d, %v, want %d", text, i, ok, want)
	}
	if !d.Contains(decode(t, text)) {
		t.Errorf("%s is not contained", text)
	}
}

func expectOutside(t *testing.T, d *Desc, v format.Value) {
	t.Helper()
	if i, ok := d.Index(v); ok {
		t.Errorf("%s has index %d, want not in the set", format.Canonical(v), i)
	}
	if d.Contains(v) {
		t.Errorf("%s is contained, want not in the set", format.Canonical(v))
	}
}

func TestLists(t *testing.T) {
	d := mustParse(t, listsText)
	expectAt(t, d, []string{`[]`, `["A"]`, `["B"]`, `["C"]`, `["A","A"]`, `["A","B"]`, `["A","C"]`, `["B","A"]`})
	expectIndex(t, d, `["B","A"]`, 7)
	expectIndex(t, d, `["A","B","A"]`, 16)
	expectIndex(t, d, `["C","C","C","C"]`, 120)
	expectOutside(t, d, decode(t, `["D"]`))
	expectOutside(t, d, decode(t, `["A","A","A","A","A"]`))
	expectOutside(t, d, format.MustString("A"))
	expectOutside(t, d, decode(t, `[1]`))
}

func TestStringDescription(t *testing.T) {
	d := mustParse(t, stringText)
	var want []string
	for _, s := range strings.Fields("b a bb ba ab aa bbb bba bab baa abb aba aab aaa") {
		want = append(want, `"`+s+`"`)
	}
	expectAt(t, d, want)
	expectIndex(t, d, `"ab"`, 4)
	expectIndex(t, d, `"aab"`, 12)
	expectOutside(t, d, format.MustString(""))
	expectOutside(t, d, format.MustString("abab"))
	expectOutside(t, d, format.MustString("ac"))
	expectOutside(t, d, format.MustString("a\xc3\xa9"))
	expectOutside(t, d, format.MustInt(1))
}

func TestRecordDescription(t *testing.T) {
	d := mustParse(t, recordText)
	expectAt(t, d, []string{
		`{"cents":0,"people":1,"tip":false}`,
		`{"cents":0,"people":1,"tip":true}`,
		`{"cents":0,"people":2,"tip":false}`,
	})
	expectIndex(t, d, `{"cents":1,"people":2,"tip":true}`, 9)
	expectOutside(t, d, decode(t, `{"cents":1,"people":2}`))
	expectOutside(t, d, decode(t, `{"cents":1,"people":2,"tip":true,"x":1}`))
	expectOutside(t, d, decode(t, `{"cents":1,"people":2,"tix":true}`))
	expectOutside(t, d, decode(t, `{"cents":3,"people":2,"tip":true}`))
	expectOutside(t, d, decode(t, `[1,2,true]`))
}

func TestTupleDescription(t *testing.T) {
	d := mustParse(t, tupleText)
	expectAt(t, d, strings.Fields(`[-1,"A"] [-1,"B"] [-1,"C"] [0,"A"] [0,"B"] [0,"C"] [1,"A"] [1,"B"] [1,"C"]`))
	expectIndex(t, d, `[0,"C"]`, 5)
	expectOutside(t, d, decode(t, `[0]`))
	expectOutside(t, d, decode(t, `[0,"C",1]`))
	expectOutside(t, d, decode(t, `[2,"C"]`))
	expectOutside(t, d, decode(t, `{"a":1}`))
}

func TestIndexAtAgree(t *testing.T) {
	for _, text := range []string{listsText, stringText, recordText, tupleText} {
		d := mustParse(t, text)
		count, over := d.Count(1 << 53)
		if over {
			t.Fatalf("%s is over the limit", text)
		}
		seen := map[string]bool{}
		for i := range count {
			v := d.At(i)
			if got, ok := d.Index(v); !ok || got != i {
				t.Errorf("%s: Index(At(%d)) is %d, %v", text, i, got, ok)
			}
			if !d.Contains(v) {
				t.Errorf("%s: At(%d) is not contained", text, i)
			}
			key := string(format.Canonical(v))
			if seen[key] {
				t.Errorf("%s: %s is listed twice", text, key)
			}
			seen[key] = true
		}
	}
}

func TestBoolDescription(t *testing.T) {
	d := mustParse(t, `{"form":"bool"}`)
	if n, over := d.Count(1 << 53); over || n != 2 {
		t.Fatalf("count %d", n)
	}
	expectIndex(t, d, `false`, 0)
	expectIndex(t, d, `true`, 1)
	expectAt(t, d, []string{`false`, `true`})
	expectOutside(t, d, format.MustInt(1))
	for _, i := range []uint64{2, 3, 1 << 63} {
		if v := d.At(i); v.Kind() != format.KindNull {
			t.Errorf("At(%d) is %s, want null", i, format.Canonical(v))
		}
	}
}

func TestIntDescription(t *testing.T) {
	d := mustParse(t, `{"form":"int","min":-2,"max":2}`)
	if n, over := d.Count(1 << 53); over || n != 5 {
		t.Fatalf("count %d", n)
	}
	expectIndex(t, d, `-2`, 0)
	expectIndex(t, d, `2`, 4)
	expectAt(t, d, []string{`-2`, `-1`, `0`, `1`, `2`})
	expectOutside(t, d, format.MustInt(3))
	expectOutside(t, d, format.Bool(true))
}

func TestLargeListContains(t *testing.T) {
	d := mustParse(t, bigText)
	items := make([]format.Value, 1000)
	for i := range items {
		items[i] = format.MustInt(7)
	}
	if !d.Contains(format.List(items)) {
		t.Fatal("a list of 1,000 sevens is not contained")
	}
	items[500] = format.MustInt(0)
	if d.Contains(format.List(items)) {
		t.Fatal("a list with a 0 is contained")
	}
	if d.Contains(format.List(append(items, format.MustInt(7)))) {
		t.Fatal("a list of 1,001 items is contained")
	}
}

func TestValuesDescriptions(t *testing.T) {
	d := mustParse(t, `{"form":"values","values":[[1,"a"],{"k":null},true]}`)
	if n, over := d.Count(1 << 53); over || n != 3 {
		t.Fatalf("count %d", n)
	}
	expectIndex(t, d, `{"k":null}`, 1)
	expectIndex(t, d, `[1,"a"]`, 0)
	expectAt(t, d, []string{`[1,"a"]`, `{"k":null}`, `true`})

	d = mustParse(t, `{"form":"values","values":[true,1,"1"]}`)
	if n, over := d.Count(1 << 53); over || n != 3 {
		t.Fatalf("count %d", n)
	}
	expectIndex(t, d, `true`, 0)
	expectIndex(t, d, `1`, 1)
	expectIndex(t, d, `"1"`, 2)
	expectOutside(t, d, format.Bool(false))
}

func TestWideIntIndex(t *testing.T) {
	d := mustParse(t, wideText)
	if !d.Contains(format.MustInt(format.MaxInt)) || !d.Contains(format.MustInt(format.MinInt)) {
		t.Fatal("the ends are not contained")
	}
}
