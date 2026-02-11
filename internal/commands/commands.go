package commands

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/graphene-sh/graphene/pkg/dockerparse"
)

const defaultControlPlaneURL = "https://api.graphene.sh"
const defaultDataPlaneURL = "https://api.graphene.sh"
const defaultWorkerRuntimeURL = "http://127.0.0.1:18082"
const defaultReplayServiceURL = "http://127.0.0.1:19083"
const defaultMigrationGeneratedAt = "2026-01-01T00:00:00Z"
const managedEnvContextFileName = "managed_env_context.json"
const defaultInitGPUClass = "A10G"
const defaultInitGPUCount = 1
const defaultInitCUDAVersion = "12.4"
const defaultInitFramework = "pytorch"
const defaultInitFrameworkVersion = "2.5.1"
const defaultInitPythonVersion = "3.11"
const defaultInitOSDistro = "ubuntu"
const defaultInitOSVersion = "22.04"
const defaultInitEntrypoint = "app.main:app"
const defaultInitDependencyLockDigest = "sha256:managed-env-empty-lock"

var supported = map[string]string{
	"init":       "graphene init: initialized project config (mock)",
	"activate":   "graphene activate: activated managed env context (mock)",
	"deactivate": "graphene deactivate: deactivated managed env context (mock)",
	"add":        "graphene add: queued managed dependency revision (mock)",
	"sync":       "graphene sync: queued managed dependency sync revision (mock)",
	"run":        "graphene run: started remote run flow (mock)",
	"dev":        "graphene dev: internal validation flow (mock)",
	"timeline":   "graphene timeline: fetched incident timeline events (mock)",
	"history":    "graphene history: fetched deployment audit events (mock)",
	"rollback":   "graphene rollback: rolled back deployment (mock)",
	"migration":  "graphene migration: imported legacy service (mock)",
}

var httpClient = &http.Client{Timeout: 3 * time.Second}
var execHttpClient = &http.Client{Timeout: 600 * time.Second}

func Execute(args []string) (string, error) {
	if len(args) == 0 {
		return Usage(), errors.New("command is required")
	}

	cmd := strings.TrimSpace(args[0])
	if cmd == "" {
		return Usage(), errors.New("command is required")
	}

	switch cmd {
	case "init":
		return executeInit(args[1:])
	case "activate":
		return executeActivate(args[1:])
	case "deactivate":
		return executeDeactivate(args[1:])
	case "add":
		return executeAdd(args[1:])
	case "sync":
		return executeSync(args[1:])
	case "login":
		return executeLogin(args[1:])
	case "whoami":
		return executeWhoami(args[1:])
	case "org":
		return executeOrg(args[1:])
	case "project":
		return executeProject(args[1:])
	case "run":
		return executeRun(args[1:])
	case "dev":
		return executeDev(args[1:])
	case "timeline":
		return executeTimeline(args[1:])
	case "history":
		return executeHistory(args[1:])
	case "preview":
		return executePreview(args[1:])
	case "deploy":
		return executeDeploy(args[1:])
	case "status":
		return executeStatus(args[1:])
	case "logs":
		return executeLogs(args[1:])
	case "rollback":
		return executeRollback(args[1:])
	case "replay":
		return executeReplay(args[1:])
	case "migration":
		return executeMigration(args[1:])
	case "volume":
		return executeVolume(args[1:])
	}

	out, ok := supported[cmd]
	if !ok {
		return Usage(), fmt.Errorf("unsupported command %q", cmd)
	}
	return out, nil
}

func Usage() string {
	return "usage: graphene <login|whoami|org|project|init|activate|deactivate|add|sync|run|dev|deploy|status|logs|timeline|history|preview|rollback|replay|migration|volume>"
}

type deployOptions struct {
	ControlPlaneURL    string
	ProjectID          string
	DeploymentID       string
	Environment        string
	ArtifactID         string
	ArtifactDigest     string
	RuntimeProfileHash string
	Build              bool
	CodeOnly           bool
	Dockerfile         string
	Port               int32
	ContextDir         string
}

type initOptions struct {
	ControlPlaneURL   string
	OrgID             string
	Name              string
	GPUClass          string
	GPUCount          int
	CUDAVersion       string
	Framework         string
	FrameworkVersion  string
	PythonVersion     string
	BaseImageRef      string
	OSDistro          string
	OSVersion         string
	Entrypoint        string
	BaseRuntimeDigest string
}

type createProjectRequest struct {
	OrgID string `json:"orgId"`
	Name  string `json:"name"`
}

type projectResponse struct {
	ProjectID string `json:"projectId"`
	OrgID     string `json:"orgId"`
	Name      string `json:"name"`
}

type createRuntimeProfileRequest struct {
	OrgID     string                    `json:"orgId"`
	ProjectID string                    `json:"projectId"`
	Spec      runtimeProfileSpecRequest `json:"spec"`
}

type runtimeProfileSpecRequest struct {
	GPUClass           string            `json:"gpuClass"`
	GPUCount           int               `json:"gpuCount"`
	CUDAVersion        string            `json:"cudaVersion"`
	Framework          string            `json:"framework"`
	FrameworkVersion   string            `json:"frameworkVersion"`
	PythonVersion      string            `json:"pythonVersion"`
	BaseImageRef       string            `json:"baseImageRef"`
	OSDistro           string            `json:"osDistro"`
	OSVersion          string            `json:"osVersion"`
	EnvVars            map[string]string `json:"envVars"`
	DependencyLockHash string            `json:"dependencyLockDigest"`
	Entrypoint         string            `json:"entrypoint"`
	CommandArgs        []string          `json:"commandArgs"`
	DeterministicFlags []string          `json:"deterministicFlags"`
}

type runtimeProfileResponse struct {
	ProfileID   string `json:"profileId"`
	OrgID       string `json:"orgId"`
	ProjectID   string `json:"projectId"`
	ProfileHash string `json:"profileHash"`
}

type invokeOptions struct {
	DataPlaneURL   string
	ProjectID      string
	RequestID      string
	IdempotencyKey string
	Input          string
	ImageURI       string
	RunSessionID   string
	RunCommand     []string
	RunCommandLine string
	VolumeID       string
}

type runOptions struct {
	ControlPlaneURL string
	DataPlaneURL    string
	ProjectID       string
	RequestID       string
	RunManifestID   string
	IdempotencyKey  string
	Dockerfile      string
	VolumeID        string
	LegacyImageMode bool
	NoBuild         bool
	Command         []string
}

type credentialsFile struct {
	SchemaVersion         string `json:"schemaVersion,omitempty"`
	AuthMode              string `json:"authMode,omitempty"`
	APIKey                string `json:"apiKey,omitempty"`
	ControlPlaneURL       string `json:"controlPlaneUrl,omitempty"`
	AccessToken           string `json:"accessToken,omitempty"`
	AccessTokenExpiresAt  string `json:"accessTokenExpiresAt,omitempty"`
	RefreshToken          string `json:"refreshToken,omitempty"`
	RefreshTokenExpiresAt string `json:"refreshTokenExpiresAt,omitempty"`
	SessionID             string `json:"sessionId,omitempty"`
	UserID                string `json:"userId,omitempty"`
	Email                 string `json:"email,omitempty"`
	ActiveOrgID           string `json:"activeOrgId,omitempty"`
	ActiveProjectID       string `json:"activeProjectId,omitempty"`
}

type authDeviceStartResponse struct {
	SchemaVersion        string `json:"schemaVersion"`
	ResponseType         string `json:"responseType"`
	DeviceCode           string `json:"deviceCode"`
	UserCode             string `json:"userCode"`
	VerificationURI      string `json:"verificationUri"`
	VerificationComplete string `json:"verificationUriComplete"`
	ExpiresInSeconds     int    `json:"expiresInSeconds"`
	PollIntervalSeconds  int    `json:"pollIntervalSeconds"`
}

type authDevicePollResponse struct {
	SchemaVersion    string           `json:"schemaVersion"`
	ResponseType     string           `json:"responseType"`
	OAuthErrorCode   string           `json:"oauthErrorCode,omitempty"`
	ErrorDescription string           `json:"errorDescription,omitempty"`
	RetryAfter       int              `json:"retryAfterSeconds,omitempty"`
	Session          authSessionEntry `json:"session,omitempty"`
}

type authSessionEntry struct {
	SchemaVersion         string   `json:"schemaVersion"`
	SessionID             string   `json:"sessionId"`
	UserID                string   `json:"userId"`
	Email                 string   `json:"email"`
	DisplayName           string   `json:"displayName,omitempty"`
	TokenType             string   `json:"tokenType"`
	AccessToken           string   `json:"accessToken"`
	AccessTokenExpiresAt  string   `json:"accessTokenExpiresAt"`
	RefreshToken          string   `json:"refreshToken"`
	RefreshTokenExpiresAt string   `json:"refreshTokenExpiresAt"`
	Scopes                []string `json:"scopes"`
	ActiveOrgID           string   `json:"activeOrgId"`
	ActiveProjectID       string   `json:"activeProjectId,omitempty"`
}

type identityContextResponse struct {
	SchemaVersion   string `json:"schemaVersion"`
	ActiveOrgID     string `json:"activeOrgId"`
	ActiveProjectID string `json:"activeProjectId,omitempty"`
	User            struct {
		UserID      string `json:"userId"`
		Email       string `json:"email"`
		DisplayName string `json:"displayName,omitempty"`
	} `json:"user"`
	Session struct {
		SessionID string   `json:"sessionId"`
		ExpiresAt string   `json:"expiresAt"`
		Scopes    []string `json:"scopes"`
	} `json:"session"`
}

type runStatusOptions struct {
	ControlPlaneURL string
	SessionID       string
}

type activateOptions struct {
	ControlPlaneURL    string
	DataPlaneURL       string
	ProjectID          string
	RuntimeProfileHash string
	BaseRuntimeDigest  string
	EmitShellHook      bool
}

type deactivateOptions struct {
	ControlPlaneURL string
	EnvSessionID    string
}

type addOptions struct {
	ControlPlaneURL   string
	EnvSessionID      string
	DependencySpecRef string
	Packages          []string
}

type syncOptions struct {
	ControlPlaneURL   string
	EnvSessionID      string
	DependencySpecRef string
	LockFile          string
}

type admitRequest struct {
	RequestID      string `json:"requestId"`
	ProjectID      string `json:"projectId"`
	IdempotencyKey string `json:"idempotencyKey,omitempty"`
}

type admitResponse struct {
	QueueID string `json:"queueId"`
}

type scheduleRequest struct {
	QueueID string `json:"queueId"`
}

type scheduleResponse struct {
	NodeID          string `json:"nodeId"`
	SchedulerSource string `json:"schedulerSource"`
	SchedulerReason string `json:"schedulerReason"`
}

type invokeRequest struct {
	QueueID string         `json:"queueId"`
	Payload map[string]any `json:"payload"`
}

type invokeResponse struct {
	ExecutionID     string `json:"executionId"`
	State           string `json:"state"`
	Output          string `json:"output"`
	ExecutionSource string `json:"executionSource"`
	ExecutionReason string `json:"executionReason"`
}

type createRunSessionRequest struct {
	ProjectID     string   `json:"projectId"`
	RequestID     string   `json:"requestId"`
	RunManifestID string   `json:"runManifestId"`
	Command       []string `json:"command,omitempty"`
}

type runSessionResponse struct {
	SessionID          string   `json:"sessionId"`
	ProjectID          string   `json:"projectId,omitempty"`
	RequestID          string   `json:"requestId,omitempty"`
	RunManifestID      string   `json:"runManifestId,omitempty"`
	RuntimeProfileHash string   `json:"runtimeProfileHash,omitempty"`
	BaseRuntimeDigest  string   `json:"baseRuntimeDigest,omitempty"`
	EnvSessionID       string   `json:"envSessionId,omitempty"`
	EnvRevisionID      string   `json:"envRevisionId,omitempty"`
	CodeRevisionID     string   `json:"codeRevisionId,omitempty"`
	Command            []string `json:"command,omitempty"`
	CommandLine        string   `json:"commandLine,omitempty"`
	Status             string   `json:"status,omitempty"`
	CreatedAt          string   `json:"createdAt,omitempty"`
}

type createEnvSessionRequest struct {
	ProjectID          string `json:"projectId"`
	RuntimeProfileHash string `json:"runtimeProfileHash"`
	BaseRuntimeDigest  string `json:"baseRuntimeDigest"`
}

type managedEnvSessionResponse struct {
	EnvSessionID       string `json:"envSessionId"`
	ProjectID          string `json:"projectId,omitempty"`
	RuntimeProfileHash string `json:"runtimeProfileHash,omitempty"`
	BaseRuntimeDigest  string `json:"baseRuntimeDigest,omitempty"`
	Status             string `json:"status,omitempty"`
	CreatedAt          string `json:"createdAt,omitempty"`
	ActivatedAt        string `json:"activatedAt,omitempty"`
	DeactivatedAt      string `json:"deactivatedAt,omitempty"`
}

type managedEnvContext struct {
	SchemaVersion      string `json:"schemaVersion"`
	ControlPlaneURL    string `json:"controlPlaneUrl"`
	DataPlaneURL       string `json:"dataPlaneUrl,omitempty"`
	ProjectID          string `json:"projectId"`
	EnvSessionID       string `json:"envSessionId"`
	RuntimeProfileHash string `json:"runtimeProfileHash"`
	BaseRuntimeDigest  string `json:"baseRuntimeDigest"`
	Status             string `json:"status"`
	ActivatedAt        string `json:"activatedAt"`
	LatestEnvRevision  string `json:"latestEnvRevisionId,omitempty"`
	LatestCodeRevision string `json:"latestCodeRevisionId,omitempty"`
	LatestRunManifest  string `json:"latestRunManifestId,omitempty"`
	LatestLockDigest   string `json:"latestDependencyLockDigest,omitempty"`
	UpdatedAt          string `json:"updatedAt,omitempty"`
}

type createEnvRevisionRequest struct {
	EnvSessionID         string `json:"envSessionId"`
	DependencyLockDigest string `json:"dependencyLockDigest"`
	DependencySpecRef    string `json:"dependencySpecRef"`
}

type managedEnvRevisionResponse struct {
	EnvRevisionID         string   `json:"envRevisionId"`
	EnvSessionID          string   `json:"envSessionId,omitempty"`
	DependencyLockDigest  string   `json:"dependencyLockDigest,omitempty"`
	DependencySpecRef     string   `json:"dependencySpecRef,omitempty"`
	DependencyLayerDigest []string `json:"dependencyLayerDigests,omitempty"`
	Status                string   `json:"status,omitempty"`
	BuildJobID            string   `json:"buildJobId,omitempty"`
	FailureReason         string   `json:"failureReason,omitempty"`
	CreatedAt             string   `json:"createdAt,omitempty"`
	UpdatedAt             string   `json:"updatedAt,omitempty"`
}

type createCodeRevisionRequest struct {
	ProjectID        string   `json:"projectId"`
	SourceDigest     string   `json:"sourceDigest"`
	SourceArchiveRef string   `json:"sourceArchiveRef"`
	ChangedPaths     []string `json:"changedPaths,omitempty"`
}

type managedCodeRevisionResponse struct {
	CodeRevisionID   string   `json:"codeRevisionId"`
	ProjectID        string   `json:"projectId,omitempty"`
	SourceDigest     string   `json:"sourceDigest,omitempty"`
	SourceArchiveRef string   `json:"sourceArchiveRef,omitempty"`
	ChangedPaths     []string `json:"changedPaths,omitempty"`
	CreatedAt        string   `json:"createdAt,omitempty"`
}

type createRunManifestRequest struct {
	ProjectID         string   `json:"projectId"`
	BaseRuntimeDigest string   `json:"baseRuntimeDigest"`
	EnvRevisionID     string   `json:"envRevisionId"`
	CodeRevisionID    string   `json:"codeRevisionId"`
	Command           []string `json:"command"`
}

type managedRunManifestResponse struct {
	RunManifestID      string   `json:"runManifestId"`
	ProjectID          string   `json:"projectId,omitempty"`
	BaseRuntimeDigest  string   `json:"baseRuntimeDigest,omitempty"`
	RuntimeProfileHash string   `json:"runtimeProfileHash,omitempty"`
	EnvSessionID       string   `json:"envSessionId,omitempty"`
	EnvRevisionID      string   `json:"envRevisionId,omitempty"`
	CodeRevisionID     string   `json:"codeRevisionId,omitempty"`
	Command            []string `json:"command,omitempty"`
	CommandLine        string   `json:"commandLine,omitempty"`
	CreatedAt          string   `json:"createdAt,omitempty"`
}

type createDeploymentRequest struct {
	ProjectID          string `json:"projectId"`
	ArtifactID         string `json:"artifactId,omitempty"`
	Environment        string `json:"environment"`
	ArtifactDigest     string `json:"artifactDigest"`
	RuntimeProfileHash string `json:"runtimeProfileHash"`
	ImageURI           string `json:"imageUri,omitempty"`
	Port               int32  `json:"port,omitempty"`
}

type deploymentResponse struct {
	ArtifactID               string `json:"artifactId"`
	DeploymentID             string `json:"deploymentId"`
	Environment              string `json:"environment"`
	Status                   string `json:"status"`
	RollbackTargetDeployment string `json:"rollbackTargetDeploymentId"`
	ImageURI                 string `json:"imageUri,omitempty"`
	URL                      string `json:"url,omitempty"`
}

type deploymentStatusResponse struct {
	DeploymentID string `json:"deploymentId"`
	ProjectID    string `json:"projectId"`
	Environment  string `json:"environment"`
	Status       string `json:"status"`
	ImageURI     string `json:"imageUri,omitempty"`
	URL          string `json:"url,omitempty"`
	Version      int    `json:"version,omitempty"`
}

type logsResponse struct {
	Logs string `json:"logs"`
}

type rollbackOptions struct {
	ControlPlaneURL string
	DeploymentID    string
}

type historyOptions struct {
	ControlPlaneURL string
	ProjectID       string
	Format          string
}

type timelineOptions struct {
	ControlPlaneURL string
	ProjectID       string
	RequestID       string
	RunSessionID    string
	DeploymentID    string
	ReplayID        string
	Cursor          string
	Limit           int
	Format          string
}

type replayOptions struct {
	ReplayServiceURL string
	EnvelopeID       string
}

type migrationOptions struct {
	ControlPlaneURL  string
	WorkerRuntimeURL string
	LegacyConfigPath string
	ProjectID        string
	Format           string
	GeneratedAt      string
}

type runReplayRequest struct {
	EnvelopeID string `json:"envelopeId"`
}

type runReplayResponse struct {
	ReplayID string `json:"replayId"`
}

type replayReportResponse struct {
	ReplayID            string                 `json:"replayId"`
	Outcome             string                 `json:"outcome"`
	StageTimingDiff     replayStageTimingDiff  `json:"stageTimingDiff"`
	EnvironmentDiff     map[string]any         `json:"environmentDiff"`
	RootCauseCandidates []replayCauseCandidate `json:"rootCauseCandidates"`
}

type replayStageTimingDiff struct {
	T5Ms float64 `json:"t5Ms"`
}

type replayCauseCandidate struct {
	Title      string  `json:"title"`
	Confidence float64 `json:"confidence"`
}

type deploymentAuditListResponse struct {
	ProjectID string                 `json:"projectId"`
	Events    []deploymentAuditEvent `json:"events"`
}

type deploymentAuditEvent struct {
	EventID                    string `json:"eventId"`
	Sequence                   int    `json:"sequence"`
	ProjectID                  string `json:"projectId"`
	DeploymentID               string `json:"deploymentId"`
	Action                     string `json:"action"`
	Environment                string `json:"environment"`
	ArtifactDigest             string `json:"artifactDigest"`
	RuntimeProfileHash         string `json:"runtimeProfileHash"`
	RollbackTargetDeploymentID string `json:"rollbackTargetDeploymentId,omitempty"`
	Source                     string `json:"source"`
	ActorType                  string `json:"actorType"`
	OccurredAt                 string `json:"occurredAt"`
}

type incidentTimelineListResponse struct {
	ProjectID  string                          `json:"projectId"`
	Scope      map[string]string               `json:"scope"`
	Events     []incidentTimelineEventResponse `json:"events"`
	NextCursor string                          `json:"nextCursor,omitempty"`
}

type incidentTimelineEventResponse struct {
	EventID       string `json:"eventId"`
	Sequence      int    `json:"sequence"`
	ProjectID     string `json:"projectId"`
	CorrelationID string `json:"correlationId"`
	Component     string `json:"component"`
	Stage         string `json:"stage"`
	Action        string `json:"action"`
	Severity      string `json:"severity"`
	Summary       string `json:"summary"`
	OccurredAt    string `json:"occurredAt"`
	RequestID     string `json:"requestId,omitempty"`
	RunSessionID  string `json:"runSessionId,omitempty"`
	DeploymentID  string `json:"deploymentId,omitempty"`
	ReplayID      string `json:"replayId,omitempty"`
	EnvelopeID    string `json:"envelopeId,omitempty"`
	QueueID       string `json:"queueId,omitempty"`
	NodeID        string `json:"nodeId,omitempty"`
	RuntimeSlotID string `json:"runtimeSlotId,omitempty"`
	StatusCode    int    `json:"statusCode,omitempty"`
	Reason        string `json:"reason,omitempty"`
}

type runtimeProbeRequestBody struct {
	Runtime runtimeProbeRuntimeTuple `json:"runtime"`
}

type runtimeProbeRuntimeTuple struct {
	Framework        string `json:"framework"`
	FrameworkVersion string `json:"frameworkVersion"`
	PythonVersion    string `json:"pythonVersion"`
	CUDAVersion      string `json:"cudaVersion"`
}

type createMigrationImportRequest struct {
	ProjectID           string         `json:"projectId"`
	LegacyConfigDigest  string         `json:"legacyConfigDigest,omitempty"`
	CompatibilityReport map[string]any `json:"compatibilityReport"`
	RecommendedManifest map[string]any `json:"recommendedManifest"`
	RuntimeProbe        map[string]any `json:"runtimeProbe,omitempty"`
}

type migrationImportResponse struct {
	ImportID               string         `json:"importId"`
	ProjectID              string         `json:"projectId"`
	LegacyConfigDigest     string         `json:"legacyConfigDigest,omitempty"`
	CompatibilityStatus    string         `json:"compatibilityStatus"`
	RuntimeProbeStatus     string         `json:"runtimeProbeStatus,omitempty"`
	CompatibilityReportRef string         `json:"compatibilityReportRef"`
	RuntimeProbeRef        string         `json:"runtimeProbeRef,omitempty"`
	RecommendedManifest    map[string]any `json:"recommendedManifest"`
	CompatibilityReport    map[string]any `json:"compatibilityReport"`
	RuntimeProbe           map[string]any `json:"runtimeProbe,omitempty"`
	CreatedAt              string         `json:"createdAt"`
}

func executeDeploy(args []string) (string, error) {
	if len(args) == 0 {
		return "graphene deploy: promoted artifact to production (mock)", nil
	}

	opts, err := parseDeployOptions(args)
	if err != nil {
		return Usage(), err
	}

	baseURL := strings.TrimRight(opts.ControlPlaneURL, "/")
	imageURI := ""

	// Code-only update: read code files and patch existing deployment
	if opts.CodeOnly {
		start := time.Now()
		fmt.Fprintln(os.Stderr, "[graphene] code-only update...")

		contextDir := opts.ContextDir
		if contextDir == "" {
			contextDir = "."
		}

		// Read code files (exclude Dockerfile, .dockerignore, .git, __pycache__)
		files, err := readCodeFiles(contextDir)
		if err != nil {
			return "", fmt.Errorf("read code files: %w", err)
		}
		fmt.Fprintf(os.Stderr, "[graphene] collected %d code file(s)\n", len(files))

		codeReq := map[string]any{
			"projectId": opts.ProjectID,
			"files":     files,
		}
		if opts.DeploymentID != "" {
			codeReq["deploymentId"] = opts.DeploymentID
		}
		payload, err := json.Marshal(codeReq)
		if err != nil {
			return "", fmt.Errorf("marshal code update: %w", err)
		}

		apiKey, _, _ := loadCredentials()
		req, err := http.NewRequest(http.MethodPost,
			baseURL+"/v1/deployments/code-update", bytes.NewReader(payload))
		if err != nil {
			return "", fmt.Errorf("create code-update request: %w", err)
		}
		req.Header.Set("Content-Type", "application/json")
		if apiKey != "" {
			req.Header.Set("Authorization", "Bearer "+apiKey)
		}

		client := &http.Client{Timeout: 30 * time.Second}
		resp, err := client.Do(req)
		if err != nil {
			return "", fmt.Errorf("code-update request failed: %w", err)
		}
		defer resp.Body.Close()

		respBody, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != http.StatusOK {
			return "", fmt.Errorf("code-update failed status=%d body=%s", resp.StatusCode, strings.TrimSpace(string(respBody)))
		}

		elapsed := time.Since(start)

		// Parse version from response
		var codeResult map[string]any
		if json.Unmarshal(respBody, &codeResult) == nil {
			if v, ok := codeResult["version"]; ok {
				fmt.Fprintf(os.Stderr, "[graphene] version incremented to v%.0f in %s\n", v, elapsed.Round(time.Millisecond))
			} else {
				fmt.Fprintf(os.Stderr, "[graphene] code updated in %s\n", elapsed.Round(time.Millisecond))
			}
		} else {
			fmt.Fprintf(os.Stderr, "[graphene] code updated in %s\n", elapsed.Round(time.Millisecond))
		}
		return string(respBody), nil
	}

	// Build phase: upload context and build image
	if opts.Build {
		fmt.Fprintln(os.Stderr, "[graphene] building image...")

		contextDir := opts.ContextDir
		if contextDir == "" {
			contextDir = "."
		}

		// Analyze Dockerfile for optimization summary
		dockerfileContent, readErr := os.ReadFile(opts.Dockerfile)
		if readErr == nil {
			if plan, optErr := dockerparse.Optimize(dockerfileContent); optErr == nil {
				fmt.Fprint(os.Stderr, plan.FormatSummary())
			}
		}

		contextBuf, err := tarBuildContext(contextDir)
		if err != nil {
			return "", fmt.Errorf("tar build context: %w", err)
		}

		// Upload build context
		var body bytes.Buffer
		writer := multipart.NewWriter(&body)
		part, err := writer.CreateFormFile("context", "context.tar.gz")
		if err != nil {
			return "", fmt.Errorf("create multipart form: %w", err)
		}
		if _, err := io.Copy(part, contextBuf); err != nil {
			return "", fmt.Errorf("write build context to form: %w", err)
		}
		if err := writer.Close(); err != nil {
			return "", fmt.Errorf("close multipart writer: %w", err)
		}

		buildClient := &http.Client{Timeout: 600 * time.Second}

		fmt.Fprintln(os.Stderr, "[graphene] uploading build context...")
		uploadResp, err := buildClient.Post(
			baseURL+"/v1/builds/upload",
			writer.FormDataContentType(),
			&body,
		)
		if err != nil {
			return "", fmt.Errorf("build upload request failed: %w", err)
		}
		defer uploadResp.Body.Close()

		if uploadResp.StatusCode != http.StatusOK {
			respBody, _ := io.ReadAll(uploadResp.Body)
			return "", fmt.Errorf("build upload failed status=%d body=%s", uploadResp.StatusCode, strings.TrimSpace(string(respBody)))
		}

		// Trigger build
		fmt.Fprintln(os.Stderr, "[graphene] building container image...")
		buildPayload, err := json.Marshal(map[string]string{
			"projectId":  opts.ProjectID,
			"dockerfile": filepath.Base(opts.Dockerfile),
		})
		if err != nil {
			return "", fmt.Errorf("marshal build request: %w", err)
		}

		buildResp, err := buildClient.Post(
			baseURL+"/v1/builds",
			"application/json",
			bytes.NewReader(buildPayload),
		)
		if err != nil {
			return "", fmt.Errorf("build request failed: %w", err)
		}
		defer buildResp.Body.Close()

		if buildResp.StatusCode != http.StatusCreated {
			respBody, _ := io.ReadAll(buildResp.Body)
			return "", fmt.Errorf("build failed status=%d body=%s", buildResp.StatusCode, strings.TrimSpace(string(respBody)))
		}

		var buildResult buildResponse
		if err := json.NewDecoder(buildResp.Body).Decode(&buildResult); err != nil {
			return "", fmt.Errorf("decode build response: %w", err)
		}

		imageURI = buildResult.ImageURI
		fmt.Fprintf(os.Stderr, "[graphene] image built: %s\n", imageURI)
	}

	// Deploy phase
	fmt.Fprintln(os.Stderr, "[graphene] creating deployment...")
	reqBody := createDeploymentRequest{
		ProjectID:          opts.ProjectID,
		ArtifactID:         opts.ArtifactID,
		Environment:        opts.Environment,
		ArtifactDigest:     opts.ArtifactDigest,
		RuntimeProfileHash: opts.RuntimeProfileHash,
		ImageURI:           imageURI,
		Port:               opts.Port,
	}

	// When using --build, provide a dummy artifact digest if not set
	if opts.Build && reqBody.ArtifactDigest == "" {
		reqBody.ArtifactDigest = "build-" + opts.ProjectID
	}
	if opts.Build && reqBody.RuntimeProfileHash == "" {
		reqBody.RuntimeProfileHash = "auto"
	}

	payload, err := json.Marshal(reqBody)
	if err != nil {
		return "", fmt.Errorf("marshal deployment request: %w", err)
	}

	apiKey, _, _ := loadCredentials()
	req, err := http.NewRequest(http.MethodPost,
		baseURL+"/v1/deployments", bytes.NewReader(payload))
	if err != nil {
		return "", fmt.Errorf("create deployment request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}

	resp, err := httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("create deployment request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusCreated {
		body, _ := io.ReadAll(resp.Body)
		return "", fmt.Errorf("create deployment failed status=%d body=%s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var deployment deploymentResponse
	if err := json.NewDecoder(resp.Body).Decode(&deployment); err != nil {
		return "", fmt.Errorf("decode deployment response: %w", err)
	}

	out := fmt.Sprintf(
		"graphene deploy: deploymentId=%s environment=%s status=%s",
		deployment.DeploymentID,
		deployment.Environment,
		deployment.Status,
	)
	if deployment.ArtifactID != "" {
		out += fmt.Sprintf(" artifactId=%s", deployment.ArtifactID)
	}
	if deployment.RollbackTargetDeployment != "" {
		out += fmt.Sprintf(" rollbackTargetDeploymentId=%s", deployment.RollbackTargetDeployment)
	}
	if deployment.URL != "" {
		out += fmt.Sprintf("\n\nRegistered. Next request will be served at %s", deployment.URL)
	}
	return out, nil
}

func executeInit(args []string) (string, error) {
	opts, err := parseInitOptions(args)
	if err != nil {
		return Usage(), err
	}

	var project projectResponse
	if _, err := doControlPlaneAuthenticatedJSONRequest(opts.ControlPlaneURL, http.MethodPost, "/v1/projects", createProjectRequest{
		OrgID: opts.OrgID,
		Name:  opts.Name,
	}, &project); err != nil {
		return "", fmt.Errorf("init project request failed: %w", err)
	}
	if strings.TrimSpace(project.ProjectID) == "" {
		return "", errors.New("init project response missing projectId")
	}

	var runtimeProfile runtimeProfileResponse
	if _, err := doControlPlaneAuthenticatedJSONRequest(opts.ControlPlaneURL, http.MethodPost, "/v1/runtime-profiles", createRuntimeProfileRequest{
		OrgID:     project.OrgID,
		ProjectID: project.ProjectID,
		Spec: runtimeProfileSpecRequest{
			GPUClass:           opts.GPUClass,
			GPUCount:           opts.GPUCount,
			CUDAVersion:        opts.CUDAVersion,
			Framework:          opts.Framework,
			FrameworkVersion:   opts.FrameworkVersion,
			PythonVersion:      opts.PythonVersion,
			BaseImageRef:       opts.BaseImageRef,
			OSDistro:           opts.OSDistro,
			OSVersion:          opts.OSVersion,
			EnvVars:            map[string]string{},
			DependencyLockHash: defaultInitDependencyLockDigest,
			Entrypoint:         opts.Entrypoint,
			CommandArgs:        []string{},
			DeterministicFlags: []string{"torch.use_deterministic_algorithms=true"},
		},
	}, &runtimeProfile); err != nil {
		return "", fmt.Errorf("init runtime profile request failed: %w", err)
	}
	if strings.TrimSpace(runtimeProfile.ProfileHash) == "" {
		return "", errors.New("init runtime profile response missing profileHash")
	}

	context := managedEnvContext{
		SchemaVersion:      "managed-env-context:v1",
		ControlPlaneURL:    strings.TrimRight(opts.ControlPlaneURL, "/"),
		DataPlaneURL:       resolveDataPlaneURL("", "", strings.TrimRight(opts.ControlPlaneURL, "/")),
		ProjectID:          project.ProjectID,
		RuntimeProfileHash: runtimeProfile.ProfileHash,
		BaseRuntimeDigest:  opts.BaseRuntimeDigest,
		Status:             "initialized",
		UpdatedAt:          time.Now().UTC().Format(time.RFC3339),
	}
	if err := saveManagedEnvContext(context); err != nil {
		return "", fmt.Errorf("persist managed env context: %w", err)
	}

	return fmt.Sprintf(
		"graphene init: projectId=%s orgId=%s name=%s gpuClass=%s cudaVersion=%s",
		project.ProjectID,
		project.OrgID,
		project.Name,
		opts.GPUClass,
		opts.CUDAVersion,
	), nil
}

func executeActivate(args []string) (string, error) {
	opts, err := parseActivateOptions(args)
	if err != nil {
		return Usage(), err
	}

	var session managedEnvSessionResponse
	if _, err := doControlPlaneAuthenticatedJSONRequest(opts.ControlPlaneURL, http.MethodPost, "/v1/env-sessions", createEnvSessionRequest{
		ProjectID:          opts.ProjectID,
		RuntimeProfileHash: opts.RuntimeProfileHash,
		BaseRuntimeDigest:  opts.BaseRuntimeDigest,
	}, &session); err != nil {
		return "", fmt.Errorf("activate request failed: %w", err)
	}
	if strings.TrimSpace(session.EnvSessionID) == "" {
		return "", errors.New("activate response missing envSessionId")
	}
	if strings.TrimSpace(session.Status) == "" {
		session.Status = "active"
	}

	ctx := managedEnvContext{
		SchemaVersion:      "managed-env-context:v1",
		ControlPlaneURL:    strings.TrimRight(opts.ControlPlaneURL, "/"),
		DataPlaneURL:       opts.DataPlaneURL,
		ProjectID:          session.ProjectID,
		EnvSessionID:       session.EnvSessionID,
		RuntimeProfileHash: session.RuntimeProfileHash,
		BaseRuntimeDigest:  session.BaseRuntimeDigest,
		Status:             session.Status,
		ActivatedAt:        session.ActivatedAt,
	}
	if ctx.ProjectID == "" {
		ctx.ProjectID = opts.ProjectID
	}
	if ctx.RuntimeProfileHash == "" {
		ctx.RuntimeProfileHash = opts.RuntimeProfileHash
	}
	if ctx.BaseRuntimeDigest == "" {
		ctx.BaseRuntimeDigest = opts.BaseRuntimeDigest
	}
	if err := saveManagedEnvContext(ctx); err != nil {
		return "", fmt.Errorf("persist managed env context: %w", err)
	}
	if opts.EmitShellHook {
		return renderManagedEnvShellHook(ctx), nil
	}

	return fmt.Sprintf(
		"graphene activate: envSessionId=%s projectId=%s status=%s",
		session.EnvSessionID,
		ctx.ProjectID,
		session.Status,
	), nil
}

func executeDeactivate(args []string) (string, error) {
	opts, err := parseDeactivateOptions(args)
	if err != nil {
		return Usage(), err
	}

	ctx, ctxErr := loadManagedEnvContext()
	hasContext := ctxErr == nil
	if ctxErr != nil && !errors.Is(ctxErr, os.ErrNotExist) {
		return "", fmt.Errorf("load managed env context: %w", ctxErr)
	}

	sessionID := opts.EnvSessionID
	if sessionID == "" && hasContext {
		sessionID = strings.TrimSpace(ctx.EnvSessionID)
	}
	if sessionID == "" {
		return "", errors.New("deactivate: --env-session-id is required when no active managed env context exists")
	}

	controlPlaneURL := strings.TrimSpace(opts.ControlPlaneURL)
	if controlPlaneURL == "" && hasContext {
		controlPlaneURL = strings.TrimSpace(ctx.ControlPlaneURL)
	}
	controlPlaneURL = normalizeOrDefault(
		controlPlaneURL,
		os.Getenv("GRAPHENE_CONTROL_PLANE_URL"),
		defaultControlPlaneURL,
	)

	var session managedEnvSessionResponse
	if _, err := doControlPlaneAuthenticatedJSONRequest(
		controlPlaneURL,
		http.MethodPost,
		"/v1/env-sessions/"+url.PathEscape(sessionID)+"/deactivate",
		map[string]any{},
		&session,
	); err != nil {
		return "", fmt.Errorf("deactivate request failed: %w", err)
	}
	if strings.TrimSpace(session.EnvSessionID) == "" {
		session.EnvSessionID = sessionID
	}
	if strings.TrimSpace(session.Status) == "" {
		session.Status = "deactivated"
	}

	if hasContext && strings.TrimSpace(ctx.EnvSessionID) == sessionID {
		if err := clearManagedEnvContext(); err != nil {
			return "", fmt.Errorf("clear managed env context: %w", err)
		}
	}

	return fmt.Sprintf(
		"graphene deactivate: envSessionId=%s status=%s",
		session.EnvSessionID,
		session.Status,
	), nil
}

func executeAdd(args []string) (string, error) {
	opts, err := parseAddOptions(args)
	if err != nil {
		return Usage(), err
	}

	ctx, err := resolveManagedEnvCommandContext(opts.ControlPlaneURL, opts.EnvSessionID)
	if err != nil {
		return "", err
	}

	lockMaterial := "action=add\npackages=" + strings.Join(opts.Packages, ",")
	lockDigest := digestString(lockMaterial)
	specRef := opts.DependencySpecRef
	if specRef == "" {
		specRef = "graphene://managed-env/add?packages=" + url.QueryEscape(strings.Join(opts.Packages, ","))
	}

	revision, err := createManagedEnvRevision(ctx.ControlPlaneURL, ctx.Context.EnvSessionID, lockDigest, specRef)
	if err != nil {
		return "", err
	}
	revision, err = buildManagedEnvRevision(ctx.ControlPlaneURL, revision.EnvRevisionID)
	if err != nil {
		return "", err
	}

	ctx.Context.LatestEnvRevision = revision.EnvRevisionID
	ctx.Context.LatestLockDigest = lockDigest
	ctx.Context.UpdatedAt = firstNonEmpty(revision.UpdatedAt, revision.CreatedAt)
	if err := saveManagedEnvContext(ctx.Context); err != nil {
		return "", fmt.Errorf("persist managed env context: %w", err)
	}

	return fmt.Sprintf(
		"graphene add: envSessionId=%s envRevisionId=%s status=%s dependencyLockDigest=%s",
		ctx.Context.EnvSessionID,
		revision.EnvRevisionID,
		firstNonEmpty(revision.Status, "queued"),
		lockDigest,
	), nil
}

func executeSync(args []string) (string, error) {
	opts, err := parseSyncOptions(args)
	if err != nil {
		return Usage(), err
	}

	ctx, err := resolveManagedEnvCommandContext(opts.ControlPlaneURL, opts.EnvSessionID)
	if err != nil {
		return "", err
	}

	lockDigest := ""
	lockSpecSource := "lock-file"
	lockData, err := os.ReadFile(opts.LockFile)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			lockDigest = firstNonEmpty(strings.TrimSpace(ctx.Context.LatestLockDigest), digestString("action=sync\nsource=managed-env-context"))
			lockSpecSource = "managed-env-context"
		} else {
			return "", fmt.Errorf("sync: read lock file failed: %w", err)
		}
	} else {
		lockDigest = digestString(string(lockData))
	}

	specRef := opts.DependencySpecRef
	if specRef == "" {
		if lockSpecSource == "lock-file" {
			specRef = "graphene://managed-env/sync?lockFile=" + url.QueryEscape(filepath.Base(opts.LockFile))
		} else {
			specRef = "graphene://managed-env/sync?source=managed-env-context"
		}
	}

	revision, err := createManagedEnvRevision(ctx.ControlPlaneURL, ctx.Context.EnvSessionID, lockDigest, specRef)
	if err != nil {
		return "", err
	}
	revision, err = buildManagedEnvRevision(ctx.ControlPlaneURL, revision.EnvRevisionID)
	if err != nil {
		return "", err
	}

	ctx.Context.LatestEnvRevision = revision.EnvRevisionID
	ctx.Context.LatestLockDigest = lockDigest
	ctx.Context.UpdatedAt = firstNonEmpty(revision.UpdatedAt, revision.CreatedAt)
	if err := saveManagedEnvContext(ctx.Context); err != nil {
		return "", fmt.Errorf("persist managed env context: %w", err)
	}

	return fmt.Sprintf(
		"graphene sync: envSessionId=%s envRevisionId=%s status=%s dependencyLockDigest=%s",
		ctx.Context.EnvSessionID,
		revision.EnvRevisionID,
		firstNonEmpty(revision.Status, "queued"),
		lockDigest,
	), nil
}

func createManagedEnvRevision(controlPlaneURL, envSessionID, lockDigest, specRef string) (managedEnvRevisionResponse, error) {
	var revision managedEnvRevisionResponse
	if _, err := doControlPlaneAuthenticatedJSONRequest(controlPlaneURL, http.MethodPost, "/v1/env-revisions", createEnvRevisionRequest{
		EnvSessionID:         envSessionID,
		DependencyLockDigest: lockDigest,
		DependencySpecRef:    specRef,
	}, &revision); err != nil {
		return managedEnvRevisionResponse{}, fmt.Errorf("env revision request failed: %w", err)
	}
	if strings.TrimSpace(revision.EnvRevisionID) == "" {
		return managedEnvRevisionResponse{}, errors.New("env revision response missing envRevisionId")
	}
	return revision, nil
}

func buildManagedEnvRevision(controlPlaneURL, envRevisionID string) (managedEnvRevisionResponse, error) {
	var revision managedEnvRevisionResponse
	if _, err := doControlPlaneAuthenticatedJSONRequest(
		controlPlaneURL,
		http.MethodPost,
		"/v1/env-revisions/"+url.PathEscape(envRevisionID)+"/build",
		map[string]any{},
		&revision,
	); err != nil {
		return managedEnvRevisionResponse{}, fmt.Errorf("env revision build request failed: %w", err)
	}
	if strings.TrimSpace(revision.EnvRevisionID) == "" {
		return managedEnvRevisionResponse{}, errors.New("env revision build response missing envRevisionId")
	}
	return revision, nil
}

func prepareManagedRunManifest(opts runOptions) (string, error) {
	ctx, err := resolveManagedEnvCommandContext(opts.ControlPlaneURL, "")
	if err != nil {
		return "", fmt.Errorf("run: --run-manifest-id not provided and managed env context is unavailable: %w", err)
	}
	if ctx.Context.ProjectID != "" && opts.ProjectID != ctx.Context.ProjectID {
		return "", fmt.Errorf("run: --project-id %s does not match active managed env projectId %s", opts.ProjectID, ctx.Context.ProjectID)
	}
	envRevisionID := strings.TrimSpace(ctx.Context.LatestEnvRevision)
	if envRevisionID == "" {
		return "", errors.New("run: active managed env context has no ready env revision (run 'graphene add ...' or 'graphene sync' first)")
	}
	baseRuntimeDigest := strings.TrimSpace(ctx.Context.BaseRuntimeDigest)
	if baseRuntimeDigest == "" {
		return "", errors.New("run: active project runtime is not initialized (run 'graphene init' then 'graphene activate')")
	}

	codeRevision, err := createManagedCodeRevision(ctx.ControlPlaneURL, opts.ProjectID)
	if err != nil {
		return "", err
	}
	runManifest, err := createManagedRunManifest(
		ctx.ControlPlaneURL,
		opts.ProjectID,
		baseRuntimeDigest,
		envRevisionID,
		codeRevision.CodeRevisionID,
		opts.Command,
	)
	if err != nil {
		return "", err
	}

	ctx.Context.LatestCodeRevision = codeRevision.CodeRevisionID
	ctx.Context.LatestRunManifest = runManifest.RunManifestID
	ctx.Context.UpdatedAt = firstNonEmpty(runManifest.CreatedAt, codeRevision.CreatedAt)
	if err := saveManagedEnvContext(ctx.Context); err != nil {
		return "", fmt.Errorf("persist managed env context: %w", err)
	}

	return runManifest.RunManifestID, nil
}

func createManagedCodeRevision(controlPlaneURL, projectID string) (managedCodeRevisionResponse, error) {
	files, err := readCodeFiles(".")
	if err != nil {
		return managedCodeRevisionResponse{}, fmt.Errorf("read code files: %w", err)
	}
	digest, changedPaths := digestCodeFiles(files)
	codeArchive, err := tarCodeFiles(files)
	if err != nil {
		return managedCodeRevisionResponse{}, fmt.Errorf("tar code files: %w", err)
	}
	uploadResult, err := uploadManagedCodeArchive(controlPlaneURL, projectID, codeArchive)
	if err != nil {
		return managedCodeRevisionResponse{}, fmt.Errorf("upload managed code archive: %w", err)
	}
	sourceArchiveRef := strings.TrimSpace(uploadResult.CodeRef)
	if sourceArchiveRef == "" {
		return managedCodeRevisionResponse{}, errors.New("managed code upload response missing codeRef")
	}

	var revision managedCodeRevisionResponse
	if _, err := doControlPlaneAuthenticatedJSONRequest(controlPlaneURL, http.MethodPost, "/v1/code-revisions", createCodeRevisionRequest{
		ProjectID:        projectID,
		SourceDigest:     digest,
		SourceArchiveRef: sourceArchiveRef,
		ChangedPaths:     changedPaths,
	}, &revision); err != nil {
		return managedCodeRevisionResponse{}, fmt.Errorf("code revision request failed: %w", err)
	}
	if strings.TrimSpace(revision.CodeRevisionID) == "" {
		return managedCodeRevisionResponse{}, errors.New("code revision response missing codeRevisionId")
	}
	return revision, nil
}

func uploadManagedCodeArchive(controlPlaneURL, projectID string, archive *bytes.Buffer) (codeUploadResponse, error) {
	projectID = strings.TrimSpace(projectID)
	if projectID == "" {
		return codeUploadResponse{}, errors.New("projectId is required")
	}
	if archive == nil || archive.Len() == 0 {
		return codeUploadResponse{}, errors.New("archive is empty")
	}

	uploadPayload := append([]byte(nil), archive.Bytes()...)
	controlPlaneBaseURL := normalizeOrDefault(strings.TrimSpace(controlPlaneURL), strings.TrimSpace(os.Getenv("GRAPHENE_CONTROL_PLANE_URL")), defaultControlPlaneURL)
	endpoint := strings.TrimRight(controlPlaneBaseURL, "/") + "/v1/builds/upload-code?projectId=" + url.QueryEscape(projectID)

	creds, token, cpURL, credsErr := loadCredentialsForControlPlane(controlPlaneURL)
	if strings.TrimSpace(cpURL) != "" {
		endpoint = strings.TrimRight(cpURL, "/") + "/v1/builds/upload-code?projectId=" + url.QueryEscape(projectID)
	}

	doUpload := func(bearerToken string) (codeUploadResponse, int, error) {
		req, err := http.NewRequest(http.MethodPost, endpoint, bytes.NewReader(uploadPayload))
		if err != nil {
			return codeUploadResponse{}, 0, fmt.Errorf("create upload request: %w", err)
		}
		req.Header.Set("Content-Type", "application/octet-stream")
		if strings.TrimSpace(bearerToken) != "" {
			req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(bearerToken))
		}

		resp, err := execHttpClient.Do(req)
		if err != nil {
			return codeUploadResponse{}, 0, fmt.Errorf("upload request failed: %w", err)
		}
		defer resp.Body.Close()

		rawBody, _ := io.ReadAll(resp.Body)
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return codeUploadResponse{}, resp.StatusCode, fmt.Errorf("upload request failed status=%d body=%s", resp.StatusCode, strings.TrimSpace(string(rawBody)))
		}

		var result codeUploadResponse
		if err := json.Unmarshal(rawBody, &result); err != nil {
			return codeUploadResponse{}, resp.StatusCode, fmt.Errorf("decode upload response: %w", err)
		}
		return result, resp.StatusCode, nil
	}

	if credsErr != nil {
		result, _, err := doUpload("")
		if err != nil {
			return codeUploadResponse{}, err
		}
		return result, nil
	}

	result, statusCode, err := doUpload(token)
	if err == nil {
		return result, nil
	}
	if statusCode != http.StatusUnauthorized || strings.TrimSpace(creds.RefreshToken) == "" {
		return codeUploadResponse{}, err
	}
	if err := refreshCredentialsToken(&creds, cpURL); err != nil {
		return codeUploadResponse{}, err
	}
	if err := saveCredentialsFile(creds); err != nil {
		return codeUploadResponse{}, fmt.Errorf("persist refreshed credentials: %w", err)
	}
	result, _, retryErr := doUpload(creds.AccessToken)
	if retryErr != nil {
		return codeUploadResponse{}, retryErr
	}
	return result, nil
}

func createManagedRunManifest(
	controlPlaneURL, projectID, baseRuntimeDigest, envRevisionID, codeRevisionID string,
	command []string,
) (managedRunManifestResponse, error) {
	var manifest managedRunManifestResponse
	if _, err := doControlPlaneAuthenticatedJSONRequest(controlPlaneURL, http.MethodPost, "/v1/run-manifests", createRunManifestRequest{
		ProjectID:         projectID,
		BaseRuntimeDigest: baseRuntimeDigest,
		EnvRevisionID:     envRevisionID,
		CodeRevisionID:    codeRevisionID,
		Command:           append([]string{}, command...),
	}, &manifest); err != nil {
		return managedRunManifestResponse{}, fmt.Errorf("run manifest request failed: %w", err)
	}
	if strings.TrimSpace(manifest.RunManifestID) == "" {
		return managedRunManifestResponse{}, errors.New("run manifest response missing runManifestId")
	}
	return manifest, nil
}

func digestCodeFiles(files map[string]string) (string, []string) {
	paths := make([]string, 0, len(files))
	for path := range files {
		paths = append(paths, path)
	}
	sort.Strings(paths)

	var b strings.Builder
	for _, path := range paths {
		b.WriteString(path)
		b.WriteByte('\n')
		b.WriteString(files[path])
		b.WriteByte('\n')
	}
	return digestString(b.String()), paths
}

func tarCodeFiles(files map[string]string) (*bytes.Buffer, error) {
	paths := make([]string, 0, len(files))
	for path := range files {
		paths = append(paths, path)
	}
	sort.Strings(paths)

	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gw)

	epoch := time.Unix(0, 0)
	for _, path := range paths {
		content := []byte(files[path])
		header := &tar.Header{
			Name:       path,
			Mode:       0o644,
			Size:       int64(len(content)),
			ModTime:    epoch,
			AccessTime: epoch,
			ChangeTime: epoch,
			Typeflag:   tar.TypeReg,
		}
		if err := tw.WriteHeader(header); err != nil {
			_ = tw.Close()
			_ = gw.Close()
			return nil, err
		}
		if _, err := tw.Write(content); err != nil {
			_ = tw.Close()
			_ = gw.Close()
			return nil, err
		}
	}
	if err := tw.Close(); err != nil {
		_ = gw.Close()
		return nil, err
	}
	if err := gw.Close(); err != nil {
		return nil, err
	}
	return &buf, nil
}

func resolveManagedEnvCommandContext(controlPlaneURL, envSessionID string) (managedEnvCommandContext, error) {
	ctx, err := loadManagedEnvContext()
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return managedEnvCommandContext{}, errors.New("active managed env context not found (run 'graphene init' then 'graphene activate' first)")
		}
		return managedEnvCommandContext{}, fmt.Errorf("load managed env context: %w", err)
	}

	if envSessionID != "" {
		ctx.EnvSessionID = envSessionID
	}
	ctx.EnvSessionID = strings.TrimSpace(ctx.EnvSessionID)
	if ctx.EnvSessionID == "" {
		return managedEnvCommandContext{}, errors.New("managed env context missing envSessionId (run 'graphene activate' again)")
	}

	resolvedControlPlaneURL := normalizeOrDefault(
		controlPlaneURL,
		ctx.ControlPlaneURL,
		os.Getenv("GRAPHENE_CONTROL_PLANE_URL"),
		defaultControlPlaneURL,
	)
	ctx.ControlPlaneURL = strings.TrimRight(resolvedControlPlaneURL, "/")
	return managedEnvCommandContext{
		ControlPlaneURL: ctx.ControlPlaneURL,
		Context:         ctx,
	}, nil
}

func digestString(value string) string {
	sum := sha256.Sum256([]byte(value))
	return fmt.Sprintf("sha256:%x", sum[:])
}

func generateRunRequestID() string {
	return fmt.Sprintf("req-%d", time.Now().UTC().UnixNano())
}

func defaultProjectName() (string, error) {
	cwd, err := os.Getwd()
	if err != nil {
		return "", fmt.Errorf("init: resolve current directory: %w", err)
	}
	name := strings.TrimSpace(filepath.Base(cwd))
	if name == "" || name == "." || name == "/" {
		return "", errors.New("init: unable to infer project name from current directory; use --name")
	}
	return name, nil
}

func defaultBaseImageRef(cudaVersion string) string {
	trimmed := strings.TrimSpace(cudaVersion)
	if trimmed == "" {
		trimmed = defaultInitCUDAVersion
	}
	trimmed = strings.TrimPrefix(trimmed, "cuda")
	return "ghcr.io/graphene/base:cuda" + trimmed
}

func deriveBaseRuntimeDigest(opts initOptions) string {
	material := strings.Join([]string{
		"gpuClass=" + opts.GPUClass,
		"gpuCount=" + strconv.Itoa(opts.GPUCount),
		"cudaVersion=" + opts.CUDAVersion,
		"framework=" + opts.Framework,
		"frameworkVersion=" + opts.FrameworkVersion,
		"pythonVersion=" + opts.PythonVersion,
		"baseImageRef=" + opts.BaseImageRef,
		"osDistro=" + opts.OSDistro,
		"osVersion=" + opts.OSVersion,
	}, "\n")
	return digestString(material)
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		trimmed := strings.TrimSpace(value)
		if trimmed != "" {
			return trimmed
		}
	}
	return ""
}

type managedEnvCommandContext struct {
	ControlPlaneURL string
	Context         managedEnvContext
}

type devOptions struct {
	WorkerRuntimeURL string
	ControlPlaneURL  string
	ProjectID        string
	VolumeID         string
	Dockerfile       string
	Command          []string
}

type devSessionResponse struct {
	SessionID string `json:"sessionId"`
	ProjectID string `json:"projectId"`
	ImageURI  string `json:"imageURI"`
	VolumeID  string `json:"volumeId,omitempty"`
	Status    string `json:"status"`
	PodName   string `json:"podName,omitempty"`
	SyncPort  int    `json:"syncPort,omitempty"`
	CreatedAt string `json:"createdAt"`
}

type devExecuteResult struct {
	SessionID string `json:"sessionId"`
	ExitCode  int    `json:"exitCode"`
	Output    string `json:"output"`
}

func executeDev(args []string) (string, error) {
	if len(args) == 0 {
		return "graphene dev: internal validation flow (mock)", nil
	}

	opts, err := parseDevOpts(args)
	if err != nil {
		return Usage(), err
	}

	// Step 1: Build base image if Dockerfile exists
	imageURI, err := buildImageIfDockerfile(runOptions{
		ControlPlaneURL: opts.ControlPlaneURL,
		ProjectID:       opts.ProjectID,
		Dockerfile:      opts.Dockerfile,
	})
	if err != nil {
		return "", fmt.Errorf("dev: build image: %w", err)
	}

	// Step 2: Create dev session (GPU Pod)
	baseURL := strings.TrimRight(opts.WorkerRuntimeURL, "/")
	payload, err := json.Marshal(map[string]any{
		"projectId": opts.ProjectID,
		"imageURI":  imageURI,
		"volumeId":  opts.VolumeID,
		"command":   opts.Command,
	})
	if err != nil {
		return "", fmt.Errorf("dev: marshal session request: %w", err)
	}

	resp, err := httpClient.Post(baseURL+"/v1/dev-sessions", "application/json", bytes.NewReader(payload))
	if err != nil {
		return "", fmt.Errorf("dev: create session request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusCreated {
		body, _ := io.ReadAll(resp.Body)
		return "", fmt.Errorf("dev: create session failed status=%d body=%s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var session devSessionResponse
	if err := json.NewDecoder(resp.Body).Decode(&session); err != nil {
		return "", fmt.Errorf("dev: decode session response: %w", err)
	}

	// Step 3: Execute command in session
	if len(opts.Command) > 0 {
		execPayload, err := json.Marshal(map[string]any{
			"command": opts.Command,
		})
		if err != nil {
			return "", fmt.Errorf("dev: marshal execute request: %w", err)
		}

		execResp, err := httpClient.Post(
			baseURL+"/v1/dev-sessions/"+session.SessionID+"/execute",
			"application/json",
			bytes.NewReader(execPayload),
		)
		if err != nil {
			return "", fmt.Errorf("dev: execute request failed: %w", err)
		}
		defer execResp.Body.Close()

		if execResp.StatusCode != http.StatusOK {
			body, _ := io.ReadAll(execResp.Body)
			return "", fmt.Errorf("dev: execute failed status=%d body=%s", execResp.StatusCode, strings.TrimSpace(string(body)))
		}

		var result devExecuteResult
		if err := json.NewDecoder(execResp.Body).Decode(&result); err != nil {
			return "", fmt.Errorf("dev: decode execute response: %w", err)
		}

		return fmt.Sprintf(
			"graphene dev: sessionId=%s status=%s podName=%s output=%s",
			session.SessionID,
			session.Status,
			session.PodName,
			result.Output,
		), nil
	}

	return fmt.Sprintf(
		"graphene dev: sessionId=%s status=%s podName=%s syncPort=%d",
		session.SessionID,
		session.Status,
		session.PodName,
		session.SyncPort,
	), nil
}

func parseDevOpts(args []string) (devOptions, error) {
	fs := flag.NewFlagSet("dev", flag.ContinueOnError)
	fs.SetOutput(io.Discard)

	var opts devOptions
	fs.StringVar(&opts.WorkerRuntimeURL, "worker-runtime-url", "", "worker runtime base URL")
	fs.StringVar(&opts.ControlPlaneURL, "control-plane-url", "", "control plane base URL")
	fs.StringVar(&opts.ProjectID, "project-id", "", "project id")
	fs.StringVar(&opts.VolumeID, "volume-id", "", "volume id to mount")
	fs.StringVar(&opts.Dockerfile, "dockerfile", "", "path to Dockerfile")

	if err := fs.Parse(args); err != nil {
		return devOptions{}, fmt.Errorf("invalid dev flags: %w", err)
	}

	opts.WorkerRuntimeURL = normalizeOrDefault(
		opts.WorkerRuntimeURL,
		os.Getenv("GRAPHENE_WORKER_RUNTIME_URL"),
		defaultWorkerRuntimeURL,
	)
	opts.ControlPlaneURL = normalizeOrDefault(
		opts.ControlPlaneURL,
		os.Getenv("GRAPHENE_CONTROL_PLANE_URL"),
		defaultControlPlaneURL,
	)
	opts.ProjectID = strings.TrimSpace(opts.ProjectID)
	opts.VolumeID = strings.TrimSpace(opts.VolumeID)
	opts.Dockerfile = strings.TrimSpace(opts.Dockerfile)
	opts.Command = sanitizeCommand(fs.Args())

	if opts.ProjectID == "" {
		return devOptions{}, errors.New("dev: --project-id is required")
	}
	return opts, nil
}

func executeRun(args []string) (string, error) {
	if len(args) == 0 {
		return "graphene run: started remote run flow (mock)", nil
	}
	if strings.TrimSpace(args[0]) == "status" {
		return executeRunStatus(args[1:])
	}

	opts, err := parseRunOptions(args)
	if err != nil {
		return Usage(), err
	}

	if opts.RunManifestID == "" {
		runManifestID, err := prepareManagedRunManifest(opts)
		if err != nil {
			return "", err
		}
		opts.RunManifestID = runManifestID
	}

	imageURI := ""
	if opts.LegacyImageMode || opts.Dockerfile != "" {
		imageURI, err = buildImageIfDockerfile(opts)
		if err != nil {
			return "", err
		}
	}

	runSession, err := bootstrapRunSession(opts)
	if err != nil {
		return "", err
	}

	invokeOpts := invokeOptions{
		DataPlaneURL:   opts.DataPlaneURL,
		ProjectID:      opts.ProjectID,
		RequestID:      opts.RequestID,
		IdempotencyKey: opts.IdempotencyKey,
		Input:          strings.Join(opts.Command, " "),
		ImageURI:       imageURI,
		RunSessionID:   runSession.SessionID,
		RunCommand:     append([]string{}, opts.Command...),
		RunCommandLine: strings.Join(opts.Command, " "),
		VolumeID:       opts.VolumeID,
	}
	return executeInvokeFlow("run", invokeOpts)
}

func bootstrapRunSession(opts runOptions) (runSessionResponse, error) {
	var session runSessionResponse
	if _, err := doControlPlaneAuthenticatedJSONRequest(opts.ControlPlaneURL, http.MethodPost, "/v1/run-sessions", createRunSessionRequest{
		ProjectID:     opts.ProjectID,
		RequestID:     opts.RequestID,
		RunManifestID: opts.RunManifestID,
		Command:       append([]string{}, opts.Command...),
	}, &session); err != nil {
		return runSessionResponse{}, fmt.Errorf("run session request failed: %w", err)
	}
	if strings.TrimSpace(session.SessionID) == "" {
		return runSessionResponse{}, errors.New("run session response missing sessionId")
	}
	return session, nil
}

func executeRunStatus(args []string) (string, error) {
	opts, err := parseRunStatusOptions(args)
	if err != nil {
		return Usage(), err
	}

	baseURL := strings.TrimRight(opts.ControlPlaneURL, "/")
	resp, err := httpClient.Get(baseURL + "/v1/run-sessions/" + opts.SessionID)
	if err != nil {
		return "", fmt.Errorf("run status request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return "", fmt.Errorf("run status failed status=%d body=%s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var session runSessionResponse
	if err := json.NewDecoder(resp.Body).Decode(&session); err != nil {
		return "", fmt.Errorf("decode run status response: %w", err)
	}
	if strings.TrimSpace(session.SessionID) == "" {
		return "", errors.New("run status response missing sessionId")
	}

	return fmt.Sprintf(
		"graphene run status: sessionId=%s projectId=%s requestId=%s status=%s commandLine=%s createdAt=%s",
		session.SessionID,
		session.ProjectID,
		session.RequestID,
		session.Status,
		session.CommandLine,
		session.CreatedAt,
	), nil
}

func executeInvokeFlow(commandName string, opts invokeOptions) (string, error) {
	baseURL := strings.TrimRight(opts.DataPlaneURL, "/")
	var creds credentialsFile
	authToken := ""
	controlPlaneURL := defaultControlPlaneURL
	hasAuthToken := false
	if loadedCreds, token, cpURL, err := loadCredentialsForControlPlane(""); err == nil {
		creds = loadedCreds
		authToken = strings.TrimSpace(token)
		controlPlaneURL = normalizeOrDefault(strings.TrimSpace(cpURL), defaultControlPlaneURL)
		hasAuthToken = authToken != ""
	}

	postJSON := func(client *http.Client, endpoint string, body any, out any) error {
		if hasAuthToken {
			if err := doAuthenticatedJSONRequestWithClient(client, http.MethodPost, endpoint, body, &creds, controlPlaneURL, authToken, out); err != nil {
				return err
			}
			// Keep in-memory token aligned when refresh happened.
			if refreshed := strings.TrimSpace(creds.AccessToken); refreshed != "" {
				authToken = refreshed
			}
			return nil
		}
		return doJSONRequestWithClient(client, http.MethodPost, endpoint, body, "", out)
	}

	var admitResult admitResponse
	if err := postJSON(httpClient, baseURL+"/v1/admit", admitRequest{
		RequestID:      opts.RequestID,
		ProjectID:      opts.ProjectID,
		IdempotencyKey: opts.IdempotencyKey,
	}, &admitResult); err != nil {
		return "", fmt.Errorf("%s admit failed: %w", commandName, err)
	}
	if strings.TrimSpace(admitResult.QueueID) == "" {
		return "", fmt.Errorf("%s admit response missing queueId", commandName)
	}

	var scheduleResult scheduleResponse
	if err := postJSON(httpClient, baseURL+"/v1/schedule", scheduleRequest{QueueID: admitResult.QueueID}, &scheduleResult); err != nil {
		return "", fmt.Errorf("%s schedule failed: %w", commandName, err)
	}

	invokeBody := map[string]any{"input": opts.Input}
	if strings.TrimSpace(opts.ImageURI) != "" {
		invokeBody["imageURI"] = strings.TrimSpace(opts.ImageURI)
	}
	if strings.TrimSpace(opts.VolumeID) != "" {
		invokeBody["volumeId"] = strings.TrimSpace(opts.VolumeID)
	}
	if strings.TrimSpace(opts.RunSessionID) != "" {
		runSessionPayload := map[string]any{
			"sessionId": strings.TrimSpace(opts.RunSessionID),
		}
		if len(opts.RunCommand) > 0 {
			runSessionPayload["command"] = append([]string{}, opts.RunCommand...)
		}
		if strings.TrimSpace(opts.RunCommandLine) != "" {
			runSessionPayload["commandLine"] = strings.TrimSpace(opts.RunCommandLine)
		}
		invokeBody["runSession"] = runSessionPayload
	}

	var invokeResult invokeResponse
	if err := postJSON(execHttpClient, baseURL+"/v1/invoke", invokeRequest{
		QueueID: admitResult.QueueID,
		Payload: invokeBody,
	}, &invokeResult); err != nil {
		return "", fmt.Errorf("%s invoke failed: %w", commandName, err)
	}
	runSessionSegment := ""
	if strings.TrimSpace(opts.RunSessionID) != "" {
		runSessionSegment = fmt.Sprintf(" runSessionId=%s", strings.TrimSpace(opts.RunSessionID))
	}
	result := fmt.Sprintf(
		"graphene %s:%s queueId=%s nodeId=%s executionId=%s state=%s schedulerSource=%s schedulerReason=%s executionSource=%s executionReason=%s",
		commandName,
		runSessionSegment,
		admitResult.QueueID,
		scheduleResult.NodeID,
		invokeResult.ExecutionID,
		invokeResult.State,
		scheduleResult.SchedulerSource,
		scheduleResult.SchedulerReason,
		invokeResult.ExecutionSource,
		invokeResult.ExecutionReason,
	)
	if strings.TrimSpace(invokeResult.Output) != "" {
		result += "\n--- output ---\n" + invokeResult.Output
	}
	return result, nil
}

func executeTimeline(args []string) (string, error) {
	if len(args) == 0 {
		return "graphene timeline: fetched incident timeline events (mock)", nil
	}

	opts, err := parseTimelineOptions(args)
	if err != nil {
		return Usage(), err
	}

	baseURL := strings.TrimRight(opts.ControlPlaneURL, "/")
	query := url.Values{}
	query.Set("projectId", opts.ProjectID)
	if opts.RequestID != "" {
		query.Set("requestId", opts.RequestID)
	}
	if opts.RunSessionID != "" {
		query.Set("runSessionId", opts.RunSessionID)
	}
	if opts.DeploymentID != "" {
		query.Set("deploymentId", opts.DeploymentID)
	}
	if opts.ReplayID != "" {
		query.Set("replayId", opts.ReplayID)
	}
	if opts.Cursor != "" {
		query.Set("cursor", opts.Cursor)
	}
	if opts.Limit > 0 {
		query.Set("limit", strconv.Itoa(opts.Limit))
	}

	resp, err := httpClient.Get(baseURL + "/v1/incidents/timeline?" + query.Encode())
	if err != nil {
		return "", fmt.Errorf("timeline request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return "", fmt.Errorf("timeline request failed status=%d body=%s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var list incidentTimelineListResponse
	if err := json.NewDecoder(resp.Body).Decode(&list); err != nil {
		return "", fmt.Errorf("decode timeline response: %w", err)
	}
	if strings.TrimSpace(list.ProjectID) == "" {
		return "", errors.New("timeline response missing projectId")
	}

	if opts.Format == "json" {
		raw, err := json.Marshal(list)
		if err != nil {
			return "", fmt.Errorf("marshal timeline response: %w", err)
		}
		return "graphene timeline: " + string(raw), nil
	}

	var b strings.Builder
	scopeSummary := make([]string, 0, 4)
	if list.Scope["requestId"] != "" {
		scopeSummary = append(scopeSummary, "requestId="+list.Scope["requestId"])
	}
	if list.Scope["runSessionId"] != "" {
		scopeSummary = append(scopeSummary, "runSessionId="+list.Scope["runSessionId"])
	}
	if list.Scope["deploymentId"] != "" {
		scopeSummary = append(scopeSummary, "deploymentId="+list.Scope["deploymentId"])
	}
	if list.Scope["replayId"] != "" {
		scopeSummary = append(scopeSummary, "replayId="+list.Scope["replayId"])
	}
	_, _ = fmt.Fprintf(
		&b,
		"graphene timeline: projectId=%s scope=%s events=%d",
		list.ProjectID,
		strings.Join(scopeSummary, ","),
		len(list.Events),
	)
	if strings.TrimSpace(list.NextCursor) != "" {
		_, _ = fmt.Fprintf(&b, " nextCursor=%s", list.NextCursor)
	}
	for _, event := range list.Events {
		_, _ = fmt.Fprintf(
			&b,
			" [sequence=%d eventId=%s component=%s stage=%s action=%s severity=%s summary=%s]",
			event.Sequence,
			event.EventID,
			event.Component,
			event.Stage,
			event.Action,
			event.Severity,
			event.Summary,
		)
	}
	return b.String(), nil
}

func executeHistory(args []string) (string, error) {
	if len(args) == 0 {
		return "graphene history: fetched deployment audit events (mock)", nil
	}

	opts, err := parseHistoryOptions(args)
	if err != nil {
		return Usage(), err
	}

	resp, err := httpClient.Get(
		strings.TrimRight(opts.ControlPlaneURL, "/") + "/v1/projects/" + opts.ProjectID + "/deployment-audit-events",
	)
	if err != nil {
		return "", fmt.Errorf("history request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return "", fmt.Errorf("history request failed status=%d body=%s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var list deploymentAuditListResponse
	if err := json.NewDecoder(resp.Body).Decode(&list); err != nil {
		return "", fmt.Errorf("decode history response: %w", err)
	}
	if strings.TrimSpace(list.ProjectID) == "" {
		return "", errors.New("history response missing projectId")
	}

	if opts.Format == "json" {
		raw, err := json.Marshal(list)
		if err != nil {
			return "", fmt.Errorf("marshal history response: %w", err)
		}
		return "graphene history: " + string(raw), nil
	}

	var b strings.Builder
	_, _ = fmt.Fprintf(&b, "graphene history: projectId=%s events=%d", list.ProjectID, len(list.Events))
	for _, event := range list.Events {
		_, _ = fmt.Fprintf(
			&b,
			" [sequence=%d eventId=%s action=%s deploymentId=%s environment=%s]",
			event.Sequence,
			event.EventID,
			event.Action,
			event.DeploymentID,
			event.Environment,
		)
	}
	return b.String(), nil
}

func executePreview(args []string) (string, error) {
	if len(args) == 0 {
		return "graphene preview: created preview deployment (mock)", nil
	}

	for _, arg := range args {
		if arg == "--environment" || strings.HasPrefix(arg, "--environment=") {
			return Usage(), errors.New("preview: --environment flag is not allowed; preview uses environment=preview")
		}
	}

	deployArgs := append([]string{}, args...)
	deployArgs = append(deployArgs, "--environment", "preview")

	out, err := executeDeploy(deployArgs)
	if err != nil {
		return out, err
	}
	return strings.Replace(out, "graphene deploy:", "graphene preview:", 1), nil
}

func executeRollback(args []string) (string, error) {
	if len(args) == 0 {
		return "graphene rollback: rolled back deployment (mock)", nil
	}

	opts, err := parseRollbackOptions(args)
	if err != nil {
		return Usage(), err
	}

	resp, err := httpClient.Post(
		strings.TrimRight(opts.ControlPlaneURL, "/")+"/v1/deployments/"+opts.DeploymentID+"/rollback",
		"application/json",
		http.NoBody,
	)
	if err != nil {
		return "", fmt.Errorf("rollback request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return "", fmt.Errorf("rollback failed status=%d body=%s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var deployment deploymentResponse
	if err := json.NewDecoder(resp.Body).Decode(&deployment); err != nil {
		return "", fmt.Errorf("decode rollback response: %w", err)
	}

	return fmt.Sprintf(
		"graphene rollback: deploymentId=%s status=%s",
		deployment.DeploymentID,
		deployment.Status,
	), nil
}

func executeReplay(args []string) (string, error) {
	if len(args) == 0 {
		return "graphene replay: started deterministic replay (mock)", nil
	}

	opts, err := parseReplayOptions(args)
	if err != nil {
		return Usage(), err
	}

	runPayload, err := json.Marshal(runReplayRequest{EnvelopeID: opts.EnvelopeID})
	if err != nil {
		return "", fmt.Errorf("marshal replay request: %w", err)
	}

	baseURL := strings.TrimRight(opts.ReplayServiceURL, "/")
	runResp, err := httpClient.Post(baseURL+"/v1/replays", "application/json", bytes.NewReader(runPayload))
	if err != nil {
		return "", fmt.Errorf("run replay request failed: %w", err)
	}
	defer runResp.Body.Close()

	if runResp.StatusCode != http.StatusAccepted {
		body, _ := io.ReadAll(runResp.Body)
		return "", fmt.Errorf("run replay failed status=%d body=%s", runResp.StatusCode, strings.TrimSpace(string(body)))
	}

	var runResult runReplayResponse
	if err := json.NewDecoder(runResp.Body).Decode(&runResult); err != nil {
		return "", fmt.Errorf("decode run replay response: %w", err)
	}
	if strings.TrimSpace(runResult.ReplayID) == "" {
		return "", errors.New("run replay response missing replayId")
	}

	reportResp, err := httpClient.Get(baseURL + "/v1/replays/" + runResult.ReplayID)
	if err != nil {
		return "", fmt.Errorf("get replay report request failed: %w", err)
	}
	defer reportResp.Body.Close()

	if reportResp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(reportResp.Body)
		return "", fmt.Errorf("get replay report failed status=%d body=%s", reportResp.StatusCode, strings.TrimSpace(string(body)))
	}

	var report replayReportResponse
	if err := json.NewDecoder(reportResp.Body).Decode(&report); err != nil {
		return "", fmt.Errorf("decode replay report response: %w", err)
	}

	out := fmt.Sprintf(
		"graphene replay: replayId=%s outcome=%s stageT5Ms=%v",
		report.ReplayID,
		report.Outcome,
		report.StageTimingDiff.T5Ms,
	)
	if changed, ok := report.EnvironmentDiff["dependencyLockChanged"]; ok {
		out += fmt.Sprintf(" dependencyLockChanged=%v", changed)
	}
	if len(report.RootCauseCandidates) > 0 {
		top := report.RootCauseCandidates[0]
		out += fmt.Sprintf(" rootCauseTop=%s confidence=%.2f", top.Title, top.Confidence)
	}
	return out, nil
}

func executeMigration(args []string) (string, error) {
	if len(args) == 0 {
		return "graphene migration: imported legacy service (mock)", nil
	}

	subcommand := strings.TrimSpace(args[0])
	switch subcommand {
	case "import":
		return executeMigrationImport(args[1:])
	default:
		return Usage(), fmt.Errorf("migration: unsupported subcommand %q", subcommand)
	}
}

func executeMigrationImport(args []string) (string, error) {
	opts, err := parseMigrationOptions(args)
	if err != nil {
		return Usage(), err
	}

	legacyRaw, err := os.ReadFile(opts.LegacyConfigPath)
	if err != nil {
		return "", fmt.Errorf("migration import: read legacy config failed: %w", err)
	}
	var legacyConfig map[string]any
	if err := json.Unmarshal(legacyRaw, &legacyConfig); err != nil {
		return "", fmt.Errorf("migration import: decode legacy config failed: %w", err)
	}

	report, manifest, err := runMigrationCompatibilityGenerator(opts.LegacyConfigPath, opts.GeneratedAt)
	if err != nil {
		return "", err
	}

	probeRuntime := inferRuntimeProbeRuntime(legacyConfig, report)
	runtimeProbe, err := probeWorkerRuntime(opts.WorkerRuntimeURL, probeRuntime)
	if err != nil {
		return "", err
	}

	legacyDigest := digestLegacyConfig(legacyConfig)
	reqBody := createMigrationImportRequest{
		ProjectID:           opts.ProjectID,
		LegacyConfigDigest:  legacyDigest,
		CompatibilityReport: report,
		RecommendedManifest: manifest,
		RuntimeProbe:        runtimeProbe,
	}
	payload, err := json.Marshal(reqBody)
	if err != nil {
		return "", fmt.Errorf("migration import: marshal control-plane request failed: %w", err)
	}

	resp, err := httpClient.Post(
		strings.TrimRight(opts.ControlPlaneURL, "/")+"/v1/migrations/imports",
		"application/json",
		bytes.NewReader(payload),
	)
	if err != nil {
		return "", fmt.Errorf("migration import request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusCreated {
		body, _ := io.ReadAll(resp.Body)
		return "", fmt.Errorf("migration import failed status=%d body=%s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var importResp migrationImportResponse
	if err := json.NewDecoder(resp.Body).Decode(&importResp); err != nil {
		return "", fmt.Errorf("decode migration import response: %w", err)
	}

	if opts.Format == "json" {
		raw, err := json.Marshal(importResp)
		if err != nil {
			return "", fmt.Errorf("marshal migration import response: %w", err)
		}
		return "graphene migration import: " + string(raw), nil
	}

	blockers, warnings := reportSummaryCounts(importResp.CompatibilityReport)
	out := fmt.Sprintf(
		"graphene migration import: importId=%s projectId=%s compatibilityStatus=%s blockers=%d warnings=%d",
		importResp.ImportID,
		importResp.ProjectID,
		importResp.CompatibilityStatus,
		blockers,
		warnings,
	)
	if importResp.RuntimeProbeStatus != "" {
		out += fmt.Sprintf(" runtimeProbeStatus=%s", importResp.RuntimeProbeStatus)
	}
	out += fmt.Sprintf(" compatibilityReportRef=%s", importResp.CompatibilityReportRef)
	if importResp.RuntimeProbeRef != "" {
		out += fmt.Sprintf(" runtimeProbeRef=%s", importResp.RuntimeProbeRef)
	}
	return out, nil
}

func parseMigrationOptions(args []string) (migrationOptions, error) {
	fs := flag.NewFlagSet("migration import", flag.ContinueOnError)
	fs.SetOutput(io.Discard)

	var opts migrationOptions
	fs.StringVar(&opts.ControlPlaneURL, "control-plane-url", "", "control plane base URL")
	fs.StringVar(&opts.WorkerRuntimeURL, "worker-runtime-url", "", "worker runtime base URL")
	fs.StringVar(&opts.LegacyConfigPath, "legacy-config", "", "legacy config path")
	fs.StringVar(&opts.ProjectID, "project-id", "", "project id")
	fs.StringVar(&opts.Format, "format", "text", "output format: text|json")
	fs.StringVar(&opts.GeneratedAt, "generated-at", "", "generatedAt override for compatibility report")

	if err := fs.Parse(args); err != nil {
		return migrationOptions{}, fmt.Errorf("invalid migration import flags: %w", err)
	}
	if fs.NArg() > 0 {
		return migrationOptions{}, fmt.Errorf("unexpected migration import args: %s", strings.Join(fs.Args(), " "))
	}

	opts.ControlPlaneURL = normalizeOrDefault(
		opts.ControlPlaneURL,
		os.Getenv("GRAPHENE_CONTROL_PLANE_URL"),
		defaultControlPlaneURL,
	)
	opts.WorkerRuntimeURL = normalizeOrDefault(
		opts.WorkerRuntimeURL,
		os.Getenv("GRAPHENE_WORKER_RUNTIME_URL"),
		defaultWorkerRuntimeURL,
	)
	opts.LegacyConfigPath = strings.TrimSpace(opts.LegacyConfigPath)
	opts.ProjectID = strings.TrimSpace(opts.ProjectID)
	opts.Format = strings.ToLower(strings.TrimSpace(opts.Format))
	opts.GeneratedAt = normalizeOrDefault(
		opts.GeneratedAt,
		os.Getenv("GRAPHENE_MIGRATION_REPORT_GENERATED_AT"),
		defaultMigrationGeneratedAt,
	)

	if opts.LegacyConfigPath == "" {
		return migrationOptions{}, errors.New("migration import: --legacy-config is required")
	}
	if opts.ProjectID == "" {
		return migrationOptions{}, errors.New("migration import: --project-id is required")
	}
	if opts.Format != "text" && opts.Format != "json" {
		return migrationOptions{}, errors.New("migration import: --format must be one of text|json")
	}
	return opts, nil
}

func runMigrationCompatibilityGenerator(legacyConfigPath, generatedAt string) (map[string]any, map[string]any, error) {
	scriptPath, err := findRepoFile("scripts/migration/generate_compat_report.py")
	if err != nil {
		return nil, nil, fmt.Errorf("migration import: %w", err)
	}

	tmpDir, err := os.MkdirTemp("", "graphene-migration-import-*")
	if err != nil {
		return nil, nil, fmt.Errorf("migration import: create temp dir failed: %w", err)
	}
	defer os.RemoveAll(tmpDir)

	manifestPath := filepath.Join(tmpDir, "manifest.json")
	reportPath := filepath.Join(tmpDir, "report.json")

	cmd := exec.Command(
		"python3",
		scriptPath,
		"--legacy-config", legacyConfigPath,
		"--manifest-out", manifestPath,
		"--report-out", reportPath,
		"--generated-at", generatedAt,
	)
	output, err := cmd.CombinedOutput()
	if err != nil {
		return nil, nil, fmt.Errorf(
			"migration import: compatibility generator failed: %w output=%s",
			err,
			strings.TrimSpace(string(output)),
		)
	}

	report, err := readJSONMap(reportPath)
	if err != nil {
		return nil, nil, fmt.Errorf("migration import: read compatibility report failed: %w", err)
	}
	manifest, err := readJSONMap(manifestPath)
	if err != nil {
		return nil, nil, fmt.Errorf("migration import: read manifest failed: %w", err)
	}
	return report, manifest, nil
}

func probeWorkerRuntime(workerRuntimeURL string, runtime runtimeProbeRuntimeTuple) (map[string]any, error) {
	if strings.TrimSpace(workerRuntimeURL) == "" {
		return nil, nil
	}

	payload, err := json.Marshal(runtimeProbeRequestBody{Runtime: runtime})
	if err != nil {
		return nil, fmt.Errorf("migration import: marshal runtime probe request failed: %w", err)
	}

	resp, err := httpClient.Post(
		strings.TrimRight(workerRuntimeURL, "/")+"/v1/runtime-probe",
		"application/json",
		bytes.NewReader(payload),
	)
	if err != nil {
		return nil, fmt.Errorf("migration import runtime probe request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf(
			"migration import runtime probe failed status=%d body=%s",
			resp.StatusCode,
			strings.TrimSpace(string(body)),
		)
	}

	runtimeProbe, err := decodeJSONMap(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("migration import: decode runtime probe response failed: %w", err)
	}
	return runtimeProbe, nil
}

func inferRuntimeProbeRuntime(legacyConfig, report map[string]any) runtimeProbeRuntimeTuple {
	env := normalizeEnvMap(legacyConfig["env"])
	adapter := strings.ToLower(strings.TrimSpace(stringValue(report["adapter"])))

	framework := normalizeOrDefault(env["FRAMEWORK"], "pytorch")
	if framework == "" {
		framework = "pytorch"
	}
	frameworkVersion := normalizeOrDefault(env["FRAMEWORK_VERSION"], "2.5.1")
	pythonVersion := normalizeOrDefault(env["PYTHON_VERSION"], "3.11")
	cudaVersion := normalizeOrDefault(env["CUDA_VERSION"], inferCUDAFromRuntimeImage(stringValue(legacyConfig["runtimeImage"])), "12.4")

	// Keep deterministic defaults per adapter unless explicit env overrides are present.
	switch adapter {
	case "fastapi", "vllm", "comfyui", "custom_worker", "unknown":
		// no-op: defaults already represent baseline probe target
	default:
		framework = "pytorch"
	}

	return runtimeProbeRuntimeTuple{
		Framework:        strings.TrimSpace(framework),
		FrameworkVersion: strings.TrimSpace(frameworkVersion),
		PythonVersion:    strings.TrimSpace(pythonVersion),
		CUDAVersion:      strings.TrimSpace(cudaVersion),
	}
}

func inferCUDAFromRuntimeImage(runtimeImage string) string {
	lower := strings.ToLower(strings.TrimSpace(runtimeImage))
	if idx := strings.Index(lower, "cuda"); idx >= 0 {
		candidate := lower[idx+4:]
		var b strings.Builder
		for _, r := range candidate {
			if (r >= '0' && r <= '9') || r == '.' {
				b.WriteRune(r)
				continue
			}
			break
		}
		if b.Len() > 0 {
			return b.String()
		}
	}
	return ""
}

func digestLegacyConfig(legacy map[string]any) string {
	raw, err := json.Marshal(legacy)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(raw)
	return fmt.Sprintf("sha256:%x", sum[:])
}

func findRepoFile(relativePath string) (string, error) {
	cwd, err := os.Getwd()
	if err != nil {
		return "", fmt.Errorf("resolve working directory failed: %w", err)
	}
	dir := cwd
	for {
		candidate := filepath.Join(dir, relativePath)
		if info, statErr := os.Stat(candidate); statErr == nil && !info.IsDir() {
			return candidate, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	return "", fmt.Errorf("required file not found: %s", relativePath)
}

func readJSONMap(path string) (map[string]any, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return out, nil
}

func decodeJSONMap(reader io.Reader) (map[string]any, error) {
	var out map[string]any
	if err := json.NewDecoder(reader).Decode(&out); err != nil {
		return nil, err
	}
	return out, nil
}

func normalizeEnvMap(raw any) map[string]string {
	typed, ok := raw.(map[string]any)
	if !ok {
		return map[string]string{}
	}
	out := make(map[string]string, len(typed))
	for key, value := range typed {
		out[strings.TrimSpace(key)] = strings.TrimSpace(stringValue(value))
	}
	return out
}

func stringValue(v any) string {
	switch typed := v.(type) {
	case string:
		return typed
	default:
		return fmt.Sprintf("%v", typed)
	}
}

func reportSummaryCounts(report map[string]any) (int, int) {
	summaryRaw, ok := report["summary"]
	if !ok {
		return 0, 0
	}
	summary, ok := summaryRaw.(map[string]any)
	if !ok {
		return 0, 0
	}
	blockers := toInt(summary["blockers"])
	warnings := toInt(summary["warnings"])
	return blockers, warnings
}

func toInt(v any) int {
	switch typed := v.(type) {
	case int:
		return typed
	case int32:
		return int(typed)
	case int64:
		return int(typed)
	case float64:
		return int(typed)
	default:
		return 0
	}
}

func parseDeployOptions(args []string) (deployOptions, error) {
	fs := flag.NewFlagSet("deploy", flag.ContinueOnError)
	fs.SetOutput(io.Discard)

	var opts deployOptions
	var port int
	fs.StringVar(&opts.ControlPlaneURL, "control-plane-url", "", "control plane base URL")
	fs.StringVar(&opts.ProjectID, "project-id", "", "project id")
	fs.StringVar(&opts.Environment, "environment", "", "deployment environment")
	fs.StringVar(&opts.ArtifactID, "artifact-id", "", "artifact id")
	fs.StringVar(&opts.ArtifactDigest, "artifact-digest", "", "artifact digest")
	fs.StringVar(&opts.RuntimeProfileHash, "runtime-profile-hash", "", "runtime profile hash")
	fs.BoolVar(&opts.Build, "build", false, "build image from Dockerfile before deploying")
	fs.BoolVar(&opts.CodeOnly, "code-only", false, "update code without rebuilding image")
	fs.StringVar(&opts.DeploymentID, "deployment-id", "", "deployment id (for code-only updates)")
	fs.StringVar(&opts.Dockerfile, "dockerfile", "Dockerfile", "path to Dockerfile")
	fs.IntVar(&port, "port", 8080, "container port for health check")
	fs.StringVar(&opts.ContextDir, "context", ".", "build context directory")

	if err := fs.Parse(args); err != nil {
		return deployOptions{}, fmt.Errorf("invalid deploy flags: %w", err)
	}
	if fs.NArg() > 0 {
		return deployOptions{}, fmt.Errorf("unexpected deploy args: %s", strings.Join(fs.Args(), " "))
	}
	opts.Port = int32(port)

	// Try loading stored credentials for control-plane URL
	if opts.ControlPlaneURL == "" {
		if _, stored, err := loadCredentials(); err == nil && stored != "" {
			opts.ControlPlaneURL = stored
		}
	}
	opts.ControlPlaneURL = normalizeOrDefault(
		opts.ControlPlaneURL,
		os.Getenv("GRAPHENE_CONTROL_PLANE_URL"),
		defaultControlPlaneURL,
	)
	opts.ProjectID = strings.TrimSpace(opts.ProjectID)
	opts.Environment = strings.TrimSpace(opts.Environment)
	opts.ArtifactID = strings.TrimSpace(opts.ArtifactID)
	opts.ArtifactDigest = strings.TrimSpace(opts.ArtifactDigest)
	opts.RuntimeProfileHash = strings.TrimSpace(opts.RuntimeProfileHash)

	if opts.ProjectID == "" {
		return deployOptions{}, errors.New("deploy: --project-id is required")
	}
	if opts.Environment == "" {
		opts.Environment = "preview"
	}
	if !opts.Build && !opts.CodeOnly && opts.ArtifactID == "" && opts.ArtifactDigest == "" {
		return deployOptions{}, errors.New("deploy: one of --build, --code-only, --artifact-id, or --artifact-digest is required")
	}
	if !opts.Build && !opts.CodeOnly && opts.RuntimeProfileHash == "" {
		return deployOptions{}, errors.New("deploy: --runtime-profile-hash is required when not using --build")
	}

	return opts, nil
}

func parseInitOptions(args []string) (initOptions, error) {
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	fs.SetOutput(io.Discard)

	var opts initOptions
	var gpuCount int
	fs.StringVar(&opts.ControlPlaneURL, "control-plane-url", "", "control plane base URL")
	fs.StringVar(&opts.OrgID, "org-id", "", "organization id")
	fs.StringVar(&opts.Name, "name", "", "project name")
	fs.StringVar(&opts.GPUClass, "gpu-class", defaultInitGPUClass, "GPU class")
	fs.IntVar(&gpuCount, "gpu-count", defaultInitGPUCount, "GPU count")
	fs.StringVar(&opts.CUDAVersion, "cuda-version", defaultInitCUDAVersion, "CUDA version")
	fs.StringVar(&opts.Framework, "framework", defaultInitFramework, "framework")
	fs.StringVar(&opts.FrameworkVersion, "framework-version", defaultInitFrameworkVersion, "framework version")
	fs.StringVar(&opts.PythonVersion, "python-version", defaultInitPythonVersion, "python version")
	fs.StringVar(&opts.BaseImageRef, "base-image-ref", "", "base image reference")
	fs.StringVar(&opts.OSDistro, "os-distro", defaultInitOSDistro, "OS distro")
	fs.StringVar(&opts.OSVersion, "os-version", defaultInitOSVersion, "OS version")
	fs.StringVar(&opts.Entrypoint, "entrypoint", defaultInitEntrypoint, "runtime entrypoint")
	fs.StringVar(&opts.BaseRuntimeDigest, "base-runtime-digest", "", "base runtime digest")

	if err := fs.Parse(args); err != nil {
		return initOptions{}, fmt.Errorf("invalid init flags: %w", err)
	}
	if fs.NArg() > 0 {
		return initOptions{}, fmt.Errorf("unexpected init args: %s", strings.Join(fs.Args(), " "))
	}

	if opts.ControlPlaneURL == "" {
		if _, stored, err := loadCredentials(); err == nil && stored != "" {
			opts.ControlPlaneURL = stored
		}
	}
	opts.ControlPlaneURL = normalizeOrDefault(
		opts.ControlPlaneURL,
		os.Getenv("GRAPHENE_CONTROL_PLANE_URL"),
		defaultControlPlaneURL,
	)
	opts.OrgID = firstNonEmpty(opts.OrgID, os.Getenv("GRAPHENE_ORG_ID"))
	if opts.OrgID == "" {
		opts.OrgID = resolveActiveOrgIDFromCredentials(opts.ControlPlaneURL)
	}
	opts.Name = strings.TrimSpace(opts.Name)
	if opts.Name == "" {
		resolvedName, err := defaultProjectName()
		if err != nil {
			return initOptions{}, err
		}
		opts.Name = resolvedName
	}
	opts.GPUClass = firstNonEmpty(opts.GPUClass, defaultInitGPUClass)
	opts.GPUCount = gpuCount
	opts.CUDAVersion = firstNonEmpty(opts.CUDAVersion, defaultInitCUDAVersion)
	opts.Framework = firstNonEmpty(opts.Framework, defaultInitFramework)
	opts.FrameworkVersion = firstNonEmpty(opts.FrameworkVersion, defaultInitFrameworkVersion)
	opts.PythonVersion = firstNonEmpty(opts.PythonVersion, defaultInitPythonVersion)
	opts.OSDistro = firstNonEmpty(opts.OSDistro, defaultInitOSDistro)
	opts.OSVersion = firstNonEmpty(opts.OSVersion, defaultInitOSVersion)
	opts.Entrypoint = firstNonEmpty(opts.Entrypoint, defaultInitEntrypoint)
	opts.BaseImageRef = firstNonEmpty(opts.BaseImageRef, defaultBaseImageRef(opts.CUDAVersion))
	opts.BaseRuntimeDigest = firstNonEmpty(opts.BaseRuntimeDigest, deriveBaseRuntimeDigest(opts))

	if opts.GPUCount <= 0 {
		return initOptions{}, errors.New("init: --gpu-count must be greater than 0")
	}
	if strings.TrimSpace(opts.OrgID) == "" {
		return initOptions{}, errors.New("init: organization is not selected (run 'graphene login', or pass --org-id)")
	}
	if strings.TrimSpace(opts.Name) == "" {
		return initOptions{}, errors.New("init: project name is required")
	}
	return opts, nil
}

func parseActivateOptions(args []string) (activateOptions, error) {
	fs := flag.NewFlagSet("activate", flag.ContinueOnError)
	fs.SetOutput(io.Discard)

	var opts activateOptions
	fs.StringVar(&opts.ControlPlaneURL, "control-plane-url", "", "control plane base URL")
	fs.StringVar(&opts.DataPlaneURL, "data-plane-url", "", "data plane base URL")
	fs.StringVar(&opts.ProjectID, "project-id", "", "project id")
	fs.BoolVar(&opts.EmitShellHook, "shell-hook", false, "emit shell hook script for uv/pip dependency virtualization")

	if err := fs.Parse(args); err != nil {
		return activateOptions{}, fmt.Errorf("invalid activate flags: %w", err)
	}
	if fs.NArg() > 0 {
		return activateOptions{}, fmt.Errorf("unexpected activate args: %s", strings.Join(fs.Args(), " "))
	}

	ctx, ctxErr := loadManagedEnvContext()
	hasContext := ctxErr == nil
	if ctxErr != nil && !errors.Is(ctxErr, os.ErrNotExist) {
		return activateOptions{}, fmt.Errorf("load managed env context: %w", ctxErr)
	}

	if opts.ControlPlaneURL == "" {
		if _, stored, err := loadCredentials(); err == nil && stored != "" {
			opts.ControlPlaneURL = stored
		}
	}
	contextControlPlaneURL := ""
	contextDataPlaneURL := ""
	contextProjectID := ""
	contextRuntimeProfileHash := ""
	contextBaseRuntimeDigest := ""
	if hasContext {
		contextControlPlaneURL = ctx.ControlPlaneURL
		contextDataPlaneURL = ctx.DataPlaneURL
		contextProjectID = ctx.ProjectID
		contextRuntimeProfileHash = ctx.RuntimeProfileHash
		contextBaseRuntimeDigest = ctx.BaseRuntimeDigest
	}
	opts.ControlPlaneURL = normalizeOrDefault(
		opts.ControlPlaneURL,
		contextControlPlaneURL,
		os.Getenv("GRAPHENE_CONTROL_PLANE_URL"),
		defaultControlPlaneURL,
	)
	opts.DataPlaneURL = resolveDataPlaneURL(opts.DataPlaneURL, contextDataPlaneURL, opts.ControlPlaneURL)
	opts.ProjectID = firstNonEmpty(opts.ProjectID, contextProjectID)
	opts.RuntimeProfileHash = firstNonEmpty(opts.RuntimeProfileHash, contextRuntimeProfileHash)
	opts.BaseRuntimeDigest = firstNonEmpty(opts.BaseRuntimeDigest, contextBaseRuntimeDigest)

	if opts.ProjectID == "" || opts.RuntimeProfileHash == "" || opts.BaseRuntimeDigest == "" {
		return activateOptions{}, errors.New("activate: current project runtime is not initialized (run 'graphene init' first)")
	}
	return opts, nil
}

func parseDeactivateOptions(args []string) (deactivateOptions, error) {
	fs := flag.NewFlagSet("deactivate", flag.ContinueOnError)
	fs.SetOutput(io.Discard)

	var opts deactivateOptions
	fs.StringVar(&opts.ControlPlaneURL, "control-plane-url", "", "control plane base URL")
	fs.StringVar(&opts.EnvSessionID, "env-session-id", "", "managed env session id")

	if err := fs.Parse(args); err != nil {
		return deactivateOptions{}, fmt.Errorf("invalid deactivate flags: %w", err)
	}
	if fs.NArg() > 0 {
		return deactivateOptions{}, fmt.Errorf("unexpected deactivate args: %s", strings.Join(fs.Args(), " "))
	}

	opts.ControlPlaneURL = strings.TrimSpace(opts.ControlPlaneURL)
	opts.EnvSessionID = strings.TrimSpace(opts.EnvSessionID)
	return opts, nil
}

func parseAddOptions(args []string) (addOptions, error) {
	fs := flag.NewFlagSet("add", flag.ContinueOnError)
	fs.SetOutput(io.Discard)

	var opts addOptions
	fs.StringVar(&opts.ControlPlaneURL, "control-plane-url", "", "control plane base URL")
	fs.StringVar(&opts.EnvSessionID, "env-session-id", "", "managed env session id")
	fs.StringVar(&opts.DependencySpecRef, "dependency-spec-ref", "", "dependency spec reference")

	if err := fs.Parse(args); err != nil {
		return addOptions{}, fmt.Errorf("invalid add flags: %w", err)
	}
	if fs.NArg() == 0 {
		return addOptions{}, errors.New("add: package arguments are required")
	}

	opts.ControlPlaneURL = strings.TrimSpace(opts.ControlPlaneURL)
	opts.EnvSessionID = strings.TrimSpace(opts.EnvSessionID)
	opts.DependencySpecRef = strings.TrimSpace(opts.DependencySpecRef)
	opts.Packages = sanitizeCommand(fs.Args())
	if len(opts.Packages) == 0 {
		return addOptions{}, errors.New("add: package arguments are required")
	}
	return opts, nil
}

func parseSyncOptions(args []string) (syncOptions, error) {
	fs := flag.NewFlagSet("sync", flag.ContinueOnError)
	fs.SetOutput(io.Discard)

	var opts syncOptions
	fs.StringVar(&opts.ControlPlaneURL, "control-plane-url", "", "control plane base URL")
	fs.StringVar(&opts.EnvSessionID, "env-session-id", "", "managed env session id")
	fs.StringVar(&opts.DependencySpecRef, "dependency-spec-ref", "", "dependency spec reference")
	fs.StringVar(&opts.LockFile, "lock-file", "uv.lock", "dependency lock file path")

	if err := fs.Parse(args); err != nil {
		return syncOptions{}, fmt.Errorf("invalid sync flags: %w", err)
	}
	if fs.NArg() > 0 {
		return syncOptions{}, fmt.Errorf("unexpected sync args: %s", strings.Join(fs.Args(), " "))
	}

	opts.ControlPlaneURL = strings.TrimSpace(opts.ControlPlaneURL)
	opts.EnvSessionID = strings.TrimSpace(opts.EnvSessionID)
	opts.DependencySpecRef = strings.TrimSpace(opts.DependencySpecRef)
	opts.LockFile = strings.TrimSpace(opts.LockFile)
	if opts.LockFile == "" {
		return syncOptions{}, errors.New("sync: --lock-file is required")
	}
	return opts, nil
}

func parseRunOptions(args []string) (runOptions, error) {
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	fs.SetOutput(io.Discard)

	var opts runOptions
	fs.StringVar(&opts.ControlPlaneURL, "control-plane-url", "", "control plane base URL")
	fs.StringVar(&opts.DataPlaneURL, "data-plane-url", "", "data plane base URL")
	fs.StringVar(&opts.ProjectID, "project-id", "", "project id")
	fs.StringVar(&opts.RequestID, "request-id", "", "request id")
	fs.StringVar(&opts.RunManifestID, "run-manifest-id", "", "run manifest id")
	fs.StringVar(&opts.IdempotencyKey, "idempotency-key", "", "idempotency key")
	fs.StringVar(&opts.Dockerfile, "dockerfile", "", "path to Dockerfile for GPU build (default: Dockerfile in CWD)")
	fs.StringVar(&opts.VolumeID, "volume-id", "", "volume id to mount")
	fs.BoolVar(&opts.LegacyImageMode, "legacy-image", false, "use legacy Dockerfile/image execution mode")
	fs.BoolVar(&opts.NoBuild, "no-build", false, "skip automatic image build even if Dockerfile exists")

	if err := fs.Parse(args); err != nil {
		return runOptions{}, fmt.Errorf("invalid run flags: %w", err)
	}
	if fs.NArg() == 0 {
		return runOptions{}, errors.New("run: command is required after --")
	}

	ctx, ctxErr := loadManagedEnvContext()
	hasContext := ctxErr == nil
	if ctxErr != nil && !errors.Is(ctxErr, os.ErrNotExist) {
		return runOptions{}, fmt.Errorf("run: load managed env context: %w", ctxErr)
	}

	contextControlPlaneURL := ""
	contextDataPlaneURL := ""
	contextProjectID := ""
	if hasContext {
		contextControlPlaneURL = ctx.ControlPlaneURL
		contextDataPlaneURL = ctx.DataPlaneURL
		contextProjectID = ctx.ProjectID
	}

	opts.ControlPlaneURL = normalizeOrDefault(
		opts.ControlPlaneURL,
		contextControlPlaneURL,
		os.Getenv("GRAPHENE_CONTROL_PLANE_URL"),
		defaultControlPlaneURL,
	)
	opts.DataPlaneURL = resolveDataPlaneURL(opts.DataPlaneURL, contextDataPlaneURL, opts.ControlPlaneURL)
	opts.ProjectID = firstNonEmpty(opts.ProjectID, contextProjectID)
	opts.RequestID = strings.TrimSpace(opts.RequestID)
	opts.RunManifestID = strings.TrimSpace(opts.RunManifestID)
	opts.IdempotencyKey = strings.TrimSpace(opts.IdempotencyKey)
	opts.Dockerfile = strings.TrimSpace(opts.Dockerfile)
	opts.VolumeID = strings.TrimSpace(opts.VolumeID)
	if opts.Dockerfile != "" {
		opts.LegacyImageMode = true
	}
	opts.Command = sanitizeCommand(fs.Args())
	if opts.ProjectID == "" {
		return runOptions{}, errors.New("run: --project-id is required (or run 'graphene init' first)")
	}
	if opts.RequestID == "" {
		opts.RequestID = generateRunRequestID()
	}
	if len(opts.Command) == 0 {
		return runOptions{}, errors.New("run: command is required after --")
	}

	return opts, nil
}

func parseRunStatusOptions(args []string) (runStatusOptions, error) {
	fs := flag.NewFlagSet("run status", flag.ContinueOnError)
	fs.SetOutput(io.Discard)

	var opts runStatusOptions
	fs.StringVar(&opts.ControlPlaneURL, "control-plane-url", "", "control plane base URL")
	fs.StringVar(&opts.SessionID, "session-id", "", "run session id")

	if err := fs.Parse(args); err != nil {
		return runStatusOptions{}, fmt.Errorf("invalid run status flags: %w", err)
	}
	if fs.NArg() > 0 {
		return runStatusOptions{}, fmt.Errorf("unexpected run status args: %s", strings.Join(fs.Args(), " "))
	}

	opts.ControlPlaneURL = normalizeOrDefault(
		opts.ControlPlaneURL,
		os.Getenv("GRAPHENE_CONTROL_PLANE_URL"),
		defaultControlPlaneURL,
	)
	opts.SessionID = strings.TrimSpace(opts.SessionID)
	if opts.SessionID == "" {
		return runStatusOptions{}, errors.New("run status: --session-id is required")
	}

	return opts, nil
}

func parseInvokeOptions(commandName string, args []string) (invokeOptions, error) {
	fs := flag.NewFlagSet(commandName, flag.ContinueOnError)
	fs.SetOutput(io.Discard)

	var opts invokeOptions
	fs.StringVar(&opts.DataPlaneURL, "data-plane-url", "", "data plane base URL")
	fs.StringVar(&opts.ProjectID, "project-id", "", "project id")
	fs.StringVar(&opts.RequestID, "request-id", "", "request id")
	fs.StringVar(&opts.IdempotencyKey, "idempotency-key", "", "idempotency key")
	fs.StringVar(&opts.Input, "input", "", "invoke input payload")

	if err := fs.Parse(args); err != nil {
		return invokeOptions{}, fmt.Errorf("invalid %s flags: %w", commandName, err)
	}
	if fs.NArg() > 0 {
		return invokeOptions{}, fmt.Errorf("unexpected %s args: %s", commandName, strings.Join(fs.Args(), " "))
	}

	opts.DataPlaneURL = normalizeOrDefault(
		opts.DataPlaneURL,
		os.Getenv("GRAPHENE_DATA_PLANE_URL"),
		defaultDataPlaneURL,
	)
	opts.ProjectID = strings.TrimSpace(opts.ProjectID)
	opts.RequestID = strings.TrimSpace(opts.RequestID)
	opts.IdempotencyKey = strings.TrimSpace(opts.IdempotencyKey)
	opts.Input = strings.TrimSpace(opts.Input)
	if opts.ProjectID == "" {
		return invokeOptions{}, fmt.Errorf("%s: --project-id is required", commandName)
	}
	if opts.RequestID == "" {
		return invokeOptions{}, fmt.Errorf("%s: --request-id is required", commandName)
	}
	if opts.Input == "" {
		return invokeOptions{}, fmt.Errorf("%s: --input is required", commandName)
	}

	return opts, nil
}

func sanitizeCommand(args []string) []string {
	command := make([]string, 0, len(args))
	for _, token := range args {
		trimmed := strings.TrimSpace(token)
		if trimmed == "" {
			continue
		}
		command = append(command, trimmed)
	}
	return command
}

func parseRollbackOptions(args []string) (rollbackOptions, error) {
	fs := flag.NewFlagSet("rollback", flag.ContinueOnError)
	fs.SetOutput(io.Discard)

	var opts rollbackOptions
	fs.StringVar(&opts.ControlPlaneURL, "control-plane-url", "", "control plane base URL")
	fs.StringVar(&opts.DeploymentID, "deployment-id", "", "deployment id")

	if err := fs.Parse(args); err != nil {
		return rollbackOptions{}, fmt.Errorf("invalid rollback flags: %w", err)
	}
	if fs.NArg() > 0 {
		return rollbackOptions{}, fmt.Errorf("unexpected rollback args: %s", strings.Join(fs.Args(), " "))
	}

	opts.ControlPlaneURL = normalizeOrDefault(
		opts.ControlPlaneURL,
		os.Getenv("GRAPHENE_CONTROL_PLANE_URL"),
		defaultControlPlaneURL,
	)
	opts.DeploymentID = strings.TrimSpace(opts.DeploymentID)
	if opts.DeploymentID == "" {
		return rollbackOptions{}, errors.New("rollback: --deployment-id is required")
	}
	return opts, nil
}

func parseHistoryOptions(args []string) (historyOptions, error) {
	fs := flag.NewFlagSet("history", flag.ContinueOnError)
	fs.SetOutput(io.Discard)

	var opts historyOptions
	fs.StringVar(&opts.ControlPlaneURL, "control-plane-url", "", "control plane base URL")
	fs.StringVar(&opts.ProjectID, "project-id", "", "project id")
	fs.StringVar(&opts.Format, "format", "text", "output format: text|json")

	if err := fs.Parse(args); err != nil {
		return historyOptions{}, fmt.Errorf("invalid history flags: %w", err)
	}
	if fs.NArg() > 0 {
		return historyOptions{}, fmt.Errorf("unexpected history args: %s", strings.Join(fs.Args(), " "))
	}

	opts.ControlPlaneURL = normalizeOrDefault(
		opts.ControlPlaneURL,
		os.Getenv("GRAPHENE_CONTROL_PLANE_URL"),
		defaultControlPlaneURL,
	)
	opts.ProjectID = strings.TrimSpace(opts.ProjectID)
	opts.Format = strings.ToLower(strings.TrimSpace(opts.Format))
	if opts.ProjectID == "" {
		return historyOptions{}, errors.New("history: --project-id is required")
	}
	if opts.Format != "text" && opts.Format != "json" {
		return historyOptions{}, errors.New("history: --format must be one of text|json")
	}
	return opts, nil
}

func parseTimelineOptions(args []string) (timelineOptions, error) {
	fs := flag.NewFlagSet("timeline", flag.ContinueOnError)
	fs.SetOutput(io.Discard)

	var opts timelineOptions
	fs.StringVar(&opts.ControlPlaneURL, "control-plane-url", "", "control plane base URL")
	fs.StringVar(&opts.ProjectID, "project-id", "", "project id")
	fs.StringVar(&opts.RequestID, "request-id", "", "request id")
	fs.StringVar(&opts.RunSessionID, "run-session-id", "", "run session id")
	fs.StringVar(&opts.DeploymentID, "deployment-id", "", "deployment id")
	fs.StringVar(&opts.ReplayID, "replay-id", "", "replay id")
	fs.StringVar(&opts.Cursor, "cursor", "", "pagination cursor")
	fs.IntVar(&opts.Limit, "limit", 100, "page size")
	fs.StringVar(&opts.Format, "format", "text", "output format: text|json")

	if err := fs.Parse(args); err != nil {
		return timelineOptions{}, fmt.Errorf("invalid timeline flags: %w", err)
	}
	if fs.NArg() > 0 {
		return timelineOptions{}, fmt.Errorf("unexpected timeline args: %s", strings.Join(fs.Args(), " "))
	}

	opts.ControlPlaneURL = normalizeOrDefault(
		opts.ControlPlaneURL,
		os.Getenv("GRAPHENE_CONTROL_PLANE_URL"),
		defaultControlPlaneURL,
	)
	opts.ProjectID = strings.TrimSpace(opts.ProjectID)
	opts.RequestID = strings.TrimSpace(opts.RequestID)
	opts.RunSessionID = strings.TrimSpace(opts.RunSessionID)
	opts.DeploymentID = strings.TrimSpace(opts.DeploymentID)
	opts.ReplayID = strings.TrimSpace(opts.ReplayID)
	opts.Cursor = strings.TrimSpace(opts.Cursor)
	opts.Format = strings.ToLower(strings.TrimSpace(opts.Format))

	if opts.ProjectID == "" {
		return timelineOptions{}, errors.New("timeline: --project-id is required")
	}
	scopeCount := 0
	for _, value := range []string{opts.RequestID, opts.RunSessionID, opts.DeploymentID, opts.ReplayID} {
		if value != "" {
			scopeCount++
		}
	}
	if scopeCount == 0 {
		return timelineOptions{}, errors.New("timeline: one of --request-id|--run-session-id|--deployment-id|--replay-id is required")
	}
	if opts.Cursor != "" {
		cursor, err := strconv.Atoi(opts.Cursor)
		if err != nil || cursor < 0 {
			return timelineOptions{}, errors.New("timeline: --cursor must be a non-negative integer")
		}
	}
	if opts.Limit <= 0 {
		return timelineOptions{}, errors.New("timeline: --limit must be greater than 0")
	}
	if opts.Format != "text" && opts.Format != "json" {
		return timelineOptions{}, errors.New("timeline: --format must be one of text|json")
	}

	return opts, nil
}

func parseReplayOptions(args []string) (replayOptions, error) {
	fs := flag.NewFlagSet("replay", flag.ContinueOnError)
	fs.SetOutput(io.Discard)

	var opts replayOptions
	fs.StringVar(&opts.ReplayServiceURL, "replay-url", "", "replay service base URL")
	fs.StringVar(&opts.EnvelopeID, "envelope-id", "", "replay envelope id")

	if err := fs.Parse(args); err != nil {
		return replayOptions{}, fmt.Errorf("invalid replay flags: %w", err)
	}
	if fs.NArg() > 0 {
		return replayOptions{}, fmt.Errorf("unexpected replay args: %s", strings.Join(fs.Args(), " "))
	}

	opts.ReplayServiceURL = normalizeOrDefault(
		opts.ReplayServiceURL,
		os.Getenv("GRAPHENE_REPLAY_URL"),
		defaultReplayServiceURL,
	)
	opts.EnvelopeID = strings.TrimSpace(opts.EnvelopeID)
	if opts.EnvelopeID == "" {
		return replayOptions{}, errors.New("replay: --envelope-id is required")
	}

	return opts, nil
}

type buildUploadResponse struct {
	BuildID         string `json:"buildId"`
	BuildContextRef string `json:"buildContextRef"`
}

type codeUploadResponse struct {
	BuildID string `json:"buildId"`
	CodeRef string `json:"codeRef"`
}

type buildResponse struct {
	BuildID  string `json:"buildId"`
	ImageURI string `json:"imageURI"`
	Status   string `json:"status"`
}

func buildImageIfDockerfile(opts runOptions) (string, error) {
	if opts.NoBuild {
		return "", nil
	}

	dockerfile := opts.Dockerfile
	if dockerfile == "" {
		dockerfile = "Dockerfile"
	}

	if _, err := os.Stat(dockerfile); err != nil {
		return "", nil
	}

	// Analyze Dockerfile for optimization summary
	dockerfileContent, readErr := os.ReadFile(dockerfile)
	if readErr == nil {
		if plan, optErr := dockerparse.Optimize(dockerfileContent); optErr == nil {
			fmt.Fprint(os.Stderr, plan.FormatSummary())
		}
	}

	contextBuf, err := tarBuildContext(".")
	if err != nil {
		return "", fmt.Errorf("tar build context: %w", err)
	}

	baseURL := strings.TrimRight(opts.ControlPlaneURL, "/")

	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("context", "context.tar.gz")
	if err != nil {
		return "", fmt.Errorf("create multipart form: %w", err)
	}
	if _, err := io.Copy(part, contextBuf); err != nil {
		return "", fmt.Errorf("write build context to form: %w", err)
	}
	if err := writer.Close(); err != nil {
		return "", fmt.Errorf("close multipart writer: %w", err)
	}

	buildClient := &http.Client{Timeout: 600 * time.Second}

	uploadResp, err := buildClient.Post(
		baseURL+"/v1/builds/upload",
		writer.FormDataContentType(),
		&body,
	)
	if err != nil {
		return "", fmt.Errorf("build upload request failed: %w", err)
	}
	defer uploadResp.Body.Close()

	if uploadResp.StatusCode != http.StatusOK {
		respBody, _ := io.ReadAll(uploadResp.Body)
		return "", fmt.Errorf("build upload failed status=%d body=%s", uploadResp.StatusCode, strings.TrimSpace(string(respBody)))
	}

	var uploadResult buildUploadResponse
	if err := json.NewDecoder(uploadResp.Body).Decode(&uploadResult); err != nil {
		return "", fmt.Errorf("decode build upload response: %w", err)
	}

	buildPayload, err := json.Marshal(map[string]string{
		"projectId":  opts.ProjectID,
		"dockerfile": filepath.Base(dockerfile),
	})
	if err != nil {
		return "", fmt.Errorf("marshal build request: %w", err)
	}

	buildResp, err := buildClient.Post(
		baseURL+"/v1/builds",
		"application/json",
		bytes.NewReader(buildPayload),
	)
	if err != nil {
		return "", fmt.Errorf("build request failed: %w", err)
	}
	defer buildResp.Body.Close()

	if buildResp.StatusCode != http.StatusCreated {
		respBody, _ := io.ReadAll(buildResp.Body)
		return "", fmt.Errorf("build failed status=%d body=%s", buildResp.StatusCode, strings.TrimSpace(string(respBody)))
	}

	var buildResult buildResponse
	if err := json.NewDecoder(buildResp.Body).Decode(&buildResult); err != nil {
		return "", fmt.Errorf("decode build response: %w", err)
	}

	return buildResult.ImageURI, nil
}

// readCodeFiles walks the directory and returns a map of filename->content,
// excluding build artifacts and non-code files.
func readCodeFiles(dir string) (map[string]string, error) {
	skipDirs := map[string]bool{
		".git": true, "node_modules": true, "__pycache__": true, ".venv": true,
	}
	skipFiles := map[string]bool{
		"Dockerfile": true, ".dockerignore": true, ".gitignore": true, ".env": true,
	}

	files := make(map[string]string)
	err := filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		relPath, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		if relPath == "." {
			return nil
		}
		base := filepath.Base(relPath)
		if info.IsDir() {
			if skipDirs[base] {
				return filepath.SkipDir
			}
			return nil
		}
		if skipFiles[base] {
			return nil
		}
		// Skip binary/large files
		if info.Size() > 1<<20 { // 1 MB limit per file (ConfigMap constraint)
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		files[relPath] = string(data)
		return nil
	})
	return files, err
}

func tarBuildContext(dir string) (*bytes.Buffer, error) {
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gw)

	err := filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}

		relPath, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		if relPath == "." {
			return nil
		}

		base := filepath.Base(relPath)
		if base == ".git" || base == "node_modules" || base == "__pycache__" || base == ".venv" {
			if info.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}

		header, err := tar.FileInfoHeader(info, "")
		if err != nil {
			return err
		}
		header.Name = relPath

		if err := tw.WriteHeader(header); err != nil {
			return err
		}

		if info.IsDir() {
			return nil
		}

		file, err := os.Open(path)
		if err != nil {
			return err
		}
		defer file.Close()

		_, err = io.Copy(tw, file)
		return err
	})
	if err != nil {
		return nil, err
	}

	if err := tw.Close(); err != nil {
		return nil, err
	}
	if err := gw.Close(); err != nil {
		return nil, err
	}

	return &buf, nil
}

func normalizeOrDefault(values ...string) string {
	for _, v := range values {
		trimmed := strings.TrimSpace(v)
		if trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func resolveDataPlaneURL(explicitValue, contextValue, controlPlaneURL string) string {
	return normalizeOrDefault(
		explicitValue,
		contextValue,
		os.Getenv("GRAPHENE_DATA_PLANE_URL"),
		inferDataPlaneURLFromControlPlane(controlPlaneURL),
		defaultDataPlaneURL,
	)
}

func renderManagedEnvShellHook(ctx managedEnvContext) string {
	var b strings.Builder
	_, _ = fmt.Fprintf(&b, "# graphene managed env shell hook\n")
	_, _ = fmt.Fprintf(&b, "export GRAPHENE_MANAGED_ENV_ACTIVE=1\n")
	_, _ = fmt.Fprintf(&b, "export GRAPHENE_CONTROL_PLANE_URL=%s\n", strconv.Quote(ctx.ControlPlaneURL))
	_, _ = fmt.Fprintf(&b, "export GRAPHENE_DATA_PLANE_URL=%s\n", strconv.Quote(ctx.DataPlaneURL))
	_, _ = fmt.Fprintf(&b, "export GRAPHENE_PROJECT_ID=%s\n", strconv.Quote(ctx.ProjectID))
	_, _ = fmt.Fprintf(&b, "export GRAPHENE_ENV_SESSION_ID=%s\n", strconv.Quote(ctx.EnvSessionID))
	_, _ = fmt.Fprintf(&b, "uv() {\n")
	_, _ = fmt.Fprintf(&b, "  if [ \"$#\" -gt 0 ]; then\n")
	_, _ = fmt.Fprintf(&b, "    case \"$1\" in\n")
	_, _ = fmt.Fprintf(&b, "      add)\n")
	_, _ = fmt.Fprintf(&b, "        shift\n")
	_, _ = fmt.Fprintf(&b, "        graphene add \"$@\"\n")
	_, _ = fmt.Fprintf(&b, "        return $?\n")
	_, _ = fmt.Fprintf(&b, "        ;;\n")
	_, _ = fmt.Fprintf(&b, "      sync)\n")
	_, _ = fmt.Fprintf(&b, "        shift\n")
	_, _ = fmt.Fprintf(&b, "        graphene sync \"$@\"\n")
	_, _ = fmt.Fprintf(&b, "        return $?\n")
	_, _ = fmt.Fprintf(&b, "        ;;\n")
	_, _ = fmt.Fprintf(&b, "    esac\n")
	_, _ = fmt.Fprintf(&b, "  fi\n")
	_, _ = fmt.Fprintf(&b, "  command uv \"$@\"\n")
	_, _ = fmt.Fprintf(&b, "}\n")
	_, _ = fmt.Fprintf(&b, "pip() {\n")
	_, _ = fmt.Fprintf(&b, "  if [ \"$#\" -gt 0 ]; then\n")
	_, _ = fmt.Fprintf(&b, "    case \"$1\" in\n")
	_, _ = fmt.Fprintf(&b, "      install)\n")
	_, _ = fmt.Fprintf(&b, "        shift\n")
	_, _ = fmt.Fprintf(&b, "        graphene add \"$@\"\n")
	_, _ = fmt.Fprintf(&b, "        return $?\n")
	_, _ = fmt.Fprintf(&b, "        ;;\n")
	_, _ = fmt.Fprintf(&b, "    esac\n")
	_, _ = fmt.Fprintf(&b, "  fi\n")
	_, _ = fmt.Fprintf(&b, "  command pip \"$@\"\n")
	_, _ = fmt.Fprintf(&b, "}\n")
	return b.String()
}

func inferDataPlaneURLFromControlPlane(controlPlaneURL string) string {
	raw := strings.TrimSpace(controlPlaneURL)
	if raw == "" {
		return ""
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return ""
	}

	host := parsed.Hostname()
	port := parsed.Port()
	if host == "" {
		return ""
	}

	hostPort := parsed.Host
	if port != "" {
		if parsedPort, convErr := strconv.Atoi(port); convErr == nil && parsedPort >= 1024 {
			hostPort = net.JoinHostPort(host, strconv.Itoa(parsedPort+1))
		}
	}

	return (&url.URL{
		Scheme: parsed.Scheme,
		Host:   hostPort,
	}).String()
}

// --- Volume Commands ---

type volumeCreateOptions struct {
	ControlPlaneURL string
	ProjectID       string
	Name            string
	MountPath       string
}

type volumeUploadOptions struct {
	ControlPlaneURL string
	VolumeID        string
	Path            string
}

type volumeListOptions struct {
	ControlPlaneURL string
	ProjectID       string
}

type volumeRemoveOptions struct {
	ControlPlaneURL string
	VolumeID        string
}

type volumeResponse struct {
	VolumeID  string `json:"volumeId"`
	ProjectID string `json:"projectId"`
	Name      string `json:"name"`
	MountPath string `json:"mountPath"`
	GCSBucket string `json:"gcsBucket,omitempty"`
	GCSPrefix string `json:"gcsPrefix,omitempty"`
	Status    string `json:"status"`
	CreatedAt string `json:"createdAt,omitempty"`
}

type volumeListResponse struct {
	ProjectID string           `json:"projectId"`
	Volumes   []volumeResponse `json:"volumes"`
}

func executeVolume(args []string) (string, error) {
	if len(args) == 0 {
		return "usage: graphene volume <create|upload|ls|rm>", errors.New("volume subcommand is required")
	}

	subcommand := strings.TrimSpace(args[0])
	switch subcommand {
	case "create":
		return executeVolumeCreate(args[1:])
	case "upload":
		return executeVolumeUpload(args[1:])
	case "ls":
		return executeVolumeLs(args[1:])
	case "rm":
		return executeVolumeRm(args[1:])
	default:
		return Usage(), fmt.Errorf("volume: unsupported subcommand %q", subcommand)
	}
}

func executeVolumeCreate(args []string) (string, error) {
	fs := flag.NewFlagSet("volume create", flag.ContinueOnError)
	fs.SetOutput(io.Discard)

	var opts volumeCreateOptions
	fs.StringVar(&opts.ControlPlaneURL, "control-plane-url", "", "control plane base URL")
	fs.StringVar(&opts.ProjectID, "project-id", "", "project id")
	fs.StringVar(&opts.Name, "name", "", "volume name")
	fs.StringVar(&opts.MountPath, "mount-path", "", "mount path in container")

	if err := fs.Parse(args); err != nil {
		return Usage(), fmt.Errorf("invalid volume create flags: %w", err)
	}

	opts.ControlPlaneURL = normalizeOrDefault(opts.ControlPlaneURL, os.Getenv("GRAPHENE_CONTROL_PLANE_URL"), defaultControlPlaneURL)
	opts.ProjectID = strings.TrimSpace(opts.ProjectID)
	opts.Name = strings.TrimSpace(opts.Name)
	opts.MountPath = strings.TrimSpace(opts.MountPath)

	if opts.ProjectID == "" {
		return Usage(), errors.New("volume create: --project-id is required")
	}
	if opts.Name == "" {
		return Usage(), errors.New("volume create: --name is required")
	}
	if opts.MountPath == "" {
		return Usage(), errors.New("volume create: --mount-path is required")
	}

	payload, err := json.Marshal(map[string]string{
		"projectId": opts.ProjectID,
		"name":      opts.Name,
		"mountPath": opts.MountPath,
	})
	if err != nil {
		return "", fmt.Errorf("marshal volume create request: %w", err)
	}

	resp, err := httpClient.Post(
		strings.TrimRight(opts.ControlPlaneURL, "/")+"/v1/volumes",
		"application/json",
		bytes.NewReader(payload),
	)
	if err != nil {
		return "", fmt.Errorf("volume create request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusCreated {
		body, _ := io.ReadAll(resp.Body)
		return "", fmt.Errorf("volume create failed status=%d body=%s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var vol volumeResponse
	if err := json.NewDecoder(resp.Body).Decode(&vol); err != nil {
		return "", fmt.Errorf("decode volume create response: %w", err)
	}

	return fmt.Sprintf(
		"graphene volume create: volumeId=%s projectId=%s name=%s mountPath=%s status=%s",
		vol.VolumeID, vol.ProjectID, vol.Name, vol.MountPath, vol.Status,
	), nil
}

func executeVolumeUpload(args []string) (string, error) {
	fs := flag.NewFlagSet("volume upload", flag.ContinueOnError)
	fs.SetOutput(io.Discard)

	var opts volumeUploadOptions
	fs.StringVar(&opts.ControlPlaneURL, "control-plane-url", "", "control plane base URL")
	fs.StringVar(&opts.VolumeID, "volume-id", "", "volume id")
	fs.StringVar(&opts.Path, "path", "", "local path to upload")

	if err := fs.Parse(args); err != nil {
		return Usage(), fmt.Errorf("invalid volume upload flags: %w", err)
	}

	opts.ControlPlaneURL = normalizeOrDefault(opts.ControlPlaneURL, os.Getenv("GRAPHENE_CONTROL_PLANE_URL"), defaultControlPlaneURL)
	opts.VolumeID = strings.TrimSpace(opts.VolumeID)
	opts.Path = strings.TrimSpace(opts.Path)

	if opts.VolumeID == "" {
		return Usage(), errors.New("volume upload: --volume-id is required")
	}
	if opts.Path == "" {
		return Usage(), errors.New("volume upload: --path is required")
	}

	// Create tar.gz of the path for upload
	contextBuf, err := tarBuildContext(opts.Path)
	if err != nil {
		return "", fmt.Errorf("tar volume content: %w", err)
	}

	baseURL := strings.TrimRight(opts.ControlPlaneURL, "/")
	uploadClient := &http.Client{Timeout: 600 * time.Second}

	resp, err := uploadClient.Post(
		baseURL+"/v1/volumes/"+opts.VolumeID+"/upload",
		"application/octet-stream",
		contextBuf,
	)
	if err != nil {
		return "", fmt.Errorf("volume upload request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return "", fmt.Errorf("volume upload failed status=%d body=%s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var result map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return "", fmt.Errorf("decode volume upload response: %w", err)
	}

	return fmt.Sprintf(
		"graphene volume upload: volumeId=%s versionId=%v status=%v",
		opts.VolumeID, result["versionId"], result["status"],
	), nil
}

func executeVolumeLs(args []string) (string, error) {
	fs := flag.NewFlagSet("volume ls", flag.ContinueOnError)
	fs.SetOutput(io.Discard)

	var opts volumeListOptions
	fs.StringVar(&opts.ControlPlaneURL, "control-plane-url", "", "control plane base URL")
	fs.StringVar(&opts.ProjectID, "project-id", "", "project id")

	if err := fs.Parse(args); err != nil {
		return Usage(), fmt.Errorf("invalid volume ls flags: %w", err)
	}

	opts.ControlPlaneURL = normalizeOrDefault(opts.ControlPlaneURL, os.Getenv("GRAPHENE_CONTROL_PLANE_URL"), defaultControlPlaneURL)
	opts.ProjectID = strings.TrimSpace(opts.ProjectID)

	if opts.ProjectID == "" {
		return Usage(), errors.New("volume ls: --project-id is required")
	}

	baseURL := strings.TrimRight(opts.ControlPlaneURL, "/")
	resp, err := httpClient.Get(baseURL + "/v1/volumes?projectId=" + url.QueryEscape(opts.ProjectID))
	if err != nil {
		return "", fmt.Errorf("volume ls request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return "", fmt.Errorf("volume ls failed status=%d body=%s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var list volumeListResponse
	if err := json.NewDecoder(resp.Body).Decode(&list); err != nil {
		return "", fmt.Errorf("decode volume ls response: %w", err)
	}

	var b strings.Builder
	fmt.Fprintf(&b, "graphene volume ls: projectId=%s volumes=%d", list.ProjectID, len(list.Volumes))
	for _, vol := range list.Volumes {
		fmt.Fprintf(&b, " [volumeId=%s name=%s mountPath=%s status=%s]", vol.VolumeID, vol.Name, vol.MountPath, vol.Status)
	}
	return b.String(), nil
}

func executeVolumeRm(args []string) (string, error) {
	fs := flag.NewFlagSet("volume rm", flag.ContinueOnError)
	fs.SetOutput(io.Discard)

	var opts volumeRemoveOptions
	fs.StringVar(&opts.ControlPlaneURL, "control-plane-url", "", "control plane base URL")
	fs.StringVar(&opts.VolumeID, "volume-id", "", "volume id")

	if err := fs.Parse(args); err != nil {
		return Usage(), fmt.Errorf("invalid volume rm flags: %w", err)
	}

	opts.ControlPlaneURL = normalizeOrDefault(opts.ControlPlaneURL, os.Getenv("GRAPHENE_CONTROL_PLANE_URL"), defaultControlPlaneURL)
	opts.VolumeID = strings.TrimSpace(opts.VolumeID)

	if opts.VolumeID == "" {
		return Usage(), errors.New("volume rm: --volume-id is required")
	}

	baseURL := strings.TrimRight(opts.ControlPlaneURL, "/")
	req, err := http.NewRequest(http.MethodDelete, baseURL+"/v1/volumes/"+opts.VolumeID, nil)
	if err != nil {
		return "", fmt.Errorf("create volume rm request: %w", err)
	}

	resp, err := httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("volume rm request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return "", fmt.Errorf("volume rm failed status=%d body=%s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	return fmt.Sprintf("graphene volume rm: volumeId=%s status=deleted", opts.VolumeID), nil
}

// --- Login Command ---

func executeLogin(args []string) (string, error) {
	fs := flag.NewFlagSet("login", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	apiKey := fs.String("api-key", "", "API key for authentication")
	controlPlaneURL := fs.String("control-plane-url", "", "control-plane URL (default: stored or "+defaultControlPlaneURL+")")
	scopes := fs.String("scopes", "control.read,control.write,data.write", "comma-separated auth scopes for device flow")
	orgID := fs.String("org-id", "", "optional org id preference for device login")
	projectID := fs.String("project-id", "", "optional project id preference for device login")
	timeout := fs.Duration("timeout", 2*time.Minute, "device login timeout (example: 90s, 2m)")
	if err := fs.Parse(args); err != nil {
		return Usage(), err
	}

	cpURL := normalizeOrDefault(*controlPlaneURL, os.Getenv("GRAPHENE_CONTROL_PLANE_URL"), defaultControlPlaneURL)

	if strings.TrimSpace(*apiKey) != "" {
		creds := credentialsFile{
			SchemaVersion:   "credentials:v2",
			AuthMode:        "api_key",
			APIKey:          strings.TrimSpace(*apiKey),
			ControlPlaneURL: cpURL,
		}
		if err := saveCredentialsFile(creds); err != nil {
			return "", fmt.Errorf("save credentials: %w", err)
		}
		credsPath, _ := credentialsPath()
		return fmt.Sprintf("graphene login: api key credentials saved to %s", credsPath), nil
	}

	parsedScopes := parseCSVValues(*scopes)
	if len(parsedScopes) == 0 {
		parsedScopes = []string{"control.read", "control.write", "data.write"}
	}

	session, start, err := runDeviceLoginFlow(
		cpURL,
		parsedScopes,
		strings.TrimSpace(*orgID),
		strings.TrimSpace(*projectID),
		*timeout,
		func(start authDeviceStartResponse) {
			if strings.TrimSpace(start.VerificationURI) == "" || strings.TrimSpace(start.UserCode) == "" {
				return
			}
			fmt.Fprintf(
				os.Stdout,
				"graphene login: open %s and approve with code %s\n",
				start.VerificationURI,
				start.UserCode,
			)
		},
	)
	if err != nil {
		return "", err
	}

	creds := credentialsFile{
		SchemaVersion:         "credentials:v2",
		AuthMode:              "oauth_device",
		ControlPlaneURL:       cpURL,
		AccessToken:           session.AccessToken,
		AccessTokenExpiresAt:  session.AccessTokenExpiresAt,
		RefreshToken:          session.RefreshToken,
		RefreshTokenExpiresAt: session.RefreshTokenExpiresAt,
		SessionID:             session.SessionID,
		UserID:                session.UserID,
		Email:                 session.Email,
		ActiveOrgID:           session.ActiveOrgID,
		ActiveProjectID:       session.ActiveProjectID,
	}
	if err := saveCredentialsFile(creds); err != nil {
		return "", fmt.Errorf("save credentials: %w", err)
	}
	credsPath, _ := credentialsPath()
	if start.UserCode != "" && start.VerificationURI != "" {
		return fmt.Sprintf(
			"graphene login: success user=%s activeOrgId=%s activeProjectId=%s verificationUri=%s userCode=%s credentials=%s",
			nonEmpty(session.Email, session.UserID),
			nonEmpty(session.ActiveOrgID, "-"),
			nonEmpty(session.ActiveProjectID, "-"),
			start.VerificationURI,
			start.UserCode,
			credsPath,
		), nil
	}
	return fmt.Sprintf(
		"graphene login: success user=%s activeOrgId=%s activeProjectId=%s credentials=%s",
		nonEmpty(session.Email, session.UserID),
		nonEmpty(session.ActiveOrgID, "-"),
		nonEmpty(session.ActiveProjectID, "-"),
		credsPath,
	), nil
}

func executeWhoami(args []string) (string, error) {
	fs := flag.NewFlagSet("whoami", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	controlPlaneURL := fs.String("control-plane-url", "", "control-plane URL override")
	jsonOutput := fs.Bool("json", false, "output raw JSON identity context")
	if err := fs.Parse(args); err != nil {
		return Usage(), err
	}

	creds, token, cpURL, err := loadCredentialsForControlPlane(*controlPlaneURL)
	if err != nil {
		return "", err
	}
	var identity identityContextResponse
	if err := doAuthenticatedJSONRequest(http.MethodGet, cpURL+"/v1/me", nil, &creds, cpURL, token, &identity); err != nil {
		return "", err
	}
	updateCredentialsFromIdentity(&creds, identity)
	if err := saveCredentialsFile(creds); err != nil {
		return "", fmt.Errorf("persist credentials: %w", err)
	}

	if *jsonOutput {
		raw, err := json.MarshalIndent(identity, "", "  ")
		if err != nil {
			return "", fmt.Errorf("marshal whoami response: %w", err)
		}
		return string(raw), nil
	}
	return fmt.Sprintf(
		"graphene whoami: user=%s email=%s activeOrgId=%s activeProjectId=%s sessionId=%s",
		nonEmpty(identity.User.UserID, "-"),
		nonEmpty(identity.User.Email, "-"),
		nonEmpty(identity.ActiveOrgID, "-"),
		nonEmpty(identity.ActiveProjectID, "-"),
		nonEmpty(identity.Session.SessionID, "-"),
	), nil
}

func executeOrg(args []string) (string, error) {
	if len(args) == 0 {
		return Usage(), errors.New("org command requires subcommand (supported: use)")
	}
	switch strings.TrimSpace(args[0]) {
	case "use":
		return executeOrgUse(args[1:])
	default:
		return Usage(), fmt.Errorf("unsupported org subcommand %q", args[0])
	}
}

func executeProject(args []string) (string, error) {
	if len(args) == 0 {
		return Usage(), errors.New("project command requires subcommand (supported: use)")
	}
	switch strings.TrimSpace(args[0]) {
	case "use":
		return executeProjectUse(args[1:])
	default:
		return Usage(), fmt.Errorf("unsupported project subcommand %q", args[0])
	}
}

func executeOrgUse(args []string) (string, error) {
	fs := flag.NewFlagSet("org use", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	controlPlaneURL := fs.String("control-plane-url", "", "control-plane URL override")
	orgIDFlag := fs.String("org-id", "", "organization id to activate")
	if err := fs.Parse(args); err != nil {
		return Usage(), err
	}
	orgID := strings.TrimSpace(*orgIDFlag)
	if orgID == "" && fs.NArg() > 0 {
		orgID = strings.TrimSpace(fs.Arg(0))
	}
	if orgID == "" {
		return Usage(), errors.New("org use: org id is required (use positional arg or --org-id)")
	}

	creds, token, cpURL, err := loadCredentialsForControlPlane(*controlPlaneURL)
	if err != nil {
		return "", err
	}
	var identity identityContextResponse
	if err := doAuthenticatedJSONRequest(http.MethodPost, cpURL+"/v1/me/active-org", map[string]any{
		"orgId": orgID,
	}, &creds, cpURL, token, &identity); err != nil {
		return "", err
	}
	updateCredentialsFromIdentity(&creds, identity)
	if err := saveCredentialsFile(creds); err != nil {
		return "", fmt.Errorf("persist credentials: %w", err)
	}
	return fmt.Sprintf("graphene org use: activeOrgId=%s activeProjectId=%s", nonEmpty(identity.ActiveOrgID, "-"), nonEmpty(identity.ActiveProjectID, "-")), nil
}

func executeProjectUse(args []string) (string, error) {
	fs := flag.NewFlagSet("project use", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	controlPlaneURL := fs.String("control-plane-url", "", "control-plane URL override")
	projectIDFlag := fs.String("project-id", "", "project id to activate")
	if err := fs.Parse(args); err != nil {
		return Usage(), err
	}
	projectID := strings.TrimSpace(*projectIDFlag)
	if projectID == "" && fs.NArg() > 0 {
		projectID = strings.TrimSpace(fs.Arg(0))
	}
	if projectID == "" {
		return Usage(), errors.New("project use: project id is required (use positional arg or --project-id)")
	}

	creds, token, cpURL, err := loadCredentialsForControlPlane(*controlPlaneURL)
	if err != nil {
		return "", err
	}
	var identity identityContextResponse
	if err := doAuthenticatedJSONRequest(http.MethodPost, cpURL+"/v1/me/active-project", map[string]any{
		"projectId": projectID,
	}, &creds, cpURL, token, &identity); err != nil {
		return "", err
	}
	updateCredentialsFromIdentity(&creds, identity)
	if err := saveCredentialsFile(creds); err != nil {
		return "", fmt.Errorf("persist credentials: %w", err)
	}
	return fmt.Sprintf("graphene project use: activeOrgId=%s activeProjectId=%s", nonEmpty(identity.ActiveOrgID, "-"), nonEmpty(identity.ActiveProjectID, "-")), nil
}

func runDeviceLoginFlow(
	controlPlaneURL string,
	scopes []string,
	orgID, projectID string,
	timeout time.Duration,
	onStart func(authDeviceStartResponse),
) (authSessionEntry, authDeviceStartResponse, error) {
	startRequest := map[string]any{
		"scopes": scopes,
	}
	if orgID != "" {
		startRequest["orgId"] = orgID
	}
	if projectID != "" {
		startRequest["projectId"] = projectID
	}
	var start authDeviceStartResponse
	if err := doJSONRequest(http.MethodPost, strings.TrimRight(controlPlaneURL, "/")+"/v1/auth/device/start", startRequest, "", &start); err != nil {
		return authSessionEntry{}, authDeviceStartResponse{}, fmt.Errorf("start device login: %w", err)
	}
	if strings.TrimSpace(start.DeviceCode) == "" {
		return authSessionEntry{}, authDeviceStartResponse{}, errors.New("start device login: missing deviceCode in response")
	}
	if onStart != nil {
		onStart(start)
	}
	if start.PollIntervalSeconds <= 0 {
		start.PollIntervalSeconds = 2
	}
	if timeout <= 0 {
		timeout = 2 * time.Minute
	}
	deadline := time.Now().Add(timeout)
	interval := time.Duration(start.PollIntervalSeconds) * time.Second
	if interval <= 0 {
		interval = 2 * time.Second
	}

	for {
		if time.Now().After(deadline) {
			return authSessionEntry{}, start, fmt.Errorf("device login timed out after %s", timeout)
		}
		var poll authDevicePollResponse
		if err := doJSONRequest(http.MethodPost, strings.TrimRight(controlPlaneURL, "/")+"/v1/auth/device/poll", map[string]any{
			"deviceCode": start.DeviceCode,
		}, "", &poll); err != nil {
			return authSessionEntry{}, start, fmt.Errorf("poll device login: %w", err)
		}

		switch strings.ToLower(strings.TrimSpace(poll.ResponseType)) {
		case "approved":
			if strings.TrimSpace(poll.Session.AccessToken) == "" || strings.TrimSpace(poll.Session.RefreshToken) == "" {
				return authSessionEntry{}, start, errors.New("poll device login: approved response missing token fields")
			}
			return poll.Session, start, nil
		case "authorization_pending":
			wait := interval
			if poll.RetryAfter > 0 {
				wait = time.Duration(poll.RetryAfter) * time.Second
			}
			time.Sleep(wait)
		case "slow_down":
			interval += time.Second
			wait := interval
			if poll.RetryAfter > 0 {
				wait = time.Duration(poll.RetryAfter) * time.Second
			}
			time.Sleep(wait)
		case "access_denied":
			if poll.ErrorDescription != "" {
				return authSessionEntry{}, start, fmt.Errorf("device login denied: %s", poll.ErrorDescription)
			}
			return authSessionEntry{}, start, errors.New("device login denied")
		case "expired_token":
			if poll.ErrorDescription != "" {
				return authSessionEntry{}, start, fmt.Errorf("device login expired: %s", poll.ErrorDescription)
			}
			return authSessionEntry{}, start, errors.New("device login expired")
		default:
			if poll.OAuthErrorCode != "" {
				return authSessionEntry{}, start, fmt.Errorf("unexpected device poll response: %s (%s)", nonEmpty(poll.ResponseType, "unknown"), poll.OAuthErrorCode)
			}
			return authSessionEntry{}, start, fmt.Errorf("unexpected device poll response: %s", nonEmpty(poll.ResponseType, "unknown"))
		}
	}
}

func grapheneConfigDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".graphene"), nil
}

func managedEnvContextPath() (string, error) {
	configDir, err := grapheneConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(configDir, managedEnvContextFileName), nil
}

func saveManagedEnvContext(ctx managedEnvContext) error {
	configDir, err := grapheneConfigDir()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(configDir, 0700); err != nil {
		return err
	}
	path, err := managedEnvContextPath()
	if err != nil {
		return err
	}
	raw, err := json.MarshalIndent(ctx, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, raw, 0600)
}

func loadManagedEnvContext() (managedEnvContext, error) {
	path, err := managedEnvContextPath()
	if err != nil {
		return managedEnvContext{}, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return managedEnvContext{}, err
	}
	var ctx managedEnvContext
	if err := json.Unmarshal(data, &ctx); err != nil {
		return managedEnvContext{}, err
	}
	return ctx, nil
}

func clearManagedEnvContext() error {
	path, err := managedEnvContextPath()
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func credentialsPath() (string, error) {
	configDir, err := grapheneConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(configDir, "credentials.json"), nil
}

func saveCredentialsFile(creds credentialsFile) error {
	configDir, err := grapheneConfigDir()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(configDir, 0o700); err != nil {
		return err
	}
	path, err := credentialsPath()
	if err != nil {
		return err
	}
	raw, err := json.MarshalIndent(creds, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, raw, 0o600)
}

func loadCredentialsFile() (credentialsFile, error) {
	path, err := credentialsPath()
	if err != nil {
		return credentialsFile{}, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return credentialsFile{}, fmt.Errorf("not logged in (run 'graphene login' first): %w", err)
	}
	var creds credentialsFile
	if err := json.Unmarshal(data, &creds); err == nil {
		return creds, nil
	}

	// Backward-compatible loader for old map-based credentials files.
	var legacy map[string]string
	if err := json.Unmarshal(data, &legacy); err != nil {
		return credentialsFile{}, fmt.Errorf("parse credentials: %w", err)
	}
	creds = credentialsFile{
		SchemaVersion:   "credentials:v1-legacy",
		AuthMode:        "api_key",
		APIKey:          legacy["apiKey"],
		ControlPlaneURL: legacy["controlPlaneUrl"],
	}
	return creds, nil
}

func loadCredentials() (apiKey, controlPlaneURL string, err error) {
	creds, err := loadCredentialsFile()
	if err != nil {
		return "", "", err
	}
	cpURL := normalizeOrDefault(creds.ControlPlaneURL, defaultControlPlaneURL)

	// Prefer OAuth access token when available.
	if strings.TrimSpace(creds.AccessToken) != "" {
		return strings.TrimSpace(creds.AccessToken), cpURL, nil
	}
	if strings.TrimSpace(creds.APIKey) != "" {
		return strings.TrimSpace(creds.APIKey), cpURL, nil
	}
	return "", "", errors.New("no usable auth token in credentials (run 'graphene login')")
}

func resolveActiveOrgIDFromCredentials(controlPlaneURL string) string {
	creds, err := loadCredentialsFile()
	if err == nil && strings.TrimSpace(creds.ActiveOrgID) != "" {
		return strings.TrimSpace(creds.ActiveOrgID)
	}
	fallbackOrgID := deriveFallbackOrgID(identityContextResponse{}, creds)

	creds, token, cpURL, err := loadCredentialsForControlPlane(controlPlaneURL)
	if err != nil || strings.TrimSpace(token) == "" {
		return fallbackOrgID
	}

	var identity identityContextResponse
	if err := doAuthenticatedJSONRequest(http.MethodGet, cpURL+"/v1/me", nil, &creds, cpURL, token, &identity); err != nil {
		return fallbackOrgID
	}
	updateCredentialsFromIdentity(&creds, identity)
	resolved := deriveFallbackOrgID(identity, creds)
	if resolved != "" && strings.TrimSpace(creds.ActiveOrgID) == "" {
		creds.ActiveOrgID = resolved
	}
	_ = saveCredentialsFile(creds)
	return resolved
}

func deriveFallbackOrgID(identity identityContextResponse, creds credentialsFile) string {
	if value := strings.TrimSpace(identity.ActiveOrgID); value != "" {
		return value
	}
	if value := strings.TrimSpace(identity.User.UserID); value != "" {
		return value
	}
	if value := strings.TrimSpace(creds.ActiveOrgID); value != "" {
		return value
	}
	if value := strings.TrimSpace(creds.UserID); value != "" {
		return value
	}
	candidate := firstNonEmpty(identity.User.Email, creds.Email)
	if candidate == "" {
		return ""
	}
	local := candidate
	if at := strings.Index(local, "@"); at >= 0 {
		local = local[:at]
	}
	return normalizeOrgIdentifier(local)
}

func normalizeOrgIdentifier(value string) string {
	trimmed := strings.TrimSpace(strings.ToLower(value))
	if trimmed == "" {
		return ""
	}

	var b strings.Builder
	lastHyphen := false
	for _, r := range trimmed {
		switch {
		case r >= 'a' && r <= 'z':
			b.WriteRune(r)
			lastHyphen = false
		case r >= '0' && r <= '9':
			b.WriteRune(r)
			lastHyphen = false
		default:
			if !lastHyphen && b.Len() > 0 {
				b.WriteRune('-')
				lastHyphen = true
			}
		}
	}

	out := strings.Trim(b.String(), "-")
	return out
}

func loadCredentialsForControlPlane(controlPlaneURLOverride string) (credentialsFile, string, string, error) {
	creds, err := loadCredentialsFile()
	if err != nil {
		return credentialsFile{}, "", "", err
	}
	cpURL := normalizeOrDefault(strings.TrimSpace(controlPlaneURLOverride), strings.TrimSpace(os.Getenv("GRAPHENE_CONTROL_PLANE_URL")), strings.TrimSpace(creds.ControlPlaneURL), defaultControlPlaneURL)
	token := strings.TrimSpace(creds.AccessToken)
	if token == "" {
		token = strings.TrimSpace(creds.APIKey)
	}
	if token == "" && strings.TrimSpace(creds.RefreshToken) != "" {
		if err := refreshCredentialsToken(&creds, cpURL); err != nil {
			return credentialsFile{}, "", "", err
		}
		token = strings.TrimSpace(creds.AccessToken)
	}
	if token == "" {
		return credentialsFile{}, "", "", errors.New("no auth token available (run 'graphene login')")
	}
	if err := saveCredentialsFile(creds); err != nil {
		return credentialsFile{}, "", "", fmt.Errorf("persist credentials: %w", err)
	}
	return creds, token, cpURL, nil
}

func doControlPlaneAuthenticatedJSONRequest(controlPlaneURL, method, path string, body any, out any) (string, error) {
	creds, token, cpURL, err := loadCredentialsForControlPlane(controlPlaneURL)
	resolvedControlPlaneURL := normalizeOrDefault(strings.TrimSpace(controlPlaneURL), strings.TrimSpace(os.Getenv("GRAPHENE_CONTROL_PLANE_URL")), defaultControlPlaneURL)
	endpoint := strings.TrimSpace(path)
	if !strings.HasPrefix(endpoint, "http://") && !strings.HasPrefix(endpoint, "https://") {
		if strings.TrimSpace(cpURL) != "" {
			endpoint = strings.TrimRight(cpURL, "/") + "/" + strings.TrimLeft(endpoint, "/")
		} else {
			endpoint = strings.TrimRight(resolvedControlPlaneURL, "/") + "/" + strings.TrimLeft(endpoint, "/")
		}
	}
	if err != nil {
		if fallbackErr := doJSONRequest(method, endpoint, body, "", out); fallbackErr == nil {
			return resolvedControlPlaneURL, nil
		} else {
			return "", fallbackErr
		}
	}
	if err := doAuthenticatedJSONRequest(method, endpoint, body, &creds, cpURL, token, out); err != nil {
		return "", err
	}
	return cpURL, nil
}

func refreshCredentialsToken(creds *credentialsFile, controlPlaneURL string) error {
	if creds == nil {
		return errors.New("credentials are required")
	}
	if strings.TrimSpace(creds.RefreshToken) == "" {
		return errors.New("refresh token is not available")
	}

	var refreshed authSessionEntry
	if err := doJSONRequest(http.MethodPost, strings.TrimRight(controlPlaneURL, "/")+"/v1/auth/refresh", map[string]any{
		"refreshToken": creds.RefreshToken,
	}, "", &refreshed); err != nil {
		return fmt.Errorf("refresh auth token: %w", err)
	}
	creds.AuthMode = "oauth_device"
	creds.AccessToken = strings.TrimSpace(refreshed.AccessToken)
	creds.AccessTokenExpiresAt = strings.TrimSpace(refreshed.AccessTokenExpiresAt)
	creds.RefreshToken = strings.TrimSpace(refreshed.RefreshToken)
	creds.RefreshTokenExpiresAt = strings.TrimSpace(refreshed.RefreshTokenExpiresAt)
	creds.SessionID = strings.TrimSpace(refreshed.SessionID)
	creds.UserID = strings.TrimSpace(refreshed.UserID)
	creds.Email = strings.TrimSpace(refreshed.Email)
	if strings.TrimSpace(refreshed.ActiveOrgID) != "" {
		creds.ActiveOrgID = strings.TrimSpace(refreshed.ActiveOrgID)
	}
	if strings.TrimSpace(refreshed.ActiveProjectID) != "" {
		creds.ActiveProjectID = strings.TrimSpace(refreshed.ActiveProjectID)
	}
	return nil
}

func updateCredentialsFromIdentity(creds *credentialsFile, identity identityContextResponse) {
	if creds == nil {
		return
	}
	if strings.TrimSpace(identity.User.UserID) != "" {
		creds.UserID = strings.TrimSpace(identity.User.UserID)
	}
	if strings.TrimSpace(identity.User.Email) != "" {
		creds.Email = strings.TrimSpace(identity.User.Email)
	}
	if strings.TrimSpace(identity.ActiveOrgID) != "" {
		creds.ActiveOrgID = strings.TrimSpace(identity.ActiveOrgID)
	}
	creds.ActiveProjectID = strings.TrimSpace(identity.ActiveProjectID)
	if strings.TrimSpace(identity.Session.SessionID) != "" {
		creds.SessionID = strings.TrimSpace(identity.Session.SessionID)
	}
}

func doAuthenticatedJSONRequest(method, endpoint string, body any, creds *credentialsFile, controlPlaneURL string, token string, out any) error {
	return doAuthenticatedJSONRequestWithClient(httpClient, method, endpoint, body, creds, controlPlaneURL, token, out)
}

func doAuthenticatedJSONRequestWithClient(client *http.Client, method, endpoint string, body any, creds *credentialsFile, controlPlaneURL string, token string, out any) error {
	if client == nil {
		client = httpClient
	}
	authToken := strings.TrimSpace(token)
	if authToken == "" {
		return errors.New("authorization token is required")
	}
	err := doJSONRequestWithClient(client, method, endpoint, body, authToken, out)
	if err == nil {
		return nil
	}

	if creds == nil || strings.TrimSpace(creds.RefreshToken) == "" {
		return err
	}
	if !strings.Contains(strings.ToLower(err.Error()), "status=401") {
		return err
	}
	controlPlaneURL = normalizeOrDefault(strings.TrimSpace(controlPlaneURL), strings.TrimSpace(creds.ControlPlaneURL), defaultControlPlaneURL)
	if refreshErr := refreshCredentialsToken(creds, controlPlaneURL); refreshErr != nil {
		return err
	}
	if saveErr := saveCredentialsFile(*creds); saveErr != nil {
		return fmt.Errorf("persist refreshed credentials: %w", saveErr)
	}
	return doJSONRequestWithClient(client, method, endpoint, body, strings.TrimSpace(creds.AccessToken), out)
}

func doJSONRequest(method, endpoint string, body any, bearerToken string, out any) error {
	return doJSONRequestWithClient(httpClient, method, endpoint, body, bearerToken, out)
}

func doJSONRequestWithClient(client *http.Client, method, endpoint string, body any, bearerToken string, out any) error {
	if client == nil {
		client = httpClient
	}
	var requestBody io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("marshal request body: %w", err)
		}
		requestBody = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, endpoint, requestBody)
	if err != nil {
		return fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if strings.TrimSpace(bearerToken) != "" {
		req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(bearerToken))
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("request failed: %w", err)
	}
	defer resp.Body.Close()

	rawBody, _ := io.ReadAll(resp.Body)
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("request failed status=%d body=%s", resp.StatusCode, strings.TrimSpace(string(rawBody)))
	}
	if out == nil || len(rawBody) == 0 {
		return nil
	}
	if err := json.Unmarshal(rawBody, out); err != nil {
		return fmt.Errorf("decode response: %w", err)
	}
	return nil
}

func parseCSVValues(raw string) []string {
	values := []string{}
	seen := map[string]struct{}{}
	for _, token := range strings.Split(raw, ",") {
		normalized := strings.TrimSpace(token)
		if normalized == "" {
			continue
		}
		lowered := strings.ToLower(normalized)
		if _, ok := seen[lowered]; ok {
			continue
		}
		seen[lowered] = struct{}{}
		values = append(values, lowered)
	}
	return values
}

func nonEmpty(value string, fallback string) string {
	if strings.TrimSpace(value) == "" {
		return fallback
	}
	return value
}

// --- Status Command ---

func executeStatus(args []string) (string, error) {
	fs := flag.NewFlagSet("status", flag.ContinueOnError)
	deploymentID := fs.String("deployment-id", "", "deployment ID to check status")
	controlPlaneURL := fs.String("control-plane-url", "", "control-plane URL override")
	if err := fs.Parse(args); err != nil {
		return "", err
	}

	if *deploymentID == "" {
		return "", errors.New("--deployment-id is required")
	}

	cpURL := *controlPlaneURL
	if cpURL == "" {
		if _, stored, err := loadCredentials(); err == nil && stored != "" {
			cpURL = stored
		} else {
			cpURL = defaultControlPlaneURL
		}
	}

	apiKey, _, _ := loadCredentials()

	req, err := http.NewRequest(http.MethodGet,
		strings.TrimRight(cpURL, "/")+"/v1/deployments/"+*deploymentID, nil)
	if err != nil {
		return "", fmt.Errorf("create status request: %w", err)
	}
	if apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}

	resp, err := httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("status request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return "", fmt.Errorf("status failed status=%d body=%s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var status deploymentStatusResponse
	if err := json.NewDecoder(resp.Body).Decode(&status); err != nil {
		return "", fmt.Errorf("decode status response: %w", err)
	}

	out := fmt.Sprintf("Deployment: %s\nStatus: %s\nEnvironment: %s",
		status.DeploymentID, status.Status, status.Environment)
	if status.URL != "" {
		out += fmt.Sprintf("\nURL: %s", status.URL)
	}
	if status.ImageURI != "" {
		out += fmt.Sprintf("\nImage: %s", status.ImageURI)
	}
	if status.Version > 0 {
		out += fmt.Sprintf("\nVersion: %d", status.Version)
	}
	return out, nil
}

// --- Logs Command ---

func executeLogs(args []string) (string, error) {
	fs := flag.NewFlagSet("logs", flag.ContinueOnError)
	deploymentID := fs.String("deployment-id", "", "deployment ID to fetch logs for")
	tail := fs.Int("tail", 200, "number of log lines to fetch")
	controlPlaneURL := fs.String("control-plane-url", "", "control-plane URL override")
	if err := fs.Parse(args); err != nil {
		return "", err
	}

	if *deploymentID == "" {
		return "", errors.New("--deployment-id is required")
	}

	cpURL := *controlPlaneURL
	if cpURL == "" {
		if _, stored, err := loadCredentials(); err == nil && stored != "" {
			cpURL = stored
		} else {
			cpURL = defaultControlPlaneURL
		}
	}

	apiKey, _, _ := loadCredentials()

	reqURL := fmt.Sprintf("%s/v1/deployments/%s/logs?tail=%d",
		strings.TrimRight(cpURL, "/"), *deploymentID, *tail)
	req, err := http.NewRequest(http.MethodGet, reqURL, nil)
	if err != nil {
		return "", fmt.Errorf("create logs request: %w", err)
	}
	if apiKey != "" {
		req.Header.Set("Authorization", "Bearer "+apiKey)
	}

	resp, err := httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("logs request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		return "", fmt.Errorf("logs failed status=%d body=%s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var logsResp logsResponse
	if err := json.NewDecoder(resp.Body).Decode(&logsResp); err != nil {
		return "", fmt.Errorf("decode logs response: %w", err)
	}

	if logsResp.Logs == "" {
		return "[no logs available]", nil
	}
	return logsResp.Logs, nil
}
