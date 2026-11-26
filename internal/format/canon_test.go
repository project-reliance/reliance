package format

import (
	"encoding/hex"
	"testing"
)

func TestCanonicalWorkedExamples(t *testing.T) {
	tests := []struct {
		name  string
		value Value
		text  string
		hash  string
	}{
		{"zero", MustInt(0), `0`, "5feceb66ffc86f38d952786c6d696c79c2dbc239dd4e91b46729d73a27fb57e9"},
		{"minus one", MustInt(-1), `-1`, "1bad6b8cf97131fceab8543e81f7757195fbb1d36b376ee994ad1cf17699c464"},
		{"largest whole number", MustInt(MaxInt), `9007199254740991`, "f40b423c2dd95ff2b2f027e22208f438cf7242862e5e746860e697308c9add26"},
		{"empty string", MustString(""), `""`, "12ae32cb1ec02d01eda3581b127c1fee3b0dc53572ed6baf239721a03d82e126"},
		{"empty list", List(nil), `[]`, "4f53cda18c2baa0c0354bb5f9a3ecbe5ed12ab4d8e11ba873c2f11161202b945"},
		{"empty record", MustRecord(), `{}`, "44136fa355b3678a1146ad16f7e8649e94fb4fc21fe77e8310c060f61caaff8a"},
		{"list of two strings", List([]Value{MustString("A"), MustString("B")}), `["A","B"]`, "b64e3448a83a5b86466465080361c1a7e1157a27ddccd4b68069cb18caffb74a"},
		{"record with a null", MustRecord(Field{"k", Null()}), `{"k":null}`, "1593875d9ce96c358d8bc6a80b95e4fa420e006fae36a5e510d1ebf07a1a55aa"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := string(Canonical(tt.value)); got != tt.text {
				t.Fatalf("canonical text %q, want %q", got, tt.text)
			}
			if got := Hash(tt.value); got != tt.hash {
				t.Fatalf("hash %s, want %s", got, tt.hash)
			}
			if got := HashBytes([]byte(tt.text)); got != tt.hash {
				t.Fatalf("HashBytes %s, want %s", got, tt.hash)
			}
		})
	}
}

func TestCanonicalOtherKinds(t *testing.T) {
	tests := []struct {
		value Value
		text  string
	}{
		{Null(), `null`},
		{Value{}, `null`},
		{Bool(true), `true`},
		{Bool(false), `false`},
		{MustInt(MinInt), `-9007199254740991`},
		{MustInt(120), `120`},
		{MustString("a\"b\\c"), `"a\"b\\c"`},
		{MustString("\x00\x1f"), `"\u0000\u001f"`},
		{List([]Value{List(nil), MustRecord()}), `[[],{}]`},
	}
	for _, tt := range tests {
		if got := string(Canonical(tt.value)); got != tt.text {
			t.Errorf("canonical text %q, want %q", got, tt.text)
		}
	}
}

func TestCanonicalEscapes(t *testing.T) {
	v := MustString("\u0008\u0009\u000a\u000c\u000d\u001f\u007f")
	got := Canonical(v)
	if len(got) != 19 {
		t.Fatalf("length %d, want 19", len(got))
	}
	if h := hex.EncodeToString(got); h != "225c625c745c6e5c665c725c75303031667f22" {
		t.Fatalf("canonical text in hex %s", h)
	}
	if h := Hash(v); h != "43535f57240e8d547dd031f62ab92972f61e6b893f6b096adaeff175fe6f210e" {
		t.Fatalf("hash %s", h)
	}
}

func TestCanonicalKeyOrder(t *testing.T) {
	// The fields are given in an order that differs from the canonical one.
	v, err := Record([]Field{
		{"\U0001F600", MustInt(0)},
		{"aa", MustInt(3)},
		{"～", MustInt(1)},
		{"B", MustInt(4)},
		{"a", MustInt(2)},
	})
	if err != nil {
		t.Fatal(err)
	}
	got := Canonical(v)
	if len(got) != 37 {
		t.Fatalf("length %d, want 37", len(got))
	}
	want := "{\"B\":4,\"a\":2,\"aa\":3,\"～\":1,\"\U0001F600\":0}"
	if string(got) != want {
		t.Fatalf("canonical text %q, want %q", got, want)
	}
	fields, _ := v.AsRecord()
	keys := []string{"B", "a", "aa", "～", "\U0001F600"}
	for i, f := range fields {
		if f.Key != keys[i] {
			t.Fatalf("key %d is %q, want %q", i, f.Key, keys[i])
		}
	}
	if h := Hash(v); h != "865c4cfb0431ecf1276e6a336d94fcdb15219a1eacb285485bba1275795f39f3" {
		t.Fatalf("hash %s", h)
	}
}

func TestCanonicalMixedRecord(t *testing.T) {
	v := MustRecord(
		Field{"b", List([]Value{MustInt(1), MustInt(-2), Bool(true), Null()})},
		Field{"a", MustString("x\ny")},
		Field{"é", MustString("\u0001\"\\")},
		Field{"～", MustInt(1)},
		Field{"\U0001F600", MustInt(0)},
	)
	got := Canonical(v)
	if len(got) != 68 {
		t.Fatalf("length %d, want 68", len(got))
	}
	want := "{\"a\":\"x\\ny\",\"b\":[1,-2,true,null],\"é\":\"\\u0001\\\"\\\\\",\"～\":1,\"\U0001F600\":0}"
	if string(got) != want {
		t.Fatalf("canonical text %q, want %q", got, want)
	}
	if h := Hash(v); h != "13540eb15e204c946388ed3d413d13b22fcc96caacda16d64af550c7ad2e5aa3" {
		t.Fatalf("hash %s", h)
	}
}

func TestAppendCanonical(t *testing.T) {
	got := AppendCanonical([]byte("x="), MustInt(5))
	if string(got) != "x=5" {
		t.Fatalf("got %q", got)
	}
}

func TestIsHash(t *testing.T) {
	tests := []struct {
		name string
		s    string
		want bool
	}{
		{"64 lowercase hex digits", "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef", true},
		{"63 digits", "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcde", false},
		{"an uppercase letter", "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdeF", false},
		{"a letter beyond f", "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdeg", false},
		{"empty", "", false},
	}
	for _, tt := range tests {
		if got := IsHash(tt.s); got != tt.want {
			t.Errorf("%s: IsHash is %v, want %v", tt.name, got, tt.want)
		}
	}
}
