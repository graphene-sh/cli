package commands

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestExecuteSupportedCommands(t *testing.T) {
	cases := []string{"init", "run", "dev", "history", "rollback", "replay", "migration"}
	for _, cmd := range cases {
		out, err := Execute([]string{cmd})
		if err != nil {
			t.Fatalf("expected no error for %s, got %v", cmd, err)
		}
		if out == "" {
			t.Fatalf("expected output for %s", cmd)
		}
	}
}

func TestExecuteHistoryMockFallback(t *testing.T) {
	out, err := Execute([]string{"history"})
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if !strings.Contains(out, "mock") {
		t.Fatalf("expected mock output, got %q", out)
	}
}

func TestExecuteHistoryAPIModeText(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Fatalf("expected GET method, got %s", r.Method)
		}
		if r.URL.Path != "/v1/projects/proj-history-1/deployment-audit-events" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"projectId": "proj-history-1",
			"events": []map[string]any{
				{
					"eventId":            "audit-00000001",
					"sequence":           1,
					"projectId":          "proj-history-1",
					"deploymentId":       "dep-history-1",
					"action":             "deploy_created",
					"environment":        "preview",
					"artifactDigest":     "sha256:artifact-1",
					"runtimeProfileHash": "rp:v1:hash-1",
					"source":             "control-plane",
					"actorType":          "system",
					"occurredAt":         "2026-02-07T19:00:00Z",
				},
			},
		})
	}))
	defer srv.Close()

	out, err := Execute([]string{
		"history",
		"--control-plane-url", srv.URL,
		"--project-id", "proj-history-1",
	})
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if !strings.Contains(out, "projectId=proj-history-1") {
		t.Fatalf("expected project id in output, got %q", out)
	}
	if !strings.Contains(out, "eventId=audit-00000001") {
		t.Fatalf("expected event id in output, got %q", out)
	}
}

func TestExecuteHistoryAPIModeJSON(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"projectId": "proj-history-json",
			"events":    []map[string]any{},
		})
	}))
	defer srv.Close()

	out, err := Execute([]string{
		"history",
		"--control-plane-url", srv.URL,
		"--project-id", "proj-history-json",
		"--format", "json",
	})
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if !strings.Contains(out, "\"projectId\":\"proj-history-json\"") {
		t.Fatalf("expected json output, got %q", out)
	}
}

func TestExecuteHistoryValidationError(t *testing.T) {
	_, err := Execute([]string{
		"history",
		"--control-plane-url", "http://127.0.0.1:18080",
	})
	if err == nil {
		t.Fatalf("expected validation error")
	}
	if !strings.Contains(err.Error(), "--project-id is required") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestExecuteHistoryFormatValidationError(t *testing.T) {
	_, err := Execute([]string{
		"history",
		"--project-id", "proj-history",
		"--format", "xml",
	})
	if err == nil {
		t.Fatalf("expected format validation error")
	}
	if !strings.Contains(err.Error(), "--format must be one of text|json") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestExecuteHistoryAPIFailure(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"error":"project not found"}`))
	}))
	defer srv.Close()

	_, err := Execute([]string{
		"history",
		"--control-plane-url", srv.URL,
		"--project-id", "proj-missing",
	})
	if err == nil {
		t.Fatalf("expected history API failure")
	}
	if !strings.Contains(err.Error(), "status=404") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestExecuteInitMockFallback(t *testing.T) {
	out, err := Execute([]string{"init"})
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if !strings.Contains(out, "mock") {
		t.Fatalf("expected mock output, got %q", out)
	}
}

func TestExecuteInitAPIMode(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Fatalf("expected POST method, got %s", r.Method)
		}
		if r.URL.Path != "/v1/projects" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		var req map[string]any
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatalf("decode request failed: %v", err)
		}
		if req["orgId"] != "org-cli" {
			t.Fatalf("unexpected org id: %#v", req["orgId"])
		}
		if req["name"] != "init-project" {
			t.Fatalf("unexpected project name: %#v", req["name"])
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"projectId": "proj-init-1",
			"orgId":     "org-cli",
			"name":      "init-project",
		})
	}))
	defer srv.Close()

	out, err := Execute([]string{
		"init",
		"--control-plane-url", srv.URL,
		"--org-id", "org-cli",
		"--name", "init-project",
	})
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if !strings.Contains(out, "projectId=proj-init-1") {
		t.Fatalf("expected project id in output, got %q", out)
	}
	if !strings.Contains(out, "orgId=org-cli") {
		t.Fatalf("expected orgId in output, got %q", out)
	}
}

func TestExecuteInitValidationError(t *testing.T) {
	_, err := Execute([]string{
		"init",
		"--name", "init-project",
	})
	if err == nil {
		t.Fatalf("expected validation error")
	}
	if !strings.Contains(err.Error(), "--org-id is required") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestExecuteInitAPIFailure(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"name is required"}`))
	}))
	defer srv.Close()

	_, err := Execute([]string{
		"init",
		"--control-plane-url", srv.URL,
		"--org-id", "org-cli",
		"--name", "init-project",
	})
	if err == nil {
		t.Fatalf("expected init API failure")
	}
	if !strings.Contains(err.Error(), "status=400") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestExecuteDevMockFallback(t *testing.T) {
	out, err := Execute([]string{"dev"})
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if !strings.Contains(out, "mock") {
		t.Fatalf("expected mock output, got %q", out)
	}
}

func TestExecuteRunMockFallback(t *testing.T) {
	out, err := Execute([]string{"run"})
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if !strings.Contains(out, "mock") {
		t.Fatalf("expected mock output, got %q", out)
	}
}

func TestExecuteRunAPIMode(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/run-sessions":
			var req map[string]any
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Fatalf("decode run session request failed: %v", err)
			}
			if req["projectId"] != "proj-run-1" {
				t.Fatalf("unexpected run session project id: %#v", req["projectId"])
			}
			if req["requestId"] != "req-run-1" {
				t.Fatalf("unexpected run session request id: %#v", req["requestId"])
			}
			command, ok := req["command"].([]any)
			if !ok || len(command) != 2 || command[0] != "python" || command[1] != "app.py" {
				t.Fatalf("unexpected run session command payload: %#v", req["command"])
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{"sessionId": "run-00000001"})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/admit":
			var req map[string]any
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Fatalf("decode admit request failed: %v", err)
			}
			if req["projectId"] != "proj-run-1" {
				t.Fatalf("unexpected project id: %#v", req["projectId"])
			}
			if req["requestId"] != "req-run-1" {
				t.Fatalf("unexpected request id: %#v", req["requestId"])
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusAccepted)
			_ = json.NewEncoder(w).Encode(map[string]any{"queueId": "queue-run-1"})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/schedule":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"nodeId":          "node-run-1",
				"schedulerSource": "remote",
				"schedulerReason": "remote_ok",
			})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/invoke":
			var req map[string]any
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Fatalf("decode invoke request failed: %v", err)
			}
			payload, ok := req["payload"].(map[string]any)
			if !ok || payload["input"] != "python app.py" {
				t.Fatalf("unexpected invoke payload: %#v", req["payload"])
			}
			runSession, ok := payload["runSession"].(map[string]any)
			if !ok {
				t.Fatalf("missing runSession payload: %#v", payload["runSession"])
			}
			if runSession["sessionId"] != "run-00000001" {
				t.Fatalf("unexpected runSession sessionId: %#v", runSession["sessionId"])
			}
			if runSession["commandLine"] != "python app.py" {
				t.Fatalf("unexpected runSession commandLine: %#v", runSession["commandLine"])
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"executionId":     "exec-run-1",
				"state":           "completed",
				"executionSource": "remote",
				"executionReason": "remote_ok",
			})
		default:
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
	}))
	defer srv.Close()

	out, err := Execute([]string{
		"run",
		"--control-plane-url", srv.URL,
		"--data-plane-url", srv.URL,
		"--project-id", "proj-run-1",
		"--request-id", "req-run-1",
		"--idempotency-key", "idem-run-1",
		"--",
		"python",
		"app.py",
	})
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if !strings.Contains(out, "graphene run:") {
		t.Fatalf("expected run output prefix, got %q", out)
	}
	if !strings.Contains(out, "runSessionId=run-00000001") {
		t.Fatalf("expected run session id in output, got %q", out)
	}
	if !strings.Contains(out, "queueId=queue-run-1") {
		t.Fatalf("expected queue id in output, got %q", out)
	}
	if !strings.Contains(out, "executionId=exec-run-1") {
		t.Fatalf("expected execution id in output, got %q", out)
	}
}

func TestExecuteRunValidationError(t *testing.T) {
	_, err := Execute([]string{
		"run",
		"--project-id", "proj-run-1",
		"--",
		"python",
		"app.py",
	})
	if err == nil {
		t.Fatalf("expected validation error")
	}
	if !strings.Contains(err.Error(), "--request-id is required") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestExecuteRunValidationErrorMissingCommand(t *testing.T) {
	_, err := Execute([]string{
		"run",
		"--project-id", "proj-run-1",
		"--request-id", "req-run-1",
	})
	if err == nil {
		t.Fatalf("expected validation error")
	}
	if !strings.Contains(err.Error(), "command is required after --") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestExecuteRunSessionAPIFailure(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/run-sessions" {
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"error":"control-plane unavailable"}`))
	}))
	defer srv.Close()

	_, err := Execute([]string{
		"run",
		"--control-plane-url", srv.URL,
		"--data-plane-url", srv.URL,
		"--project-id", "proj-run-1",
		"--request-id", "req-run-1",
		"--",
		"python",
		"app.py",
	})
	if err == nil {
		t.Fatalf("expected run session API failure")
	}
	if !strings.Contains(err.Error(), "run session failed status=503") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestExecuteRunStatusAPIMode(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/v1/run-sessions/run-00000001" {
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"sessionId":   "run-00000001",
			"projectId":   "proj-run-1",
			"requestId":   "req-run-1",
			"status":      "queued",
			"commandLine": "python app.py",
			"createdAt":   "2026-02-08T00:00:00Z",
		})
	}))
	defer srv.Close()

	out, err := Execute([]string{
		"run",
		"status",
		"--control-plane-url", srv.URL,
		"--session-id", "run-00000001",
	})
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if !strings.Contains(out, "graphene run status:") {
		t.Fatalf("expected run status output prefix, got %q", out)
	}
	if !strings.Contains(out, "sessionId=run-00000001") {
		t.Fatalf("expected session id in output, got %q", out)
	}
	if !strings.Contains(out, "status=queued") {
		t.Fatalf("expected status in output, got %q", out)
	}
}

func TestExecuteRunStatusValidationError(t *testing.T) {
	_, err := Execute([]string{
		"run",
		"status",
	})
	if err == nil {
		t.Fatalf("expected validation error")
	}
	if !strings.Contains(err.Error(), "--session-id is required") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestExecuteRunStatusAPIFailure(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/v1/run-sessions/run-missing" {
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"error":"run session not found"}`))
	}))
	defer srv.Close()

	_, err := Execute([]string{
		"run",
		"status",
		"--control-plane-url", srv.URL,
		"--session-id", "run-missing",
	})
	if err == nil {
		t.Fatalf("expected API failure")
	}
	if !strings.Contains(err.Error(), "run status failed status=404") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestExecuteDevAPIMode(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/admit":
			var req map[string]any
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Fatalf("decode admit request failed: %v", err)
			}
			if req["projectId"] != "proj-dev-1" {
				t.Fatalf("unexpected project id: %#v", req["projectId"])
			}
			if req["requestId"] != "req-dev-1" {
				t.Fatalf("unexpected request id: %#v", req["requestId"])
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusAccepted)
			_ = json.NewEncoder(w).Encode(map[string]any{"queueId": "queue-dev-1"})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/schedule":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"nodeId":          "node-dev-1",
				"schedulerSource": "remote",
				"schedulerReason": "remote_ok",
			})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/invoke":
			var req map[string]any
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Fatalf("decode invoke request failed: %v", err)
			}
			payload, ok := req["payload"].(map[string]any)
			if !ok || payload["input"] != "hello-dev" {
				t.Fatalf("unexpected invoke payload: %#v", req["payload"])
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"executionId":     "exec-dev-1",
				"state":           "completed",
				"executionSource": "remote",
				"executionReason": "remote_ok",
			})
		default:
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
	}))
	defer srv.Close()

	out, err := Execute([]string{
		"dev",
		"--data-plane-url", srv.URL,
		"--project-id", "proj-dev-1",
		"--request-id", "req-dev-1",
		"--input", "hello-dev",
		"--idempotency-key", "idem-dev-1",
	})
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if !strings.Contains(out, "queueId=queue-dev-1") {
		t.Fatalf("expected queue id in output, got %q", out)
	}
	if !strings.Contains(out, "executionId=exec-dev-1") {
		t.Fatalf("expected execution id in output, got %q", out)
	}
	if !strings.Contains(out, "schedulerSource=remote") {
		t.Fatalf("expected scheduler source in output, got %q", out)
	}
}

func TestExecuteDevValidationError(t *testing.T) {
	_, err := Execute([]string{
		"dev",
		"--project-id", "proj-dev-1",
		"--input", "hello-dev",
	})
	if err == nil {
		t.Fatalf("expected validation error")
	}
	if !strings.Contains(err.Error(), "--request-id is required") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestExecuteDevScheduleAPIFailure(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/admit":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusAccepted)
			_ = json.NewEncoder(w).Encode(map[string]any{"queueId": "queue-dev-1"})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/schedule":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadGateway)
			_, _ = w.Write([]byte(`{"error":"scheduler unavailable"}`))
		default:
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
	}))
	defer srv.Close()

	_, err := Execute([]string{
		"dev",
		"--data-plane-url", srv.URL,
		"--project-id", "proj-dev-1",
		"--request-id", "req-dev-1",
		"--input", "hello-dev",
	})
	if err == nil {
		t.Fatalf("expected dev schedule failure")
	}
	if !strings.Contains(err.Error(), "dev schedule failed status=502") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestExecutePreviewMockFallback(t *testing.T) {
	out, err := Execute([]string{"preview"})
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if !strings.Contains(out, "mock") {
		t.Fatalf("expected mock output, got %q", out)
	}
}

func TestExecutePreviewAPIMode(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req map[string]any
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatalf("decode request failed: %v", err)
		}
		if req["environment"] != "preview" {
			t.Fatalf("expected preview environment, got %#v", req["environment"])
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"deploymentId": "dep-preview-1",
			"environment":  "preview",
			"status":       "active",
		})
	}))
	defer srv.Close()

	out, err := Execute([]string{
		"preview",
		"--control-plane-url", srv.URL,
		"--project-id", "proj-cli",
		"--artifact-digest", "sha256:artifact-preview",
		"--runtime-profile-hash", "rp:v1:hash-preview",
	})
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if !strings.Contains(out, "graphene preview:") {
		t.Fatalf("expected preview output prefix, got %q", out)
	}
	if !strings.Contains(out, "deploymentId=dep-preview-1") {
		t.Fatalf("expected deployment id in output, got %q", out)
	}
}

func TestExecutePreviewAPIModeWithArtifactID(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req map[string]any
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatalf("decode request failed: %v", err)
		}
		if req["artifactId"] != "art-preview-1" {
			t.Fatalf("expected artifactId=art-preview-1, got %#v", req["artifactId"])
		}
		if req["environment"] != "preview" {
			t.Fatalf("expected preview environment, got %#v", req["environment"])
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"artifactId":   "art-preview-1",
			"deploymentId": "dep-preview-2",
			"environment":  "preview",
			"status":       "active",
		})
	}))
	defer srv.Close()

	out, err := Execute([]string{
		"preview",
		"--control-plane-url", srv.URL,
		"--project-id", "proj-cli",
		"--artifact-id", "art-preview-1",
		"--runtime-profile-hash", "rp:v1:hash-preview",
	})
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if !strings.Contains(out, "artifactId=art-preview-1") {
		t.Fatalf("expected artifact id in output, got %q", out)
	}
}

func TestExecutePreviewRejectsEnvironmentFlag(t *testing.T) {
	_, err := Execute([]string{
		"preview",
		"--environment", "production",
		"--project-id", "proj-cli",
		"--artifact-digest", "sha256:artifact-preview",
		"--runtime-profile-hash", "rp:v1:hash-preview",
	})
	if err == nil {
		t.Fatalf("expected environment-flag error")
	}
	if !strings.Contains(err.Error(), "--environment flag is not allowed") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestExecutePreviewValidationError(t *testing.T) {
	_, err := Execute([]string{
		"preview",
		"--artifact-digest", "sha256:artifact-preview",
		"--runtime-profile-hash", "rp:v1:hash-preview",
	})
	if err == nil {
		t.Fatalf("expected validation error")
	}
	if !strings.Contains(err.Error(), "--project-id is required") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestExecutePreviewAPIFailure(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"runtimeProfileHash not found"}`))
	}))
	defer srv.Close()

	_, err := Execute([]string{
		"preview",
		"--control-plane-url", srv.URL,
		"--project-id", "proj-cli",
		"--artifact-digest", "sha256:artifact-preview",
		"--runtime-profile-hash", "rp:v1:missing",
	})
	if err == nil {
		t.Fatalf("expected preview API failure")
	}
	if !strings.Contains(err.Error(), "status=400") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestExecuteDeployMockFallback(t *testing.T) {
	out, err := Execute([]string{"deploy"})
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if !strings.Contains(out, "mock") {
		t.Fatalf("expected mock output, got %q", out)
	}
}

func TestExecuteDeployAPIMode(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Fatalf("expected POST method, got %s", r.Method)
		}
		if r.URL.Path != "/v1/deployments" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		var req map[string]any
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatalf("decode request failed: %v", err)
		}
		if req["projectId"] != "proj-cli" {
			t.Fatalf("unexpected project id: %#v", req["projectId"])
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"deploymentId": "dep-9001",
			"environment":  "preview",
			"status":       "active",
		})
	}))
	defer srv.Close()

	out, err := Execute([]string{
		"deploy",
		"--control-plane-url", srv.URL,
		"--project-id", "proj-cli",
		"--environment", "preview",
		"--artifact-digest", "sha256:artifact-cli",
		"--runtime-profile-hash", "rp:v1:hash-cli",
	})
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if !strings.Contains(out, "deploymentId=dep-9001") {
		t.Fatalf("expected deployment id in output, got %q", out)
	}
}

func TestExecuteDeployAPIModeWithArtifactID(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req map[string]any
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatalf("decode request failed: %v", err)
		}
		if req["artifactId"] != "art-00000042" {
			t.Fatalf("expected artifactId=art-00000042, got %#v", req["artifactId"])
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"artifactId":   "art-00000042",
			"deploymentId": "dep-9002",
			"environment":  "preview",
			"status":       "active",
		})
	}))
	defer srv.Close()

	out, err := Execute([]string{
		"deploy",
		"--control-plane-url", srv.URL,
		"--project-id", "proj-cli",
		"--environment", "preview",
		"--artifact-id", "art-00000042",
		"--runtime-profile-hash", "rp:v1:hash-cli",
	})
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if !strings.Contains(out, "artifactId=art-00000042") {
		t.Fatalf("expected artifact id in output, got %q", out)
	}
}

func TestExecuteDeployValidationError(t *testing.T) {
	_, err := Execute([]string{
		"deploy",
		"--environment", "preview",
		"--artifact-digest", "sha256:artifact-cli",
		"--runtime-profile-hash", "rp:v1:hash-cli",
	})
	if err == nil {
		t.Fatalf("expected validation error")
	}
	if !strings.Contains(err.Error(), "--project-id is required") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestExecuteDeployValidationErrorRequiresArtifactReference(t *testing.T) {
	_, err := Execute([]string{
		"deploy",
		"--project-id", "proj-cli",
		"--environment", "preview",
		"--runtime-profile-hash", "rp:v1:hash-cli",
	})
	if err == nil {
		t.Fatalf("expected validation error")
	}
	if !strings.Contains(err.Error(), "one of --artifact-id or --artifact-digest is required") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestExecuteDeployAPIFailure(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"runtimeProfileHash not found"}`))
	}))
	defer srv.Close()

	_, err := Execute([]string{
		"deploy",
		"--control-plane-url", srv.URL,
		"--project-id", "proj-cli",
		"--environment", "preview",
		"--artifact-digest", "sha256:artifact-cli",
		"--runtime-profile-hash", "rp:v1:missing",
	})
	if err == nil {
		t.Fatalf("expected deploy API failure")
	}
	if !strings.Contains(err.Error(), "status=400") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestExecuteRollbackMockFallback(t *testing.T) {
	out, err := Execute([]string{"rollback"})
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if !strings.Contains(out, "mock") {
		t.Fatalf("expected mock output, got %q", out)
	}
}

func TestExecuteRollbackAPIMode(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Fatalf("expected POST method, got %s", r.Method)
		}
		if r.URL.Path != "/v1/deployments/dep-rollback-1/rollback" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"deploymentId": "dep-rollback-1",
			"status":       "rolled_back",
		})
	}))
	defer srv.Close()

	out, err := Execute([]string{
		"rollback",
		"--control-plane-url", srv.URL,
		"--deployment-id", "dep-rollback-1",
	})
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if !strings.Contains(out, "deploymentId=dep-rollback-1") {
		t.Fatalf("expected deployment id in output, got %q", out)
	}
	if !strings.Contains(out, "status=rolled_back") {
		t.Fatalf("expected rolled_back status in output, got %q", out)
	}
}

func TestExecuteRollbackValidationError(t *testing.T) {
	_, err := Execute([]string{
		"rollback",
		"--control-plane-url", "http://127.0.0.1:18080",
	})
	if err == nil {
		t.Fatalf("expected validation error")
	}
	if !strings.Contains(err.Error(), "--deployment-id is required") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestExecuteRollbackAPIFailure(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"error":"deployment not found"}`))
	}))
	defer srv.Close()

	_, err := Execute([]string{
		"rollback",
		"--control-plane-url", srv.URL,
		"--deployment-id", "dep-missing",
	})
	if err == nil {
		t.Fatalf("expected rollback API failure")
	}
	if !strings.Contains(err.Error(), "status=404") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestExecuteReplayMockFallback(t *testing.T) {
	out, err := Execute([]string{"replay"})
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if !strings.Contains(out, "mock") {
		t.Fatalf("expected mock output, got %q", out)
	}
}

func TestExecuteReplayAPIMode(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/replays":
			var req map[string]any
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Fatalf("decode run replay request failed: %v", err)
			}
			if req["envelopeId"] != "env-1111" {
				t.Fatalf("unexpected envelope id: %#v", req["envelopeId"])
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusAccepted)
			_ = json.NewEncoder(w).Encode(map[string]any{"replayId": "rep-2222"})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/replays/rep-2222":
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"replayId": "rep-2222",
				"outcome":  "reproduced",
				"stageTimingDiff": map[string]any{
					"t5Ms": 6.4,
				},
				"environmentDiff": map[string]any{
					"dependencyLockChanged": true,
				},
				"rootCauseCandidates": []map[string]any{
					{"title": "mock:cache-miss-regression", "confidence": 0.83},
				},
			})
		default:
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
	}))
	defer srv.Close()

	out, err := Execute([]string{
		"replay",
		"--replay-url", srv.URL,
		"--envelope-id", "env-1111",
	})
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if !strings.Contains(out, "replayId=rep-2222") {
		t.Fatalf("expected replay id in output, got %q", out)
	}
	if !strings.Contains(out, "outcome=reproduced") {
		t.Fatalf("expected outcome in output, got %q", out)
	}
	if !strings.Contains(out, "dependencyLockChanged=true") {
		t.Fatalf("expected dependencyLockChanged marker in output, got %q", out)
	}
}

func TestExecuteReplayValidationError(t *testing.T) {
	_, err := Execute([]string{
		"replay",
		"--replay-url", "http://127.0.0.1:19083",
	})
	if err == nil {
		t.Fatalf("expected validation error")
	}
	if !strings.Contains(err.Error(), "--envelope-id is required") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestExecuteReplayRunAPIFailure(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"error":"envelope not found"}`))
	}))
	defer srv.Close()

	_, err := Execute([]string{
		"replay",
		"--replay-url", srv.URL,
		"--envelope-id", "env-missing",
	})
	if err == nil {
		t.Fatalf("expected replay run API failure")
	}
	if !strings.Contains(err.Error(), "status=404") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestExecuteReplayReportAPIFailure(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && r.URL.Path == "/v1/replays" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusAccepted)
			_ = json.NewEncoder(w).Encode(map[string]any{"replayId": "rep-missing"})
			return
		}
		if r.Method == http.MethodGet && r.URL.Path == "/v1/replays/rep-missing" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"replay report not found"}`))
			return
		}
		t.Fatalf("unexpected request: %s %s", r.Method, r.URL.Path)
	}))
	defer srv.Close()

	_, err := Execute([]string{
		"replay",
		"--replay-url", srv.URL,
		"--envelope-id", "env-1111",
	})
	if err == nil {
		t.Fatalf("expected replay report API failure")
	}
	if !strings.Contains(err.Error(), "status=404") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestExecuteMigrationMockFallback(t *testing.T) {
	out, err := Execute([]string{"migration"})
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if !strings.Contains(out, "mock") {
		t.Fatalf("expected mock output, got %q", out)
	}
}

func TestExecuteMigrationImportAPIModeText(t *testing.T) {
	legacyConfigPath := writeLegacyConfig(t, map[string]any{
		"serviceName":  "migration-cli",
		"runtimeImage": "ghcr.io/example/fastapi-infer:1.4.2",
		"entrypoint":   "python -m app.server",
		"environment":  "preview",
		"env": map[string]any{
			"MODEL_NAME": "small-llm",
			"WORKERS":    "2",
		},
		"dependencyLockDigest": "sha256:dep-cli",
	})

	worker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/runtime-probe" {
			t.Fatalf("unexpected worker request: %s %s", r.Method, r.URL.Path)
		}
		var req map[string]any
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatalf("decode worker runtime probe request: %v", err)
		}
		runtimePayload, ok := req["runtime"].(map[string]any)
		if !ok {
			t.Fatalf("runtime payload missing")
		}
		if runtimePayload["framework"] != "pytorch" {
			t.Fatalf("unexpected runtime framework: %v", runtimePayload["framework"])
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"schemaVersion":       "migration-runtime-probe:v1",
			"generatedAt":         "2026-01-01T00:00:00Z",
			"probeSource":         "worker_runtime",
			"compatibilityStatus": "pass",
			"runtime": map[string]any{
				"framework":        "pytorch",
				"frameworkVersion": "2.5.1",
				"pythonVersion":    "3.11",
				"cudaVersion":      "12.4",
			},
			"detectedRuntime": map[string]any{
				"framework":        "pytorch",
				"frameworkVersion": "2.5.1",
				"pythonVersion":    "3.11",
				"cudaVersion":      "12.4",
			},
			"checks": []map[string]any{
				{
					"id":            "framework-family-match",
					"mismatchClass": "framework_family_mismatch",
					"severity":      "info",
					"result":        "pass",
					"message":       "ok",
				},
			},
			"summary": map[string]any{
				"blockers":    0,
				"warnings":    0,
				"checksTotal": 1,
			},
		})
	}))
	defer worker.Close()

	controlPlane := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/migrations/imports" {
			t.Fatalf("unexpected control-plane request: %s %s", r.Method, r.URL.Path)
		}
		var req map[string]any
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatalf("decode migration import request: %v", err)
		}
		if req["projectId"] != "proj-migration-cli" {
			t.Fatalf("unexpected project id: %v", req["projectId"])
		}
		report, ok := req["compatibilityReport"].(map[string]any)
		if !ok || len(report) == 0 {
			t.Fatalf("compatibilityReport must be present")
		}
		manifest, ok := req["recommendedManifest"].(map[string]any)
		if !ok || len(manifest) == 0 {
			t.Fatalf("recommendedManifest must be present")
		}
		runtimeProbe, ok := req["runtimeProbe"].(map[string]any)
		if !ok || runtimeProbe["compatibilityStatus"] != "pass" {
			t.Fatalf("runtimeProbe compatibilityStatus must be pass")
		}

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"importId":               "mimp-00000001",
			"projectId":              "proj-migration-cli",
			"compatibilityStatus":    "pass",
			"runtimeProbeStatus":     "pass",
			"compatibilityReportRef": "migrpt-00000001",
			"runtimeProbeRef":        "migprobe-00000001",
			"recommendedManifest":    manifest,
			"compatibilityReport":    report,
			"runtimeProbe":           runtimeProbe,
			"createdAt":              "2026-02-07T21:00:00Z",
		})
	}))
	defer controlPlane.Close()

	out, err := Execute([]string{
		"migration",
		"import",
		"--legacy-config", legacyConfigPath,
		"--project-id", "proj-migration-cli",
		"--control-plane-url", controlPlane.URL,
		"--worker-runtime-url", worker.URL,
	})
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if !strings.Contains(out, "importId=mimp-00000001") {
		t.Fatalf("expected import id in output, got %q", out)
	}
	if !strings.Contains(out, "compatibilityStatus=pass") {
		t.Fatalf("expected compatibility status in output, got %q", out)
	}
	if !strings.Contains(out, "runtimeProbeStatus=pass") {
		t.Fatalf("expected runtime probe status in output, got %q", out)
	}
}

func TestExecuteMigrationImportAPIModeJSON(t *testing.T) {
	legacyConfigPath := writeLegacyConfig(t, map[string]any{
		"serviceName":  "migration-cli-json",
		"runtimeImage": "ghcr.io/example/fastapi-infer:1.4.2",
		"entrypoint":   "python -m app.server",
		"environment":  "preview",
		"env": map[string]any{
			"WORKERS": "2",
		},
	})

	worker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"schemaVersion":       "migration-runtime-probe:v1",
			"generatedAt":         "2026-01-01T00:00:00Z",
			"probeSource":         "worker_runtime",
			"compatibilityStatus": "warn",
			"runtime": map[string]any{
				"framework":        "pytorch",
				"frameworkVersion": "2.5.1",
				"pythonVersion":    "3.11",
				"cudaVersion":      "12.4",
			},
			"detectedRuntime": map[string]any{
				"framework":        "pytorch",
				"frameworkVersion": "2.5.1",
				"pythonVersion":    "3.11",
				"cudaVersion":      "12.4",
			},
			"checks": []map[string]any{
				{
					"id":            "python-version-minor-mismatch",
					"mismatchClass": "python_version_mismatch",
					"severity":      "warning",
					"result":        "warn",
					"message":       "warn",
				},
			},
			"summary": map[string]any{
				"blockers":    0,
				"warnings":    1,
				"checksTotal": 1,
			},
		})
	}))
	defer worker.Close()

	controlPlane := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req map[string]any
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatalf("decode migration import request: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"importId":               "mimp-00000009",
			"projectId":              req["projectId"],
			"compatibilityStatus":    "warn",
			"runtimeProbeStatus":     "warn",
			"compatibilityReportRef": "migrpt-00000009",
			"runtimeProbeRef":        "migprobe-00000009",
			"recommendedManifest":    req["recommendedManifest"],
			"compatibilityReport":    req["compatibilityReport"],
			"runtimeProbe":           req["runtimeProbe"],
			"createdAt":              "2026-02-07T21:00:00Z",
		})
	}))
	defer controlPlane.Close()

	out, err := Execute([]string{
		"migration",
		"import",
		"--legacy-config", legacyConfigPath,
		"--project-id", "proj-migration-json",
		"--control-plane-url", controlPlane.URL,
		"--worker-runtime-url", worker.URL,
		"--format", "json",
	})
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if !strings.Contains(out, "\"importId\":\"mimp-00000009\"") {
		t.Fatalf("expected json output importId, got %q", out)
	}
	if !strings.Contains(out, "\"runtimeProbeStatus\":\"warn\"") {
		t.Fatalf("expected json output runtimeProbeStatus, got %q", out)
	}
}

func TestExecuteMigrationImportValidationError(t *testing.T) {
	_, err := Execute([]string{
		"migration",
		"import",
		"--project-id", "proj-migration-cli",
	})
	if err == nil {
		t.Fatalf("expected validation error")
	}
	if !strings.Contains(err.Error(), "--legacy-config is required") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestExecuteMigrationImportAPIFailure(t *testing.T) {
	legacyConfigPath := writeLegacyConfig(t, map[string]any{
		"serviceName":  "migration-cli-fail",
		"runtimeImage": "ghcr.io/example/fastapi-infer:1.4.2",
		"entrypoint":   "python -m app.server",
		"environment":  "preview",
		"env": map[string]any{
			"WORKERS": "2",
		},
	})

	worker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"schemaVersion":       "migration-runtime-probe:v1",
			"generatedAt":         "2026-01-01T00:00:00Z",
			"probeSource":         "worker_runtime",
			"compatibilityStatus": "pass",
			"runtime": map[string]any{
				"framework":        "pytorch",
				"frameworkVersion": "2.5.1",
				"pythonVersion":    "3.11",
				"cudaVersion":      "12.4",
			},
			"detectedRuntime": map[string]any{
				"framework":        "pytorch",
				"frameworkVersion": "2.5.1",
				"pythonVersion":    "3.11",
				"cudaVersion":      "12.4",
			},
			"checks": []map[string]any{
				{
					"id":            "framework-family-match",
					"mismatchClass": "framework_family_mismatch",
					"severity":      "info",
					"result":        "pass",
					"message":       "ok",
				},
			},
			"summary": map[string]any{
				"blockers":    0,
				"warnings":    0,
				"checksTotal": 1,
			},
		})
	}))
	defer worker.Close()

	controlPlane := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"project not found"}`))
	}))
	defer controlPlane.Close()

	_, err := Execute([]string{
		"migration",
		"import",
		"--legacy-config", legacyConfigPath,
		"--project-id", "proj-missing",
		"--control-plane-url", controlPlane.URL,
		"--worker-runtime-url", worker.URL,
	})
	if err == nil {
		t.Fatalf("expected migration import API failure")
	}
	if !strings.Contains(err.Error(), "status=400") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestExecuteUnsupportedCommand(t *testing.T) {
	_, err := Execute([]string{"unknown"})
	if err == nil {
		t.Fatalf("expected error for unknown command")
	}
}

func writeLegacyConfig(t *testing.T, payload map[string]any) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "legacy-config.json")
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal legacy config: %v", err)
	}
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		t.Fatalf("write legacy config: %v", err)
	}
	return path
}
