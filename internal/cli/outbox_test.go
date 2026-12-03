package cli

import (
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/RayLSun/shendu/internal/outbox"
	"github.com/RayLSun/shendu/pkg/model"
)

func withStdin(t *testing.T, payload string) {
	t.Helper()
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatalf("stdin pipe: %v", err)
	}
	if _, err := writer.WriteString(payload); err != nil {
		t.Fatalf("stdin write: %v", err)
	}
	_ = writer.Close()
	original := os.Stdin
	os.Stdin = reader
	t.Cleanup(func() { os.Stdin = original; _ = reader.Close() })
}

// A hook whose server cannot even be started (port owned by another service)
// must not lose the event and must not fail the Agent's lifecycle: the event
// is spooled for replay instead.
func TestHookEventIsSpooledWhenServerCannotStart(t *testing.T) {
	setupAttachTestEnvironment(t)
	occupied, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("occupy port: %v", err)
	}
	defer occupied.Close()
	baseURL := "http://" + occupied.Addr().String()
	withStdin(t, `{"session_id":"sess-spool"}`)

	if err := runHermesHook([]string{"--agent", "hermes-test", "--event", "on_session_start", "--url", baseURL, "--cwd", t.TempDir()}); err != nil {
		t.Fatalf("hook must exit cleanly when the event is spooled: %v", err)
	}

	box := outbox.Open(outboxDir())
	entries, err := box.Entries()
	if err != nil {
		t.Fatalf("read outbox: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("outbox entries = %d, want 1", len(entries))
	}
	if entries[0].BaseURL != baseURL || entries[0].AgentName != "hermes-test" {
		t.Fatalf("spooled routing = %+v", entries[0])
	}
	if entries[0].Event.EventType != model.AgentEventSessionStarted || entries[0].Event.Session.ExternalSessionID != "sess-spool" {
		t.Fatalf("spooled event = %+v", entries[0].Event)
	}
}

func TestDeliverAgentEventSpoolsOnServerError(t *testing.T) {
	setupAttachTestEnvironment(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer server.Close()
	event := model.AgentEvent{EventID: "evt-503", EventType: model.AgentEventCheckpoint, OccurredAt: time.Now().UTC()}

	_, spooled, err := deliverAgentEvent(server.URL, "codex", "token", event, nil)
	if err != nil || !spooled {
		t.Fatalf("5xx must be spooled: spooled=%v err=%v", spooled, err)
	}
	if outbox.Open(outboxDir()).Count() != 1 {
		t.Fatal("5xx event was not written to the outbox")
	}
}

func TestDeliverAgentEventDoesNotSpoolClientError(t *testing.T) {
	setupAttachTestEnvironment(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusConflict)
	}))
	defer server.Close()
	event := model.AgentEvent{EventID: "evt-409", EventType: model.AgentEventCheckpoint, OccurredAt: time.Now().UTC()}

	_, spooled, err := deliverAgentEvent(server.URL, "codex", "token", event, nil)
	if err == nil {
		t.Fatal("4xx must surface the server rejection")
	}
	if spooled || outbox.Open(outboxDir()).Count() != 0 {
		t.Fatalf("4xx must not be spooled: spooled=%v count=%d", spooled, outbox.Open(outboxDir()).Count())
	}
}

// The replay path must land the spooled event in the server exactly once.
func TestFlushOutboxReplaysIntoLiveServer(t *testing.T) {
	setupAttachTestEnvironment(t)
	st, baseURL := newAttachTestServer(t, nil)
	if _, _, err := ensureAgentConfig(baseURL, "spool-agent", "generic"); err != nil {
		t.Fatalf("connect agent: %v", err)
	}
	box := outbox.Open(outboxDir())
	if _, err := box.Add(outbox.Entry{BaseURL: baseURL, AgentName: "spool-agent", Event: model.AgentEvent{
		EventID: "evt-replay", IdempotencyKey: "key-replay", SchemaVersion: "1.0",
		EventType: model.AgentEventSessionStarted, OccurredAt: time.Now().UTC(),
		Source:  model.AgentEventSource{Adapter: "test", Agent: "spool-agent"},
		Session: model.AgentEventSession{ExternalSessionID: "sess-replay"},
	}}); err != nil {
		t.Fatal(err)
	}
	// A spool for an agent whose credentials no longer exist is kept, not lost.
	if _, err := box.Add(outbox.Entry{BaseURL: baseURL, AgentName: "ghost-agent", Event: model.AgentEvent{
		EventID: "evt-ghost", EventType: model.AgentEventSessionStarted, OccurredAt: time.Now().UTC(),
		Session: model.AgentEventSession{ExternalSessionID: "sess-ghost"},
	}}); err != nil {
		t.Fatal(err)
	}

	if err := flushOutbox(); err != nil {
		t.Fatalf("flush: %v", err)
	}
	var delivered int
	if err := st.DB().QueryRow(`SELECT COUNT(*) FROM agent_events WHERE idempotency_key = 'key-replay'`).Scan(&delivered); err != nil {
		t.Fatal(err)
	}
	if delivered != 1 {
		t.Fatalf("replayed events in server = %d, want 1", delivered)
	}
	entries, _ := box.Entries()
	if len(entries) != 1 || entries[0].AgentName != "ghost-agent" {
		t.Fatalf("outbox after flush = %+v, want only the credential-less entry", entries)
	}
}
