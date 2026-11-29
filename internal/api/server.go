package api

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"mime"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/RayLSun/shendu/internal/city"
	"github.com/RayLSun/shendu/internal/domain"
	"github.com/RayLSun/shendu/internal/store"
)

type Server struct {
	store   *store.Store
	web     fs.FS
	baseURL string
}

func New(st *store.Store, web fs.FS, baseURL string) *Server {
	if baseURL == "" {
		baseURL = "http://127.0.0.1:8787"
	}
	return &Server{store: st, web: web, baseURL: strings.TrimRight(baseURL, "/")}
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.handleHealth)
	mux.HandleFunc("GET /api/v1/tasks", s.handleListTasks)
	mux.HandleFunc("POST /api/v1/tasks", s.handleCreateTask)
	mux.HandleFunc("GET /api/v1/tasks/{task_id}", s.handleGetTask)
	mux.HandleFunc("GET /api/v1/tasks/{task_id}/context", s.handleTaskContext)
	mux.HandleFunc("POST /api/v1/tasks/{task_id}/claim", s.handleClaim)
	mux.HandleFunc("POST /api/v1/tasks/{task_id}/heartbeat", s.handleHeartbeat)
	mux.HandleFunc("POST /api/v1/tasks/{task_id}/checkpoints", s.handleCheckpoint)
	mux.HandleFunc("POST /api/v1/tasks/{task_id}/handoffs", s.handleHandoff)
	mux.HandleFunc("POST /api/v1/tasks/{task_id}/release", s.handleRelease)
	mux.HandleFunc("POST /api/v1/tasks/{task_id}/complete", s.handleComplete)
	mux.HandleFunc("GET /api/v1/city", s.handleCity)
	mux.HandleFunc("GET /api/v1/workspace", s.handleWorkspace)
	mux.HandleFunc("GET /api/v1/workspace/export", s.handleExport)
	mux.HandleFunc("POST /api/v1/workspace/import", s.handleImport)
	mux.HandleFunc("POST /api/v1/agents/connect", s.handleConnect)
	mux.HandleFunc("GET /api/v1/agents/me", s.handleMe)
	mux.HandleFunc("/", s.handleStatic)
	return mux
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":         true,
		"service":    "shendu",
		"version":    "0.1.0-local",
		"time":       time.Now().UTC(),
		"workspace":  s.store.WorkspaceID(),
		"local_only": true,
	})
}

func (s *Server) handleListTasks(w http.ResponseWriter, r *http.Request) {
	tasks, err := s.store.ListTasks(r.Context())
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"tasks": tasks})
}

func (s *Server) handleGetTask(w http.ResponseWriter, r *http.Request) {
	context, err := s.store.GetTaskContext(r.Context(), r.PathValue("task_id"))
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, context)
}

func (s *Server) handleTaskContext(w http.ResponseWriter, r *http.Request) {
	s.handleGetTask(w, r)
}

func (s *Server) handleCreateTask(w http.ResponseWriter, r *http.Request) {
	actor := domain.Actor{Type: domain.ActorUser, ID: s.store.OwnerID()}
	if agent, err := s.optionalAgent(r); err == nil && agent.ID != "" {
		actor = domain.Actor{Type: domain.ActorAgent, ID: agent.ID}
	} else if err != nil {
		writeStoreError(w, err)
		return
	}
	var req domain.CreateTaskRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	task, err := s.store.CreateTask(r.Context(), actor, req, requestID(r))
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, task)
}

func (s *Server) handleClaim(w http.ResponseWriter, r *http.Request) {
	agent, err := s.requiredAgent(r)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	leaseDuration := 30 * time.Minute
	var body struct {
		LeaseSeconds int `json:"lease_seconds"`
	}
	if r.ContentLength != 0 {
		if err := decodeJSONAllowEmpty(r, &body); err != nil {
			writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
			return
		}
	}
	if body.LeaseSeconds > 0 {
		leaseDuration = time.Duration(body.LeaseSeconds) * time.Second
	}
	result, err := s.store.ClaimTask(r.Context(), r.PathValue("task_id"), agent.ID, leaseDuration, requestID(r))
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) handleHeartbeat(w http.ResponseWriter, r *http.Request) {
	agent, err := s.requiredAgent(r)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	leaseDuration := 30 * time.Minute
	var body struct {
		LeaseSeconds int `json:"lease_seconds"`
	}
	if r.ContentLength != 0 {
		if err := decodeJSONAllowEmpty(r, &body); err != nil {
			writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
			return
		}
	}
	if body.LeaseSeconds > 0 {
		leaseDuration = time.Duration(body.LeaseSeconds) * time.Second
	}
	lease, err := s.store.Heartbeat(r.Context(), r.PathValue("task_id"), agent.ID, leaseDuration)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, lease)
}

func (s *Server) handleCheckpoint(w http.ResponseWriter, r *http.Request) {
	agent, err := s.requiredAgent(r)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	var req domain.CheckpointRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	event, err := s.store.Checkpoint(r.Context(), r.PathValue("task_id"), domain.Actor{Type: domain.ActorAgent, ID: agent.ID}, req, requestID(r))
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, event)
}

func (s *Server) handleHandoff(w http.ResponseWriter, r *http.Request) {
	agent, err := s.requiredAgent(r)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	var req domain.HandoffRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	handoff, err := s.store.CreateHandoff(r.Context(), r.PathValue("task_id"), domain.Actor{Type: domain.ActorAgent, ID: agent.ID}, req, requestID(r))
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, handoff)
}

func (s *Server) handleRelease(w http.ResponseWriter, r *http.Request) {
	agent, err := s.requiredAgent(r)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	if err := s.store.ReleaseTask(r.Context(), r.PathValue("task_id"), domain.Actor{Type: domain.ActorAgent, ID: agent.ID}, requestID(r)); err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleComplete(w http.ResponseWriter, r *http.Request) {
	agent, err := s.requiredAgent(r)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	if err := s.store.CompleteTask(r.Context(), r.PathValue("task_id"), domain.Actor{Type: domain.ActorAgent, ID: agent.ID}, requestID(r)); err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleCity(w http.ResponseWriter, r *http.Request) {
	tasks, err := s.store.ListTasks(r.Context())
	if err != nil {
		writeStoreError(w, err)
		return
	}
	counts, err := s.store.SubtaskCounts(r.Context())
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, city.Build(tasks, counts))
}

func (s *Server) handleWorkspace(w http.ResponseWriter, r *http.Request) {
	workspace, err := s.store.Workspace(r.Context())
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, workspace)
}

func (s *Server) handleExport(w http.ResponseWriter, r *http.Request) {
	pkg, err := s.store.ExportWorkspace(r.Context())
	if err != nil {
		writeStoreError(w, err)
		return
	}
	w.Header().Set("Content-Disposition", `attachment; filename="shendu-workspace.json"`)
	writeJSON(w, http.StatusOK, pkg)
}

func (s *Server) handleImport(w http.ResponseWriter, r *http.Request) {
	var pkg domain.ExportPackage
	if err := decodeJSON(r, &pkg); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if err := s.store.ImportWorkspace(r.Context(), pkg); err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (s *Server) handleConnect(w http.ResponseWriter, r *http.Request) {
	if !isLoopbackRemote(r.RemoteAddr) {
		writeError(w, http.StatusForbidden, "loopback_only", "agent connection is only available on the local machine")
		return
	}
	var req domain.AgentConnectRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	agent, err := s.store.UpsertAgent(r.Context(), s.store.WorkspaceID(), req)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	token, tokenHash, err := newAgentToken()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "token_error", err.Error())
		return
	}
	if err := s.store.ReplaceAgentToken(r.Context(), s.store.WorkspaceID(), agent.ID, tokenHash, nil); err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, domain.AgentConnectResponse{
		Agent:       agent,
		Token:       token,
		WorkspaceID: s.store.WorkspaceID(),
		BaseURL:     s.baseURL,
		Guide:       agentGuide(agent.Name, s.baseURL),
	})
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	agent, err := s.requiredAgent(r)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, agent)
}

func (s *Server) requiredAgent(r *http.Request) (domain.Agent, error) {
	agent, err := s.optionalAgent(r)
	if err != nil {
		return domain.Agent{}, err
	}
	if agent.ID == "" {
		return domain.Agent{}, store.ErrUnauthorized
	}
	return agent, nil
}

func (s *Server) optionalAgent(r *http.Request) (domain.Agent, error) {
	header := strings.TrimSpace(r.Header.Get("Authorization"))
	if header == "" {
		return domain.Agent{}, nil
	}
	const prefix = "Bearer "
	if !strings.HasPrefix(header, prefix) {
		return domain.Agent{}, store.ErrUnauthorized
	}
	token := strings.TrimSpace(strings.TrimPrefix(header, prefix))
	if token == "" {
		return domain.Agent{}, store.ErrUnauthorized
	}
	agent, err := s.store.AuthenticateAgentToken(r.Context(), hashToken(token))
	if err != nil {
		return domain.Agent{}, err
	}
	return agent, nil
}

func (s *Server) handleStatic(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.NotFound(w, r)
		return
	}
	if s.web == nil {
		writeJSON(w, http.StatusOK, map[string]string{
			"service": "shendu",
			"message": "Web UI is not built. Run `cd web && pnpm install && pnpm build`.",
		})
		return
	}
	path := strings.TrimPrefix(r.URL.Path, "/")
	if path == "" {
		path = "index.html"
	}
	if data, err := fs.ReadFile(s.web, path); err == nil {
		serveAsset(w, r, path, data)
		return
	}
	index, err := fs.ReadFile(s.web, "index.html")
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]string{
			"service": "shendu",
			"message": "Web UI is not built. Run `cd web && pnpm install && pnpm build`.",
		})
		return
	}
	serveAsset(w, r, "index.html", index)
}

func decodeJSON(r *http.Request, target any) error {
	decoder := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 8<<20))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return fmt.Errorf("decode request: %w", err)
	}
	var extra any
	if err := decoder.Decode(&extra); err == nil {
		return errors.New("request body must contain a single JSON object")
	}
	return nil
}

func decodeJSONAllowEmpty(r *http.Request, target any) error {
	if r.Body == nil || r.ContentLength == 0 {
		return nil
	}
	return decodeJSON(r, target)
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func writeStoreError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, store.ErrConflict), errors.Is(err, store.ErrLeaseRequired):
		writeError(w, http.StatusConflict, "conflict", err.Error())
	case errors.Is(err, store.ErrUnauthorized):
		writeError(w, http.StatusUnauthorized, "unauthorized", "valid agent token required")
	default:
		writeError(w, http.StatusInternalServerError, "internal_error", err.Error())
	}
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]any{
		"error": map[string]string{"code": code, "message": message},
	})
}

func requestID(r *http.Request) string {
	if value := strings.TrimSpace(r.Header.Get("Idempotency-Key")); value != "" {
		return value
	}
	return strings.TrimSpace(r.Header.Get("X-Idempotency-Key"))
}

func newAgentToken() (token, hash string, err error) {
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", "", err
	}
	token = "sd_" + base64.RawURLEncoding.EncodeToString(raw[:])
	return token, hashToken(token), nil
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func isLoopbackRemote(remoteAddr string) bool {
	if remoteAddr == "" {
		return true
	}
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		host = remoteAddr
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	return ip != nil && ip.IsLoopback()
}

func agentGuide(name, baseURL string) string {
	return fmt.Sprintf(`你是神都的施工 Agent。神都地址：%s。

请遵守以下工作方式：
1. 先运行 `+"`shendu task list --agent %s`"+`，查看当前未完工的大楼。
2. 选择目标后运行 `+"`shendu task context <task-id> --agent %s`"+`，读取交接包、楼层、最近事件和当前租约。
3. 开始工作前运行 `+"`shendu task claim <task-id> --agent %s`"+`，领取建造权。
4. 每个关键阶段运行 `+"`shendu checkpoint <task-id> --agent %s --summary \"...\" --next \"...\"`"+`。
5. 结束或交接时运行 `+"`shendu handoff <task-id> --agent %s --goal \"...\" --status \"...\" --next \"...\"`"+`。
6. 不要把已完成的工作只留在当前会话里；神都中的交接包才是下一位 Agent 的可靠上下文。

神都不会抓取你的会话。你必须主动推送进度和交接状态。`, baseURL, name, name, name, name, name)
}

func serveAsset(w http.ResponseWriter, r *http.Request, name string, data []byte) {
	if contentType := mime.TypeByExtension(filepath.Ext(name)); contentType != "" {
		w.Header().Set("Content-Type", contentType)
	}
	http.ServeContent(w, r, name, time.Now(), bytes.NewReader(data))
}
