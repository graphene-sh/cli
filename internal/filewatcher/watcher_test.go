package filewatcher

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestScanAndDetectChanges(t *testing.T) {
	dir := t.TempDir()

	// Create initial file
	filePath := filepath.Join(dir, "main.py")
	if err := os.WriteFile(filePath, []byte("print('hello')"), 0644); err != nil {
		t.Fatal(err)
	}

	w := NewWatcher(dir, 100*time.Millisecond)
	if err := w.Scan(); err != nil {
		t.Fatalf("Scan: %v", err)
	}

	// No changes yet
	events, err := w.DetectChanges()
	if err != nil {
		t.Fatalf("DetectChanges: %v", err)
	}
	if len(events) != 0 {
		t.Errorf("expected 0 changes, got %d", len(events))
	}

	// Modify file
	time.Sleep(10 * time.Millisecond)
	if err := os.WriteFile(filePath, []byte("print('world')"), 0644); err != nil {
		t.Fatal(err)
	}

	events, err = w.DetectChanges()
	if err != nil {
		t.Fatalf("DetectChanges: %v", err)
	}
	if len(events) != 1 {
		t.Fatalf("expected 1 change, got %d", len(events))
	}
	if events[0].IsDepChange {
		t.Error("main.py should not be a dep change")
	}
}

func TestDepFileDetection(t *testing.T) {
	dir := t.TempDir()

	w := NewWatcher(dir, 100*time.Millisecond)
	if err := w.Scan(); err != nil {
		t.Fatal(err)
	}

	// Create requirements.txt
	reqPath := filepath.Join(dir, "requirements.txt")
	if err := os.WriteFile(reqPath, []byte("torch==2.0"), 0644); err != nil {
		t.Fatal(err)
	}

	events, err := w.DetectChanges()
	if err != nil {
		t.Fatalf("DetectChanges: %v", err)
	}
	if len(events) != 1 {
		t.Fatalf("expected 1 change, got %d", len(events))
	}
	if !events[0].IsDepChange {
		t.Error("requirements.txt should be a dep change")
	}
	if !HasDepChanges(events) {
		t.Error("HasDepChanges should return true")
	}
}

func TestNewFileDetected(t *testing.T) {
	dir := t.TempDir()

	w := NewWatcher(dir, 100*time.Millisecond)
	if err := w.Scan(); err != nil {
		t.Fatal(err)
	}

	// Add new file
	if err := os.WriteFile(filepath.Join(dir, "new.py"), []byte("x=1"), 0644); err != nil {
		t.Fatal(err)
	}

	events, err := w.DetectChanges()
	if err != nil {
		t.Fatalf("DetectChanges: %v", err)
	}
	if len(events) != 1 {
		t.Fatalf("expected 1 change, got %d", len(events))
	}
}

func TestDeletedFileDetected(t *testing.T) {
	dir := t.TempDir()

	filePath := filepath.Join(dir, "temp.py")
	if err := os.WriteFile(filePath, []byte("temp"), 0644); err != nil {
		t.Fatal(err)
	}

	w := NewWatcher(dir, 100*time.Millisecond)
	if err := w.Scan(); err != nil {
		t.Fatal(err)
	}

	// Delete file
	os.Remove(filePath)

	events, err := w.DetectChanges()
	if err != nil {
		t.Fatalf("DetectChanges: %v", err)
	}
	if len(events) != 1 {
		t.Fatalf("expected 1 change, got %d", len(events))
	}
}
