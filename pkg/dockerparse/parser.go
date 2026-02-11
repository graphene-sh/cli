package dockerparse

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"fmt"
	"strings"
)

// CopyLine represents a COPY instruction in a Dockerfile.
type CopyLine struct {
	LineNumber int
	Raw        string
	Src        string
	Dst        string
	IsCode     bool // true if this copies application code (not deps)
}

// DockerfileAnalysis is the result of analyzing a Dockerfile.
type DockerfileAnalysis struct {
	BaseImage     string
	SystemDeps    []string   // apt-get/apk install packages
	PythonDeps    []string   // pip install packages or requirements files
	CodeCopyLines []CopyLine // COPY instructions that copy code
	DepsCopyLines []CopyLine // COPY instructions for dependency files
	EntryPoint    []string
	CMD           []string
	WorkDir       string
	RawLines      []string
}

// Analyze parses a Dockerfile and classifies its instructions.
func Analyze(content []byte) (*DockerfileAnalysis, error) {
	a := &DockerfileAnalysis{}
	scanner := bufio.NewScanner(bytes.NewReader(content))
	lineNum := 0
	var continuation strings.Builder

	for scanner.Scan() {
		lineNum++
		line := scanner.Text()
		a.RawLines = append(a.RawLines, line)

		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}

		// Handle line continuations
		if strings.HasSuffix(trimmed, "\\") {
			continuation.WriteString(strings.TrimSuffix(trimmed, "\\"))
			continuation.WriteString(" ")
			continue
		}
		if continuation.Len() > 0 {
			continuation.WriteString(trimmed)
			trimmed = continuation.String()
			continuation.Reset()
		}

		instruction, rest := splitInstruction(trimmed)
		switch strings.ToUpper(instruction) {
		case "FROM":
			if a.BaseImage == "" {
				a.BaseImage = parseFrom(rest)
			}
		case "RUN":
			parseDeps(a, rest)
		case "COPY":
			cl := parseCopy(lineNum, trimmed, rest)
			if cl.IsCode {
				a.CodeCopyLines = append(a.CodeCopyLines, cl)
			} else {
				a.DepsCopyLines = append(a.DepsCopyLines, cl)
			}
		case "ENTRYPOINT":
			a.EntryPoint = parseShellOrExec(rest)
		case "CMD":
			a.CMD = parseShellOrExec(rest)
		case "WORKDIR":
			a.WorkDir = strings.TrimSpace(rest)
		}
	}
	return a, scanner.Err()
}

// BaseImageCacheKey returns a deterministic hash for the base image + system deps + python deps.
func (a *DockerfileAnalysis) BaseImageCacheKey() string {
	h := sha256.New()
	fmt.Fprintf(h, "base:%s\n", a.BaseImage)
	for _, dep := range a.SystemDeps {
		fmt.Fprintf(h, "sys:%s\n", dep)
	}
	for _, dep := range a.PythonDeps {
		fmt.Fprintf(h, "py:%s\n", dep)
	}
	return fmt.Sprintf("sha256:%x", h.Sum(nil))
}

// HasCodeCopy returns true if the Dockerfile copies application code.
func (a *DockerfileAnalysis) HasCodeCopy() bool {
	return len(a.CodeCopyLines) > 0
}

func splitInstruction(line string) (string, string) {
	parts := strings.SplitN(line, " ", 2)
	if len(parts) < 2 {
		return parts[0], ""
	}
	return parts[0], strings.TrimSpace(parts[1])
}

func parseFrom(rest string) string {
	// FROM image:tag AS name
	parts := strings.Fields(rest)
	if len(parts) == 0 {
		return ""
	}
	return parts[0]
}

func parseDeps(a *DockerfileAnalysis, run string) {
	lower := strings.ToLower(run)

	// System deps: apt-get install or apk add
	if strings.Contains(lower, "apt-get install") || strings.Contains(lower, "apk add") {
		packages := extractPackages(run)
		a.SystemDeps = append(a.SystemDeps, packages...)
		return
	}

	// Python deps: pip install
	if strings.Contains(lower, "pip install") || strings.Contains(lower, "pip3 install") {
		if strings.Contains(lower, "requirements") {
			a.PythonDeps = append(a.PythonDeps, "requirements.txt")
		} else {
			packages := extractPipPackages(run)
			a.PythonDeps = append(a.PythonDeps, packages...)
		}
	}
}

func extractPackages(run string) []string {
	var packages []string
	parts := strings.Fields(run)
	inInstall := false
	for _, part := range parts {
		if part == "install" || part == "add" {
			inInstall = true
			continue
		}
		if !inInstall {
			continue
		}
		if strings.HasPrefix(part, "-") || strings.HasPrefix(part, "&&") || part == "\\" {
			continue
		}
		packages = append(packages, part)
	}
	return packages
}

func extractPipPackages(run string) []string {
	var packages []string
	parts := strings.Fields(run)
	inInstall := false
	for _, part := range parts {
		if part == "install" {
			inInstall = true
			continue
		}
		if !inInstall {
			continue
		}
		if strings.HasPrefix(part, "-") || strings.HasPrefix(part, "&&") || part == "\\" {
			continue
		}
		packages = append(packages, part)
	}
	return packages
}

func parseCopy(lineNum int, raw, rest string) CopyLine {
	// Strip --from= and --chown= flags
	fields := strings.Fields(rest)
	var args []string
	for _, f := range fields {
		if strings.HasPrefix(f, "--") {
			continue
		}
		args = append(args, f)
	}

	cl := CopyLine{
		LineNumber: lineNum,
		Raw:        raw,
	}
	if len(args) >= 2 {
		cl.Src = args[0]
		cl.Dst = args[len(args)-1]
	}

	// Classify: dependency file copies vs code copies
	cl.IsCode = isCodeCopy(cl.Src)
	return cl
}

// isCodeCopy returns true if the COPY source looks like application code
// rather than dependency files.
func isCodeCopy(src string) bool {
	lower := strings.ToLower(src)
	// Dependency files that should NOT be classified as code
	depPatterns := []string{
		"requirements.txt", "requirements", "pyproject.toml",
		"setup.py", "setup.cfg", "poetry.lock", "pipfile",
		"package.json", "package-lock.json", "yarn.lock",
		"go.mod", "go.sum", "cargo.toml", "cargo.lock",
	}
	for _, p := range depPatterns {
		if strings.Contains(lower, p) {
			return false
		}
	}
	// Broad copies like "." or "./" or "src/" are code
	if src == "." || src == "./" || src == "*" {
		return true
	}
	// Directory copies are generally code
	if strings.HasSuffix(src, "/") {
		return true
	}
	return true
}

func parseShellOrExec(rest string) []string {
	trimmed := strings.TrimSpace(rest)
	if strings.HasPrefix(trimmed, "[") {
		// Exec form: ["executable", "param1"]
		trimmed = strings.Trim(trimmed, "[]")
		var parts []string
		for _, p := range strings.Split(trimmed, ",") {
			p = strings.TrimSpace(p)
			p = strings.Trim(p, "\"'")
			if p != "" {
				parts = append(parts, p)
			}
		}
		return parts
	}
	return strings.Fields(trimmed)
}
