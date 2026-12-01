package adapter

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/RayLSun/shendu/pkg/model"
)

func TestTranslateCodexHookLifecycle(t *testing.T) {
	anchor := ProjectAnchor{
		CWD: "/tmp/project", Root: "/tmp/project", ProjectKey: "git:example/project", Title: "project",
	}
	tests := []struct {
		name        string
		eventName   string
		payload     string
		wantType    string
		wantTurn    string
		wantSummary string
	}{
		{
			name:      "session start creates no turn",
			eventName: model.AgentEventSessionStarted,
			payload:   `{"session_id":"session-1","cwd":"/tmp/project","hook_event_name":"SessionStart","source":"startup","transcript_path":"/secret/transcript.jsonl"}`,
			wantType:  model.AgentEventSessionStarted,
		},
		{
			name:        "first prompt starts a turn",
			eventName:   model.AgentEventTurnStarted,
			payload:     `{"session_id":"session-1","turn_id":"turn-1","cwd":"/tmp/project","hook_event_name":"UserPromptSubmit","prompt":"  实现神都自动接入  ","transcript_path":"/secret/transcript.jsonl"}`,
			wantType:    model.AgentEventTurnStarted,
			wantTurn:    "turn-1",
			wantSummary: "实现神都自动接入",
		},
		{
			name:        "machine context is reduced to readable intent",
			eventName:   model.AgentEventTurnStarted,
			payload:     `{"session_id":"session-orca","turn_id":"turn-orca","cwd":"/tmp/project","hook_event_name":"UserPromptSubmit","prompt":"[Orca: internal context. ` + "`orca bot chats`" + `]\n<<<\nchat:123  \"Home\"  last reply: \"private content\"\n>>>\n\nLook around: find what is waiting on your owner and suggest up to 5 next steps."}`,
			wantType:    model.AgentEventTurnStarted,
			wantTurn:    "turn-orca",
			wantSummary: "Orca 自动化任务：Look around: find what is waiting on your owner and suggest up to 5 next steps.",
		},
		{
			name:        "stop completes the same turn",
			eventName:   model.AgentEventTurnCompleted,
			payload:     `{"session_id":"session-1","turn_id":"turn-1","cwd":"/tmp/project","hook_event_name":"Stop","last_assistant_message":"  接入完成  ","transcript_path":"/secret/transcript.jsonl"}`,
			wantType:    model.AgentEventTurnCompleted,
			wantTurn:    "turn-1",
			wantSummary: "接入完成",
		},
		{
			name:      "session end creates no task",
			eventName: model.AgentEventSessionEnded,
			payload:   `{"session_id":"session-1","cwd":"/tmp/project","hook_event_name":"SessionEnd","reason":"exit","transcript_path":"/secret/transcript.jsonl"}`,
			wantType:  model.AgentEventSessionEnded,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			input, err := ParseCodexHookInput([]byte(test.payload))
			if err != nil {
				t.Fatalf("ParseCodexHookInput: %v", err)
			}
			event, err := TranslateCodexHook(test.eventName, input, anchor, "codex")
			if err != nil {
				t.Fatalf("TranslateCodexHook: %v", err)
			}
			if event.EventType != test.wantType {
				t.Fatalf("event type = %q, want %q", event.EventType, test.wantType)
			}
			if event.Session.ExternalTurnID != test.wantTurn {
				t.Fatalf("turn id = %q, want %q", event.Session.ExternalTurnID, test.wantTurn)
			}
			if got := agentStringForTest(event.Payload["summary"]); got != test.wantSummary {
				t.Fatalf("summary = %q, want %q", got, test.wantSummary)
			}
			if event.Source.Adapter != "codex-hooks" {
				t.Fatalf("adapter = %q, want codex-hooks", event.Source.Adapter)
			}
			encoded, err := json.Marshal(event)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(encoded), "transcript_path") || strings.Contains(string(encoded), "/secret/transcript.jsonl") {
				t.Fatalf("transcript path leaked into event: %s", encoded)
			}
		})
	}
}

func TestCodexTurnIDIsStableWhenHostOmitsIt(t *testing.T) {
	input := CodexHookInput{SessionID: "session-stable", Prompt: "first prompt"}
	first, err := TranslateCodexHook(model.AgentEventTurnStarted, input, ProjectAnchor{ProjectKey: "p"}, "codex")
	if err != nil {
		t.Fatal(err)
	}
	input.Prompt = "different prompt"
	second, err := TranslateCodexHook(model.AgentEventTurnStarted, input, ProjectAnchor{ProjectKey: "p"}, "codex")
	if err != nil {
		t.Fatal(err)
	}
	if first.Session.ExternalTurnID == "" || first.Session.ExternalTurnID != second.Session.ExternalTurnID {
		t.Fatalf("fallback turn IDs differ: %q vs %q", first.Session.ExternalTurnID, second.Session.ExternalTurnID)
	}
}

func TestTranslateCodexHookRequiresSessionID(t *testing.T) {
	_, err := TranslateCodexHook(model.AgentEventSessionStarted, CodexHookInput{}, ProjectAnchor{}, "codex")
	if err == nil || !strings.Contains(err.Error(), "session_id") {
		t.Fatalf("missing session_id error = %v", err)
	}
}

func agentStringForTest(value any) string {
	text, _ := value.(string)
	return text
}
