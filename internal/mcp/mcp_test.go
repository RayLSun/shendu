package mcp

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/RayLSun/shendu/pkg/client"
	"github.com/RayLSun/shendu/pkg/model"
)

func serveRPC(t *testing.T, server *Server, lines ...string) []map[string]any {
	t.Helper()
	var output bytes.Buffer
	if err := server.Serve(context.Background(), strings.NewReader(strings.Join(lines, "\n")+"\n"), &output); err != nil {
		t.Fatalf("serve: %v", err)
	}
	var responses []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(output.String()), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var response map[string]any
		if err := json.Unmarshal([]byte(line), &response); err != nil {
			t.Fatalf("stdout contains non-JSON-RPC data %q: %v", line, err)
		}
		if response["jsonrpc"] != "2.0" {
			t.Fatalf("response jsonrpc = %#v", response["jsonrpc"])
		}
		responses = append(responses, response)
	}
	return responses
}

func TestInitializeAndToolsList(t *testing.T) {
	t.Parallel()
	server := New(client.New("http://127.0.0.1:1", ""), "test-version")
	responses := serveRPC(t, server,
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":"tools","method":"tools/list"}`,
	)
	if len(responses) != 2 {
		t.Fatalf("responses = %d, want 2 (notification must not respond): %+v", len(responses), responses)
	}
	initResult := responses[0]["result"].(map[string]any)
	if initResult["protocolVersion"] != protocolVersion {
		t.Fatalf("protocol version = %#v", initResult["protocolVersion"])
	}
	info := initResult["serverInfo"].(map[string]any)
	if info["name"] != "shendu" || info["version"] != "test-version" {
		t.Fatalf("server info = %+v", info)
	}
	listResult := responses[1]["result"].(map[string]any)
	tools := listResult["tools"].([]any)
	if len(tools) != 14 {
		t.Fatalf("tool count = %d, want 14", len(tools))
	}
	names := make(map[string]bool)
	for _, raw := range tools {
		tool := raw.(map[string]any)
		names[tool["name"].(string)] = true
		if tool["inputSchema"] == nil {
			t.Errorf("tool %v missing schema", tool["name"])
		}
	}
	for _, name := range []string{"agent_event", "task_create", "task_context", "task_handoff", "attachment_upload", "transcript_import"} {
		if !names[name] {
			t.Errorf("missing tool %q", name)
		}
	}
}

func TestUnknownToolAndInvalidArgumentsAreToolErrors(t *testing.T) {
	t.Parallel()
	server := New(client.New("http://127.0.0.1:1", ""), "test")
	responses := serveRPC(t, server,
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"missing","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"task_context","arguments":{"task_id":"x","unexpected":true}}}`,
	)
	if len(responses) != 2 {
		t.Fatalf("responses = %d", len(responses))
	}
	for _, response := range responses {
		result := response["result"].(map[string]any)
		if result["isError"] != true {
			t.Errorf("result isError = %#v, result=%+v", result["isError"], result)
		}
	}
	if text := responses[0]["result"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"]; !strings.Contains(text.(string), "unknown tool") {
		t.Errorf("unknown tool error = %q", text)
	}
	if text := responses[1]["result"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"]; !strings.Contains(text.(string), "unknown field") {
		t.Errorf("invalid argument error = %q", text)
	}
}

func TestAttachmentUploadIsDecodedWithoutLoss(t *testing.T) {
	t.Parallel()
	payload := []byte{0x00, 0x10, 0x80, 0xff, 'a', 't', 't', 'a', 'c', 'h'}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/tasks/task-1/attachments" {
			t.Errorf("path = %q", r.URL.Path)
		}
		if r.Header.Get("Idempotency-Key") == "" {
			t.Error("missing idempotency key")
		}
		mediaType, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil || mediaType != "multipart/form-data" {
			t.Fatalf("content type = %q, err=%v", r.Header.Get("Content-Type"), err)
		}
		reader := multipart.NewReader(r.Body, params["boundary"])
		part, err := reader.NextPart()
		if err != nil {
			t.Fatalf("part: %v", err)
		}
		got, err := io.ReadAll(part)
		if err != nil {
			t.Fatalf("read part: %v", err)
		}
		if !bytes.Equal(got, payload) {
			t.Fatalf("attachment bytes changed: %v", got)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"artifact": model.Artifact{ID: "artifact-1", Title: "raw.bin", URI: "attachment://artifact-1"},
			"event":    model.Event{ID: "event-1", Type: "attachment.uploaded"},
		})
	}))
	defer server.Close()

	args, _ := json.Marshal(map[string]any{
		"task_id":        "task-1",
		"title":          "raw.bin",
		"filename":       "raw.bin",
		"content_type":   "application/octet-stream",
		"content_base64": base64.StdEncoding.EncodeToString(payload),
	})
	call, _ := json.Marshal(map[string]any{"name": "attachment_upload", "arguments": json.RawMessage(args)})
	lines := []string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":` + string(call) + `}`,
	}
	responses := serveRPC(t, New(client.New(server.URL, ""), "test"), lines...)
	if len(responses) != 2 {
		t.Fatalf("responses = %d", len(responses))
	}
	result := responses[1]["result"].(map[string]any)
	if result["isError"] == true {
		t.Fatalf("upload tool error: %+v", result)
	}
	structured := result["structuredContent"].(map[string]any)
	artifact := structured["artifact"].(map[string]any)
	if artifact["id"] != "artifact-1" {
		t.Fatalf("artifact = %+v", artifact)
	}
}

func TestMalformedInputReturnsParseError(t *testing.T) {
	t.Parallel()
	responses := serveRPC(t, New(client.New("http://127.0.0.1:1", ""), "test"), `{not json}`)
	if len(responses) != 1 {
		t.Fatalf("responses = %d", len(responses))
	}
	errorObject := responses[0]["error"].(map[string]any)
	if errorObject["code"].(float64) != -32700 {
		t.Fatalf("error = %+v", errorObject)
	}
}

func TestMethodNotFound(t *testing.T) {
	t.Parallel()
	responses := serveRPC(t, New(client.New("http://127.0.0.1:1", ""), "test"),
		`{"jsonrpc":"2.0","id":9,"method":"resources/list"}`)
	errorObject := responses[0]["error"].(map[string]any)
	if errorObject["code"].(float64) != -32601 {
		t.Fatalf("error = %+v", errorObject)
	}
}

func TestAgentEventUsesStableIdempotencyKey(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/v1/agent-events" {
			t.Errorf("request = %s %s", r.Method, r.URL.Path)
		}
		if got := r.Header.Get("Idempotency-Key"); got != "mcp-stable-key" {
			t.Errorf("idempotency key = %q", got)
		}
		var event model.AgentEvent
		if err := json.NewDecoder(r.Body).Decode(&event); err != nil {
			t.Errorf("decode event: %v", err)
		}
		if event.EventType != model.AgentEventSessionStarted || event.Session.ExternalSessionID != "mcp-session" {
			t.Errorf("event = %+v", event)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusAccepted)
		_ = json.NewEncoder(w).Encode(model.AgentEventResult{
			Accepted: true, EventID: event.EventID, SessionID: "session-row", EventType: event.EventType,
		})
	}))
	defer server.Close()

	args, _ := json.Marshal(map[string]any{
		"schema_version":  "1.0",
		"event_id":        "mcp-event",
		"idempotency_key": "mcp-stable-key",
		"event_type":      model.AgentEventSessionStarted,
		"session":         map[string]any{"external_session_id": "mcp-session"},
	})
	call, _ := json.Marshal(map[string]any{"name": "agent_event", "arguments": json.RawMessage(args)})
	responses := serveRPC(t, New(client.New(server.URL, "token"), "test"),
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":`+string(call)+`}`,
	)
	if len(responses) != 2 {
		t.Fatalf("responses = %d", len(responses))
	}
	result := responses[1]["result"].(map[string]any)
	if result["isError"] == true {
		t.Fatalf("agent_event tool error: %+v", result)
	}
	structured := result["structuredContent"].(map[string]any)
	if structured["accepted"] != true || structured["session_id"] != "session-row" {
		t.Fatalf("structured result = %+v", structured)
	}
}

// The handshake hook is the server-side proof that a real host spawned MCP;
// it must fire exactly once even if a host re-initialises.
func TestOnInitializeFiresOncePerHostHandshake(t *testing.T) {
	t.Parallel()
	server := New(client.New("http://127.0.0.1:1", ""), "test-version")
	calls := 0
	server.OnInitialize = func() { calls++ }
	serveRPC(t, server,
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"initialize","params":{}}`,
	)
	if calls != 1 {
		t.Fatalf("OnInitialize calls = %d, want 1", calls)
	}
}

// MCP requires structuredContent to be a JSON object; several clients
// (Hermes among them) reject arrays outright, which made task_list unusable.
func TestTaskListStructuredContentIsAnObject(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"tasks":[]}`))
	}))
	defer server.Close()
	rpc := New(client.New(server.URL, "token"), "test")
	responses := serveRPC(t, rpc, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"task_list","arguments":{}}}`)
	result := responses[0]["result"].(map[string]any)
	if isError, _ := result["isError"].(bool); isError {
		t.Fatalf("task_list failed: %v", result["content"])
	}
	structured, ok := result["structuredContent"].(map[string]any)
	if !ok {
		t.Fatalf("structuredContent = %#v, want an object", result["structuredContent"])
	}
	if _, ok := structured["tasks"]; !ok {
		t.Fatalf("structuredContent = %#v, want a tasks key", structured)
	}
}
