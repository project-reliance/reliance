package dialect

import (
	"runtime"
	"strconv"
	"testing"

	"go.starlark.net/starlark"
	"go.starlark.net/syntax"

	"reliance/internal/format"
)

// Before it stops, the walk uses memory that depends on the value size
// limit alone, not on the length of a list or dict of the program.
func TestWalkMemory(t *testing.T) {
	list, err := starlark.EvalOptions(&syntax.FileOptions{}, &starlark.Thread{}, "test", "[0] * 50000000", nil)
	if err != nil {
		t.Fatal(err)
	}
	const entries = 2000000
	dict := starlark.NewDict(entries)
	for i := range entries {
		if err := dict.SetKey(starlark.String("k"+strconv.Itoa(i)), starlark.MakeInt(i)); err != nil {
			t.Fatal(err)
		}
	}
	for _, x := range []starlark.Value{list, dict} {
		var before, after runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&before)
		_, kind := walk(x, 65536)
		runtime.ReadMemStats(&after)
		if kind != limit {
			t.Errorf("%s: kind %s, want limit", x.Type(), kindNames[kind])
		}
		n := after.TotalAlloc - before.TotalAlloc
		t.Logf("%s: the walk allocated %d bytes", x.Type(), n)
		if n >= 4000000 {
			t.Errorf("%s: the walk allocated %d bytes", x.Type(), n)
		}
	}
}

// The walk counts the size of the canonical text of strings and numbers
// exactly: a limit of that size fits, and one byte less does not.
func TestWalkCountsCanonicalSize(t *testing.T) {
	var parts []starlark.Value
	var values []format.Value
	for _, s := range []string{"", "a", "\"\\\b\t\n\f\r", "\x00\x01\x1f", "\x7f\xc3\xa9 ~"} {
		parts = append(parts, starlark.String(s))
		values = append(values, format.MustString(s))
	}
	for _, n := range []int64{0, 7, -1, 10, format.MaxInt, format.MinInt} {
		parts = append(parts, starlark.MakeInt64(n))
		values = append(values, format.MustInt(n))
	}
	parts = append(parts, starlark.None, starlark.True, starlark.False)
	values = append(values, format.Null(), format.Bool(true), format.Bool(false))
	for i, x := range parts {
		size := len(format.Canonical(values[i]))
		got, kind := walk(x, size)
		if kind != value || !format.Equal(got, values[i]) {
			t.Errorf("%s with the limit %d: kind %s, value %s", x, size, kindNames[kind], format.Canonical(got))
		}
		if _, kind := walk(x, size-1); kind != limit {
			t.Errorf("%s with the limit %d: kind %s, want limit", x, size-1, kindNames[kind])
		}
	}
}

// The fields of a record from a dict are in ascending key order, and its
// size is that of its canonical text.
func TestWalkDict(t *testing.T) {
	d := starlark.NewDict(0)
	for _, k := range []string{"b", "a", "\xc3\xa9", "B"} {
		if err := d.SetKey(starlark.String(k), starlark.MakeInt(len(k))); err != nil {
			t.Fatal(err)
		}
	}
	want := `{"B":1,"a":1,"b":1,"` + "\xc3\xa9" + `":2}`
	got, kind := walk(d, len(want))
	if kind != value || string(format.Canonical(got)) != want {
		t.Fatalf("kind %s, value %s", kindNames[kind], format.Canonical(got))
	}
	if _, kind := walk(d, len(want)-1); kind != limit {
		t.Fatalf("kind %s, want limit", kindNames[kind])
	}
}
