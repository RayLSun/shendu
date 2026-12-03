package api

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/RayLSun/shendu/internal/domain"
	"github.com/RayLSun/shendu/internal/store"
	"gopkg.in/yaml.v3"
)

type testServer struct {
	store  *store.Store
	server *httptest.Server
}

func newTestServer(t *testing.T) *testServer {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "shendu.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	ctx := context.Background()
	if err := st.Migrate(ctx); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if _, err := st.EnsureWorkspace(ctx, "test-owner", "API 测试神都"); err != nil {
		t.Fatalf("ensure workspace: %v", err)
	}
	ts := httptest.NewServer(New(st, nil, "http://127.0.0.1:8787").Handler())
	t.Cleanup(ts.Close)
	return &testServer{store: st, server: ts}
}

func (ts *testServer) request(t *testing.T, method, path, token, idempotency string, body any) (int, []byte) {
	t.Helper()
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal request: %v", err)
		}
		reader = bytes.NewReader(data)
	}
	req, err := http.NewRequest(method, ts.server.URL+path, reader)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if idempotency != "" {
		req.Header.Set("Idempotency-Key", idempotency)
	}
	resp, err := ts.server.Client().Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read response: %v", err)
	}
	return resp.StatusCode, data
}

func (ts *testServer) connect(t *testing.T, name string) domain.AgentConnectResponse {
	t.Helper()
	status, data := ts.request(t, http.MethodPost, "/api/v1/agents/connect", "", "", domain.AgentConnectRequest{
		Name: name, Kind: "test", Platform: "test",
	})
	if status != http.StatusOK {
		t.Fatalf("connect %s status = %d, body = %s", name, status, data)
	}
	var result domain.AgentConnectResponse
	if err := json.Unmarshal(data, &result); err != nil {
		t.Fatalf("decode connect response: %v", err)
	}
	if result.Token == "" || result.Agent.ID == "" {
		t.Fatalf("connect response missing token or agent: %+v", result)
	}
	return result
}

func (ts *testServer) createTask(t *testing.T, title string) domain.Task {
	t.Helper()
	status, data := ts.request(t, http.MethodPost, "/api/v1/tasks", "", "", domain.CreateTaskRequest{
		Title: title, District: "technology", Scale: "standard",
		Subtasks: []string{"阶段一", "阶段二"},
	})
	if status != http.StatusCreated {
		t.Fatalf("create task status = %d, body = %s", status, data)
	}
	var task domain.Task
	if err := json.Unmarshal(data, &task); err != nil {
		t.Fatalf("decode task: %v", err)
	}
	return task
}

func TestRequiresAgentTokenForClaim(t *testing.T) {
	ts := newTestServer(t)
	task := ts.createTask(t, "需要认证的大楼")

	status, data := ts.request(t, http.MethodPost, "/api/v1/tasks/"+task.ID+"/claim", "", "", map[string]int{"lease_seconds": 60})
	if status != http.StatusUnauthorized {
		t.Fatalf("missing token status = %d, want 401, body = %s", status, data)
	}

	status, data = ts.request(t, http.MethodPost, "/api/v1/tasks/"+task.ID+"/claim", "sd_invalid", "", map[string]int{"lease_seconds": 60})
	if status != http.StatusUnauthorized {
		t.Fatalf("invalid token status = %d, want 401, body = %s", status, data)
	}
}

func TestOnboardingEndpointReturnsLocalExecutable(t *testing.T) {
	ts := newTestServer(t)
	status, data := ts.request(t, http.MethodGet, "/api/v1/onboarding", "", "", nil)
	if status != http.StatusOK {
		t.Fatalf("onboarding status = %d, body = %s", status, data)
	}
	var info onboardingInfo
	if err := json.Unmarshal(data, &info); err != nil {
		t.Fatalf("decode onboarding response: %v", err)
	}
	if !filepath.IsAbs(info.Executable) {
		t.Fatalf("onboarding executable = %q, want absolute path", info.Executable)
	}
	if strings.TrimSpace(info.Command) == "" {
		t.Fatal("onboarding command is empty")
	}
	if info.BaseURL != "http://127.0.0.1:8787" {
		t.Fatalf("onboarding base URL = %q", info.BaseURL)
	}
	if info.Version != localVersion {
		t.Fatalf("onboarding version = %q, want %q", info.Version, localVersion)
	}
}

func TestConnectIsLoopbackOnly(t *testing.T) {
	ts := newTestServer(t)
	body := bytes.NewBufferString(`{"name":"remote-agent","kind":"test","platform":"test"}`)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/agents/connect", body)
	req.RemoteAddr = "203.0.113.10:4321"
	req.Header.Set("Content-Type", "application/json")

	recorder := httptest.NewRecorder()
	New(ts.store, nil, "http://127.0.0.1:8787").Handler().ServeHTTP(recorder, req)
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("remote connect status = %d, want 403, body = %s", recorder.Code, recorder.Body.String())
	}
}

func TestAgentTokenCannotCrossWorkspace(t *testing.T) {
	ts := newTestServer(t)
	ctx := context.Background()
	now := time.Now().UTC()
	otherWorkspaceID := domain.NewID()
	otherAgentID := domain.NewID()
	const otherToken = "sd_other_workspace_token"

	if _, err := ts.store.DB().ExecContext(ctx, `
		INSERT INTO workspaces (id, owner_id, kind, name, description, created_at, updated_at)
		VALUES (?, ?, ?, ?, '', ?, ?)`,
		otherWorkspaceID, "other-owner", domain.WorkspaceKindLocal, "其他神都", now, now,
	); err != nil {
		t.Fatalf("insert other workspace: %v", err)
	}
	if _, err := ts.store.DB().ExecContext(ctx, `
		INSERT INTO agents (id, workspace_id, name, kind, platform, scopes, last_seen_at, created_at)
		VALUES (?, ?, 'other-agent', 'test', 'test', '[]', ?, ?)`,
		otherAgentID, otherWorkspaceID, now, now,
	); err != nil {
		t.Fatalf("insert other agent: %v", err)
	}
	if _, err := ts.store.DB().ExecContext(ctx, `
		INSERT INTO agent_tokens (id, workspace_id, agent_id, token_hash, scopes, created_at)
		VALUES (?, ?, ?, ?, '[]', ?)`,
		domain.NewID(), otherWorkspaceID, otherAgentID, hashToken(otherToken), now,
	); err != nil {
		t.Fatalf("insert other token: %v", err)
	}

	status, data := ts.request(t, http.MethodGet, "/api/v1/agents/me", otherToken, "", nil)
	if status != http.StatusUnauthorized {
		t.Fatalf("cross-workspace token status = %d, want 401, body = %s", status, data)
	}
	event := domain.AgentEvent{
		SchemaVersion: "1.0",
		EventType:     domain.AgentEventSessionStarted,
		OccurredAt:    now,
		Source:        domain.AgentEventSource{Adapter: "test", Agent: "other-agent", HostID: "host"},
		Workspace:     domain.AgentEventWorkspace{ProjectKey: "project-other"},
		Session:       domain.AgentEventSession{ExternalSessionID: "session-other"},
	}
	status, data = ts.request(t, http.MethodPost, "/api/v1/agent-events", otherToken, "cross-workspace-event", event)
	if status != http.StatusUnauthorized {
		t.Fatalf("cross-workspace agent event status = %d, want 401, body = %s", status, data)
	}
	status, data = ts.request(t, http.MethodPost, "/api/v1/project-links", otherToken, "cross-workspace-link", domain.ProjectLinkRequest{
		ProjectKey: "project-other", Title: "其他工作区",
	})
	if status != http.StatusUnauthorized {
		t.Fatalf("cross-workspace project link status = %d, want 401, body = %s", status, data)
	}
}

func TestAgentEventAPIRequiresBearerToken(t *testing.T) {
	ts := newTestServer(t)
	event := domain.AgentEvent{
		SchemaVersion: "1.0",
		EventType:     domain.AgentEventSessionStarted,
		OccurredAt:    time.Now().UTC(),
		Source:        domain.AgentEventSource{Adapter: "test", Agent: "event-agent", HostID: "host-a"},
		Workspace:     domain.AgentEventWorkspace{ProjectKey: "project-auth"},
		Session:       domain.AgentEventSession{ExternalSessionID: "session-auth"},
	}
	for _, token := range []string{"", "sd_invalid"} {
		status, data := ts.request(t, http.MethodPost, "/api/v1/agent-events", token, "", event)
		if status != http.StatusUnauthorized {
			t.Fatalf("token %q status = %d, want 401, body = %s", token, status, data)
		}
	}
}

func TestAgentEventAPIAcceptsAndReplaysIdempotencyKey(t *testing.T) {
	ts := newTestServer(t)
	agent := ts.connect(t, "event-api-agent")
	event := domain.AgentEvent{
		SchemaVersion: "1.0",
		EventType:     domain.AgentEventTurnStarted,
		OccurredAt:    time.Now().UTC(),
		Source:        domain.AgentEventSource{Adapter: "test-api", Agent: agent.Agent.Name, HostID: "host-api"},
		Workspace:     domain.AgentEventWorkspace{ProjectKey: "project-api-event", ProjectTitle: "API 事件大楼"},
		Session:       domain.AgentEventSession{ExternalSessionID: "session-api", ExternalTurnID: "turn-api"},
		Payload:       map[string]any{"summary": "开始执行"},
	}
	status, data := ts.request(t, http.MethodPost, "/api/v1/agent-events", agent.Token, "event-api-key", event)
	if status != http.StatusAccepted {
		t.Fatalf("first event status = %d, body = %s", status, data)
	}
	var first domain.AgentEventResult
	if err := json.Unmarshal(data, &first); err != nil {
		t.Fatalf("decode first event: %v", err)
	}
	if !first.Accepted || first.Replay || first.TaskID == "" || first.ExecutionID == "" {
		t.Fatalf("unexpected first event result: %+v", first)
	}

	status, data = ts.request(t, http.MethodPost, "/api/v1/agent-events", agent.Token, "event-api-key", event)
	if status != http.StatusAccepted {
		t.Fatalf("replay event status = %d, body = %s", status, data)
	}
	var replay domain.AgentEventResult
	if err := json.Unmarshal(data, &replay); err != nil {
		t.Fatalf("decode replay event: %v", err)
	}
	if !replay.Replay || replay.EventID != first.EventID || replay.TaskID != first.TaskID || replay.ExecutionID != first.ExecutionID {
		t.Fatalf("replay did not return original result: first=%+v replay=%+v", first, replay)
	}
}

func TestProjectLinkAPIAllowsLoopbackAndRejectsRemoteAnonymous(t *testing.T) {
	ts := newTestServer(t)
	task := ts.createTask(t, "项目关联大楼")
	reqBody := domain.ProjectLinkRequest{
		ProjectKey: "git:example.com/project-link.git", TaskID: task.ID, Title: task.Title,
	}
	status, data := ts.request(t, http.MethodPost, "/api/v1/project-links", "", "project-link-loopback", reqBody)
	if status != http.StatusCreated {
		t.Fatalf("loopback project link status = %d, body = %s", status, data)
	}
	var link domain.ProjectLink
	if err := json.Unmarshal(data, &link); err != nil {
		t.Fatalf("decode project link: %v", err)
	}
	if link.TaskID != task.ID || link.ProjectKey != reqBody.ProjectKey {
		t.Fatalf("unexpected project link: %+v", link)
	}

	remoteBody, err := json.Marshal(reqBody)
	if err != nil {
		t.Fatalf("marshal remote link: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/v1/project-links", bytes.NewReader(remoteBody))
	req.RemoteAddr = "203.0.113.30:4567"
	req.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	New(ts.store, nil, "http://127.0.0.1:8787").Handler().ServeHTTP(recorder, req)
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("remote anonymous link status = %d, want 401, body = %s", recorder.Code, recorder.Body.String())
	}
}

func TestProjectLinkAPIIdempotencyAndConflict(t *testing.T) {
	ts := newTestServer(t)
	firstTask := ts.createTask(t, "第一栋关联楼")
	secondTask := ts.createTask(t, "第二栋关联楼")
	reqBody := domain.ProjectLinkRequest{
		ProjectKey: "git:example.com/link-idempotency.git", TaskID: firstTask.ID, Title: firstTask.Title,
	}
	status, data := ts.request(t, http.MethodPost, "/api/v1/project-links", "", "link-key", reqBody)
	if status != http.StatusCreated {
		t.Fatalf("first link status = %d, body = %s", status, data)
	}
	var first domain.ProjectLink
	if err := json.Unmarshal(data, &first); err != nil {
		t.Fatalf("decode first link: %v", err)
	}
	status, data = ts.request(t, http.MethodPost, "/api/v1/project-links", "", "link-key", reqBody)
	if status != http.StatusCreated {
		t.Fatalf("replay link status = %d, body = %s", status, data)
	}
	var replay domain.ProjectLink
	if err := json.Unmarshal(data, &replay); err != nil {
		t.Fatalf("decode replay link: %v", err)
	}
	if replay.ID != first.ID || replay.TaskID != first.TaskID {
		t.Fatalf("link replay changed result: first=%+v replay=%+v", first, replay)
	}
	conflict := reqBody
	conflict.TaskID = secondTask.ID
	conflict.Title = secondTask.Title
	status, data = ts.request(t, http.MethodPost, "/api/v1/project-links", "", "link-conflict-key", conflict)
	if status != http.StatusConflict {
		t.Fatalf("conflicting link status = %d, want 409, body = %s", status, data)
	}
}

func TestProjectLinkAPIList(t *testing.T) {
	ts := newTestServer(t)
	task := ts.createTask(t, "可列出关联楼")
	projectKey := "git:example.com/list-links.git"
	status, data := ts.request(t, http.MethodPost, "/api/v1/project-links", "", "list-link", domain.ProjectLinkRequest{
		ProjectKey: projectKey, TaskID: task.ID, Title: task.Title,
	})
	if status != http.StatusCreated {
		t.Fatalf("create link status = %d, body = %s", status, data)
	}
	status, data = ts.request(t, http.MethodGet, "/api/v1/project-links", "", "", nil)
	if status != http.StatusOK {
		t.Fatalf("list links status = %d, body = %s", status, data)
	}
	var result struct {
		ProjectLinks []domain.ProjectLink `json:"project_links"`
	}
	if err := json.Unmarshal(data, &result); err != nil {
		t.Fatalf("decode links: %v", err)
	}
	if len(result.ProjectLinks) != 1 || result.ProjectLinks[0].ProjectKey != projectKey {
		t.Fatalf("unexpected project links: %+v", result.ProjectLinks)
	}
}

func TestClaimReplayConflictAndHandoffTakeover(t *testing.T) {
	ts := newTestServer(t)
	task := ts.createTask(t, "可交接的大楼")
	agentA := ts.connect(t, "agent-a")
	agentB := ts.connect(t, "agent-b")

	status, data := ts.request(t, http.MethodPost, "/api/v1/tasks/"+task.ID+"/claim", agentA.Token, "claim-a", map[string]int{"lease_seconds": 600})
	if status != http.StatusOK {
		t.Fatalf("agent A claim status = %d, body = %s", status, data)
	}
	var first domain.ClaimResult
	if err := json.Unmarshal(data, &first); err != nil {
		t.Fatalf("decode first claim: %v", err)
	}

	status, data = ts.request(t, http.MethodPost, "/api/v1/tasks/"+task.ID+"/claim", agentA.Token, "claim-a", map[string]int{"lease_seconds": 600})
	if status != http.StatusOK {
		t.Fatalf("claim replay status = %d, body = %s", status, data)
	}
	var replay domain.ClaimResult
	if err := json.Unmarshal(data, &replay); err != nil {
		t.Fatalf("decode replay: %v", err)
	}
	if replay.Execution.ID != first.Execution.ID || replay.Lease.ID != first.Lease.ID {
		t.Fatalf("claim replay did not return the original result: first=%+v replay=%+v", first, replay)
	}

	status, data = ts.request(t, http.MethodPost, "/api/v1/tasks/"+task.ID+"/claim", agentB.Token, "claim-b", map[string]int{"lease_seconds": 600})
	if status != http.StatusConflict {
		t.Fatalf("concurrent claim status = %d, want 409, body = %s", status, data)
	}

	status, data = ts.request(t, http.MethodPost, "/api/v1/tasks/"+task.ID+"/handoffs", agentA.Token, "handoff-a", domain.HandoffRequest{
		Goal: "交给下一个 Agent", StatusSummary: "阶段已完成", NextActions: []string{"继续施工"},
	})
	if status != http.StatusCreated {
		t.Fatalf("handoff status = %d, body = %s", status, data)
	}

	status, data = ts.request(t, http.MethodPost, "/api/v1/tasks/"+task.ID+"/claim", agentB.Token, "claim-b-after-handoff", map[string]int{"lease_seconds": 600})
	if status != http.StatusOK {
		t.Fatalf("takeover claim status = %d, body = %s", status, data)
	}
	var takeover domain.ClaimResult
	if err := json.Unmarshal(data, &takeover); err != nil {
		t.Fatalf("decode takeover: %v", err)
	}
	if takeover.Execution.AgentID != agentB.Agent.ID {
		t.Fatalf("takeover execution agent = %s, want %s", takeover.Execution.AgentID, agentB.Agent.ID)
	}
}

func TestCheckpointIdempotency(t *testing.T) {
	ts := newTestServer(t)
	task := ts.createTask(t, "检查点大楼")
	agent := ts.connect(t, "checkpoint-agent")
	if status, data := ts.request(t, http.MethodPost, "/api/v1/tasks/"+task.ID+"/claim", agent.Token, "checkpoint-claim", nil); status != http.StatusOK {
		t.Fatalf("claim status = %d, body = %s", status, data)
	}
	progress := 42
	body := domain.CheckpointRequest{Summary: "已完成一半", Next: "继续", Progress: &progress}
	status, data := ts.request(t, http.MethodPost, "/api/v1/tasks/"+task.ID+"/checkpoints", agent.Token, "checkpoint-key", body)
	if status != http.StatusCreated {
		t.Fatalf("checkpoint status = %d, body = %s", status, data)
	}
	var first domain.Event
	if err := json.Unmarshal(data, &first); err != nil {
		t.Fatalf("decode checkpoint: %v", err)
	}
	status, data = ts.request(t, http.MethodPost, "/api/v1/tasks/"+task.ID+"/checkpoints", agent.Token, "checkpoint-key", body)
	if status != http.StatusCreated {
		t.Fatalf("checkpoint replay status = %d, body = %s", status, data)
	}
	var replay domain.Event
	if err := json.Unmarshal(data, &replay); err != nil {
		t.Fatalf("decode checkpoint replay: %v", err)
	}
	if replay.ID != first.ID {
		t.Fatalf("checkpoint replay id = %s, want %s", replay.ID, first.ID)
	}
}

func TestImportRejectsUnsupportedFormat(t *testing.T) {
	ts := newTestServer(t)
	status, data := ts.request(t, http.MethodPost, "/api/v1/workspace/import", "", "", map[string]int{"format_version": 99})
	if status != http.StatusConflict {
		t.Fatalf("unsupported import status = %d, want 409, body = %s", status, data)
	}
}

func TestCityEndpointReturnsPalaceAndBuildings(t *testing.T) {
	ts := newTestServer(t)
	task := ts.createTask(t, "城市接口大楼")
	status, data := ts.request(t, http.MethodGet, "/api/v1/city", "", "", nil)
	if status != http.StatusOK {
		t.Fatalf("city status = %d, body = %s", status, data)
	}
	var city domain.City
	if err := json.Unmarshal(data, &city); err != nil {
		t.Fatalf("decode city: %v", err)
	}
	if city.Palace.X != 0 || city.Palace.Z != 0 {
		t.Fatalf("palace not centered: %+v", city.Palace)
	}
	if len(city.Buildings) != 1 || city.Buildings[0].ID != task.ID {
		t.Fatalf("city buildings = %+v, want task %s", city.Buildings, task.ID)
	}
	if fmt.Sprintf("%.0f", city.Buffer) != "40" {
		t.Fatalf("palace buffer = %v, want 40", city.Buffer)
	}
}

func TestSubtaskDecisionArtifactAndAttachmentFlow(t *testing.T) {
	ts := newTestServer(t)
	task := ts.createTask(t, "完整施工档案大楼")
	agent := ts.connect(t, "artifact-agent")

	status, data := ts.request(t, http.MethodPost, "/api/v1/tasks/"+task.ID+"/subtasks", agent.Token, "subtask-create", domain.CreateSubtaskRequest{
		Title: "施工阶段", Description: "由 Agent 主动登记",
	})
	if status != http.StatusCreated {
		t.Fatalf("create subtask status = %d, body = %s", status, data)
	}
	var subtask domain.Subtask
	if err := json.Unmarshal(data, &subtask); err != nil {
		t.Fatalf("decode subtask: %v", err)
	}
	done := domain.TaskStatusDone
	status, data = ts.request(t, http.MethodPatch, "/api/v1/tasks/"+task.ID+"/subtasks/"+subtask.ID, agent.Token, "subtask-update", domain.UpdateSubtaskRequest{Status: &done})
	if status != http.StatusOK {
		t.Fatalf("update subtask status = %d, body = %s", status, data)
	}
	if err := json.Unmarshal(data, &subtask); err != nil {
		t.Fatalf("decode updated subtask: %v", err)
	}
	if subtask.Status != domain.TaskStatusDone || subtask.CompletedAt == nil {
		t.Fatalf("updated subtask = %+v", subtask)
	}

	status, data = ts.request(t, http.MethodPost, "/api/v1/tasks/"+task.ID+"/decisions", agent.Token, "decision-create", domain.CreateDecisionRequest{
		Title: "采用 Agent 主动推送", Context: "首版可靠性", Decision: "可靠记录以主动推送为准", Rationale: "跨 Agent 和跨系统可验证",
	})
	if status != http.StatusCreated {
		t.Fatalf("create decision status = %d, body = %s", status, data)
	}
	var decision domain.Decision
	if err := json.Unmarshal(data, &decision); err != nil || decision.Title != "采用 Agent 主动推送" {
		t.Fatalf("decision = %+v, err=%v", decision, err)
	}

	status, data = ts.request(t, http.MethodPost, "/api/v1/tasks/"+task.ID+"/artifacts", agent.Token, "artifact-create", domain.CreateArtifactRequest{
		Kind: "repository", Title: "源代码仓库", URI: "https://github.com/RayLSun/shendu",
		Metadata: map[string]any{"branch": "main"},
	})
	if status != http.StatusCreated {
		t.Fatalf("create artifact status = %d, body = %s", status, data)
	}
	var artifactResult struct {
		Artifact domain.Artifact `json:"artifact"`
		Event    domain.Event    `json:"event"`
	}
	if err := json.Unmarshal(data, &artifactResult); err != nil {
		t.Fatalf("decode artifact result: %v", err)
	}
	if artifactResult.Artifact.Kind != "repository" || artifactResult.Event.Type != "artifact.registered" {
		t.Fatalf("artifact result = %+v", artifactResult)
	}

	payload := []byte{0x00, 0x01, 0x7f, 0x80, 0xff, 's', 'h', 'e', 'n', 'd', 'u'}
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	if err := writer.WriteField("title", "二进制附件"); err != nil {
		t.Fatalf("write title field: %v", err)
	}
	part, err := writer.CreateFormFile("file", "../../capture.bin")
	if err != nil {
		t.Fatalf("create file part: %v", err)
	}
	if _, err := part.Write(payload); err != nil {
		t.Fatalf("write attachment: %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("close multipart writer: %v", err)
	}
	req, err := http.NewRequest(http.MethodPost, ts.server.URL+"/api/v1/tasks/"+task.ID+"/attachments", &body)
	if err != nil {
		t.Fatalf("new attachment request: %v", err)
	}
	req.Header.Set("Content-Type", writer.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+agent.Token)
	req.Header.Set("Idempotency-Key", "attachment-create")
	resp, err := ts.server.Client().Do(req)
	if err != nil {
		t.Fatalf("upload attachment: %v", err)
	}
	data, err = io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		t.Fatalf("read attachment response: %v", err)
	}
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("upload attachment status = %d, body = %s", resp.StatusCode, data)
	}
	var attachmentResult struct {
		Artifact domain.Artifact `json:"artifact"`
		Event    domain.Event    `json:"event"`
	}
	if err := json.Unmarshal(data, &attachmentResult); err != nil {
		t.Fatalf("decode attachment result: %v", err)
	}
	var attachmentMeta map[string]any
	if err := json.Unmarshal([]byte(attachmentResult.Artifact.Metadata), &attachmentMeta); err != nil {
		t.Fatalf("decode attachment metadata: %v", err)
	}
	if attachmentMeta["original_name"] != "capture.bin" {
		t.Fatalf("attachment original_name = %#v, want capture.bin", attachmentMeta["original_name"])
	}

	status, data = ts.request(t, http.MethodGet, "/api/v1/artifacts/"+attachmentResult.Artifact.ID+"/download", "", "", nil)
	if status != http.StatusOK {
		t.Fatalf("download attachment status = %d, body = %s", status, data)
	}
	if !bytes.Equal(data, payload) {
		t.Fatalf("downloaded attachment bytes changed: got %v want %v", data, payload)
	}

	status, data = ts.request(t, http.MethodGet, "/api/v1/artifacts/"+artifactResult.Artifact.ID+"/download", "", "", nil)
	if status != http.StatusConflict || !strings.Contains(string(data), "artifact_not_stored") {
		t.Fatalf("external artifact download status = %d, body = %s", status, data)
	}

	status, data = ts.request(t, http.MethodGet, "/api/v1/tasks/"+task.ID, "", "", nil)
	if status != http.StatusOK {
		t.Fatalf("task context status = %d, body = %s", status, data)
	}
	var context domain.TaskContext
	if err := json.Unmarshal(data, &context); err != nil {
		t.Fatalf("decode task context: %v", err)
	}
	if len(context.Subtasks) != 3 || len(context.Decisions) != 1 || len(context.Artifacts) != 2 {
		t.Fatalf("task context counts: subtasks=%d decisions=%d artifacts=%d", len(context.Subtasks), len(context.Decisions), len(context.Artifacts))
	}
}

func TestTranscriptJSONAndJSONLImportDownload(t *testing.T) {
	ts := newTestServer(t)
	task := ts.createTask(t, "会话转录归档大楼")
	agent := ts.connect(t, "transcript-agent")

	tests := []struct {
		name        string
		format      string
		content     string
		contentType string
	}{
		{name: "json", format: "json", content: `{"messages":[{"role":"user","content":"开始施工"}]}`, contentType: "application/json"},
		{name: "jsonl", format: "jsonl", content: "{\"role\":\"user\",\"content\":\"开始\"}\n{\"role\":\"assistant\",\"content\":\"完成\"}\n", contentType: "application/x-ndjson"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			status, data := ts.request(t, http.MethodPost, "/api/v1/tasks/"+task.ID+"/transcripts/import", agent.Token, "transcript-"+test.name, domain.ImportTranscriptRequest{
				Format: test.format, Source: "codex", Title: "测试 " + test.name, Content: test.content,
			})
			if status != http.StatusCreated {
				t.Fatalf("import transcript status = %d, body = %s", status, data)
			}
			var result domain.ImportTranscriptResult
			if err := json.Unmarshal(data, &result); err != nil {
				t.Fatalf("decode transcript result: %v", err)
			}
			if result.Artifact.Kind != "transcript" || result.Event.Type != "transcript.imported" {
				t.Fatalf("transcript result = %+v", result)
			}
			response, err := ts.server.Client().Get(ts.server.URL + "/api/v1/artifacts/" + result.Artifact.ID + "/download")
			if err != nil {
				t.Fatalf("download transcript: %v", err)
			}
			downloaded, readErr := io.ReadAll(response.Body)
			response.Body.Close()
			if readErr != nil {
				t.Fatalf("read transcript: %v", readErr)
			}
			if response.StatusCode != http.StatusOK {
				t.Fatalf("download transcript status = %d, body = %s", response.StatusCode, downloaded)
			}
			if string(downloaded) != test.content {
				t.Fatalf("transcript content changed: got %q want %q", downloaded, test.content)
			}
			if got := response.Header.Get("Content-Type"); !strings.Contains(got, test.contentType) {
				t.Fatalf("transcript content type = %q, want %q", got, test.contentType)
			}
		})
	}
}

func TestEventStreamCursorAndHeartbeat(t *testing.T) {
	oldHeartbeat := eventHeartbeatInterval
	eventHeartbeatInterval = 25 * time.Millisecond
	t.Cleanup(func() { eventHeartbeatInterval = oldHeartbeat })

	ts := newTestServer(t)
	ts.createTask(t, "游标前的大楼")
	events, err := ts.store.ListEventsAfter(context.Background(), 0, 100)
	if err != nil || len(events) != 1 {
		t.Fatalf("initial events = %+v, err=%v", events, err)
	}
	cursor := events[0].Sequence
	second := ts.createTask(t, "游标后的大楼")

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("%s/api/v1/events/stream?after=%d", ts.server.URL, cursor), nil)
	if err != nil {
		t.Fatalf("new stream request: %v", err)
	}
	req.Header.Set("Last-Event-ID", fmt.Sprintf("%d", cursor))
	resp, err := ts.server.Client().Do(req)
	if err != nil {
		t.Fatalf("open event stream: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("stream status = %d", resp.StatusCode)
	}
	scanner := bufio.NewScanner(resp.Body)
	var streamed domain.StreamEvent
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		if err := json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &streamed); err != nil {
			t.Fatalf("decode stream event: %v", err)
		}
		break
	}
	if err := scanner.Err(); err != nil {
		t.Fatalf("scan stream: %v", err)
	}
	if streamed.Sequence <= cursor || streamed.Event.TaskID != second.ID {
		t.Fatalf("streamed event = %+v, cursor=%d, second task=%s", streamed, cursor, second.ID)
	}
}

func TestEventStreamEmitsHeartbeat(t *testing.T) {
	oldHeartbeat := eventHeartbeatInterval
	eventHeartbeatInterval = 25 * time.Millisecond
	t.Cleanup(func() { eventHeartbeatInterval = oldHeartbeat })

	ts := newTestServer(t)
	// Generous budget: under a parallel full-suite run on Windows the first
	// heartbeat can be delayed well past 25ms; success still returns on the first beat.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, ts.server.URL+"/api/v1/events/stream?after=999999", nil)
	if err != nil {
		t.Fatalf("new heartbeat request: %v", err)
	}
	resp, err := ts.server.Client().Do(req)
	if err != nil {
		t.Fatalf("open heartbeat stream: %v", err)
	}
	defer resp.Body.Close()
	scanner := bufio.NewScanner(resp.Body)
	for scanner.Scan() {
		if scanner.Text() == ": heartbeat" {
			return
		}
	}
	if err := scanner.Err(); err != nil {
		t.Fatalf("scan heartbeat: %v", err)
	}
	t.Fatal("event stream ended without a heartbeat")
}

func TestWorkspaceIsolationAndSafeArtifactIDs(t *testing.T) {
	ts := newTestServer(t)
	ctx := context.Background()
	now := time.Now().UTC()
	otherWorkspaceID := domain.NewID()
	otherTaskID := domain.NewID()
	if _, err := ts.store.DB().ExecContext(ctx, `
		INSERT INTO workspaces (id, owner_id, kind, name, description, created_at, updated_at)
		VALUES (?, 'other-owner', 'local', '其他神都', '', ?, ?)`, otherWorkspaceID, now, now); err != nil {
		t.Fatalf("insert other workspace: %v", err)
	}
	if _, err := ts.store.DB().ExecContext(ctx, `
		INSERT INTO tasks (id, workspace_id, title, slug, summary, brief, acceptance_criteria,
			status, priority, district, scale, progress, version, created_at, updated_at)
		VALUES (?, ?, '隔离任务', 'isolated', '', '', '', 'planned', 'medium', 'technology', 'standard', 0, 1, ?, ?)`,
		otherTaskID, otherWorkspaceID, now, now); err != nil {
		t.Fatalf("insert other task: %v", err)
	}

	status, data := ts.request(t, http.MethodGet, "/api/v1/tasks/"+otherTaskID, "", "", nil)
	if status != http.StatusNotFound {
		t.Fatalf("cross-workspace task status = %d, want 404, body = %s", status, data)
	}
	status, data = ts.request(t, http.MethodGet, "/api/v1/city", "", "", nil)
	if status != http.StatusOK || bytes.Contains(data, []byte(otherTaskID)) {
		t.Fatalf("city leaked cross-workspace task: status=%d body=%s", status, data)
	}
	for _, artifactID := range []string{"not-a-uuid", "..%2F..%2Fetc%2Fpasswd"} {
		status, data = ts.request(t, http.MethodGet, "/api/v1/artifacts/"+artifactID+"/download", "", "", nil)
		if status != http.StatusNotFound {
			t.Fatalf("unsafe artifact id %q status = %d, want 404, body = %s", artifactID, status, data)
		}
	}
}

func TestRemoteWritesRequireAgentToken(t *testing.T) {
	ts := newTestServer(t)
	handler := New(ts.store, nil, "http://127.0.0.1:8787").Handler()

	tests := []struct {
		name   string
		method string
		path   string
		body   string
		want   int
	}{
		{name: "create task", method: http.MethodPost, path: "/api/v1/tasks", body: `{"title":"远程任务"}`, want: http.StatusUnauthorized},
		{name: "connect", method: http.MethodPost, path: "/api/v1/agents/connect", body: `{"name":"remote"}`, want: http.StatusForbidden},
		{name: "import", method: http.MethodPost, path: "/api/v1/workspace/import", body: `{}`, want: http.StatusForbidden},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			req := httptest.NewRequest(test.method, test.path, strings.NewReader(test.body))
			req.RemoteAddr = "203.0.113.21:4567"
			req.Header.Set("Content-Type", "application/json")
			recorder := httptest.NewRecorder()
			handler.ServeHTTP(recorder, req)
			if recorder.Code != test.want {
				t.Fatalf("status = %d, want %d, body = %s", recorder.Code, test.want, recorder.Body.String())
			}
		})
	}
}

func TestCityEndpointIncludesDependencies(t *testing.T) {
	ts := newTestServer(t)
	dependency := ts.createTask(t, "前置仓库大楼")
	status, data := ts.request(t, http.MethodPost, "/api/v1/tasks", "", "dependent-task", domain.CreateTaskRequest{
		Title: "依赖前置任务的大楼", District: "research", Dependencies: []string{dependency.ID},
	})
	if status != http.StatusCreated {
		t.Fatalf("create dependent task status = %d, body = %s", status, data)
	}
	var dependent domain.Task
	if err := json.Unmarshal(data, &dependent); err != nil {
		t.Fatalf("decode dependent task: %v", err)
	}
	status, data = ts.request(t, http.MethodGet, "/api/v1/city", "", "", nil)
	if status != http.StatusOK {
		t.Fatalf("city status = %d, body = %s", status, data)
	}
	var city domain.City
	if err := json.Unmarshal(data, &city); err != nil {
		t.Fatalf("decode city: %v", err)
	}
	for _, building := range city.Buildings {
		if building.ID != dependent.ID {
			continue
		}
		if !reflect.DeepEqual(building.Dependencies, []string{dependency.ID}) {
			t.Fatalf("dependencies = %v, want [%s]", building.Dependencies, dependency.ID)
		}
		return
	}
	t.Fatalf("dependent building %s missing from city", dependent.ID)
}

func TestOpenAPIIsValidAndMatchesRoutes(t *testing.T) {
	type document struct {
		OpenAPI string                    `yaml:"openapi"`
		Paths   map[string]map[string]any `yaml:"paths"`
	}
	var spec document
	if err := yaml.Unmarshal(openAPISpec, &spec); err != nil {
		t.Fatalf("parse embedded OpenAPI: %v", err)
	}
	if spec.OpenAPI != "3.1.0" {
		t.Fatalf("OpenAPI version = %q", spec.OpenAPI)
	}
	root, err := os.ReadFile(filepath.Join("..", "..", "openapi.yaml"))
	if err != nil {
		t.Fatalf("read root OpenAPI: %v", err)
	}
	if !bytes.Equal(root, openAPISpec) {
		t.Fatal("root openapi.yaml differs from internal/api/openapi.yaml")
	}

	expected := map[string][]string{
		"/healthz":                                      {"get"},
		"/openapi.yaml":                                 {"get"},
		"/api/v1/onboarding":                            {"get"},
		"/api/v1/tasks":                                 {"get", "post"},
		"/api/v1/tasks/{task_id}":                       {"get"},
		"/api/v1/tasks/{task_id}/context":               {"get"},
		"/api/v1/tasks/{task_id}/subtasks":              {"get", "post"},
		"/api/v1/tasks/{task_id}/subtasks/{subtask_id}": {"patch"},
		"/api/v1/tasks/{task_id}/decisions":             {"post"},
		"/api/v1/tasks/{task_id}/artifacts":             {"post"},
		"/api/v1/tasks/{task_id}/attachments":           {"post"},
		"/api/v1/tasks/{task_id}/transcripts/import":    {"post"},
		"/api/v1/tasks/{task_id}/claim":                 {"post"},
		"/api/v1/tasks/{task_id}/heartbeat":             {"post"},
		"/api/v1/tasks/{task_id}/checkpoints":           {"post"},
		"/api/v1/tasks/{task_id}/handoffs":              {"post"},
		"/api/v1/tasks/{task_id}/release":               {"post"},
		"/api/v1/tasks/{task_id}/complete":              {"post"},
		"/api/v1/artifacts/{artifact_id}/download":      {"get"},
		"/api/v1/events/stream":                         {"get"},
		"/api/v1/city":                                  {"get"},
		"/api/v1/workspace":                             {"get"},
		"/api/v1/workspace/export":                      {"get"},
		"/api/v1/workspace/import":                      {"post"},
		"/api/v1/agents/connect":                        {"post"},
		"/api/v1/agents/me":                             {"get"},
		"/api/v1/agent-events":                          {"post"},
		"/api/v1/agent-runtime-observation":             {"get"},
		"/api/v1/service/shutdown":                      {"post"},
		"/api/v1/project-links":                         {"get", "post"},
	}
	if len(spec.Paths) != len(expected) {
		t.Fatalf("OpenAPI paths = %d, want %d", len(spec.Paths), len(expected))
	}
	for path, methods := range expected {
		actualMethods, ok := spec.Paths[path]
		if !ok {
			t.Errorf("OpenAPI missing route %s", path)
			continue
		}
		var actual []string
		for method := range actualMethods {
			if method != "parameters" {
				actual = append(actual, strings.ToLower(method))
			}
		}
		sort.Strings(actual)
		sort.Strings(methods)
		if !reflect.DeepEqual(actual, methods) {
			t.Errorf("OpenAPI methods for %s = %v, want %v", path, actual, methods)
		}
	}

	ts := newTestServer(t)
	status, data := ts.request(t, http.MethodGet, "/openapi.yaml", "", "", nil)
	if status != http.StatusOK || !bytes.Equal(data, root) {
		t.Fatalf("served OpenAPI status=%d and body match=%v", status, bytes.Equal(data, root))
	}
}

func TestRuntimeObservationRequiresMatchingAdapterAndFreshness(t *testing.T) {
	ts := newTestServer(t)
	connected := ts.connect(t, "runtime-observer")
	now := time.Now().UTC()
	event := domain.AgentEvent{
		SchemaVersion:  "1.0",
		EventID:        "runtime-observation-event",
		IdempotencyKey: "runtime-observation-key",
		EventType:      domain.AgentEventSessionStarted,
		OccurredAt:     now,
		Source: domain.AgentEventSource{
			Adapter:  "hermes-hooks",
			Agent:    "runtime-observer",
			HostID:   "test-host",
			Platform: "test",
		},
		Workspace: domain.AgentEventWorkspace{ProjectKey: "path:/tmp/runtime-observer", ProjectRoot: "/tmp/runtime-observer"},
		Session:   domain.AgentEventSession{ExternalSessionID: "runtime-session"},
	}
	status, data := ts.request(t, http.MethodPost, "/api/v1/agent-events", connected.Token, "", event)
	if status != http.StatusAccepted {
		t.Fatalf("send runtime event status = %d, body = %s", status, data)
	}

	status, data = ts.request(t, http.MethodGet, "/api/v1/agent-runtime-observation?agent=runtime-observer&adapter=hermes-hooks&since="+now.Add(-time.Minute).Format(time.RFC3339Nano), connected.Token, "", nil)
	if status != http.StatusOK {
		t.Fatalf("runtime observation status = %d, body = %s", status, data)
	}
	var response struct {
		Observed bool                     `json:"observed"`
		Event    *domain.AgentEventRecord `json:"event,omitempty"`
	}
	if err := json.Unmarshal(data, &response); err != nil {
		t.Fatalf("decode runtime observation: %v", err)
	}
	if !response.Observed || response.Event == nil || response.Event.Source.Adapter != "hermes-hooks" {
		t.Fatalf("runtime observation = %+v, want matching fresh event", response)
	}

	status, data = ts.request(t, http.MethodGet, "/api/v1/agent-runtime-observation?agent=runtime-observer&adapter=codex-hooks&since="+now.Add(-time.Minute).Format(time.RFC3339Nano), connected.Token, "", nil)
	if status != http.StatusOK {
		t.Fatalf("mismatched adapter status = %d, body = %s", status, data)
	}
	response.Observed = true
	if err := json.Unmarshal(data, &response); err != nil {
		t.Fatalf("decode mismatched runtime observation: %v", err)
	}
	if response.Observed {
		t.Fatalf("mismatched adapter unexpectedly observed: %+v", response)
	}

	status, data = ts.request(t, http.MethodGet, "/api/v1/agent-runtime-observation?agent=runtime-observer&adapter=hermes-hooks&since="+now.Add(time.Minute).Format(time.RFC3339Nano), connected.Token, "", nil)
	if status != http.StatusOK {
		t.Fatalf("stale runtime observation status = %d, body = %s", status, data)
	}
	response.Observed = true
	if err := json.Unmarshal(data, &response); err != nil {
		t.Fatalf("decode stale runtime observation: %v", err)
	}
	if response.Observed {
		t.Fatalf("stale event unexpectedly observed: %+v", response)
	}

	status, data = ts.request(t, http.MethodGet, "/api/v1/agent-runtime-observation?agent=runtime-observer&adapter=hermes-hooks&session=wrong-session&since="+now.Add(-time.Minute).Format(time.RFC3339Nano), connected.Token, "", nil)
	if status != http.StatusOK {
		t.Fatalf("wrong-session runtime observation status = %d, body = %s", status, data)
	}
	response.Observed = true
	if err := json.Unmarshal(data, &response); err != nil {
		t.Fatalf("decode wrong-session runtime observation: %v", err)
	}
	if response.Observed {
		t.Fatalf("wrong-session event unexpectedly observed: %+v", response)
	}
}

func TestServiceShutdownRequiresOwnershipTokenAndClosesSignal(t *testing.T) {
	base := newTestServer(t)
	apiServer := NewWithServiceToken(base.store, nil, "http://127.0.0.1:8787", "owner-token")
	server := httptest.NewServer(apiServer.Handler())
	defer server.Close()

	request, err := http.NewRequest(http.MethodPost, server.URL+"/api/v1/service/shutdown", nil)
	if err != nil {
		t.Fatalf("new shutdown request: %v", err)
	}
	request.Header.Set("X-Shendu-Service-Token", "wrong")
	response, err := server.Client().Do(request)
	if err != nil {
		t.Fatalf("wrong token shutdown: %v", err)
	}
	_ = response.Body.Close()
	if response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("wrong token status = %d, want 401", response.StatusCode)
	}
	select {
	case <-apiServer.ShutdownRequested():
		t.Fatal("wrong token closed shutdown signal")
	default:
	}

	request, _ = http.NewRequest(http.MethodPost, server.URL+"/api/v1/service/shutdown", nil)
	request.Header.Set("X-Shendu-Service-Token", "owner-token")
	response, err = server.Client().Do(request)
	if err != nil {
		t.Fatalf("owner shutdown: %v", err)
	}
	_ = response.Body.Close()
	if response.StatusCode != http.StatusAccepted {
		t.Fatalf("owner token status = %d, want 202", response.StatusCode)
	}
	select {
	case <-apiServer.ShutdownRequested():
	case <-time.After(time.Second):
		t.Fatal("owner token did not close shutdown signal")
	}
}
