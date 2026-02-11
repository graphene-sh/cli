package dockerparse

import (
	"strings"
	"testing"
)

func TestAnalyzeFastAPI(t *testing.T) {
	dockerfile := `FROM python:3.11-slim
RUN apt-get update && apt-get install -y curl git
WORKDIR /app
COPY requirements.txt .
RUN pip install -r requirements.txt
COPY . /app
ENTRYPOINT ["python", "main.py"]
`
	a, err := Analyze([]byte(dockerfile))
	if err != nil {
		t.Fatalf("Analyze failed: %v", err)
	}
	if a.BaseImage != "python:3.11-slim" {
		t.Errorf("BaseImage = %q, want python:3.11-slim", a.BaseImage)
	}
	if len(a.SystemDeps) != 2 {
		t.Errorf("SystemDeps = %v, want 2 packages", a.SystemDeps)
	}
	if len(a.PythonDeps) != 1 {
		t.Errorf("PythonDeps = %v, want 1 entry", a.PythonDeps)
	}
	if len(a.CodeCopyLines) != 1 {
		t.Errorf("CodeCopyLines = %d, want 1", len(a.CodeCopyLines))
	}
	if len(a.DepsCopyLines) != 1 {
		t.Errorf("DepsCopyLines = %d, want 1", len(a.DepsCopyLines))
	}
	if !a.HasCodeCopy() {
		t.Error("HasCodeCopy() = false, want true")
	}
}

func TestAnalyzeVLLM(t *testing.T) {
	dockerfile := `FROM nvidia/cuda:12.4.0-runtime-ubuntu22.04
RUN apt-get update && apt-get install -y python3 python3-pip
COPY requirements.txt /app/requirements.txt
RUN pip3 install -r /app/requirements.txt
COPY . /app
WORKDIR /app
CMD ["python3", "-m", "vllm.entrypoints.openai.api_server"]
`
	a, err := Analyze([]byte(dockerfile))
	if err != nil {
		t.Fatalf("Analyze failed: %v", err)
	}
	if a.BaseImage != "nvidia/cuda:12.4.0-runtime-ubuntu22.04" {
		t.Errorf("BaseImage = %q", a.BaseImage)
	}
	if !a.HasCodeCopy() {
		t.Error("HasCodeCopy() = false, want true")
	}
	if len(a.CMD) != 3 {
		t.Errorf("CMD = %v, want 3 parts", a.CMD)
	}
}

func TestAnalyzePlainPython(t *testing.T) {
	dockerfile := `FROM python:3.10
COPY script.py /app/script.py
CMD ["python", "/app/script.py"]
`
	a, err := Analyze([]byte(dockerfile))
	if err != nil {
		t.Fatalf("Analyze failed: %v", err)
	}
	if a.BaseImage != "python:3.10" {
		t.Errorf("BaseImage = %q", a.BaseImage)
	}
	if len(a.SystemDeps) != 0 {
		t.Errorf("SystemDeps = %v, want 0", a.SystemDeps)
	}
	if len(a.CodeCopyLines) != 1 {
		t.Errorf("CodeCopyLines = %d, want 1", len(a.CodeCopyLines))
	}
}

func TestGenerateBaseDockerfile(t *testing.T) {
	dockerfile := `FROM python:3.11-slim
RUN apt-get update && apt-get install -y curl
COPY requirements.txt .
RUN pip install -r requirements.txt
COPY . /app
ENTRYPOINT ["python", "main.py"]
`
	a, err := Analyze([]byte(dockerfile))
	if err != nil {
		t.Fatalf("Analyze failed: %v", err)
	}

	base := GenerateBaseDockerfile(a)
	baseStr := string(base)

	if !strings.Contains(baseStr, "FROM python:3.11-slim") {
		t.Error("base dockerfile should contain FROM")
	}
	if !strings.Contains(baseStr, "COPY requirements.txt") {
		t.Error("base dockerfile should contain deps COPY")
	}
	if !strings.Contains(baseStr, "# [graphene] code copy removed: COPY . /app") {
		t.Error("base dockerfile should have code COPY commented out")
	}
}

func TestSplit(t *testing.T) {
	dockerfile := `FROM python:3.11
COPY requirements.txt .
RUN pip install -r requirements.txt
COPY . /app
CMD ["python", "main.py"]
`
	result, err := Split([]byte(dockerfile))
	if err != nil {
		t.Fatalf("Split failed: %v", err)
	}
	if !result.CanSplit {
		t.Error("CanSplit = false, want true")
	}
	if len(result.CodeCopyLines) != 1 {
		t.Errorf("CodeCopyLines = %d, want 1", len(result.CodeCopyLines))
	}
	if result.BaseHash == "" {
		t.Error("BaseHash should not be empty")
	}
}

func TestBaseImageCacheKeyDeterministic(t *testing.T) {
	dockerfile := `FROM python:3.11
RUN apt-get update && apt-get install -y curl
RUN pip install torch
COPY . /app
`
	a1, _ := Analyze([]byte(dockerfile))
	a2, _ := Analyze([]byte(dockerfile))
	if a1.BaseImageCacheKey() != a2.BaseImageCacheKey() {
		t.Error("BaseImageCacheKey should be deterministic")
	}
}

func TestOptimizeFastAPI(t *testing.T) {
	dockerfile := `FROM python:3.11-slim
RUN apt-get update && apt-get install -y curl git
WORKDIR /app
COPY requirements.txt .
RUN pip install -r requirements.txt
COPY . /app
ENTRYPOINT ["python", "main.py"]
`
	plan, err := Optimize([]byte(dockerfile))
	if err != nil {
		t.Fatalf("Optimize failed: %v", err)
	}
	if plan.BaseImage != "python:3.11-slim" {
		t.Errorf("BaseImage = %q, want python:3.11-slim", plan.BaseImage)
	}
	if !plan.CodeRemoved {
		t.Error("CodeRemoved = false, want true")
	}
	if len(plan.Stages) != 3 {
		t.Errorf("Stages = %d, want 3 (base, deps, code)", len(plan.Stages))
	}
	if plan.Stages[0].Name != "base" {
		t.Errorf("Stage[0].Name = %q, want base", plan.Stages[0].Name)
	}
	if plan.Stages[1].Name != "deps" {
		t.Errorf("Stage[1].Name = %q, want deps", plan.Stages[1].Name)
	}
	if plan.Stages[2].Name != "code" {
		t.Errorf("Stage[2].Name = %q, want code", plan.Stages[2].Name)
	}
	if !plan.Stages[0].Cached || !plan.Stages[1].Cached {
		t.Error("base and deps stages should be cached")
	}
	if plan.Stages[2].Cached {
		t.Error("code stage should not be cached")
	}
	if plan.SystemDepsLayer == "" {
		t.Error("SystemDepsLayer should not be empty")
	}
	if plan.PythonDepsLayer == "" {
		t.Error("PythonDepsLayer should not be empty")
	}
	if plan.CacheKey == "" {
		t.Error("CacheKey should not be empty")
	}
}

func TestOptimizeDeterministic(t *testing.T) {
	dockerfile := `FROM python:3.11
RUN apt-get update && apt-get install -y curl
RUN pip install torch
COPY . /app
`
	plan1, err := Optimize([]byte(dockerfile))
	if err != nil {
		t.Fatalf("Optimize failed: %v", err)
	}
	plan2, err := Optimize([]byte(dockerfile))
	if err != nil {
		t.Fatalf("Optimize failed: %v", err)
	}
	if plan1.CacheKey != plan2.CacheKey {
		t.Error("CacheKey should be deterministic")
	}
	if len(plan1.Stages) != len(plan2.Stages) {
		t.Error("Stages count should be deterministic")
	}
}

func TestOptimizeNoDeps(t *testing.T) {
	dockerfile := `FROM python:3.10
COPY script.py /app/script.py
CMD ["python", "/app/script.py"]
`
	plan, err := Optimize([]byte(dockerfile))
	if err != nil {
		t.Fatalf("Optimize failed: %v", err)
	}
	if plan.SystemDepsLayer != "" {
		t.Error("SystemDepsLayer should be empty")
	}
	if plan.PythonDepsLayer != "" {
		t.Error("PythonDepsLayer should be empty")
	}
	// base + code stages only (no deps stage)
	if len(plan.Stages) != 2 {
		t.Errorf("Stages = %d, want 2 (base, code)", len(plan.Stages))
	}
}

func TestFormatSummary(t *testing.T) {
	dockerfile := `FROM python:3.11-slim
RUN apt-get update && apt-get install -y curl
COPY requirements.txt .
RUN pip install -r requirements.txt
COPY . /app
`
	plan, err := Optimize([]byte(dockerfile))
	if err != nil {
		t.Fatalf("Optimize failed: %v", err)
	}
	summary := plan.FormatSummary()
	if !strings.Contains(summary, "Base:") {
		t.Error("summary should contain Base:")
	}
	if !strings.Contains(summary, "Deps:") {
		t.Error("summary should contain Deps:")
	}
	if !strings.Contains(summary, "Code:") {
		t.Error("summary should contain Code:")
	}
	if !strings.Contains(summary, "Build skipped") {
		t.Error("summary should contain build skipped message")
	}
}

func TestNoCodeCopy(t *testing.T) {
	dockerfile := `FROM python:3.11
RUN pip install torch
CMD ["python", "-c", "import torch; print(torch.cuda.is_available())"]
`
	a, err := Analyze([]byte(dockerfile))
	if err != nil {
		t.Fatalf("Analyze failed: %v", err)
	}
	if a.HasCodeCopy() {
		t.Error("HasCodeCopy() = true, want false for no COPY")
	}
	result, err := Split([]byte(dockerfile))
	if err != nil {
		t.Fatalf("Split failed: %v", err)
	}
	if result.CanSplit {
		t.Error("CanSplit should be false when no code COPY")
	}
}
