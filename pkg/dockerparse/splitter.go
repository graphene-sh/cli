package dockerparse

import (
	"strings"
)

// GenerateBaseDockerfile creates a Dockerfile without code COPY lines.
// This enables building a base image that can be reused when only code changes.
func GenerateBaseDockerfile(a *DockerfileAnalysis) []byte {
	codeLineNumbers := make(map[int]bool)
	for _, cl := range a.CodeCopyLines {
		codeLineNumbers[cl.LineNumber] = true
	}

	var b strings.Builder
	for i, line := range a.RawLines {
		lineNum := i + 1
		if codeLineNumbers[lineNum] {
			b.WriteString("# [graphene] code copy removed: ")
			b.WriteString(line)
			b.WriteString("\n")
			continue
		}
		b.WriteString(line)
		b.WriteString("\n")
	}
	return []byte(b.String())
}

// SplitResult contains the outcome of splitting a Dockerfile.
type SplitResult struct {
	BaseDockerfile []byte
	OriginalHash   string
	BaseHash       string
	CodeCopyLines  []CopyLine
	CanSplit       bool
}

// Split analyzes and splits a Dockerfile into base + code.
func Split(content []byte) (*SplitResult, error) {
	analysis, err := Analyze(content)
	if err != nil {
		return nil, err
	}

	result := &SplitResult{
		OriginalHash:  analysis.BaseImageCacheKey(),
		CodeCopyLines: analysis.CodeCopyLines,
		CanSplit:      analysis.HasCodeCopy(),
	}

	if result.CanSplit {
		result.BaseDockerfile = GenerateBaseDockerfile(analysis)
		// Reanalyze the base dockerfile for its cache key
		baseAnalysis, err := Analyze(result.BaseDockerfile)
		if err != nil {
			return nil, err
		}
		result.BaseHash = baseAnalysis.BaseImageCacheKey()
	}

	return result, nil
}
