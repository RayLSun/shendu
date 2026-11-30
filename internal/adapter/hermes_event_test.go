package adapter

import (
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
			"task_id":"task-external",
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

	input.Extra.AssistantResponse = "已完成"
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

func TestHermesStableTurnID(t *testing.T) {
	first := stableHermesTurnID("session", "same message")
	second := stableHermesTurnID("session", "same message")
	differentMessage := stableHermesTurnID("session", "different message")
	differentSession := stableHermesTurnID("other", "same message")
	if first != second || first == differentMessage || first == differentSession {
		t.Fatalf("unexpected stable IDs: %q %q %q %q", first, second, differentMessage, differentSession)
	}
}
