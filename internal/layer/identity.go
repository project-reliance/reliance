package layer

import (
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"time"

	"reliance/internal/format"
	"reliance/internal/store"
)

var (
	// ErrLayerExists is the refusal of InitLayer when layer.json or
	// registry.json is there. An identity or a registry is never overwritten.
	ErrLayerExists = errors.New("layer exists")

	// ErrNotInitialized is given when layer.json or registry.json is absent
	// or does not read: "store not initialized".
	ErrNotInitialized = errors.New("store not initialized")
)

// lockWait is how long a command waits for the store lock (section 2.4).
const lockWait = 10 * time.Second

// InitLayer writes the identity of the store and an empty registry
// (sections 20.1 and 22.5). The identity is 32 bytes from random, as 64
// hex digits. It takes the store lock and refuses with ErrLayerExists when
// either file is there, whatever it holds.
func InitLayer(s *store.Store, random io.Reader) (id string, err error) {
	var b [32]byte
	if _, err := io.ReadFull(random, b[:]); err != nil {
		return "", fmt.Errorf("read 32 random bytes: %w", err)
	}
	id = hex.EncodeToString(b[:])

	unlock, err := s.Lock(lockWait)
	if err != nil {
		return "", err
	}
	defer unlock()
	for _, name := range []string{"layer.json", "registry.json"} {
		_, err := s.ReadRoot(name)
		switch {
		case err == nil, errors.Is(err, store.ErrEvidenceMissing):
			return "", fmt.Errorf("%w: %s is there", ErrLayerExists, name)
		case !errors.Is(err, store.ErrAbsent):
			return "", err
		}
	}
	layer := document("layer", field("id", text(id)))
	if err := s.ReplaceRoot("layer.json", format.Canonical(layer)); err != nil {
		return "", err
	}
	if err := s.ReplaceRoot("registry.json", format.Canonical(registryDocument(&Registry{}))); err != nil {
		return "", err
	}
	return id, nil
}

// LayerID reads the identity of the store from layer.json. A file that is
// absent or does not read gives ErrNotInitialized.
func LayerID(s *store.Store) (string, error) {
	data, err := s.ReadRoot("layer.json")
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrNotInitialized, err)
	}
	v, err := format.Decode(data, format.DefaultLimits())
	if err != nil {
		return "", fmt.Errorf("%w: layer.json: %v", ErrNotInitialized, err)
	}
	f, err := format.ReadDocument(v, "layer", "id")
	if err != nil {
		return "", fmt.Errorf("%w: layer.json: %v", ErrNotInitialized, err)
	}
	id, err := f.Hash("id")
	if err != nil {
		return "", fmt.Errorf("%w: layer.json: %v", ErrNotInitialized, err)
	}
	return id, nil
}
