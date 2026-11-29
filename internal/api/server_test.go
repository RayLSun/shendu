package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/RayLSun/shendu/internal/domain"
	"github.com/RayLSun/shendu/internal/store"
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
