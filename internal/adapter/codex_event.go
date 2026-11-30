package adapter

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"runtime"
	"strings"
	"time"

	"github.com/RayLSun/shendu/pkg/model"
)

// CodexHookInput is the stable subset of the Codex lifecycle hook payload.
// transcript_path is intentionally omitted: v1 records lifecycle state and
// concise summaries, not a complete conversation transcript.
type CodexHookInput struct {
	HookEventName        string `json:"hook_event_name"`
	SessionID            string `json:"session_id"`
	TurnID               string `json:"turn_id"`
	CWD                  string `json:"cwd"`
	Model                string `json:"model"`
	PermissionMode       string `json:"permission_mode"`
	Source               string `json:"source"`
	Prompt               string `json:"prompt"`
	LastAssistantMessage string `json:"last_assistant_message"`
	Reason               string `json:"reason"`
}

func ParseCodexHookInput(data []byte) (CodexHookInput, error) {
	var input CodexHookInput
	if err := json.Unmarshal(data, &input); err != nil {
		return CodexHookInput{}, fmt.Errorf("parse Codex hook payload: %w", err)
	}
	input.HookEventName = strings.TrimSpace(input.HookEventName)
	input.SessionID = strings.TrimSpace(input.SessionID)
	input.TurnID = strings.TrimSpace(input.TurnID)
	input.CWD = strings.TrimSpace(input.CWD)
	input.Model = strings.TrimSpace(input.Model)
	input.PermissionMode = strings.TrimSpace(input.PermissionMode)
	input.Source = strings.TrimSpace(input.Source)
	input.Prompt = strings.TrimSpace(input.Prompt)
	input.LastAssistantMessage = strings.TrimSpace(input.LastAssistantMessage)
	input.Reason = strings.TrimSpace(input.Reason)
	return input, nil
}

// TranslateCodexHook converts one Codex lifecycle callback into the standard
// Shendu event contract. SessionStart and SessionEnd only maintain session
// state; the first UserPromptSubmit is what creates a task and execution.
func TranslateCodexHook(eventName string, input CodexHookInput, anchor ProjectAnchor, agentName string) (model.AgentEvent, error) {
	eventName = strings.TrimSpace(eventName)
	if eventName == "" {
		eventName = input.HookEventName
	}

	var eventType string
	switch eventName {
	case model.AgentEventSessionStarted:
		eventType = model.AgentEventSessionStarted
	case model.AgentEventTurnStarted:
		eventType = model.AgentEventTurnStarted
	case model.AgentEventTurnCompleted:
		eventType = model.AgentEventTurnCompleted
	case model.AgentEventSessionEnded:
		eventType = model.AgentEventSessionEnded
	default:
		return model.AgentEvent{}, fmt.Errorf("unsupported Codex hook event %q", eventName)
	}
	if input.SessionID == "" {
		return model.AgentEvent{}, fmt.Errorf("Codex hook %s payload is missing session_id", eventName)
	}

	turnID := ""
	if eventType == model.AgentEventTurnStarted || eventType == model.AgentEventTurnCompleted {
		turnID = stableCodexTurnID(input.SessionID, input.TurnID)
	}

	payload := map[string]any{}
	for key, value := range map[string]string{
		"model":           input.Model,
		"permission_mode": input.PermissionMode,
		"source":          input.Source,
		"reason":          input.Reason,
	} {
		if value != "" {
			payload[key] = value
		}
	}
	switch eventType {
	case model.AgentEventTurnStarted:
		if summary := summarizeCodexHookText(input.Prompt); summary != "" {
			payload["summary"] = summary
		}
	case model.AgentEventTurnCompleted:
		if summary := summarizeCodexHookText(input.LastAssistantMessage); summary != "" {
			payload["summary"] = summary
		}
	}

	agentName = firstNonEmpty(agentName, "codex")
	hostID := HostID()
	key, err := IdempotencyKeyWithPayload(agentName, "codex-hooks", hostID, input.SessionID, turnID, eventType, payload)
	if err != nil {
		return model.AgentEvent{}, err
	}
	return model.AgentEvent{
		SchemaVersion:  "1.0",
		EventID:        EventID(key),
		IdempotencyKey: key,
		EventType:      eventType,
		OccurredAt:     time.Now().UTC(),
		Source: model.AgentEventSource{
			Adapter:      "codex-hooks",
			Agent:        agentName,
			HostID:       hostID,
			Platform:     runtime.GOOS,
			Capabilities: []string{"hooks", "shell"},
		},
		Workspace: WorkspaceFromAnchor(anchor),
		Session: model.AgentEventSession{
			ExternalSessionID: input.SessionID,
			ExternalTurnID:    turnID,
		},
		Payload: payload,
	}, nil
}

func stableCodexTurnID(sessionID, turnID string) string {
	if turnID = strings.TrimSpace(turnID); turnID != "" {
		return turnID
	}
	sum := sha256.Sum256([]byte(strings.TrimSpace(sessionID)))
	return "turn-" + hex.EncodeToString(sum[:12])
}

func summarizeCodexHookText(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return ""
	}
	const limit = 2000
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	return string(runes[:limit]) + "…"
}
