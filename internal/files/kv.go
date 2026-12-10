package files

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sync"
)

// KV is a tiny JSON-backed key-value store for channel state that must
// survive a restart (the owner JID). It is not the application database: it
// holds a handful of strings and is rewritten atomically on every change.
type KV struct {
	path string
	mu   sync.Mutex
	data map[string]string
}

// NewKV loads the store, creating an empty file when it does not exist.
func NewKV(path string) (*KV, error) {
	kv := &KV{path: path, data: map[string]string{}}

	raw, err := os.ReadFile(path)
	switch {
	case os.IsNotExist(err):
		if err := kv.flush(); err != nil {
			return nil, err
		}
		return kv, nil
	case err != nil:
		return nil, fmt.Errorf("files: read kv %s: %w", path, err)
	}

	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &kv.data); err != nil {
			return nil, fmt.Errorf("files: decode kv %s: %w", path, err)
		}
	}
	return kv, nil
}

// Get returns the stored value, or an empty string when the key is absent.
func (k *KV) Get(_ context.Context, key string) (string, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.data[key], nil
}

// Set stores a value and flushes the file atomically.
func (k *KV) Set(_ context.Context, key, value string) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.data[key] = value
	return k.flush()
}

func (k *KV) flush() error {
	encoded, err := json.MarshalIndent(k.data, "", "  ")
	if err != nil {
		return fmt.Errorf("files: encode kv: %w", err)
	}
	return SaveAtomic(k.path, string(encoded)+"\n")
}
