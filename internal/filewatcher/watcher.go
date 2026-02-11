package filewatcher

import (
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Event describes a file change.
type Event struct {
	Path    string
	IsDepChange bool // true if deps file (requirements.txt, pyproject.toml, etc.) changed
}

// depsFiles are dependency manifest files that trigger a rebuild when changed.
var depsFiles = map[string]bool{
	"requirements.txt": true,
	"pyproject.toml":   true,
	"setup.py":         true,
	"setup.cfg":        true,
	"Pipfile":          true,
	"Pipfile.lock":     true,
	"poetry.lock":      true,
}

// Watcher polls the filesystem for changes (simplified fsnotify alternative).
type Watcher struct {
	dir      string
	interval time.Duration
	state    map[string]time.Time
}

// NewWatcher creates a file watcher for the given directory.
func NewWatcher(dir string, interval time.Duration) *Watcher {
	return &Watcher{
		dir:      dir,
		interval: interval,
		state:    make(map[string]time.Time),
	}
}

// Scan captures the current file state for comparison.
func (w *Watcher) Scan() error {
	w.state = make(map[string]time.Time)
	return filepath.Walk(w.dir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return nil // skip errors
		}
		base := filepath.Base(path)
		if base == ".git" || base == "node_modules" || base == "__pycache__" || base == ".venv" {
			if info.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if !info.IsDir() {
			w.state[path] = info.ModTime()
		}
		return nil
	})
}

// DetectChanges compares current file state with previous scan and returns changed files.
func (w *Watcher) DetectChanges() ([]Event, error) {
	current := make(map[string]time.Time)
	_ = filepath.Walk(w.dir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		base := filepath.Base(path)
		if base == ".git" || base == "node_modules" || base == "__pycache__" || base == ".venv" {
			if info.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if !info.IsDir() {
			current[path] = info.ModTime()
		}
		return nil
	})

	var events []Event

	// Check for modified or new files
	for path, modTime := range current {
		prevTime, existed := w.state[path]
		if !existed || !modTime.Equal(prevTime) {
			relPath, _ := filepath.Rel(w.dir, path)
			events = append(events, Event{
				Path:        relPath,
				IsDepChange: isDepsFile(relPath),
			})
		}
	}

	// Check for deleted files
	for path := range w.state {
		if _, ok := current[path]; !ok {
			relPath, _ := filepath.Rel(w.dir, path)
			events = append(events, Event{
				Path:        relPath,
				IsDepChange: isDepsFile(relPath),
			})
		}
	}

	w.state = current
	return events, nil
}

// HasDepChanges checks if any event is a dependency file change.
func HasDepChanges(events []Event) bool {
	for _, e := range events {
		if e.IsDepChange {
			return true
		}
	}
	return false
}

func isDepsFile(relPath string) bool {
	base := filepath.Base(relPath)
	return depsFiles[base] || strings.HasSuffix(base, ".lock")
}
