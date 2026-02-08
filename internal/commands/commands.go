package commands

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const defaultControlPlaneURL = "http://127.0.0.1:18080"
const defaultDataPlaneURL = "http://127.0.0.1:18081"
const defaultWorkerRuntimeURL = "http://127.0.0.1:18082"
const defaultReplayServiceURL = "http://127.0.0.1:19083"
const defaultMigrationGeneratedAt = "2026-01-01T00:00:00Z"

var supported = map[string]string{
	"init":      "graphene init: initialized project config (mock)",
	"run":       "graphene run: started remote run flow (mock)",
	"dev":       "graphene dev: internal validation flow (mock)",
	"history":   "graphene history: fetched deployment audit events (mock)",
	"rollback":  "graphene rollback: rolled back deployment (mock)",
	"migration": "graphene migration: imported legacy service (mock)",
}

var httpClient = &http.Client{Timeout: 3 * time.Second}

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
	case "run":
		return executeRun(args[1:])
	case "dev":
		return executeDev(args[1:])
	case "history":
		return executeHistory(args[1:])
	case "preview":
		return executePreview(args[1:])
	case "deploy":
		return executeDeploy(args[1:])
	case "rollback":
		return executeRollback(args[1:])
	case "replay":
		return executeReplay(args[1:])
	case "migration":
		return executeMigration(args[1:])
	}

	out, ok := supported[cmd]
	if !ok {
		return Usage(), fmt.Errorf("unsupported command %q", cmd)
	}
	return out, nil
}

func Usage() string {
	return "usage: graphene <init|run|dev|history|preview|deploy|rollback|replay|migration>"
}

type deployOptions struct {
	ControlPlaneURL    string
	ProjectID          string
	Environment        string
	ArtifactID         string
	ArtifactDigest     string
	RuntimeProfileHash string
}

type initOptions struct {
	ControlPlaneURL string
	OrgID           string
	Name            string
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

type invokeOptions struct {
	DataPlaneURL   string
	ProjectID      string
	RequestID      string
	IdempotencyKey string
	Input          string
	RunSessionID   string
	RunCommand     []string
	RunCommandLine string
}

type runOptions struct {
	ControlPlaneURL string
	DataPlaneURL    string
	ProjectID       string
	RequestID       string
	IdempotencyKey  string
	Command         []string
}

type runStatusOptions struct {
	ControlPlaneURL string
	SessionID       string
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
	ExecutionSource string `json:"executionSource"`
	ExecutionReason string `json:"executionReason"`
}

type createRunSessionRequest struct {
	ProjectID string   `json:"projectId"`
	RequestID string   `json:"requestId"`
	Command   []string `json:"command"`
}

type runSessionResponse struct {
	SessionID   string   `json:"sessionId"`
	ProjectID   string   `json:"projectId,omitempty"`
	RequestID   string   `json:"requestId,omitempty"`
	Command     []string `json:"command,omitempty"`
	CommandLine string   `json:"commandLine,omitempty"`
	Status      string   `json:"status,omitempty"`
	CreatedAt   string   `json:"createdAt,omitempty"`
}

type createDeploymentRequest struct {
	ProjectID          string `json:"projectId"`
	ArtifactID         string `json:"artifactId,omitempty"`
	Environment        string `json:"environment"`
	ArtifactDigest     string `json:"artifactDigest"`
	RuntimeProfileHash string `json:"runtimeProfileHash"`
}

type deploymentResponse struct {
	ArtifactID               string `json:"artifactId"`
	DeploymentID             string `json:"deploymentId"`
	Environment              string `json:"environment"`
	Status                   string `json:"status"`
	RollbackTargetDeployment string `json:"rollbackTargetDeploymentId"`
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

	reqBody := createDeploymentRequest{
		ProjectID:          opts.ProjectID,
		ArtifactID:         opts.ArtifactID,
		Environment:        opts.Environment,
		ArtifactDigest:     opts.ArtifactDigest,
		RuntimeProfileHash: opts.RuntimeProfileHash,
	}
	payload, err := json.Marshal(reqBody)
	if err != nil {
		return "", fmt.Errorf("marshal deployment request: %w", err)
	}

	resp, err := httpClient.Post(
		strings.TrimRight(opts.ControlPlaneURL, "/")+"/v1/deployments",
		"application/json",
		bytes.NewReader(payload),
	)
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
	return out, nil
}

func executeInit(args []string) (string, error) {
	if len(args) == 0 {
		return "graphene init: initialized project config (mock)", nil
	}

	opts, err := parseInitOptions(args)
	if err != nil {
		return Usage(), err
	}

	payload, err := json.Marshal(createProjectRequest{
		OrgID: opts.OrgID,
		Name:  opts.Name,
	})
	if err != nil {
		return "", fmt.Errorf("marshal init project request: %w", err)
	}

	resp, err := httpClient.Post(
		strings.TrimRight(opts.ControlPlaneURL, "/")+"/v1/projects",
		"application/json",
		bytes.NewReader(payload),
	)
	if err != nil {
		return "", fmt.Errorf("init project request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusCreated {
		body, _ := io.ReadAll(resp.Body)
		return "", fmt.Errorf("init project failed status=%d body=%s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var project projectResponse
	if err := json.NewDecoder(resp.Body).Decode(&project); err != nil {
		return "", fmt.Errorf("decode init project response: %w", err)
	}
	return fmt.Sprintf(
		"graphene init: projectId=%s orgId=%s name=%s",
		project.ProjectID,
		project.OrgID,
		project.Name,
	), nil
}

func executeDev(args []string) (string, error) {
	if len(args) == 0 {
		return "graphene dev: internal validation flow (mock)", nil
	}

	opts, err := parseDevOptions(args)
	if err != nil {
		return Usage(), err
	}
	return executeInvokeFlow("dev", opts)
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
		RunSessionID:   runSession.SessionID,
		RunCommand:     append([]string{}, opts.Command...),
		RunCommandLine: strings.Join(opts.Command, " "),
	}
	return executeInvokeFlow("run", invokeOpts)
}

func bootstrapRunSession(opts runOptions) (runSessionResponse, error) {
	payload, err := json.Marshal(createRunSessionRequest{
		ProjectID: opts.ProjectID,
		RequestID: opts.RequestID,
		Command:   append([]string{}, opts.Command...),
	})
	if err != nil {
		return runSessionResponse{}, fmt.Errorf("marshal run session request: %w", err)
	}

	baseURL := strings.TrimRight(opts.ControlPlaneURL, "/")
	resp, err := httpClient.Post(baseURL+"/v1/run-sessions", "application/json", bytes.NewReader(payload))
	if err != nil {
		return runSessionResponse{}, fmt.Errorf("run session request failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusCreated {
		body, _ := io.ReadAll(resp.Body)
		return runSessionResponse{}, fmt.Errorf("run session failed status=%d body=%s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var session runSessionResponse
	if err := json.NewDecoder(resp.Body).Decode(&session); err != nil {
		return runSessionResponse{}, fmt.Errorf("decode run session response: %w", err)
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
	admitPayload, err := json.Marshal(admitRequest{
		RequestID:      opts.RequestID,
		ProjectID:      opts.ProjectID,
		IdempotencyKey: opts.IdempotencyKey,
	})
	if err != nil {
		return "", fmt.Errorf("marshal %s admit request: %w", commandName, err)
	}

	admitResp, err := httpClient.Post(baseURL+"/v1/admit", "application/json", bytes.NewReader(admitPayload))
	if err != nil {
		return "", fmt.Errorf("%s admit request failed: %w", commandName, err)
	}
	defer admitResp.Body.Close()
	if admitResp.StatusCode != http.StatusAccepted {
		body, _ := io.ReadAll(admitResp.Body)
		return "", fmt.Errorf("%s admit failed status=%d body=%s", commandName, admitResp.StatusCode, strings.TrimSpace(string(body)))
	}

	var admitResult admitResponse
	if err := json.NewDecoder(admitResp.Body).Decode(&admitResult); err != nil {
		return "", fmt.Errorf("decode %s admit response: %w", commandName, err)
	}
	if strings.TrimSpace(admitResult.QueueID) == "" {
		return "", fmt.Errorf("%s admit response missing queueId", commandName)
	}

	schedulePayload, err := json.Marshal(scheduleRequest{QueueID: admitResult.QueueID})
	if err != nil {
		return "", fmt.Errorf("marshal %s schedule request: %w", commandName, err)
	}
	scheduleResp, err := httpClient.Post(baseURL+"/v1/schedule", "application/json", bytes.NewReader(schedulePayload))
	if err != nil {
		return "", fmt.Errorf("%s schedule request failed: %w", commandName, err)
	}
	defer scheduleResp.Body.Close()
	if scheduleResp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(scheduleResp.Body)
		return "", fmt.Errorf("%s schedule failed status=%d body=%s", commandName, scheduleResp.StatusCode, strings.TrimSpace(string(body)))
	}

	var scheduleResult scheduleResponse
	if err := json.NewDecoder(scheduleResp.Body).Decode(&scheduleResult); err != nil {
		return "", fmt.Errorf("decode %s schedule response: %w", commandName, err)
	}

	invokeBody := map[string]any{"input": opts.Input}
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

	invokePayload, err := json.Marshal(invokeRequest{
		QueueID: admitResult.QueueID,
		Payload: invokeBody,
	})
	if err != nil {
		return "", fmt.Errorf("marshal %s invoke request: %w", commandName, err)
	}
	invokeResp, err := httpClient.Post(baseURL+"/v1/invoke", "application/json", bytes.NewReader(invokePayload))
	if err != nil {
		return "", fmt.Errorf("%s invoke request failed: %w", commandName, err)
	}
	defer invokeResp.Body.Close()
	if invokeResp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(invokeResp.Body)
		return "", fmt.Errorf("%s invoke failed status=%d body=%s", commandName, invokeResp.StatusCode, strings.TrimSpace(string(body)))
	}

	var invokeResult invokeResponse
	if err := json.NewDecoder(invokeResp.Body).Decode(&invokeResult); err != nil {
		return "", fmt.Errorf("decode %s invoke response: %w", commandName, err)
	}
	runSessionSegment := ""
	if strings.TrimSpace(opts.RunSessionID) != "" {
		runSessionSegment = fmt.Sprintf(" runSessionId=%s", strings.TrimSpace(opts.RunSessionID))
	}
	return fmt.Sprintf(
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
	), nil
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
	fs.StringVar(&opts.ControlPlaneURL, "control-plane-url", "", "control plane base URL")
	fs.StringVar(&opts.ProjectID, "project-id", "", "project id")
	fs.StringVar(&opts.Environment, "environment", "", "deployment environment")
	fs.StringVar(&opts.ArtifactID, "artifact-id", "", "artifact id")
	fs.StringVar(&opts.ArtifactDigest, "artifact-digest", "", "artifact digest")
	fs.StringVar(&opts.RuntimeProfileHash, "runtime-profile-hash", "", "runtime profile hash")

	if err := fs.Parse(args); err != nil {
		return deployOptions{}, fmt.Errorf("invalid deploy flags: %w", err)
	}
	if fs.NArg() > 0 {
		return deployOptions{}, fmt.Errorf("unexpected deploy args: %s", strings.Join(fs.Args(), " "))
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
		return deployOptions{}, errors.New("deploy: --environment is required")
	}
	if opts.ArtifactID == "" && opts.ArtifactDigest == "" {
		return deployOptions{}, errors.New("deploy: one of --artifact-id or --artifact-digest is required")
	}
	if opts.RuntimeProfileHash == "" {
		return deployOptions{}, errors.New("deploy: --runtime-profile-hash is required")
	}

	return opts, nil
}

func parseInitOptions(args []string) (initOptions, error) {
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	fs.SetOutput(io.Discard)

	var opts initOptions
	fs.StringVar(&opts.ControlPlaneURL, "control-plane-url", "", "control plane base URL")
	fs.StringVar(&opts.OrgID, "org-id", "", "organization id")
	fs.StringVar(&opts.Name, "name", "", "project name")

	if err := fs.Parse(args); err != nil {
		return initOptions{}, fmt.Errorf("invalid init flags: %w", err)
	}
	if fs.NArg() > 0 {
		return initOptions{}, fmt.Errorf("unexpected init args: %s", strings.Join(fs.Args(), " "))
	}

	opts.ControlPlaneURL = normalizeOrDefault(
		opts.ControlPlaneURL,
		os.Getenv("GRAPHENE_CONTROL_PLANE_URL"),
		defaultControlPlaneURL,
	)
	opts.OrgID = strings.TrimSpace(opts.OrgID)
	opts.Name = strings.TrimSpace(opts.Name)
	if opts.OrgID == "" {
		return initOptions{}, errors.New("init: --org-id is required")
	}
	if opts.Name == "" {
		return initOptions{}, errors.New("init: --name is required")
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
	fs.StringVar(&opts.IdempotencyKey, "idempotency-key", "", "idempotency key")

	if err := fs.Parse(args); err != nil {
		return runOptions{}, fmt.Errorf("invalid run flags: %w", err)
	}
	if fs.NArg() == 0 {
		return runOptions{}, errors.New("run: command is required after --")
	}

	opts.ControlPlaneURL = normalizeOrDefault(
		opts.ControlPlaneURL,
		os.Getenv("GRAPHENE_CONTROL_PLANE_URL"),
		defaultControlPlaneURL,
	)
	opts.DataPlaneURL = normalizeOrDefault(
		opts.DataPlaneURL,
		os.Getenv("GRAPHENE_DATA_PLANE_URL"),
		defaultDataPlaneURL,
	)
	opts.ProjectID = strings.TrimSpace(opts.ProjectID)
	opts.RequestID = strings.TrimSpace(opts.RequestID)
	opts.IdempotencyKey = strings.TrimSpace(opts.IdempotencyKey)
	opts.Command = sanitizeCommand(fs.Args())
	if opts.ProjectID == "" {
		return runOptions{}, errors.New("run: --project-id is required")
	}
	if opts.RequestID == "" {
		return runOptions{}, errors.New("run: --request-id is required")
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

func parseDevOptions(args []string) (invokeOptions, error) {
	return parseInvokeOptions("dev", args)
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

func normalizeOrDefault(values ...string) string {
	for _, v := range values {
		trimmed := strings.TrimSpace(v)
		if trimmed != "" {
			return trimmed
		}
	}
	return ""
}
