package agent

import (
	"context"
	"strings"
	"testing"
)

type fakeProfileStore struct {
	current       string
	appliedNext   string
	appliedSource string
	version       int64
	err           error
}

func (f *fakeProfileStore) Current(context.Context) (string, error) {
	return f.current, f.err
}

func (f *fakeProfileStore) Apply(_ context.Context, next, source string) (int64, error) {
	if f.err != nil {
		return 0, f.err
	}
	f.appliedNext = next
	f.appliedSource = source
	return f.version, nil
}

func TestRememberAppendsFactAndVersions(t *testing.T) {
	store := &fakeProfileStore{current: "El usuario vive en Buenos Aires.\n", version: 7}
	tool := NewRememberTool(store)

	result, err := tool.Run(context.Background(), map[string]any{"fact": "Se llama Carlos"})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}

	if result["saved"] != true {
		t.Fatalf("saved = %v, want true", result["saved"])
	}
	if result["version"] != nil {
		t.Fatalf("unexpected version field: %v", result["version"])
	}
	if result["replaced_version"] != int64(7) {
		t.Fatalf("replaced_version = %v", result["replaced_version"])
	}
	if store.appliedSource != "user" {
		t.Fatalf("source = %q, want user", store.appliedSource)
	}
	if !strings.Contains(store.appliedNext, "El usuario vive en Buenos Aires.") ||
		!strings.Contains(store.appliedNext, "- Se llama Carlos") {
		t.Fatalf("next profile = %q", store.appliedNext)
	}
}

func TestRememberStartsAnEmptyProfile(t *testing.T) {
	store := &fakeProfileStore{version: 1}
	tool := NewRememberTool(store)

	if _, err := tool.Run(context.Background(), map[string]any{"fact": "Se llama Carlos"}); err != nil {
		t.Fatalf("Run: %v", err)
	}

	if store.appliedNext != "- Se llama Carlos\n" {
		t.Fatalf("next = %q", store.appliedNext)
	}
}

func TestRememberSkipsDuplicateFact(t *testing.T) {
	store := &fakeProfileStore{current: "- Se llama Carlos\n"}
	tool := NewRememberTool(store)

	result, err := tool.Run(context.Background(), map[string]any{"fact": "se llama carlos"})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if result["saved"] != false {
		t.Fatalf("saved = %v, want false", result["saved"])
	}
	if store.appliedNext != "" {
		t.Fatalf("profile must not be written on a duplicate, got %q", store.appliedNext)
	}
}

func TestRememberRequiresFact(t *testing.T) {
	tool := NewRememberTool(&fakeProfileStore{})

	if _, err := tool.Run(context.Background(), map[string]any{}); err == nil {
		t.Fatal("expected error without fact")
	}
}
