package adapter

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/RayLSun/shendu/pkg/model"
)

func TestTranslateHermesHook(t *testing.T) {
	payload := []byte(`{
		"hook_event_name":"pre_llm_call",
		"session_id":"session-1",
		"profile":"default",
		"extra":{
			"task_id":"hermes-own-task",
			"shendu_task_id":"task-external",
			"user_message":"继续实现统一接入",
			"model":"test-model",
			"platform":"darwin",
			"is_first_turn":true
		}
	}`)
	input, err := ParseHermesHookInput(payload)
	if err != nil {
		t.Fatal(err)
	}
	anchor := ProjectAnchor{
		CWD: "/tmp/project", Root: "/tmp/project", ProjectKey: "git:github.com/RayLSun/shendu",
		Title: "神都", Source: "git_origin",
	}
	first, ignored, err := TranslateHermesHook("", input, anchor, "hermes")
	if err != nil || ignored {
		t.Fatalf("TranslateHermesHook first = ignored %v, err %v", ignored, err)
	}
	if first.EventType != model.AgentEventTurnStarted || first.Session.ExternalSessionID != "session-1" {
		t.Fatalf("first event = %+v", first)
	}
	if first.Payload["summary"] != "继续实现统一接入" || first.Session.ExternalTurnID == "" {
		t.Fatalf("first event payload/session = %+v", first)
	}
	if first.Source.Adapter != "hermes-hooks" || first.Workspace.ProjectKey != anchor.ProjectKey {
		t.Fatalf("first event source/workspace = %+v", first)
	}
	// Hermes passes its own kanban task id; treating it as a Shendu task id
	// made every turn 404. Only the explicit shendu_task_id routes to a Task.
	if first.Payload["task_id"] != "task-external" {
		t.Fatalf("task routing = %v, want the explicit shendu_task_id", first.Payload["task_id"])
	}

	input.Extra.AssistantResponse = "已完成"
	input.HookEventName = "post_llm_call"
	completed, ignored, err := TranslateHermesHook("post_llm_call", input, anchor, "hermes")
	if err != nil || ignored {
		t.Fatalf("TranslateHermesHook completed = ignored %v, err %v", ignored, err)
	}
	if completed.Session.ExternalTurnID != first.Session.ExternalTurnID {
		t.Fatalf("turn ID changed: first=%q completed=%q", first.Session.ExternalTurnID, completed.Session.ExternalTurnID)
	}
	if completed.Payload["summary"] != "已完成" {
		t.Fatalf("completed summary = %#v", completed.Payload["summary"])
	}

	input.HookEventName = "on_session_end"
	_, ignored, err = TranslateHermesHook("on_session_end", input, anchor, "hermes")
	if err != nil || !ignored {
		t.Fatalf("on_session_end = ignored %v, err %v", ignored, err)
	}
}

func TestTranslateHermesHookValidation(t *testing.T) {
	_, _, err := TranslateHermesHook("unknown", HermesHookInput{SessionID: "s"}, ProjectAnchor{}, "hermes")
	if err == nil || !strings.Contains(err.Error(), "unsupported") {
		t.Fatalf("unsupported event error = %v", err)
	}
	_, _, err = TranslateHermesHook("pre_llm_call", HermesHookInput{}, ProjectAnchor{}, "hermes")
	if err == nil || !strings.Contains(err.Error(), "missing session_id") {
		t.Fatalf("missing session error = %v", err)
	}
}

func TestTranslateHermesHookMapsNativeAndLegacyNames(t *testing.T) {
	anchor := ProjectAnchor{CWD: "/tmp/p", Root: "/tmp/p", ProjectKey: "git:github.com/RayLSun/shendu"}
	tests := []struct {
		name        string
		cliEvent    string
		payloadHook string
		wantType    string
		ignored     bool
	}{
		{name: "native session start", cliEvent: "on_session_start", wantType: model.AgentEventSessionStarted},
		{name: "legacy session start", cliEvent: model.AgentEventSessionStarted, wantType: model.AgentEventSessionStarted},
		{name: "native turn started", cliEvent: "pre_llm_call", wantType: model.AgentEventTurnStarted},
		{name: "legacy turn started", cliEvent: model.AgentEventTurnStarted, wantType: model.AgentEventTurnStarted},
		{name: "native turn completed", cliEvent: "post_llm_call", wantType: model.AgentEventTurnCompleted},
		{name: "legacy turn completed", cliEvent: model.AgentEventTurnCompleted, wantType: model.AgentEventTurnCompleted},
		{name: "payload overrides mismatched cli event", cliEvent: model.AgentEventTurnCompleted, payloadHook: "pre_llm_call", wantType: model.AgentEventTurnStarted},
		{name: "payload canonical alias is compatible", cliEvent: "pre_llm_call", payloadHook: model.AgentEventTurnCompleted, wantType: model.AgentEventTurnCompleted},
		{name: "native session end ignored", cliEvent: "on_session_end", ignored: true},
		{name: "legacy session end ignored", cliEvent: model.AgentEventSessionEnded, ignored: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			data, err := json.Marshal(map[string]any{
				"hook_event_name": test.payloadHook,
				"session_id":      "session-route",
				"extra": map[string]any{
					"user_message":       "测试事件映射",
					"assistant_response": "完成",
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			input, err := ParseHermesHookInput(data)
			if err != nil {
				t.Fatal(err)
			}
			event, ignored, err := TranslateHermesHook(test.cliEvent, input, anchor, "hermes")
			if err != nil {
				t.Fatalf("TranslateHermesHook: %v", err)
			}
			if ignored != test.ignored {
				t.Fatalf("ignored = %v, want %v", ignored, test.ignored)
			}
			if !ignored && event.EventType != test.wantType {
				t.Fatalf("event type = %q, want %q", event.EventType, test.wantType)
			}
		})
	}
}

func TestTranslateHermesHookRejectsUnknownPayloadEvent(t *testing.T) {
	input := HermesHookInput{HookEventName: "unknown_hook", SessionID: "session-unknown"}
	_, _, err := TranslateHermesHook("pre_llm_call", input, ProjectAnchor{ProjectKey: "p"}, "hermes")
	if err == nil || !strings.Contains(err.Error(), "unknown_hook") {
		t.Fatalf("unknown payload event error = %v", err)
	}
}

func TestHermesStableTurnID(t *testing.T) {
	first := stableHermesTurnID("session", "same message")
	second := stableHermesTurnID("session", "same message")
	differentMessage := stableHermesTurnID("session", "different message")
	differentSession := stableHermesTurnID("other", "same message")
	if first != second || first == differentMessage || first == differentSession {
		t.Fatalf("unexpected stable IDs: %q %q %q %q", first, second, differentMessage, differentSession)
	}
}
