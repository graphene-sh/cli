package dockerparse

import (
	"fmt"
	"strings"

	"golang.org/x/text/cases"
	"golang.org/x/text/language"
)

// OptimizationPlan describes how to restructure a Dockerfile for optimal layer caching.
type OptimizationPlan struct {
	BaseImage          string
	SystemDepsLayer    string // apt-get/apk install combined
	PythonDepsLayer    string // pip install combined
	CodeRemoved        bool   // true if code COPY lines were removed
	CacheKey           string // deterministic hash for base + deps
	OriginalLineCount  int
	OptimizedLineCount int
	Stages             []OptimizationStage
}

// OptimizationStage describes one stage of the optimized build.
type OptimizationStage struct {
	Name        string
	Description string
	Cached      bool // whether this stage is expected to be cacheable
}

// Optimize analyzes a Dockerfile and produces an optimization plan.
func Optimize(content []byte) (*OptimizationPlan, error) {
	analysis, err := Analyze(content)
	if err != nil {
		return nil, err
	}

	plan := &OptimizationPlan{
		BaseImage:         analysis.BaseImage,
		CodeRemoved:       analysis.HasCodeCopy(),
		OriginalLineCount: len(analysis.RawLines),
	}

	// Stage 1: Base + system deps
	plan.Stages = append(plan.Stages, OptimizationStage{
		Name:        "base",
		Description: fmt.Sprintf("FROM %s + %d system packages", analysis.BaseImage, len(analysis.SystemDeps)),
		Cached:      true,
	})
	if len(analysis.SystemDeps) > 0 {
		plan.SystemDepsLayer = buildSystemDepsRun(analysis.SystemDeps)
	}

	// Stage 2: Python deps
	if len(analysis.PythonDeps) > 0 {
		plan.Stages = append(plan.Stages, OptimizationStage{
			Name:        "deps",
			Description: fmt.Sprintf("%d python packages", len(analysis.PythonDeps)),
			Cached:      true,
		})
		plan.PythonDepsLayer = buildPythonDepsRun(analysis.PythonDeps)
	}

	// Stage 3: Code (mounted, not in image)
	if analysis.HasCodeCopy() {
		plan.Stages = append(plan.Stages, OptimizationStage{
			Name:        "code",
			Description: fmt.Sprintf("%d code COPY lines removed (mounted at runtime)", len(analysis.CodeCopyLines)),
			Cached:      false,
		})
	}

	plan.CacheKey = analysis.BaseImageCacheKey()

	// Count optimized lines
	baseDockerfile := GenerateBaseDockerfile(analysis)
	optimized, _ := Analyze(baseDockerfile)
	if optimized != nil {
		plan.OptimizedLineCount = len(optimized.RawLines)
	}

	return plan, nil
}

// FormatSummary produces a human-readable summary of the optimization plan.
func (p *OptimizationPlan) FormatSummary() string {
	var b strings.Builder
	for _, stage := range p.Stages {
		cached := "cached"
		if !stage.Cached {
			cached = "mounted, not in image"
		}
		title := cases.Title(language.English).String(stage.Name)
		fmt.Fprintf(&b, "%s: %s (%s)\n", title, stage.Description, cached)
	}
	if p.CodeRemoved {
		b.WriteString("→ Build skipped when only code changes (reusing cached image)\n")
	}
	return b.String()
}

func buildSystemDepsRun(deps []string) string {
	if len(deps) == 0 {
		return ""
	}
	return fmt.Sprintf("RUN apt-get update && apt-get install -y %s && rm -rf /var/lib/apt/lists/*",
		strings.Join(deps, " "))
}

func buildPythonDepsRun(deps []string) string {
	if len(deps) == 0 {
		return ""
	}
	// If it references requirements.txt, use pip install -r
	for _, d := range deps {
		if strings.Contains(d, "requirements") {
			return "RUN pip install --no-cache-dir -r requirements.txt"
		}
	}
	return fmt.Sprintf("RUN pip install --no-cache-dir %s", strings.Join(deps, " "))
}
