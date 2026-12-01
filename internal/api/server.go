package api

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	_ "embed"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"mime/multipart"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/RayLSun/shendu/internal/adapter"
	"github.com/RayLSun/shendu/internal/city"
	"github.com/RayLSun/shendu/internal/domain"
	"github.com/RayLSun/shendu/internal/store"
)

//go:embed openapi.yaml
var openAPISpec []byte

const localVersion = "0.1.0-local"
const ProtocolVersion = "1"

// eventHeartbeatInterval is a variable so tests can verify the SSE heartbeat
// without making the normal test suite wait for the production 15s cadence.
var eventHeartbeatInterval = 15 * time.Second

type Server struct {
	store             *store.Store
	web               fs.FS
	baseURL           string
	shutdownToken     string
	shutdownRequested chan struct{}
	shutdownOnce      sync.Once
}

func New(st *store.Store, web fs.FS, baseURL string) *Server {
	return NewWithServiceToken(st, web, baseURL, "")
}

func NewWithServiceToken(st *store.Store, web fs.FS, baseURL, shutdownToken string) *Server {
	if baseURL == "" {
		baseURL = "http://127.0.0.1:8787"
	}
	return &Server{
		store:             st,
		web:               web,
		baseURL:           strings.TrimRight(baseURL, "/"),
		shutdownToken:     strings.TrimSpace(shutdownToken),
		shutdownRequested: make(chan struct{}),
	}
}

func (s *Server) ShutdownRequested() <-chan struct{} {
	return s.shutdownRequested
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", s.handleHealth)
	mux.HandleFunc("GET /openapi.yaml", s.handleOpenAPI)
	mux.HandleFunc("GET /api/v1/onboarding", s.handleOnboarding)
	mux.HandleFunc("GET /api/v1/tasks", s.handleListTasks)
	mux.HandleFunc("POST /api/v1/tasks", s.handleCreateTask)
	mux.HandleFunc("GET /api/v1/tasks/{task_id}", s.handleGetTask)
	mux.HandleFunc("GET /api/v1/tasks/{task_id}/context", s.handleTaskContext)
	mux.HandleFunc("GET /api/v1/tasks/{task_id}/subtasks", s.handleListSubtasks)
	mux.HandleFunc("POST /api/v1/tasks/{task_id}/subtasks", s.handleCreateSubtask)
	mux.HandleFunc("PATCH /api/v1/tasks/{task_id}/subtasks/{subtask_id}", s.handleUpdateSubtask)
	mux.HandleFunc("POST /api/v1/tasks/{task_id}/decisions", s.handleCreateDecision)
	mux.HandleFunc("POST /api/v1/tasks/{task_id}/artifacts", s.handleCreateArtifact)
	mux.HandleFunc("POST /api/v1/tasks/{task_id}/transcripts/import", s.handleImportTranscript)
	mux.HandleFunc("POST /api/v1/tasks/{task_id}/attachments", s.handleUploadAttachment)
	mux.HandleFunc("POST /api/v1/tasks/{task_id}/claim", s.handleClaim)
	mux.HandleFunc("POST /api/v1/tasks/{task_id}/heartbeat", s.handleHeartbeat)
	mux.HandleFunc("POST /api/v1/tasks/{task_id}/checkpoints", s.handleCheckpoint)
	mux.HandleFunc("POST /api/v1/tasks/{task_id}/handoffs", s.handleHandoff)
	mux.HandleFunc("POST /api/v1/tasks/{task_id}/release", s.handleRelease)
	mux.HandleFunc("POST /api/v1/tasks/{task_id}/complete", s.handleComplete)
	mux.HandleFunc("GET /api/v1/artifacts/{artifact_id}/download", s.handleDownloadArtifact)
	mux.HandleFunc("GET /api/v1/events/stream", s.handleEventStream)
	mux.HandleFunc("GET /api/v1/city", s.handleCity)
	mux.HandleFunc("GET /api/v1/workspace", s.handleWorkspace)
	mux.HandleFunc("GET /api/v1/workspace/export", s.handleExport)
	mux.HandleFunc("POST /api/v1/workspace/import", s.handleImport)
	mux.HandleFunc("POST /api/v1/agents/connect", s.handleConnect)
	mux.HandleFunc("GET /api/v1/agents/me", s.handleMe)
	mux.HandleFunc("GET /api/v1/agent-runtime-observation", s.handleAgentRuntimeObservation)
	mux.HandleFunc("POST /api/v1/agent-events", s.handleAgentEvent)
	if s.shutdownToken != "" {
		mux.HandleFunc("POST /api/v1/service/shutdown", s.handleServiceShutdown)
	}
	mux.HandleFunc("POST /api/v1/project-links", s.handleCreateProjectLink)
	mux.HandleFunc("GET /api/v1/project-links", s.handleListProjectLinks)
	mux.HandleFunc("/", s.handleStatic)
	return mux
}

func (s *Server) handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":               true,
		"service":          "shendu",
		"version":          localVersion,
		"protocol_version": ProtocolVersion,
		"pid":              os.Getpid(),
		"time":             time.Now().UTC(),
		"workspace":        s.store.WorkspaceID(),
		"local_only":       true,
	})
}

func (s *Server) handleServiceShutdown(w http.ResponseWriter, r *http.Request) {
	if !isLoopbackRemote(r.RemoteAddr) {
		writeError(w, http.StatusForbidden, "loopback_only", "service shutdown is only available on the local machine")
		return
	}
	provided := r.Header.Get("X-Shendu-Service-Token")
	if subtle.ConstantTimeCompare([]byte(provided), []byte(s.shutdownToken)) != 1 {
		writeError(w, http.StatusUnauthorized, "service_token_invalid", "service ownership token is invalid")
		return
	}
	s.shutdownOnce.Do(func() { close(s.shutdownRequested) })
	writeJSON(w, http.StatusAccepted, map[string]any{"shutting_down": true, "service": "shendu", "protocol_version": ProtocolVersion})
}

type onboardingInfo struct {
	Executable string `json:"executable"`
	Command    string `json:"command"`
	BaseURL    string `json:"base_url"`
	Version    string `json:"version"`
}

func (s *Server) handleOnboarding(w http.ResponseWriter, r *http.Request) {
	if !isLoopbackRemote(r.RemoteAddr) {
		writeError(w, http.StatusForbidden, "loopback_only", "agent onboarding is only available on the local machine")
		return
	}
	executable, err := os.Executable()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "executable_error", err.Error())
		return
	}
	command, err := adapter.ShellQuote(executable)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "executable_error", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, onboardingInfo{
		Executable: executable,
		Command:    command,
		BaseURL:    s.baseURL,
		Version:    localVersion,
	})
}

func (s *Server) handleOpenAPI(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/yaml; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(openAPISpec)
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

func (s *Server) handleListSubtasks(w http.ResponseWriter, r *http.Request) {
	taskID := r.PathValue("task_id")
	if _, err := s.store.GetTask(r.Context(), taskID); err != nil {
		writeStoreError(w, err)
		return
	}
	subtasks, err := s.store.ListSubtasks(r.Context(), taskID)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"subtasks": subtasks})
}

func (s *Server) handleCreateSubtask(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.writeActor(w, r)
	if !ok {
		return
	}
	var req domain.CreateSubtaskRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	subtask, err := s.store.AddSubtask(r.Context(), r.PathValue("task_id"), actor, req, requestID(r))
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, subtask)
}

func (s *Server) handleUpdateSubtask(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.writeActor(w, r)
	if !ok {
		return
	}
	var req domain.UpdateSubtaskRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	subtask, err := s.store.UpdateSubtask(r.Context(), r.PathValue("task_id"), r.PathValue("subtask_id"), actor, req, requestID(r))
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, subtask)
}

func (s *Server) handleCreateDecision(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.writeActor(w, r)
	if !ok {
		return
	}
	var req domain.CreateDecisionRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	decision, err := s.store.CreateDecision(r.Context(), r.PathValue("task_id"), actor, req, requestID(r))
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, decision)
}

func (s *Server) handleCreateArtifact(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.writeActor(w, r)
	if !ok {
		return
	}
	var req domain.CreateArtifactRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	artifact, event, err := s.store.RegisterArtifact(r.Context(), r.PathValue("task_id"), actor, req, requestID(r))
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"artifact": artifact, "event": event})
}

func (s *Server) handleImportTranscript(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.writeActor(w, r)
	if !ok {
		return
	}
	var req domain.ImportTranscriptRequest
	if err := decodeJSONLimit(r, &req, 20<<20); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	result, err := s.store.ImportTranscriptContent(r.Context(), r.PathValue("task_id"), actor, req, requestID(r))
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, result)
}

func (s *Server) handleUploadAttachment(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.writeActor(w, r)
	if !ok {
		return
	}
	if err := r.ParseMultipartForm(1 << 20); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_multipart", err.Error())
		return
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}
	file, header, err := r.FormFile("file")
	if err != nil {
		writeError(w, http.StatusBadRequest, "missing_file", "multipart field \"file\" is required")
		return
	}
	defer file.Close()
	data, err := readMultipartFile(file, 32<<20)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_file", err.Error())
		return
	}
	title := strings.TrimSpace(r.FormValue("title"))
	if title == "" {
		title = header.Filename
	}
	contentType := strings.TrimSpace(header.Header.Get("Content-Type"))
	if contentType == "" {
		contentType = http.DetectContentType(data)
	}
	artifact, event, err := s.store.RegisterAttachment(
		r.Context(), r.PathValue("task_id"), actor, title, header.Filename,
		contentType, data, requestID(r),
	)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"artifact": artifact, "event": event})
}

func (s *Server) handleDownloadArtifact(w http.ResponseWriter, r *http.Request) {
	artifact, err := s.store.GetArtifactByID(r.Context(), r.PathValue("artifact_id"))
	if err != nil {
		writeStoreError(w, err)
		return
	}
	var path, downloadName, contentType string
	switch artifact.Kind {
	case "attachment":
		path, err = s.store.AttachmentPath(artifact.ID)
		metadata := decodeMetadata(artifact.Metadata)
		downloadName = stringMetadata(metadata, "original_name")
		contentType = stringMetadata(metadata, "mime_type")
	case "transcript":
		metadata := decodeMetadata(artifact.Metadata)
		format := stringMetadata(metadata, "format")
		path, err = s.store.TranscriptPath(artifact.ID, format)
		downloadName = artifact.Title + "." + format
		if format == "jsonl" {
			contentType = "application/x-ndjson"
		} else {
			contentType = "application/json"
		}
	default:
		writeError(w, http.StatusConflict, "artifact_not_stored", "external artifacts must be fetched from their own URI")
		return
	}
	if err != nil {
		writeStoreError(w, err)
		return
	}
	file, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			writeStoreError(w, store.ErrNotFound)
			return
		}
		writeError(w, http.StatusInternalServerError, "artifact_read_failed", err.Error())
		return
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "artifact_read_failed", err.Error())
		return
	}
	if downloadName == "" || downloadName == "." {
		downloadName = artifact.ID
	}
	if contentType == "" {
		contentType = mime.TypeByExtension(filepath.Ext(downloadName))
	}
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": filepath.Base(downloadName)}))
	http.ServeContent(w, r, filepath.Base(downloadName), info.ModTime(), file)
}

func (s *Server) handleEventStream(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeError(w, http.StatusInternalServerError, "stream_unsupported", "HTTP streaming is unavailable")
		return
	}
	cursor, err := streamCursor(r)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_cursor", err.Error())
		return
	}
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache, no-transform")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	heartbeat := time.NewTicker(eventHeartbeatInterval)
	defer heartbeat.Stop()
	for {
		events, err := s.store.ListEventsAfter(r.Context(), cursor, 200)
		if err != nil {
			if r.Context().Err() != nil {
				return
			}
			_, _ = fmt.Fprintf(w, "event: error\ndata: %s\n\n", mustJSONString(map[string]string{"error": err.Error()}))
			flusher.Flush()
			return
		}
		for _, item := range events {
			data, err := json.Marshal(item)
			if err != nil {
				return
			}
			_, _ = fmt.Fprintf(w, "id: %d\ndata: %s\n\n", item.Sequence, data)
			cursor = item.Sequence
		}
		if len(events) > 0 {
			flusher.Flush()
			continue
		}
		select {
		case <-r.Context().Done():
			return
		case <-ticker.C:
		case <-heartbeat.C:
			_, _ = io.WriteString(w, ": heartbeat\n\n")
			flusher.Flush()
		}
	}
}

func (s *Server) handleCreateTask(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.writeActor(w, r)
	if !ok {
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
	dependencies, err := s.store.DependencyMap(r.Context())
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, city.BuildWithDependencies(tasks, counts, dependencies))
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
	if !isLoopbackRemote(r.RemoteAddr) {
		writeError(w, http.StatusForbidden, "loopback_only", "workspace import is only available on the local machine")
		return
	}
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

func (s *Server) handleAgentEvent(w http.ResponseWriter, r *http.Request) {
	agent, err := s.requiredAgent(r)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	var event domain.AgentEvent
	if err := decodeJSON(r, &event); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if key := requestID(r); key != "" {
		event.IdempotencyKey = key
	}
	result, err := s.store.ProcessAgentEvent(r.Context(), agent, event)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, result)
}

func (s *Server) handleAgentRuntimeObservation(w http.ResponseWriter, r *http.Request) {
	agent, err := s.requiredAgent(r)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	agentName := strings.TrimSpace(r.URL.Query().Get("agent"))
	if agentName == "" {
		agentName = agent.Name
	}
	if agentName != agent.Name {
		writeStoreError(w, store.ErrUnauthorized)
		return
	}
	adapterName := strings.TrimSpace(r.URL.Query().Get("adapter"))
	if adapterName == "" {
		writeError(w, http.StatusBadRequest, "missing_adapter", "adapter query parameter is required")
		return
	}
	since := time.Now().UTC().Add(-10 * time.Minute)
	sessionID := strings.TrimSpace(r.URL.Query().Get("session"))
	if raw := strings.TrimSpace(r.URL.Query().Get("since")); raw != "" {
		parsed, parseErr := time.Parse(time.RFC3339Nano, raw)
		if parseErr != nil {
			writeError(w, http.StatusBadRequest, "invalid_since", parseErr.Error())
			return
		}
		since = parsed.UTC()
	}
	observation, err := s.store.LatestAgentRuntimeObservation(r.Context(), agentName, adapterName, sessionID, since)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, observation)
}

func (s *Server) handleCreateProjectLink(w http.ResponseWriter, r *http.Request) {
	actor, ok := s.writeActor(w, r)
	if !ok {
		return
	}
	var req domain.ProjectLinkRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	link, err := s.store.LinkProject(r.Context(), actor, req, requestID(r))
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, link)
}

func (s *Server) handleListProjectLinks(w http.ResponseWriter, r *http.Request) {
	agent, err := s.optionalAgent(r)
	if err != nil {
		writeStoreError(w, err)
		return
	}
	if agent.ID == "" && !isLoopbackRemote(r.RemoteAddr) {
		writeStoreError(w, store.ErrUnauthorized)
		return
	}
	links, err := s.store.ListProjectLinks(r.Context())
	if err != nil {
		writeStoreError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"project_links": links})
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

func (s *Server) writeActor(w http.ResponseWriter, r *http.Request) (domain.Actor, bool) {
	agent, err := s.optionalAgent(r)
	if err != nil {
		writeStoreError(w, err)
		return domain.Actor{}, false
	}
	if agent.ID != "" {
		return domain.Actor{Type: domain.ActorAgent, ID: agent.ID}, true
	}
	if !isLoopbackRemote(r.RemoteAddr) {
		writeStoreError(w, store.ErrUnauthorized)
		return domain.Actor{}, false
	}
	return domain.Actor{Type: domain.ActorUser, ID: s.store.OwnerID()}, true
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
	return decodeJSONLimit(r, target, 8<<20)
}

func decodeJSONLimit(r *http.Request, target any, limit int64) error {
	decoder := json.NewDecoder(http.MaxBytesReader(nil, r.Body, limit))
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

func readMultipartFile(file multipart.File, maxBytes int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(file, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("file exceeds %d bytes", maxBytes)
	}
	return data, nil
}

func decodeMetadata(raw string) map[string]any {
	var result map[string]any
	if strings.TrimSpace(raw) == "" || json.Unmarshal([]byte(raw), &result) != nil {
		return map[string]any{}
	}
	return result
}

func stringMetadata(metadata map[string]any, key string) string {
	if value, ok := metadata[key].(string); ok {
		return strings.TrimSpace(value)
	}
	return ""
}

func streamCursor(r *http.Request) (int64, error) {
	raw := strings.TrimSpace(r.URL.Query().Get("after"))
	if raw == "" {
		raw = strings.TrimSpace(r.Header.Get("Last-Event-ID"))
	}
	if raw == "" {
		return 0, nil
	}
	cursor, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || cursor < 0 {
		return 0, errors.New("event cursor must be a non-negative integer")
	}
	return cursor, nil
}

func mustJSONString(value any) string {
	data, err := json.Marshal(value)
	if err != nil {
		return `{"error":"json encoding failed"}`
	}
	return string(data)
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

神都只接受 Agent 主动写入，不会自动抓取当前会话。请遵守以下工作方式：
1. 如果当前环境提供神都 MCP 工具，优先调用 task_list、task_context、task_claim、task_checkpoint 和 task_handoff；否则使用下面的 CLI。
2. 先运行 `+"`shendu task list --agent %s`"+`，查看当前未完工的大楼。
3. 选择目标后运行 `+"`shendu task context <task-id> --agent %s`"+`，读取交接包、楼层、最近事件和当前租约。
4. 开始工作前运行 `+"`shendu task claim <task-id> --agent %s`"+`，领取建造权。
5. 每个关键阶段运行 `+"`shendu checkpoint <task-id> --agent %s --summary \"...\" --next \"...\"`"+`。
6. 结束或交接时运行 `+"`shendu handoff <task-id> --agent %s --goal \"...\" --status \"...\" --next \"...\"`"+`。
7. 不要把已完成的工作只留在当前会话里；神都中的交接包才是下一位 Agent 的可靠上下文。`, baseURL, name, name, name, name, name)
}

func serveAsset(w http.ResponseWriter, r *http.Request, name string, data []byte) {
	if contentType := mime.TypeByExtension(filepath.Ext(name)); contentType != "" {
		w.Header().Set("Content-Type", contentType)
	}
	http.ServeContent(w, r, name, time.Now(), bytes.NewReader(data))
}
