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
	cases := []string{"run", "dev", "timeline", "history", "rollback", "replay", "migration"}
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

func TestExecuteLoginAPIKeyMode(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	out, err := Execute([]string{
		"login",
		"--api-key", "legacy-api-key",
		"--control-plane-url", "http://127.0.0.1:28080",
	})
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if !strings.Contains(out, "api key credentials saved") {
		t.Fatalf("unexpected output: %q", out)
	}

	credsPath := filepath.Join(home, ".graphene", "credentials.json")
	raw, err := os.ReadFile(credsPath)
	if err != nil {
		t.Fatalf("read credentials file failed: %v", err)
	}
	var creds map[string]any
	if err := json.Unmarshal(raw, &creds); err != nil {
		t.Fatalf("decode credentials failed: %v", err)
	}
	if creds["apiKey"] != "legacy-api-key" {
		t.Fatalf("unexpected apiKey: %#v", creds["apiKey"])
	}
}

func TestExecuteLoginDeviceFlow(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/auth/device/start":
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"schemaVersion":       "auth-device-flow:v1",
				"responseType":        "device_start",
				"deviceCode":          "devc-12345678",
				"userCode":            "ABCD-EFGH",
				"verificationUri":     "https://console.graphene.sh/device",
				"pollIntervalSeconds": 1,
			})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/auth/device/poll":
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"schemaVersion": "auth-device-flow:v1",
				"responseType":  "approved",
				"session": map[string]any{
					"schemaVersion":         "auth-session:v1",
					"sessionId":             "sess-1",
					"userId":                "usr-1",
					"email":                 "dev@graphene.sh",
					"tokenType":             "Bearer",
					"accessToken":           "access-1",
					"accessTokenExpiresAt":  "2026-02-11T10:00:00Z",
					"refreshToken":          "refresh-1",
					"refreshTokenExpiresAt": "2026-03-11T10:00:00Z",
					"scopes":                []string{"control.read", "control.write"},
					"activeOrgId":           "org-1",
					"activeProjectId":       "proj-1",
				},
			})
		default:
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
	}))
	defer srv.Close()

	out, err := Execute([]string{
		"login",
		"--control-plane-url", srv.URL,
		"--timeout", "5s",
	})
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if !strings.Contains(out, "graphene login: success") {
		t.Fatalf("unexpected output: %q", out)
	}

	credsPath := filepath.Join(home, ".graphene", "credentials.json")
	raw, err := os.ReadFile(credsPath)
	if err != nil {
		t.Fatalf("read credentials file failed: %v", err)
	}
	var creds map[string]any
	if err := json.Unmarshal(raw, &creds); err != nil {
		t.Fatalf("decode credentials failed: %v", err)
	}
	if creds["accessToken"] != "access-1" {
		t.Fatalf("unexpected accessToken: %#v", creds["accessToken"])
	}
	if creds["refreshToken"] != "refresh-1" {
		t.Fatalf("unexpected refreshToken: %#v", creds["refreshToken"])
	}
}

func TestExecuteWhoamiRefreshesExpiredToken(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	writeCredentialsFile(t, home, map[string]any{
		"schemaVersion":         "credentials:v2",
		"authMode":              "oauth_device",
		"controlPlaneUrl":       "http://unused",
		"accessToken":           "expired-token",
		"refreshToken":          "refresh-token",
		"accessTokenExpiresAt":  "2026-02-11T01:00:00Z",
		"refreshTokenExpiresAt": "2026-03-11T01:00:00Z",
	})

	var meCallCount int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/me":
			meCallCount++
			if meCallCount == 1 {
				w.WriteHeader(http.StatusUnauthorized)
				_ = json.NewEncoder(w).Encode(map[string]any{"error": "token expired"})
				return
			}
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"schemaVersion":   "identity-context:v1",
				"activeOrgId":     "org-new",
				"activeProjectId": "proj-new",
				"user": map[string]any{
					"userId": "usr-new",
					"email":  "new@graphene.sh",
				},
				"session": map[string]any{
					"sessionId": "sess-new",
					"expiresAt": "2026-02-11T10:00:00Z",
					"scopes":    []string{"control.read"},
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/auth/refresh":
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"schemaVersion":         "auth-session:v1",
				"sessionId":             "sess-new",
				"userId":                "usr-new",
				"email":                 "new@graphene.sh",
				"tokenType":             "Bearer",
				"accessToken":           "access-new",
				"accessTokenExpiresAt":  "2026-02-11T10:00:00Z",
				"refreshToken":          "refresh-new",
				"refreshTokenExpiresAt": "2026-03-11T10:00:00Z",
				"scopes":                []string{"control.read"},
				"activeOrgId":           "org-new",
				"activeProjectId":       "proj-new",
			})
		default:
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
	}))
	defer srv.Close()

	out, err := Execute([]string{
		"whoami",
		"--control-plane-url", srv.URL,
	})
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if !strings.Contains(out, "activeOrgId=org-new") {
		t.Fatalf("unexpected output: %q", out)
	}
	if meCallCount != 2 {
		t.Fatalf("expected 2 /v1/me calls (retry after refresh), got %d", meCallCount)
	}
}

func TestExecuteOrgUseAndProjectUse(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/me/active-org":
			var req map[string]any
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Fatalf("decode active-org request: %v", err)
			}
			if req["orgId"] != "org-selected" {
				t.Fatalf("unexpected orgId: %#v", req["orgId"])
			}
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"schemaVersion":   "identity-context:v1",
				"activeOrgId":     "org-selected",
				"activeProjectId": "proj-selected",
				"user": map[string]any{
					"userId": "usr-1",
					"email":  "dev@graphene.sh",
				},
				"session": map[string]any{
					"sessionId": "sess-1",
					"expiresAt": "2026-02-11T10:00:00Z",
					"scopes":    []string{"control.read", "control.write"},
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/me/active-project":
			var req map[string]any
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Fatalf("decode active-project request: %v", err)
			}
			if req["projectId"] != "proj-selected" {
				t.Fatalf("unexpected projectId: %#v", req["projectId"])
			}
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"schemaVersion":   "identity-context:v1",
				"activeOrgId":     "org-selected",
				"activeProjectId": "proj-selected",
				"user": map[string]any{
					"userId": "usr-1",
					"email":  "dev@graphene.sh",
				},
				"session": map[string]any{
					"sessionId": "sess-1",
					"expiresAt": "2026-02-11T10:00:00Z",
					"scopes":    []string{"control.read", "control.write"},
				},
			})
		default:
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
	}))
	defer srv.Close()

	writeCredentialsFile(t, home, map[string]any{
		"schemaVersion":   "credentials:v2",
		"authMode":        "oauth_device",
		"controlPlaneUrl": srv.URL,
		"accessToken":     "access-token",
		"refreshToken":    "refresh-token",
	})

	orgOut, err := Execute([]string{
		"org", "use", "org-selected",
	})
	if err != nil {
		t.Fatalf("expected no error for org use, got %v", err)
	}
	if !strings.Contains(orgOut, "activeOrgId=org-selected") {
		t.Fatalf("unexpected org use output: %q", orgOut)
	}

	projectOut, err := Execute([]string{
		"project", "use", "proj-selected",
	})
	if err != nil {
		t.Fatalf("expected no error for project use, got %v", err)
	}
	if !strings.Contains(projectOut, "activeProjectId=proj-selected") {
		t.Fatalf("unexpected project use output: %q", projectOut)
	}
}

func TestExecuteActivateAPIModePersistsContext(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	const (
		projectID          = "proj-activate-1"
		runtimeProfileHash = "rp:v1:hash-activate"
		baseRuntimeDigest  = "sha256:1111111111111111111111111111111111111111111111111111111111111111"
		envSessionID       = "envs-00000001"
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/env-sessions" {
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		var req map[string]any
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatalf("decode request failed: %v", err)
		}
		if req["projectId"] != projectID {
			t.Fatalf("unexpected projectId: %#v", req["projectId"])
		}
		if req["runtimeProfileHash"] != runtimeProfileHash {
			t.Fatalf("unexpected runtimeProfileHash: %#v", req["runtimeProfileHash"])
		}
		if req["baseRuntimeDigest"] != baseRuntimeDigest {
			t.Fatalf("unexpected baseRuntimeDigest: %#v", req["baseRuntimeDigest"])
		}
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"envSessionId":       envSessionID,
			"projectId":          projectID,
			"runtimeProfileHash": runtimeProfileHash,
			"baseRuntimeDigest":  baseRuntimeDigest,
			"status":             "active",
			"activatedAt":        "2026-02-11T05:00:00Z",
		})
	}))
	defer srv.Close()

	writeManagedEnvContextFile(t, home, map[string]any{
		"schemaVersion":      "managed-env-context:v1",
		"controlPlaneUrl":    srv.URL,
		"projectId":          projectID,
		"runtimeProfileHash": runtimeProfileHash,
		"baseRuntimeDigest":  baseRuntimeDigest,
		"status":             "initialized",
	})

	out, err := Execute([]string{
		"activate",
		"--control-plane-url", srv.URL,
		"--project-id", projectID,
	})
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if !strings.Contains(out, "envSessionId="+envSessionID) {
		t.Fatalf("expected env session id in output, got %q", out)
	}

	contextPath := filepath.Join(home, ".graphene", managedEnvContextFileName)
	raw, err := os.ReadFile(contextPath)
	if err != nil {
		t.Fatalf("read managed env context failed: %v", err)
	}
	var stored map[string]any
	if err := json.Unmarshal(raw, &stored); err != nil {
		t.Fatalf("decode managed env context failed: %v", err)
	}
	if stored["envSessionId"] != envSessionID {
		t.Fatalf("unexpected stored envSessionId: %#v", stored["envSessionId"])
	}
	if stored["projectId"] != projectID {
		t.Fatalf("unexpected stored projectId: %#v", stored["projectId"])
	}
	if stored["dataPlaneUrl"] != inferDataPlaneURLFromControlPlane(srv.URL) {
		t.Fatalf("unexpected stored dataPlaneUrl: %#v", stored["dataPlaneUrl"])
	}
}

func TestExecuteActivateUsesInitializedContextDefaults(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	contextPayload := map[string]any{
		"schemaVersion":      "managed-env-context:v1",
		"controlPlaneUrl":    "",
		"projectId":          "proj-init-context",
		"runtimeProfileHash": "rp:v1:init-context-hash",
		"baseRuntimeDigest":  "sha256:2222222222222222222222222222222222222222222222222222222222222222",
		"status":             "initialized",
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/env-sessions" {
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		var req map[string]any
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatalf("decode request failed: %v", err)
		}
		if req["projectId"] != "proj-init-context" {
			t.Fatalf("unexpected projectId: %#v", req["projectId"])
		}
		if req["runtimeProfileHash"] != "rp:v1:init-context-hash" {
			t.Fatalf("unexpected runtimeProfileHash: %#v", req["runtimeProfileHash"])
		}
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"envSessionId":       "envs-ctx-1",
			"projectId":          "proj-init-context",
			"runtimeProfileHash": "rp:v1:init-context-hash",
			"baseRuntimeDigest":  "sha256:2222222222222222222222222222222222222222222222222222222222222222",
			"status":             "active",
			"activatedAt":        "2026-02-11T08:00:00Z",
		})
	}))
	defer srv.Close()

	contextPayload["controlPlaneUrl"] = srv.URL
	writeManagedEnvContextFile(t, home, contextPayload)

	out, err := Execute([]string{"activate"})
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if !strings.Contains(out, "envSessionId=envs-ctx-1") {
		t.Fatalf("expected env session id in output, got %q", out)
	}
}

func TestExecuteActivateShellHookOutput(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	const (
		projectID          = "proj-shell-hook-1"
		runtimeProfileHash = "rp:v1:hash-shell-hook-1"
		baseRuntimeDigest  = "sha256:3333333333333333333333333333333333333333333333333333333333333333"
		envSessionID       = "envs-shell-hook-1"
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/env-sessions" {
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"envSessionId":       envSessionID,
			"projectId":          projectID,
			"runtimeProfileHash": runtimeProfileHash,
			"baseRuntimeDigest":  baseRuntimeDigest,
			"status":             "active",
			"activatedAt":        "2026-02-11T09:00:00Z",
		})
	}))
	defer srv.Close()

	writeManagedEnvContextFile(t, home, map[string]any{
		"schemaVersion":      "managed-env-context:v1",
		"controlPlaneUrl":    srv.URL,
		"projectId":          projectID,
		"runtimeProfileHash": runtimeProfileHash,
		"baseRuntimeDigest":  baseRuntimeDigest,
		"status":             "initialized",
	})

	out, err := Execute([]string{
		"activate",
		"--control-plane-url", srv.URL,
		"--project-id", projectID,
		"--shell-hook",
	})
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if !strings.Contains(out, "uv() {") {
		t.Fatalf("expected uv shell override, got %q", out)
	}
	if !strings.Contains(out, "pip() {") {
		t.Fatalf("expected pip shell override, got %q", out)
	}
	if !strings.Contains(out, "graphene add \"$@\"") {
		t.Fatalf("expected dependency virtualization routing, got %q", out)
	}
	if !strings.Contains(out, "GRAPHENE_ENV_SESSION_ID") {
		t.Fatalf("expected session env exports in shell hook, got %q", out)
	}
}

func TestExecuteActivateValidationError(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	_, err := Execute([]string{
		"activate",
		"--project-id", "proj-activate-1",
	})
	if err == nil {
		t.Fatalf("expected validation error")
	}
	if !strings.Contains(err.Error(), "current project runtime is not initialized") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestExecuteDeactivateAPIModeUsesStoredContextAndClearsFile(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	contextDir := filepath.Join(home, ".graphene")
	if err := os.MkdirAll(contextDir, 0o700); err != nil {
		t.Fatalf("create context dir failed: %v", err)
	}
	contextPath := filepath.Join(contextDir, managedEnvContextFileName)
	contextPayload := map[string]any{
		"schemaVersion":      "managed-env-context:v1",
		"controlPlaneUrl":    "",
		"projectId":          "proj-activate-1",
		"envSessionId":       "envs-00000001",
		"runtimeProfileHash": "rp:v1:hash-activate",
		"baseRuntimeDigest":  "sha256:1111111111111111111111111111111111111111111111111111111111111111",
		"status":             "active",
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/env-sessions/envs-00000001/deactivate" {
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"envSessionId": "envs-00000001",
			"status":       "deactivated",
		})
	}))
	defer srv.Close()
	contextPayload["controlPlaneUrl"] = srv.URL
	raw, err := json.Marshal(contextPayload)
	if err != nil {
		t.Fatalf("marshal managed env context failed: %v", err)
	}
	if err := os.WriteFile(contextPath, raw, 0o600); err != nil {
		t.Fatalf("write managed env context failed: %v", err)
	}

	out, err := Execute([]string{"deactivate"})
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if !strings.Contains(out, "status=deactivated") {
		t.Fatalf("expected deactivated status in output, got %q", out)
	}
	if _, err := os.Stat(contextPath); !os.IsNotExist(err) {
		t.Fatalf("expected context file to be removed, err=%v", err)
	}
}

func TestExecuteDeactivateValidationErrorMissingContext(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	_, err := Execute([]string{"deactivate"})
	if err == nil {
		t.Fatalf("expected validation error")
	}
	if !strings.Contains(err.Error(), "--env-session-id is required when no active managed env context exists") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestExecuteAddAPIMode(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		expectedDigest := digestString("action=add\npackages=numpy,pandas")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/env-revisions":
			var req map[string]any
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Fatalf("decode request failed: %v", err)
			}
			if req["envSessionId"] != "envs-00000002" {
				t.Fatalf("unexpected envSessionId: %#v", req["envSessionId"])
			}
			if req["dependencyLockDigest"] != expectedDigest {
				t.Fatalf("unexpected dependencyLockDigest: %#v", req["dependencyLockDigest"])
			}
			if req["dependencySpecRef"] != "graphene://managed-env/add?packages=numpy%2Cpandas" {
				t.Fatalf("unexpected dependencySpecRef: %#v", req["dependencySpecRef"])
			}
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"envRevisionId":        "envr-00000002",
				"envSessionId":         "envs-00000002",
				"dependencyLockDigest": expectedDigest,
				"status":               "queued",
				"createdAt":            "2026-02-11T05:10:00Z",
			})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/env-revisions/envr-00000002/build":
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"envRevisionId":        "envr-00000002",
				"envSessionId":         "envs-00000002",
				"dependencyLockDigest": expectedDigest,
				"status":               "ready",
				"createdAt":            "2026-02-11T05:10:00Z",
				"updatedAt":            "2026-02-11T05:10:05Z",
			})
		default:
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
	}))
	defer srv.Close()

	writeManagedEnvContextFile(t, home, map[string]any{
		"schemaVersion":      "managed-env-context:v1",
		"controlPlaneUrl":    srv.URL,
		"projectId":          "proj-activate-1",
		"envSessionId":       "envs-00000002",
		"runtimeProfileHash": "rp:v1:hash-activate",
		"baseRuntimeDigest":  "sha256:1111111111111111111111111111111111111111111111111111111111111111",
		"status":             "active",
	})

	out, err := Execute([]string{"add", "numpy", "pandas"})
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if !strings.Contains(out, "envRevisionId=envr-00000002") {
		t.Fatalf("expected envRevisionId in output, got %q", out)
	}
	if !strings.Contains(out, "status=ready") {
		t.Fatalf("expected ready status in output, got %q", out)
	}

	contextPath := filepath.Join(home, ".graphene", managedEnvContextFileName)
	raw, err := os.ReadFile(contextPath)
	if err != nil {
		t.Fatalf("read managed env context failed: %v", err)
	}
	var stored map[string]any
	if err := json.Unmarshal(raw, &stored); err != nil {
		t.Fatalf("decode managed env context failed: %v", err)
	}
	if stored["latestEnvRevisionId"] != "envr-00000002" {
		t.Fatalf("unexpected latestEnvRevisionId: %#v", stored["latestEnvRevisionId"])
	}
}

func TestExecuteAddValidationError(t *testing.T) {
	_, err := Execute([]string{"add"})
	if err == nil {
		t.Fatalf("expected validation error")
	}
	if !strings.Contains(err.Error(), "add: package arguments are required") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestExecuteSyncAPIMode(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	lockFile := filepath.Join(t.TempDir(), "uv.lock")
	lockContent := "requires-python = \">=3.11\"\npackage = \"torch==2.5.1\"\n"
	if err := os.WriteFile(lockFile, []byte(lockContent), 0o644); err != nil {
		t.Fatalf("write lock file failed: %v", err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		expectedDigest := digestString(lockContent)
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/env-revisions":
			var req map[string]any
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Fatalf("decode request failed: %v", err)
			}
			if req["dependencyLockDigest"] != expectedDigest {
				t.Fatalf("unexpected dependencyLockDigest: %#v", req["dependencyLockDigest"])
			}
			if req["dependencySpecRef"] != "graphene://managed-env/sync?lockFile=uv.lock" {
				t.Fatalf("unexpected dependencySpecRef: %#v", req["dependencySpecRef"])
			}
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"envRevisionId": "envr-00000003",
				"status":        "queued",
				"createdAt":     "2026-02-11T05:11:00Z",
			})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/env-revisions/envr-00000003/build":
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"envRevisionId": "envr-00000003",
				"status":        "ready",
				"updatedAt":     "2026-02-11T05:11:05Z",
			})
		default:
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
	}))
	defer srv.Close()

	writeManagedEnvContextFile(t, home, map[string]any{
		"schemaVersion":      "managed-env-context:v1",
		"controlPlaneUrl":    srv.URL,
		"projectId":          "proj-activate-1",
		"envSessionId":       "envs-00000002",
		"runtimeProfileHash": "rp:v1:hash-activate",
		"baseRuntimeDigest":  "sha256:1111111111111111111111111111111111111111111111111111111111111111",
		"status":             "active",
	})

	out, err := Execute([]string{"sync", "--lock-file", lockFile})
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if !strings.Contains(out, "envRevisionId=envr-00000003") {
		t.Fatalf("expected envRevisionId in output, got %q", out)
	}
	if !strings.Contains(out, "status=ready") {
		t.Fatalf("expected ready status in output, got %q", out)
	}
}

func TestExecuteSyncFallsBackToManagedEnvContextDigestWhenLockFileMissing(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	expectedDigest := "sha256:1111111111111111111111111111111111111111111111111111111111111111"

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/env-revisions":
			var req map[string]any
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Fatalf("decode request failed: %v", err)
			}
			if req["dependencyLockDigest"] != expectedDigest {
				t.Fatalf("unexpected dependencyLockDigest: %#v", req["dependencyLockDigest"])
			}
			if req["dependencySpecRef"] != "graphene://managed-env/sync?source=managed-env-context" {
				t.Fatalf("unexpected dependencySpecRef: %#v", req["dependencySpecRef"])
			}
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"envRevisionId": "envr-00000004",
				"status":        "queued",
				"createdAt":     "2026-02-11T06:01:00Z",
			})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/env-revisions/envr-00000004/build":
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"envRevisionId": "envr-00000004",
				"status":        "ready",
				"updatedAt":     "2026-02-11T06:01:05Z",
			})
		default:
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
	}))
	defer srv.Close()

	writeManagedEnvContextFile(t, home, map[string]any{
		"schemaVersion":              "managed-env-context:v1",
		"controlPlaneUrl":            srv.URL,
		"projectId":                  "proj-activate-1",
		"envSessionId":               "envs-00000002",
		"runtimeProfileHash":         "rp:v1:hash-activate",
		"baseRuntimeDigest":          "sha256:1111111111111111111111111111111111111111111111111111111111111111",
		"latestDependencyLockDigest": expectedDigest,
		"status":                     "active",
	})

	out, err := Execute([]string{"sync", "--lock-file", filepath.Join(t.TempDir(), "missing.lock")})
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if !strings.Contains(out, "envRevisionId=envr-00000004") {
		t.Fatalf("expected envRevisionId in output, got %q", out)
	}
}

func TestExecuteSyncValidationErrorMissingContext(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	lockFile := filepath.Join(t.TempDir(), "uv.lock")
	if err := os.WriteFile(lockFile, []byte("lock"), 0o644); err != nil {
		t.Fatalf("write lock file failed: %v", err)
	}

	_, err := Execute([]string{"sync", "--lock-file", lockFile})
	if err == nil {
		t.Fatalf("expected validation error")
	}
	if !strings.Contains(err.Error(), "active managed env context not found") {
		t.Fatalf("unexpected error: %v", err)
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

func TestExecuteTimelineMockFallback(t *testing.T) {
	out, err := Execute([]string{"timeline"})
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if !strings.Contains(out, "mock") {
		t.Fatalf("expected mock output, got %q", out)
	}
}

func TestExecuteTimelineAPIModeText(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Fatalf("expected GET method, got %s", r.Method)
		}
		if r.URL.Path != "/v1/incidents/timeline" {
			t.Fatalf("unexpected path: %s", r.URL.Path)
		}
		query := r.URL.Query()
		if query.Get("projectId") != "proj-timeline-1" {
			t.Fatalf("unexpected projectId query: %s", query.Get("projectId"))
		}
		if query.Get("requestId") != "req-timeline-1" {
			t.Fatalf("unexpected requestId query: %s", query.Get("requestId"))
		}
		if query.Get("limit") != "2" {
			t.Fatalf("unexpected limit query: %s", query.Get("limit"))
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"projectId": "proj-timeline-1",
			"scope": map[string]any{
				"requestId": "req-timeline-1",
			},
			"events": []map[string]any{
				{
					"eventId":       "timeline-00000001",
					"sequence":      1,
					"projectId":     "proj-timeline-1",
					"correlationId": "req-timeline-1",
					"component":     "data-plane",
					"stage":         "admit",
					"action":        "admit_accepted",
					"severity":      "info",
					"summary":       "request admitted",
					"occurredAt":    "2026-02-08T03:50:00Z",
				},
			},
			"nextCursor": "1",
		})
	}))
	defer srv.Close()

	out, err := Execute([]string{
		"timeline",
		"--control-plane-url", srv.URL,
		"--project-id", "proj-timeline-1",
		"--request-id", "req-timeline-1",
		"--limit", "2",
	})
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if !strings.Contains(out, "graphene timeline: projectId=proj-timeline-1") {
		t.Fatalf("expected project id in output, got %q", out)
	}
	if !strings.Contains(out, "eventId=timeline-00000001") {
		t.Fatalf("expected eventId in output, got %q", out)
	}
	if !strings.Contains(out, "nextCursor=1") {
		t.Fatalf("expected nextCursor in output, got %q", out)
	}
}

func TestExecuteTimelineAPIModeJSON(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"projectId": "proj-timeline-json",
			"scope": map[string]any{
				"deploymentId": "dep-1",
			},
			"events": []map[string]any{},
		})
	}))
	defer srv.Close()

	out, err := Execute([]string{
		"timeline",
		"--control-plane-url", srv.URL,
		"--project-id", "proj-timeline-json",
		"--deployment-id", "dep-1",
		"--format", "json",
	})
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if !strings.Contains(out, "\"projectId\":\"proj-timeline-json\"") {
		t.Fatalf("expected json output, got %q", out)
	}
}

func TestExecuteTimelineValidationError(t *testing.T) {
	_, err := Execute([]string{
		"timeline",
		"--project-id", "proj-timeline",
	})
	if err == nil {
		t.Fatalf("expected validation error")
	}
	if !strings.Contains(err.Error(), "one of --request-id|--run-session-id|--deployment-id|--replay-id is required") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestExecuteTimelineFormatValidationError(t *testing.T) {
	_, err := Execute([]string{
		"timeline",
		"--project-id", "proj-timeline",
		"--request-id", "req-1",
		"--format", "xml",
	})
	if err == nil {
		t.Fatalf("expected format validation error")
	}
	if !strings.Contains(err.Error(), "--format must be one of text|json") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestExecuteTimelineAPIFailure(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"error":"project not found"}`))
	}))
	defer srv.Close()

	_, err := Execute([]string{
		"timeline",
		"--control-plane-url", srv.URL,
		"--project-id", "proj-missing",
		"--request-id", "req-1",
	})
	if err == nil {
		t.Fatalf("expected timeline API failure")
	}
	if !strings.Contains(err.Error(), "status=404") {
		t.Fatalf("unexpected error: %v", err)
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

func TestExecuteInitAPIMode(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/projects":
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
		case r.Method == http.MethodPost && r.URL.Path == "/v1/runtime-profiles":
			var req map[string]any
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Fatalf("decode runtime profile request failed: %v", err)
			}
			if req["orgId"] != "org-cli" {
				t.Fatalf("unexpected runtime profile orgId: %#v", req["orgId"])
			}
			if req["projectId"] != "proj-init-1" {
				t.Fatalf("unexpected runtime profile projectId: %#v", req["projectId"])
			}
			spec, ok := req["spec"].(map[string]any)
			if !ok {
				t.Fatalf("expected spec payload, got %#v", req["spec"])
			}
			if spec["cudaVersion"] != "12.4" {
				t.Fatalf("unexpected cudaVersion: %#v", spec["cudaVersion"])
			}
			if spec["baseImageRef"] != "ghcr.io/graphene/base:cuda12.4" {
				t.Fatalf("unexpected baseImageRef: %#v", spec["baseImageRef"])
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"profileId":   "rp-0001",
				"profileHash": "rp:v1:init-hash",
				"projectId":   "proj-init-1",
				"orgId":       "org-cli",
			})
		default:
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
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
	if strings.Contains(out, "runtimeProfileHash=") {
		t.Fatalf("runtime profile hash must not be user-visible, got %q", out)
	}

	contextPath := filepath.Join(home, ".graphene", managedEnvContextFileName)
	raw, err := os.ReadFile(contextPath)
	if err != nil {
		t.Fatalf("read managed env context failed: %v", err)
	}
	var stored map[string]any
	if err := json.Unmarshal(raw, &stored); err != nil {
		t.Fatalf("decode managed env context failed: %v", err)
	}
	if stored["projectId"] != "proj-init-1" {
		t.Fatalf("unexpected stored projectId: %#v", stored["projectId"])
	}
	if stored["runtimeProfileHash"] != "rp:v1:init-hash" {
		t.Fatalf("unexpected stored runtimeProfileHash: %#v", stored["runtimeProfileHash"])
	}
	if stored["status"] != "initialized" {
		t.Fatalf("unexpected stored status: %#v", stored["status"])
	}
}

func TestExecuteInitValidationError(t *testing.T) {
	_, err := Execute([]string{
		"init",
		"--gpu-count", "0",
	})
	if err == nil {
		t.Fatalf("expected validation error")
	}
	if !strings.Contains(err.Error(), "--gpu-count must be greater than 0") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestExecuteInitDefaultsOrgFromLoginContext(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	writeCredentialsFile(t, home, map[string]any{
		"schemaVersion":   "credentials:v2",
		"authMode":        "oauth_device",
		"controlPlaneUrl": "https://api.graphene.sh",
		"accessToken":     "access-token",
		"refreshToken":    "refresh-token",
		"activeOrgId":     "org-from-login",
	})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/projects":
			var req map[string]any
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Fatalf("decode request failed: %v", err)
			}
			if req["orgId"] != "org-from-login" {
				t.Fatalf("unexpected orgId: %#v", req["orgId"])
			}
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"projectId": "proj-org-from-login",
				"orgId":     "org-from-login",
				"name":      "init-project",
			})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/runtime-profiles":
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"profileId":   "rp-login-org",
				"profileHash": "rp:v1:login-org",
			})
		default:
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
	}))
	defer srv.Close()

	out, err := Execute([]string{
		"init",
		"--control-plane-url", srv.URL,
		"--name", "init-project",
	})
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if !strings.Contains(out, "orgId=org-from-login") {
		t.Fatalf("expected inferred org in output, got %q", out)
	}
}

func TestExecuteInitDefaultsOrgFromLoginUserIdentity(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	writeCredentialsFile(t, home, map[string]any{
		"schemaVersion":   "credentials:v2",
		"authMode":        "oauth_device",
		"controlPlaneUrl": "https://api.graphene.sh",
		"userId":          "usr-owner-42",
		"email":           "owner42@graphene.sh",
	})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/projects":
			var req map[string]any
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Fatalf("decode request failed: %v", err)
			}
			if req["orgId"] != "usr-owner-42" {
				t.Fatalf("unexpected orgId: %#v", req["orgId"])
			}
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"projectId": "proj-org-from-user",
				"orgId":     "usr-owner-42",
				"name":      "init-project",
			})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/runtime-profiles":
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"profileId":   "rp-login-user",
				"profileHash": "rp:v1:login-user",
			})
		default:
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
	}))
	defer srv.Close()

	out, err := Execute([]string{
		"init",
		"--control-plane-url", srv.URL,
		"--name", "init-project",
	})
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if !strings.Contains(out, "orgId=usr-owner-42") {
		t.Fatalf("expected inferred org from user identity, got %q", out)
	}
}

func TestExecuteInitDefaultsProjectNameFromWorkingDirectory(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("GRAPHENE_ORG_ID", "org-env-default")

	workdir := filepath.Join(t.TempDir(), "init-default-project")
	if err := os.MkdirAll(workdir, 0o755); err != nil {
		t.Fatalf("create workdir failed: %v", err)
	}
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd failed: %v", err)
	}
	if err := os.Chdir(workdir); err != nil {
		t.Fatalf("chdir failed: %v", err)
	}
	defer func() { _ = os.Chdir(cwd) }()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/projects":
			var req map[string]any
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Fatalf("decode request failed: %v", err)
			}
			if req["orgId"] != "org-env-default" {
				t.Fatalf("unexpected orgId: %#v", req["orgId"])
			}
			if req["name"] != "init-default-project" {
				t.Fatalf("unexpected name: %#v", req["name"])
			}
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"projectId": "proj-init-default",
				"orgId":     "org-env-default",
				"name":      "init-default-project",
			})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/runtime-profiles":
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"profileId":   "rp-default",
				"profileHash": "rp:v1:default-hash",
			})
		default:
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
	}))
	defer srv.Close()

	out, err := Execute([]string{
		"init",
		"--control-plane-url", srv.URL,
	})
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if !strings.Contains(out, "name=init-default-project") {
		t.Fatalf("expected inferred project name in output, got %q", out)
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
			if req["runManifestId"] != "runm-00000001" {
				t.Fatalf("unexpected run session manifest id: %#v", req["runManifestId"])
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
		"--run-manifest-id", "runm-00000001",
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

func TestExecuteRunAPIModeUsesBearerTokenForDataPlaneRequests(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	writeCredentialsFile(t, home, map[string]any{
		"schemaVersion":         "credentials:v2",
		"authMode":              "oauth_device",
		"accessToken":           "access-token-run-auth",
		"accessTokenExpiresAt":  "2099-01-01T00:00:00Z",
		"refreshToken":          "refresh-token-run-auth",
		"refreshTokenExpiresAt": "2099-01-02T00:00:00Z",
		"controlPlaneUrl":       "https://api.graphene.sh",
	})

	expectBearer := func(r *http.Request) {
		t.Helper()
		if got := strings.TrimSpace(r.Header.Get("Authorization")); got != "Bearer access-token-run-auth" {
			t.Fatalf("expected bearer token header, got %q for %s %s", got, r.Method, r.URL.Path)
		}
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/run-sessions":
			expectBearer(r)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{"sessionId": "run-auth-1"})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/admit":
			expectBearer(r)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusAccepted)
			_ = json.NewEncoder(w).Encode(map[string]any{"queueId": "queue-auth-1"})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/schedule":
			expectBearer(r)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"nodeId":          "node-auth-1",
				"schedulerSource": "remote",
				"schedulerReason": "remote_ok",
			})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/invoke":
			expectBearer(r)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"executionId":     "exec-auth-1",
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
		"--project-id", "proj-auth-run-1",
		"--request-id", "req-auth-run-1",
		"--run-manifest-id", "runm-auth-1",
		"--idempotency-key", "idem-auth-1",
		"--",
		"python",
		"main.py",
	})
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if !strings.Contains(out, "executionId=exec-auth-1") {
		t.Fatalf("expected execution id in output, got %q", out)
	}
}

func TestExecuteRunAPIModeAutoManagedManifest(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	workdir := t.TempDir()
	if err := os.WriteFile(filepath.Join(workdir, "app.py"), []byte("print('graphene managed run')\n"), 0o644); err != nil {
		t.Fatalf("write app.py failed: %v", err)
	}
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd failed: %v", err)
	}
	if err := os.Chdir(workdir); err != nil {
		t.Fatalf("chdir failed: %v", err)
	}
	defer func() { _ = os.Chdir(cwd) }()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		const codeRef = "gs://graphene-builds/code/proj-run-2/bld-run-9.tar.gz"
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/builds/upload-code":
			if r.URL.Query().Get("projectId") != "proj-run-2" {
				t.Fatalf("unexpected upload projectId query: %q", r.URL.RawQuery)
			}
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"buildId": "bld-run-9",
				"codeRef": codeRef,
			})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/code-revisions":
			var req map[string]any
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Fatalf("decode code revision request failed: %v", err)
			}
			if req["projectId"] != "proj-run-2" {
				t.Fatalf("unexpected project id: %#v", req["projectId"])
			}
			if req["sourceArchiveRef"] != codeRef {
				t.Fatalf("unexpected sourceArchiveRef: %#v", req["sourceArchiveRef"])
			}
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"codeRevisionId": "coder-00000009",
			})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/run-manifests":
			var req map[string]any
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Fatalf("decode run manifest request failed: %v", err)
			}
			if req["envRevisionId"] != "envr-00000021" {
				t.Fatalf("unexpected env revision id: %#v", req["envRevisionId"])
			}
			if req["codeRevisionId"] != "coder-00000009" {
				t.Fatalf("unexpected code revision id: %#v", req["codeRevisionId"])
			}
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"runManifestId": "runm-00000009",
			})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/run-sessions":
			var req map[string]any
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Fatalf("decode run session request failed: %v", err)
			}
			if req["runManifestId"] != "runm-00000009" {
				t.Fatalf("unexpected run manifest id: %#v", req["runManifestId"])
			}
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"sessionId": "run-00000009",
			})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/admit":
			w.WriteHeader(http.StatusAccepted)
			_ = json.NewEncoder(w).Encode(map[string]any{"queueId": "queue-run-9"})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/schedule":
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"nodeId":          "node-run-9",
				"schedulerSource": "remote",
				"schedulerReason": "remote_ok",
			})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/invoke":
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"executionId":     "exec-run-9",
				"state":           "completed",
				"executionSource": "remote",
				"executionReason": "remote_ok",
			})
		default:
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
	}))
	defer srv.Close()

	writeManagedEnvContextFile(t, home, map[string]any{
		"schemaVersion":       "managed-env-context:v1",
		"controlPlaneUrl":     srv.URL,
		"projectId":           "proj-run-2",
		"envSessionId":        "envs-00000021",
		"runtimeProfileHash":  "rp:v1:hash-run-2",
		"baseRuntimeDigest":   "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
		"status":              "active",
		"latestEnvRevisionId": "envr-00000021",
	})

	out, err := Execute([]string{
		"run",
		"--control-plane-url", srv.URL,
		"--data-plane-url", srv.URL,
		"--project-id", "proj-run-2",
		"--request-id", "req-run-2",
		"--",
		"python",
		"app.py",
	})
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if !strings.Contains(out, "runSessionId=run-00000009") {
		t.Fatalf("expected run session id in output, got %q", out)
	}
	if !strings.Contains(out, "executionId=exec-run-9") {
		t.Fatalf("expected execution id in output, got %q", out)
	}

	contextPath := filepath.Join(home, ".graphene", managedEnvContextFileName)
	raw, err := os.ReadFile(contextPath)
	if err != nil {
		t.Fatalf("read managed env context failed: %v", err)
	}
	var stored map[string]any
	if err := json.Unmarshal(raw, &stored); err != nil {
		t.Fatalf("decode managed env context failed: %v", err)
	}
	if stored["latestCodeRevisionId"] != "coder-00000009" {
		t.Fatalf("unexpected latestCodeRevisionId: %#v", stored["latestCodeRevisionId"])
	}
	if stored["latestRunManifestId"] != "runm-00000009" {
		t.Fatalf("unexpected latestRunManifestId: %#v", stored["latestRunManifestId"])
	}
}

func TestExecuteRunValidationError(t *testing.T) {
	t.Setenv("HOME", t.TempDir())

	_, err := Execute([]string{
		"run",
		"--",
		"python",
		"app.py",
	})
	if err == nil {
		t.Fatalf("expected validation error")
	}
	if !strings.Contains(err.Error(), "--project-id is required") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestExecuteRunUsesContextDataPlaneURL(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	workdir := t.TempDir()
	if err := os.WriteFile(filepath.Join(workdir, "app.py"), []byte("print('context data-plane')\n"), 0o644); err != nil {
		t.Fatalf("write app.py failed: %v", err)
	}
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd failed: %v", err)
	}
	if err := os.Chdir(workdir); err != nil {
		t.Fatalf("chdir failed: %v", err)
	}
	defer func() { _ = os.Chdir(cwd) }()

	cp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		const codeRef = "gs://graphene-builds/code/proj-context-dp/bld-dpctx-1.tar.gz"
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/builds/upload-code":
			if r.URL.Query().Get("projectId") != "proj-context-dp" {
				t.Fatalf("unexpected upload projectId query: %q", r.URL.RawQuery)
			}
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(map[string]any{"buildId": "bld-dpctx-1", "codeRef": codeRef})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/code-revisions":
			var req map[string]any
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Fatalf("decode code revision request failed: %v", err)
			}
			if req["sourceArchiveRef"] != codeRef {
				t.Fatalf("unexpected sourceArchiveRef: %#v", req["sourceArchiveRef"])
			}
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{"codeRevisionId": "coder-dpctx-1"})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/run-manifests":
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{"runManifestId": "runm-dpctx-1"})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/run-sessions":
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{"sessionId": "run-dpctx-1"})
		default:
			t.Fatalf("unexpected control-plane request: %s %s", r.Method, r.URL.Path)
		}
	}))
	defer cp.Close()

	dp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/admit":
			w.WriteHeader(http.StatusAccepted)
			_ = json.NewEncoder(w).Encode(map[string]any{"queueId": "queue-dpctx-1"})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/schedule":
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"nodeId":          "node-dpctx-1",
				"schedulerSource": "remote",
				"schedulerReason": "remote_ok",
			})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/invoke":
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"executionId":     "exec-dpctx-1",
				"state":           "completed",
				"executionSource": "remote",
				"executionReason": "remote_ok",
			})
		default:
			t.Fatalf("unexpected data-plane request: %s %s", r.Method, r.URL.Path)
		}
	}))
	defer dp.Close()

	writeManagedEnvContextFile(t, home, map[string]any{
		"schemaVersion":       "managed-env-context:v1",
		"controlPlaneUrl":     cp.URL,
		"dataPlaneUrl":        dp.URL,
		"projectId":           "proj-context-dp",
		"envSessionId":        "envs-context-dp",
		"runtimeProfileHash":  "rp:v1:hash-context-dp",
		"baseRuntimeDigest":   "sha256:4444444444444444444444444444444444444444444444444444444444444444",
		"status":              "active",
		"latestEnvRevisionId": "envr-context-dp",
	})

	out, err := Execute([]string{
		"run",
		"--",
		"python",
		"app.py",
	})
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if !strings.Contains(out, "executionId=exec-dpctx-1") {
		t.Fatalf("expected execution id in output, got %q", out)
	}
}

func TestInferDataPlaneURLFromControlPlane(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{
			name:  "public api host",
			input: "https://api.graphene.sh",
			want:  "https://api.graphene.sh",
		},
		{
			name:  "local forwarded port",
			input: "http://127.0.0.1:28080",
			want:  "http://127.0.0.1:28081",
		},
		{
			name:  "standard tls port kept",
			input: "https://api.graphene.sh:443",
			want:  "https://api.graphene.sh:443",
		},
		{
			name:  "invalid url",
			input: "not-a-url",
			want:  "",
		},
	}

	for _, tc := range tests {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			got := inferDataPlaneURLFromControlPlane(tc.input)
			if got != tc.want {
				t.Fatalf("unexpected inferred data plane URL: got=%q want=%q", got, tc.want)
			}
		})
	}
}

func TestResolveDataPlaneURLPrecedence(t *testing.T) {
	t.Setenv("GRAPHENE_DATA_PLANE_URL", "http://env-data-plane:19081")

	got := resolveDataPlaneURL("http://flag-data-plane:28081", "http://context-data-plane:18081", "http://127.0.0.1:28080")
	if got != "http://flag-data-plane:28081" {
		t.Fatalf("expected explicit data plane URL to win, got %q", got)
	}

	got = resolveDataPlaneURL("", "http://context-data-plane:18081", "http://127.0.0.1:28080")
	if got != "http://context-data-plane:18081" {
		t.Fatalf("expected context data plane URL to win, got %q", got)
	}

	t.Setenv("GRAPHENE_DATA_PLANE_URL", "")
	got = resolveDataPlaneURL("", "", "http://127.0.0.1:28080")
	if got != "http://127.0.0.1:28081" {
		t.Fatalf("expected inferred data plane URL, got %q", got)
	}
}

func TestExecuteRunUsesContextProjectAndAutoRequestID(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	workdir := t.TempDir()
	if err := os.WriteFile(filepath.Join(workdir, "app.py"), []byte("print('context run')\n"), 0o644); err != nil {
		t.Fatalf("write app.py failed: %v", err)
	}
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd failed: %v", err)
	}
	if err := os.Chdir(workdir); err != nil {
		t.Fatalf("chdir failed: %v", err)
	}
	defer func() { _ = os.Chdir(cwd) }()

	writeManagedEnvContextFile(t, home, map[string]any{
		"schemaVersion":       "managed-env-context:v1",
		"controlPlaneUrl":     "http://example.invalid",
		"projectId":           "proj-context-run",
		"envSessionId":        "envs-00000031",
		"runtimeProfileHash":  "rp:v1:hash-context-run",
		"baseRuntimeDigest":   "sha256:3333333333333333333333333333333333333333333333333333333333333333",
		"status":              "active",
		"latestEnvRevisionId": "envr-00000031",
	})

	var runSessionRequestID string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		const codeRef = "gs://graphene-builds/code/proj-context-run/bld-ctx-1.tar.gz"
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/v1/builds/upload-code":
			if r.URL.Query().Get("projectId") != "proj-context-run" {
				t.Fatalf("unexpected upload projectId query: %q", r.URL.RawQuery)
			}
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(map[string]any{"buildId": "bld-ctx-1", "codeRef": codeRef})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/code-revisions":
			var req map[string]any
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Fatalf("decode code revision request failed: %v", err)
			}
			if req["sourceArchiveRef"] != codeRef {
				t.Fatalf("unexpected sourceArchiveRef: %#v", req["sourceArchiveRef"])
			}
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{"codeRevisionId": "coder-ctx-1"})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/run-manifests":
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{"runManifestId": "runm-ctx-1"})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/run-sessions":
			var req map[string]any
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Fatalf("decode run session request failed: %v", err)
			}
			if req["projectId"] != "proj-context-run" {
				t.Fatalf("unexpected project id: %#v", req["projectId"])
			}
			requestID, _ := req["requestId"].(string)
			runSessionRequestID = requestID
			if !strings.HasPrefix(requestID, "req-") {
				t.Fatalf("expected generated request id prefix req-, got %q", requestID)
			}
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{"sessionId": "run-ctx-1"})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/admit":
			var req map[string]any
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Fatalf("decode admit request failed: %v", err)
			}
			if req["projectId"] != "proj-context-run" {
				t.Fatalf("unexpected admit project id: %#v", req["projectId"])
			}
			if req["requestId"] != runSessionRequestID {
				t.Fatalf("admit request id mismatch: %#v != %q", req["requestId"], runSessionRequestID)
			}
			w.WriteHeader(http.StatusAccepted)
			_ = json.NewEncoder(w).Encode(map[string]any{"queueId": "queue-ctx-1"})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/schedule":
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"nodeId":          "node-ctx-1",
				"schedulerSource": "remote",
				"schedulerReason": "remote_ok",
			})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/invoke":
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"executionId":     "exec-ctx-1",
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
		"--",
		"python",
		"app.py",
	})
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if !strings.Contains(out, "executionId=exec-ctx-1") {
		t.Fatalf("expected execution id in output, got %q", out)
	}
}

func TestExecuteRunValidationErrorMissingRunManifestID(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	_, err := Execute([]string{
		"run",
		"--project-id", "proj-run-1",
		"--request-id", "req-run-1",
		"--",
		"python",
		"app.py",
	})
	if err == nil {
		t.Fatalf("expected validation error")
	}
	if !strings.Contains(err.Error(), "managed env context is unavailable") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestExecuteRunValidationErrorMissingCommand(t *testing.T) {
	_, err := Execute([]string{
		"run",
		"--project-id", "proj-run-1",
		"--request-id", "req-run-1",
		"--run-manifest-id", "runm-00000001",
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
		"--run-manifest-id", "runm-00000001",
		"--",
		"python",
		"app.py",
	})
	if err == nil {
		t.Fatalf("expected run session API failure")
	}
	if !strings.Contains(err.Error(), "run session request failed: request failed status=503") {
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
		case r.Method == http.MethodPost && r.URL.Path == "/v1/dev-sessions":
			var req map[string]any
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Fatalf("decode dev session request failed: %v", err)
			}
			if req["projectId"] != "proj-dev-1" {
				t.Fatalf("unexpected project id: %#v", req["projectId"])
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"sessionId": "dev-0001",
				"projectId": "proj-dev-1",
				"status":    "running",
				"podName":   "dev-pod-dev-0001",
				"syncPort":  8873,
			})
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/execute"):
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"sessionId": "dev-0001",
				"exitCode":  0,
				"output":    "hello world",
			})
		default:
			t.Fatalf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
	}))
	defer srv.Close()

	out, err := Execute([]string{
		"dev",
		"--worker-runtime-url", srv.URL,
		"--project-id", "proj-dev-1",
		"python", "main.py",
	})
	if err != nil {
		t.Fatalf("expected no error, got %v", err)
	}
	if !strings.Contains(out, "sessionId=dev-0001") {
		t.Fatalf("expected session id in output, got %q", out)
	}
	if !strings.Contains(out, "status=running") {
		t.Fatalf("expected status in output, got %q", out)
	}
}

func TestExecuteDevValidationError(t *testing.T) {
	_, err := Execute([]string{
		"dev",
		"--volume-id", "vol-1",
	})
	if err == nil {
		t.Fatalf("expected validation error")
	}
	if !strings.Contains(err.Error(), "--project-id is required") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestExecuteDevScheduleAPIFailure(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`{"error":"worker unavailable"}`))
	}))
	defer srv.Close()

	_, err := Execute([]string{
		"dev",
		"--worker-runtime-url", srv.URL,
		"--project-id", "proj-dev-1",
		"python", "main.py",
	})
	if err == nil {
		t.Fatalf("expected dev session creation failure")
	}
	if !strings.Contains(err.Error(), "create session failed status=500") {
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
	if !strings.Contains(err.Error(), "one of --build, --code-only, --artifact-id, or --artifact-digest is required") {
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

func writeManagedEnvContextFile(t *testing.T, home string, payload map[string]any) {
	t.Helper()
	configDir := filepath.Join(home, ".graphene")
	if err := os.MkdirAll(configDir, 0o700); err != nil {
		t.Fatalf("create managed env config dir failed: %v", err)
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal managed env context payload failed: %v", err)
	}
	if err := os.WriteFile(filepath.Join(configDir, managedEnvContextFileName), raw, 0o600); err != nil {
		t.Fatalf("write managed env context file failed: %v", err)
	}
}

func writeCredentialsFile(t *testing.T, home string, payload map[string]any) {
	t.Helper()
	configDir := filepath.Join(home, ".graphene")
	if err := os.MkdirAll(configDir, 0o700); err != nil {
		t.Fatalf("create credentials config dir failed: %v", err)
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal credentials payload failed: %v", err)
	}
	if err := os.WriteFile(filepath.Join(configDir, "credentials.json"), raw, 0o600); err != nil {
		t.Fatalf("write credentials file failed: %v", err)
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
