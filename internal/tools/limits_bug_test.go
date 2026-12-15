package tools

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestValidateImageDimensions(t *testing.T) {
	if err := validateImageDimensions(1200, 800); err != nil {
		t.Fatalf("normal image rejected: %v", err)
	}
	if err := validateImageDimensions(8000, 6000); err != nil {
		t.Fatalf("large photo rejected: %v", err)
	}
	if err := validateImageDimensions(12000, 12000); err == nil {
		t.Fatal("pixel bomb should be rejected")
	}
	if err := validateImageDimensions(12001, 10); err == nil {
		t.Fatal("oversized side should be rejected")
	}
}

func TestLoadImageRejectsOversizedFileBeforeRead(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "huge.png")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Truncate(int64(MaxImageFileBytes) + 1); err != nil {
		_ = f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadImage(dir, "huge.png"); err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Fatalf("err = %v, want size limit error", err)
	}
}
