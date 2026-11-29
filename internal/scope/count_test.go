package scope

import (
	"testing"
	"time"

	"reliance/internal/format"
)

func TestCount(t *testing.T) {
	tests := []struct {
		text string
		want uint64
	}{
		{listsText, 121},
		{stringText, 14},
		{recordText, 18},
		{tupleText, 9},
		{`{"form":"bool"}`, 2},
		{`{"form":"int","min":-2,"max":2}`, 5},
		{`{"form":"values","values":[[1,"a"],{"k":null},true]}`, 3},
		{`{"form":"values","values":[true,1,"1"]}`, 3},
		{`{"form":"string","alphabet":"a","min_len":2,"max_len":5}`, 4},
		{`{"form":"list","item":{"form":"bool"},"min_len":0,"max_len":0}`, 1},
		{`{"form":"list","item":` + bigText + `,"min_len":0,"max_len":0}`, 1},
	}
	for _, tt := range tests {
		n, over := mustParse(t, tt.text).Count(1 << 53)
		if over || n != tt.want {
			t.Errorf("%s: count %d, over %v, want %d", tt.text, n, over, tt.want)
		}
	}
}

func TestCountLimitIsInclusive(t *testing.T) {
	d := mustParse(t, listsText)
	if n, over := d.Count(121); over || n != 121 {
		t.Fatalf("limit 121 gives %d, %v", n, over)
	}
	if _, over := d.Count(120); !over {
		t.Fatal("limit 120 is not passed")
	}
}

func TestCountWideInt(t *testing.T) {
	if _, over := mustParse(t, wideText).Count(1 << 53); !over {
		t.Fatal("not over the limit")
	}
}

func TestCountLargeListReturnsAtOnce(t *testing.T) {
	d := mustParse(t, bigText)
	start := time.Now()
	_, over := d.Count(100_000)
	if !over {
		t.Fatal("not over the limit")
	}
	if _, over := d.Count(1 << 53); !over {
		t.Fatal("not over the limit of 2^53")
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("took %v", elapsed)
	}
	// Each level is far over any limit, and the product must not wrap.
	nested := `{"form":"tuple","items":[` + bigText + `,` + bigText + `,` + bigText + `]}`
	if _, over := mustParse(t, nested).Count(1 << 53); !over {
		t.Fatal("nested tuple not over the limit")
	}
	deep := `{"form":"list","item":` + bigText + `,"min_len":0,"max_len":2147483647}`
	if _, over := mustParse(t, deep).Count(1 << 53); !over {
		t.Fatal("deep list not over the limit")
	}
	long := `{"form":"string","alphabet":"ab","min_len":2147483647,"max_len":2147483647}`
	if _, over := mustParse(t, long).Count(1 << 53); !over {
		t.Fatal("long string not over the limit")
	}
	single := `{"form":"string","alphabet":"a","min_len":0,"max_len":2147483647}`
	if n, over := mustParse(t, single).Count(1 << 53); over || n != 2147483648 {
		t.Fatalf("single character alphabet gives %d, %v", n, over)
	}
}

// Lengths far beyond any value in memory are valid. None of these tests
// calls At, because the values are too large to make.
func TestHugeLengths(t *testing.T) {
	start := time.Now()

	d := mustParse(t, `{"form":"string","alphabet":"a","min_len":3000000000,"max_len":3000000000}`)
	if n, over := d.Count(100); over || n != 1 {
		t.Errorf("count %d, over %v", n, over)
	}
	if n, over := d.LargestSize(1 << 53); over || n != 3000000002 {
		t.Errorf("largest size %d, over %v", n, over)
	}
	if _, over := d.LargestSize(65536); !over {
		t.Error("largest size is not over 65536")
	}
	if d.Contains(format.MustString("aaa")) {
		t.Error("aaa is contained")
	}
	if _, ok := d.Index(format.MustString("aaa")); ok {
		t.Error("aaa has an index")
	}

	d = mustParse(t, `{"form":"list","item":{"form":"values","values":[0]},"min_len":3000000000,"max_len":3000000000}`)
	if n, over := d.Count(100); over || n != 1 {
		t.Errorf("list count %d, over %v", n, over)
	}
	if n, over := d.LargestSize(1 << 53); over || n != 6000000001 {
		t.Errorf("list largest size %d, over %v", n, over)
	}
	if d.Contains(decode(t, `[0,0]`)) {
		t.Error("[0,0] is contained")
	}

	d = mustParse(t, `{"form":"string","alphabet":"ab","min_len":0,"max_len":9007199254740991}`)
	if _, over := d.Count(1 << 62); !over {
		t.Error("count is not over 2^62")
	}
	// The largest size is 2^53 + 1, so it passes the limit 2^53 by one.
	if n, over := d.LargestSize(1 << 62); over || n != 9007199254740993 {
		t.Errorf("largest size %d, over %v", n, over)
	}
	if _, over := d.LargestSize(1 << 53); !over {
		t.Error("largest size is not over 2^53")
	}
	if !d.Contains(format.MustString("abba")) {
		t.Error("abba is not contained")
	}

	d = mustParse(t, `{"form":"string","alphabet":"a","min_len":0,"max_len":9007199254740991}`)
	if n, over := d.Count(1 << 62); over || n != 9007199254740992 {
		t.Errorf("count %d, over %v", n, over)
	}
	if i, ok := d.Index(format.MustString("aaa")); !ok || i != 3 {
		t.Errorf("index of aaa is %d, %v", i, ok)
	}

	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("took %v", elapsed)
	}
}

func TestLargestSize(t *testing.T) {
	tests := []struct {
		text string
		want uint64
	}{
		{listsText, 17},
		{stringText, 5},
		{recordText, 34},
		{tupleText, 8},
		{`{"form":"string","alphabet":"a\"","min_len":0,"max_len":3}`, 8},
		{`{"form":"values","values":["ok"]}`, 4},
		{`{"form":"int","min":-100,"max":5}`, 4},
		{`{"form":"bool"}`, 5},
		{`{"form":"list","item":{"form":"bool"},"min_len":0,"max_len":0}`, 2},
		{bigText, 5001},
		{wideText, 17},
		{`{"form":"record","fields":{"a\"b":{"form":"bool"}}}`, 2 + 6 + 1 + 5},
	}
	for _, tt := range tests {
		n, over := mustParse(t, tt.text).LargestSize(1 << 53)
		if over || n != tt.want {
			t.Errorf("%s: largest size %d, over %v, want %d", tt.text, n, over, tt.want)
		}
	}
}

// nestedTuples gives the description of bool inside n tuples of one item
// each. It is built as a value, because the text of 33 such tuples is deeper
// than the default depth limit of the decoder.
func nestedTuples(n int) format.Value {
	d := format.MustRecord(format.Field{Key: "form", Value: format.MustString("bool")})
	for range n {
		d = format.MustRecord(
			format.Field{Key: "form", Value: format.MustString("tuple")},
			format.Field{Key: "items", Value: format.List([]format.Value{d})},
		)
	}
	return d
}

// The depths of the last paragraph of interface section 10.8, and more.
func TestLargestDepth(t *testing.T) {
	tests := []struct {
		name string
		text string
		want int
	}{
		{"IDS", idsText, 0},
		{"LISTS", listsText, 1},
		{"a list of LISTS", `{"form":"list","item":` + listsText + `,"min_len":0,"max_len":2}`, 2},
		{"a list of bool with max_len 0", `{"form":"list","item":{"form":"bool"},"min_len":0,"max_len":0}`, 1},
		{"a list of LISTS with max_len 0", `{"form":"list","item":` + listsText + `,"min_len":0,"max_len":0}`, 1},
		{"values [[1,[2]],3]", `{"form":"values","values":[[1,[2]],3]}`, 2},
		{"a tuple of an int and LISTS", `{"form":"tuple","items":[{"form":"int","min":0,"max":1},` + listsText + `]}`, 2},
		{"a record with one field of bool", `{"form":"record","fields":{"a":{"form":"bool"}}}`, 1},
		{"bool", `{"form":"bool"}`, 0},
		{"int", wideText, 0},
		{"string", stringText, 0},
		{"values with the empty list and the empty record", `{"form":"values","values":[[],{},1]}`, 1},
		{"a list with min_len 1", `{"form":"list","item":{"form":"bool"},"min_len":1,"max_len":1}`, 1},
		{"a record of a list and an int", `{"form":"record","fields":{"a":` + listsText + `,"b":{"form":"int","min":0,"max":1}}}`, 2},
	}
	for _, tt := range tests {
		if got := mustParse(t, tt.text).LargestDepth(); got != tt.want {
			t.Errorf("%s: largest depth %d, want %d", tt.name, got, tt.want)
		}
	}
	// A tuple with no items is not a description that Parse accepts, but
	// the rule gives it the depth of an empty list.
	if got := (&Desc{form: formTuple}).LargestDepth(); got != 1 {
		t.Errorf("a tuple with no items: largest depth %d, want 1", got)
	}
	for _, n := range []int{32, 33} {
		d, err := Parse(nestedTuples(n), "")
		if err != nil {
			t.Fatalf("%d tuples: %v", n, err)
		}
		if got := d.LargestDepth(); got != n {
			t.Errorf("bool inside %d tuples: largest depth %d, want %d", n, got, n)
		}
	}
}

// depthOf gives the depth of a value by rule D9 of the format document.
func depthOf(v format.Value) int {
	var parts []format.Value
	switch v.Kind() {
	case format.KindList:
		parts, _ = v.AsList()
	case format.KindRecord:
		fields, _ := v.AsRecord()
		for _, f := range fields {
			parts = append(parts, f.Value)
		}
	default:
		return 0
	}
	deepest := 0
	for _, p := range parts {
		deepest = max(deepest, depthOf(p))
	}
	return 1 + deepest
}

func TestLargestDepthMatchesListing(t *testing.T) {
	for _, text := range []string{
		listsText, stringText, recordText, tupleText,
		`{"form":"list","item":` + tupleText + `,"min_len":0,"max_len":1}`,
		`{"form":"list","item":{"form":"values","values":[[[]],1]},"min_len":0,"max_len":2}`,
	} {
		d := mustParse(t, text)
		count, _ := d.Count(1 << 53)
		deepest := 0
		for i := range count {
			deepest = max(deepest, depthOf(d.At(i)))
		}
		if got := d.LargestDepth(); got != deepest {
			t.Errorf("%s: largest depth %d, listing gives %d", text, got, deepest)
		}
	}
}

func TestLargestSizeMatchesListing(t *testing.T) {
	for _, text := range []string{listsText, stringText, recordText, tupleText} {
		d := mustParse(t, text)
		count, _ := d.Count(1 << 53)
		var largest uint64
		for i := range count {
			if n := uint64(len(format.Canonical(d.At(i)))); n > largest {
				largest = n
			}
		}
		if n, _ := d.LargestSize(1 << 53); n != largest {
			t.Errorf("%s: largest size %d, listing gives %d", text, n, largest)
		}
	}
}

func TestLargestSizeOverLimit(t *testing.T) {
	d := mustParse(t, bigText)
	start := time.Now()
	if _, over := d.LargestSize(100); !over {
		t.Fatal("not over the limit")
	}
	if n, over := d.LargestSize(5001); over || n != 5001 {
		t.Fatalf("limit 5001 gives %d, %v", n, over)
	}
	if _, over := d.LargestSize(5000); !over {
		t.Fatal("limit 5000 is not passed")
	}
	deep := `{"form":"list","item":{"form":"list","item":` + bigText + `,"min_len":0,"max_len":2147483647},"min_len":0,"max_len":2147483647}`
	if _, over := mustParse(t, deep).LargestSize(1 << 53); !over {
		t.Fatal("deep list not over the limit")
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("took %v", elapsed)
	}
}
