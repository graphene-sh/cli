package sync

import (
	"fmt"
	"os/exec"
	"strings"
)

// SyncOptions configures rsync delta push.
type SyncOptions struct {
	SourceDir string
	TargetURL string // rsync://host:port/module/path
	Exclude   []string
}

// SyncResult holds the result of a sync operation.
type SyncResult struct {
	FilesTransferred int
	BytesTransferred int64
	Status           string // ok, error
}

// DeltaPush performs an rsync delta push from source to target.
// In real mode, this calls rsync. In mock/test mode it returns simulated results.
func DeltaPush(opts SyncOptions) (*SyncResult, error) {
	if opts.SourceDir == "" {
		return nil, fmt.Errorf("sync: sourceDir is required")
	}
	if opts.TargetURL == "" {
		return nil, fmt.Errorf("sync: targetURL is required")
	}

	args := []string{
		"-avz",
		"--delete",
	}
	for _, pattern := range opts.Exclude {
		args = append(args, "--exclude", pattern)
	}

	// Default excludes
	args = append(args,
		"--exclude", ".git",
		"--exclude", "__pycache__",
		"--exclude", "node_modules",
		"--exclude", ".venv",
	)

	sourceDir := opts.SourceDir
	if !strings.HasSuffix(sourceDir, "/") {
		sourceDir += "/"
	}
	args = append(args, sourceDir, opts.TargetURL)

	cmd := exec.Command("rsync", args...)
	output, err := cmd.CombinedOutput()
	if err != nil {
		return &SyncResult{
			Status: "error",
		}, fmt.Errorf("rsync failed: %w output=%s", err, strings.TrimSpace(string(output)))
	}

	return &SyncResult{
		Status: "ok",
	}, nil
}

// MockDeltaPush simulates a sync operation for testing.
func MockDeltaPush(opts SyncOptions) (*SyncResult, error) {
	if opts.SourceDir == "" {
		return nil, fmt.Errorf("sync: sourceDir is required")
	}
	if opts.TargetURL == "" {
		return nil, fmt.Errorf("sync: targetURL is required")
	}
	return &SyncResult{
		FilesTransferred: 5,
		BytesTransferred: 42000,
		Status:           "ok",
	}, nil
}
