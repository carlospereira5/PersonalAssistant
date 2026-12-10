package files

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSaveAtomicAndLoad(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "USER.md")

	if err := SaveAtomic(path, "# Profile\n"); err != nil {
		t.Fatalf("save: %v", err)
	}

	got, err := Load(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if got != "# Profile\n" {
		t.Fatalf("content = %q", got)
	}
}

func TestSaveAtomicReplacesContent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "USER.md")

	if err := SaveAtomic(path, "v1"); err != nil {
		t.Fatalf("first save: %v", err)
	}
	if err := SaveAtomic(path, "v2 longer content"); err != nil {
		t.Fatalf("second save: %v", err)
	}

	got, err := Load(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if got != "v2 longer content" {
		t.Fatalf("content = %q", got)
	}
}

func TestSaveAtomicLeavesNoTempFiles(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "USER.md")

	if err := SaveAtomic(path, "content"); err != nil {
		t.Fatalf("save: %v", err)
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read dir: %v", err)
	}
	for _, entry := range entries {
		if strings.Contains(entry.Name(), ".tmp-") {
			t.Fatalf("temp file left behind: %s", entry.Name())
		}
	}
	if len(entries) != 1 {
		t.Fatalf("dir has %d entries, want 1", len(entries))
	}
}

func TestLoadMissingFile(t *testing.T) {
	_, err := Load(filepath.Join(t.TempDir(), "absent.md"))
	if !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("err = %v, want os.ErrNotExist", err)
	}
}

func TestExists(t *testing.T) {
	path := filepath.Join(t.TempDir(), "USER.md")

	ok, err := Exists(path)
	if err != nil {
		t.Fatalf("exists missing: %v", err)
	}
	if ok {
		t.Fatal("exists = true for missing file")
	}

	if err := SaveAtomic(path, "x"); err != nil {
		t.Fatalf("save: %v", err)
	}
	ok, err = Exists(path)
	if err != nil {
		t.Fatalf("exists present: %v", err)
	}
	if !ok {
		t.Fatal("exists = false for present file")
	}
}

func TestHashIsStableAndContentAddressed(t *testing.T) {
	a := Hash("same content")
	b := Hash("same content")
	c := Hash("other content")

	if a != b {
		t.Fatalf("hash not stable: %s != %s", a, b)
	}
	if a == c {
		t.Fatal("different content produced the same hash")
	}
	if len(a) != 64 {
		t.Fatalf("hash length = %d, want 64", len(a))
	}
}
