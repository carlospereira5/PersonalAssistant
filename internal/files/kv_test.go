package files

import (
	"context"
	"path/filepath"
	"testing"
)

func TestKVSurvivesReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "channel.json")
	ctx := context.Background()

	kv, err := NewKV(path)
	if err != nil {
		t.Fatalf("NewKV: %v", err)
	}
	if err := kv.Set(ctx, "admin_jid", "54911@s.whatsapp.net"); err != nil {
		t.Fatalf("Set: %v", err)
	}

	reopened, err := NewKV(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	value, err := reopened.Get(ctx, "admin_jid")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if value != "54911@s.whatsapp.net" {
		t.Fatalf("value = %q", value)
	}
}

func TestKVMissingKeyIsEmpty(t *testing.T) {
	kv, err := NewKV(filepath.Join(t.TempDir(), "channel.json"))
	if err != nil {
		t.Fatalf("NewKV: %v", err)
	}
	value, err := kv.Get(context.Background(), "nope")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if value != "" {
		t.Fatalf("value = %q", value)
	}
}

func TestKVDistinctKeysDoNotCollide(t *testing.T) {
	ctx := context.Background()
	kv, err := NewKV(filepath.Join(t.TempDir(), "channel.json"))
	if err != nil {
		t.Fatalf("NewKV: %v", err)
	}
	if err := kv.Set(ctx, "a", "1"); err != nil {
		t.Fatalf("Set a: %v", err)
	}
	if err := kv.Set(ctx, "b", "2"); err != nil {
		t.Fatalf("Set b: %v", err)
	}

	a, _ := kv.Get(ctx, "a")
	b, _ := kv.Get(ctx, "b")
	if a != "1" || b != "2" {
		t.Fatalf("a=%q b=%q", a, b)
	}
}
