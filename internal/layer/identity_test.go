package layer

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"reliance/internal/store"
)

// fixedRandom gives the same bytes on every read, so a test knows the
// identity that InitLayer makes.
type fixedRandom byte

func (r fixedRandom) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = byte(r)
	}
	return len(p), nil
}

// newBareStore makes a store with no layer files and opens it. It gives
// the path of the store too.
func newBareStore(t *testing.T) (string, *store.Store) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "s")
	if err := store.Init(dir, store.Operator, time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	s, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return dir, s
}

// newLayerStore makes a store with an initialized layer.
func newLayerStore(t *testing.T) (string, *store.Store) {
	t.Helper()
	dir, s := newBareStore(t)
	if _, err := InitLayer(s, fixedRandom(0xab)); err != nil {
		t.Fatal(err)
	}
	return dir, s
}

func TestInitLayerWritesBothFiles(t *testing.T) {
	dir, s := newBareStore(t)
	id, err := InitLayer(s, fixedRandom(0xab))
	if err != nil {
		t.Fatal(err)
	}
	want := "abababababababababababababababababababababababababababababababab"
	if id != want {
		t.Fatalf("InitLayer = %s; want %s", id, want)
	}
	layer, err := os.ReadFile(filepath.Join(dir, "layer.json"))
	if err != nil {
		t.Fatal(err)
	}
	if string(layer) != `{"format":1,"id":"`+want+`","type":"layer"}` {
		t.Errorf("layer.json = %s", layer)
	}
	registry, err := os.ReadFile(filepath.Join(dir, "registry.json"))
	if err != nil {
		t.Fatal(err)
	}
	if string(registry) != `{"format":1,"receipts":[],"releases":[],"tasks":[],"type":"registry"}` {
		t.Errorf("registry.json = %s", registry)
	}
	got, err := LayerID(s)
	if err != nil || got != want {
		t.Errorf("LayerID = %s, %v", got, err)
	}
}

func TestInitLayerTwiceIsRefused(t *testing.T) {
	dir, s := newLayerStore(t)
	before, err := os.ReadFile(filepath.Join(dir, "layer.json"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := InitLayer(s, fixedRandom(0xcd)); !errors.Is(err, ErrLayerExists) {
		t.Fatalf("second InitLayer = %v; want ErrLayerExists", err)
	}
	after, err := os.ReadFile(filepath.Join(dir, "layer.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Errorf("the identity changed: %s", after)
	}
}

func TestInitLayerRefusesWhenEitherFileExists(t *testing.T) {
	for _, name := range []string{"layer.json", "registry.json"} {
		t.Run(name, func(t *testing.T) {
			dir, s := newBareStore(t)
			path := filepath.Join(dir, name)
			if err := os.WriteFile(path, []byte("old"), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := InitLayer(s, fixedRandom(1)); !errors.Is(err, ErrLayerExists) {
				t.Fatalf("InitLayer = %v; want ErrLayerExists", err)
			}
			if b, err := os.ReadFile(path); err != nil || string(b) != "old" {
				t.Errorf("%s = %q, %v", name, b, err)
			}
			for _, other := range []string{"layer.json", "registry.json"} {
				if other == name {
					continue
				}
				if _, err := os.Lstat(filepath.Join(dir, other)); !errors.Is(err, os.ErrNotExist) {
					t.Errorf("%s was written: %v", other, err)
				}
			}
		})
	}
}

// A short source of random bytes stops InitLayer before it writes.
func TestInitLayerShortRandom(t *testing.T) {
	dir, s := newBareStore(t)
	if _, err := InitLayer(s, bytes.NewReader(make([]byte, 31))); err == nil {
		t.Fatal("InitLayer gave no error with 31 random bytes")
	}
	if _, err := os.Lstat(filepath.Join(dir, "layer.json")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("layer.json was written: %v", err)
	}
}

func TestLayerIDRefusals(t *testing.T) {
	id := "abababababababababababababababababababababababababababababababab"
	tests := []struct {
		name    string
		content string // "" leaves the file absent
	}{
		{"absent", ""},
		{"not JSON", "{"},
		{"another type", `{"format":1,"id":"` + id + `","type":"registry"}`},
		{"an unknown field", `{"extra":1,"format":1,"id":"` + id + `","type":"layer"}`},
		{"a short id", `{"format":1,"id":"abab","type":"layer"}`},
		{"capitals", `{"format":1,"id":"ABABABABABABABABABABABABABABABABABABABABABABABABABABABABABABABAB","type":"layer"}`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir, s := newBareStore(t)
			if tc.content != "" {
				if err := os.WriteFile(filepath.Join(dir, "layer.json"), []byte(tc.content), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if got, err := LayerID(s); !errors.Is(err, ErrNotInitialized) {
				t.Fatalf("LayerID = %q, %v; want ErrNotInitialized", got, err)
			}
		})
	}
	// The same document with white space reads, since a document in a file
	// may hold white space.
	dir, s := newBareStore(t)
	spaced := "{ \"type\": \"layer\", \"format\": 1, \"id\": \"" + id + "\" }\n"
	if err := os.WriteFile(filepath.Join(dir, "layer.json"), []byte(spaced), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := LayerID(s); err != nil || got != id {
		t.Errorf("LayerID = %q, %v", got, err)
	}
}
