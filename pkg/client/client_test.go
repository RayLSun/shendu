package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/RayLSun/shendu/pkg/model"
)

func TestJSONMutationSetsHeadersAndDecodesResponse(t *testing.T) {
	t.Parallel()
	const token = "sd_test_token"
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Method != http.MethodPost || r.URL.Path != "/api/v1/tasks" {
			t.Errorf("request = %s %s", r.Method, r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer "+token {
			t.Errorf("authorization = %q", got)
		}
		if got := r.Header.Get("Content-Type"); got != "application/json" {
			t.Errorf("content-type = %q", got)
		}
		if got := r.Header.Get("Idempotency-Key"); got == "" {
			t.Error("missing idempotency key")
		}
		var input model.CreateTaskRequest
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
			t.Errorf("decode request: %v", err)
		}
		if input.Title != "大楼" {
			t.Errorf("title = %q", input.Title)
		}
		writeTestJSON(t, w, http.StatusCreated, model.Task{ID: "task-1", Title: input.Title})
	}))
	defer server.Close()

	client := New(server.URL+"/", token)
	task, err := client.CreateTask(context.Background(), model.CreateTaskRequest{Title: "大楼"})
	if err != nil {
		t.Fatalf("create task: %v", err)
	}
	if task.ID != "task-1" || task.Title != "大楼" {
		t.Fatalf("task = %+v", task)
	}
	if calls.Load() != 1 {
		t.Fatalf("calls = %d", calls.Load())
	}
}

func TestUploadAttachmentPreservesBytesAndSendsIdempotencyKey(t *testing.T) {
	t.Parallel()
	payload := []byte{0x00, 0x01, 0xff, 's', 'h', 'e', 'n', 'd', 'u', '\n', 0x7f}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.EscapedPath() != "/api/v1/tasks/task%2Fone/attachments" {
			t.Errorf("request = %s %s", r.Method, r.URL.EscapedPath())
		}
		if got := r.Header.Get("Idempotency-Key"); got == "" {
			t.Error("missing idempotency key")
		}
		mediaType, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil || mediaType != "multipart/form-data" || params["boundary"] == "" {
			t.Fatalf("content-type = %q, err=%v", r.Header.Get("Content-Type"), err)
		}
		reader := multipart.NewReader(r.Body, params["boundary"])
		part, err := reader.NextPart()
		if err != nil {
			t.Fatalf("next part: %v", err)
		}
		if part.FormName() != "file" || part.FileName() != "capture.bin" {
			t.Errorf("part = name %q filename %q", part.FormName(), part.FileName())
		}
		if got := part.Header.Get("Content-Type"); got != "application/x-shendu-test" {
			t.Errorf("part content-type = %q", got)
		}
		got, err := io.ReadAll(part)
		if err != nil {
			t.Fatalf("read part: %v", err)
		}
		if !bytes.Equal(got, payload) {
			t.Fatalf("payload changed: %v", got)
		}
		titlePart, err := reader.NextPart()
		if err != nil {
			t.Fatalf("next title part: %v", err)
		}
		title, _ := io.ReadAll(titlePart)
		if string(title) != "测试附件" {
			t.Errorf("title = %q", title)
		}
		writeTestJSON(t, w, http.StatusCreated, map[string]any{
			"artifact": model.Artifact{ID: "artifact-1", Title: "测试附件", URI: "attachment://artifact-1"},
			"event":    model.Event{ID: "event-1", Type: "attachment.uploaded"},
		})
	}))
	defer server.Close()

	client := New(server.URL, "")
	artifact, event, err := client.UploadAttachment(context.Background(), "task/one", "测试附件", "../../capture.bin", "application/x-shendu-test", bytes.NewReader(payload))
	if err != nil {
		t.Fatalf("upload attachment: %v", err)
	}
	if artifact.ID != "artifact-1" || event.ID != "event-1" {
		t.Fatalf("artifact/event = %+v / %+v", artifact, event)
	}
}

func TestHTTPErrorCarriesStatusAndBody(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusConflict)
		_, _ = io.WriteString(w, `{"error":{"code":"lease_conflict","message":"任务已被领取"}}`)
	}))
	defer server.Close()

	_, err := New(server.URL, "").ListTasks(context.Background())
	var httpErr *HTTPError
	if !errors.As(err, &httpErr) {
		t.Fatalf("error = %T %v, want *HTTPError", err, err)
	}
	if httpErr.StatusCode != http.StatusConflict || !strings.Contains(httpErr.Body, "lease_conflict") {
		t.Fatalf("http error = %+v", httpErr)
	}
}

func TestDownloadArtifactUsesSafeServerFilename(t *testing.T) {
	t.Parallel()
	content := []byte("download bytes")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.EscapedPath() != "/api/v1/artifacts/art%2Fone/download" {
			t.Errorf("path = %q", r.URL.EscapedPath())
		}
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": "../../报告.txt"}))
		_, _ = w.Write(content)
	}))
	defer server.Close()

	var destination bytes.Buffer
	name, err := New(server.URL, "").DownloadArtifact(context.Background(), "art/one", &destination)
	if err != nil {
		t.Fatalf("download: %v", err)
	}
	if name != "报告.txt" {
		t.Fatalf("filename = %q", name)
	}
	if !bytes.Equal(destination.Bytes(), content) {
		t.Fatalf("content = %q", destination.Bytes())
	}
}

func TestStreamEventsSkipsReadyEventAndParsesCursor(t *testing.T) {
	t.Parallel()
	want := model.StreamEvent{
		Sequence: 7,
		Event: model.Event{
			ID: "event-7", TaskID: "task-7", Type: "task.created",
			Payload: map[string]any{"title": "新大楼"}, CreatedAt: time.Date(2026, 11, 29, 10, 0, 0, 0, time.UTC),
		},
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("after"); got != "3" {
			t.Errorf("after = %q", got)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		encoder := json.NewEncoder(w)
		_, _ = io.WriteString(w, "id: 0\ndata: {\"ready\":true}\n\n")
		_, _ = io.WriteString(w, "id: 7\ndata: ")
		if err := encoder.Encode(want); err != nil {
			t.Errorf("encode event: %v", err)
		}
		_, _ = io.WriteString(w, "\n")
	}))
	defer server.Close()

	stop := errors.New("stop")
	var got model.StreamEvent
	err := New(server.URL, "").StreamEvents(context.Background(), 3, func(event model.StreamEvent) error {
		got = event
		return stop
	})
	if !errors.Is(err, stop) {
		t.Fatalf("stream error = %v, want stop", err)
	}
	if got.Sequence != want.Sequence || got.Event.ID != want.Event.ID || got.Event.Payload["title"] != "新大楼" {
		t.Fatalf("event = %+v", got)
	}
}

func TestDownloadArtifactToFileDoesNotEscapeDirectory(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": "../outside.txt"}))
		_, _ = io.WriteString(w, "safe")
	}))
	defer server.Close()

	parent := t.TempDir()
	directory := filepath.Join(parent, "downloads")
	path, err := New(server.URL, "").DownloadArtifactToFile(context.Background(), "artifact-1", directory)
	if err != nil {
		t.Fatalf("download to file: %v", err)
	}
	if filepath.Dir(path) != directory {
		t.Fatalf("download escaped directory: %q", path)
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != "safe" {
		t.Fatalf("downloaded bytes = %q, err=%v", data, err)
	}
}

func writeTestJSON(t *testing.T, w http.ResponseWriter, status int, value any) {
	t.Helper()
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(value); err != nil {
		t.Errorf("encode response: %v", err)
	}
}

func TestSendAgentEventUsesStableIdempotencyKey(t *testing.T) {
	t.Parallel()
	const key = "stable-agent-event-key"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/v1/agent-events" {
			t.Errorf("request = %s %s", r.Method, r.URL.Path)
		}
		if got := r.Header.Get("Idempotency-Key"); got != key {
			t.Errorf("idempotency key = %q, want %q", got, key)
		}
		var event model.AgentEvent
		if err := json.NewDecoder(r.Body).Decode(&event); err != nil {
			t.Errorf("decode event: %v", err)
		}
		if event.IdempotencyKey != key {
			t.Errorf("event key = %q", event.IdempotencyKey)
		}
		writeTestJSON(t, w, http.StatusAccepted, model.AgentEventResult{
			Accepted: true, EventID: event.EventID, SessionID: "session-1", EventType: event.EventType,
		})
	}))
	defer server.Close()

	event := model.AgentEvent{
		SchemaVersion: "1.0", EventID: "event-1", IdempotencyKey: key,
		EventType: model.AgentEventSessionStarted,
		Session:   model.AgentEventSession{ExternalSessionID: "session-1"},
	}
	result, err := New(server.URL, "token").SendAgentEvent(context.Background(), event)
	if err != nil {
		t.Fatalf("send agent event: %v", err)
	}
	if !result.Accepted || result.SessionID != "session-1" {
		t.Fatalf("result = %+v", result)
	}
}

func TestProjectLinkClient(t *testing.T) {
	t.Parallel()
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/project-links":
			calls.Add(1)
			if got := r.Header.Get("Idempotency-Key"); got == "" {
				t.Error("missing idempotency key")
			}
			var req model.ProjectLinkRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Errorf("decode request: %v", err)
			}
			writeTestJSON(t, w, http.StatusCreated, model.ProjectLink{
				ID: "link-1", ProjectKey: req.ProjectKey, TaskID: "task-1", Title: req.Title,
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/project-links":
			calls.Add(1)
			writeTestJSON(t, w, http.StatusOK, map[string]any{"project_links": []model.ProjectLink{
				{ID: "link-1", ProjectKey: "git:example/repo", TaskID: "task-1"},
			}})
		default:
			t.Errorf("unexpected request = %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	client := New(server.URL, "token")
	link, err := client.LinkProject(context.Background(), model.ProjectLinkRequest{
		ProjectKey: "git:example/repo", Title: "示例项目",
	})
	if err != nil {
		t.Fatalf("link project: %v", err)
	}
	if link.ID != "link-1" || link.TaskID != "task-1" {
		t.Fatalf("link = %+v", link)
	}
	links, err := client.ListProjectLinks(context.Background())
	if err != nil {
		t.Fatalf("list project links: %v", err)
	}
	if len(links) != 1 || links[0].ID != "link-1" {
		t.Fatalf("links = %+v", links)
	}
	if calls.Load() != 2 {
		t.Fatalf("calls = %d", calls.Load())
	}
}
