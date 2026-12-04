package adapter

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/RayLSun/shendu/pkg/model"
)

// HermesHookInput is the stable subset of a Hermes lifecycle hook payload.
// We deliberately do not persist conversation_history: full transcripts must
// be imported explicitly.
type HermesHookInput struct {
	HookEventName string `json:"hook_event_name"`
	SessionID     string `json:"session_id"`
	CWD           string `json:"cwd"`
	Profile       string `json:"profile"`
	Extra         struct {
		SessionID string `json:"session_id"`
		// ShenduTaskID routes to a Shendu Task. Hermes's own `task_id` (its kanban
		// task) is deliberately not read: it is not a Shendu id.
		ShenduTaskID      string `json:"shendu_task_id"`
		TurnID            string `json:"turn_id"`
		UserMessage       string `json:"user_message"`
		AssistantResponse string `json:"assistant_response"`
		IsFirstTurn       bool   `json:"is_first_turn"`
		Model             string `json:"model"`
		Platform          string `json:"platform"`
	} `json:"extra"`
}

var hermesHookRoutes = []HookEventRoute{
	{Native: "on_session_start", Canonical: model.AgentEventSessionStarted},
	{Native: "pre_llm_call", Canonical: model.AgentEventTurnStarted},
	{Native: "post_llm_call", Canonical: model.AgentEventTurnCompleted},
	{Native: "on_session_end", Canonical: model.AgentEventSessionEnded},
}

func ParseHermesHookInput(data []byte) (HermesHookInput, error) {
	var input HermesHookInput
	if err := json.Unmarshal(data, &input); err != nil {
		return HermesHookInput{}, fmt.Errorf("parse Hermes hook payload: %w", err)
	}
	input.HookEventName = strings.TrimSpace(input.HookEventName)
	input.SessionID = strings.TrimSpace(input.SessionID)
	input.CWD = strings.TrimSpace(input.CWD)
	input.Profile = strings.TrimSpace(input.Profile)
	input.Extra.SessionID = strings.TrimSpace(input.Extra.SessionID)
	input.Extra.ShenduTaskID = strings.TrimSpace(input.Extra.ShenduTaskID)
	input.Extra.TurnID = strings.TrimSpace(input.Extra.TurnID)
	input.Extra.UserMessage = strings.TrimSpace(input.Extra.UserMessage)
	input.Extra.AssistantResponse = strings.TrimSpace(input.Extra.AssistantResponse)
	input.Extra.Model = strings.TrimSpace(input.Extra.Model)
	input.Extra.Platform = strings.TrimSpace(input.Extra.Platform)
	return input, nil
}

// TranslateHermesHook converts a Hermes lifecycle callback into the standard
// Shendu event contract. The second return value is true when the hook is
// intentionally ignored.
func TranslateHermesHook(eventName string, input HermesHookInput, anchor ProjectAnchor, agentName string) (model.AgentEvent, bool, error) {
	requestedEvent := strings.TrimSpace(input.HookEventName)
	if requestedEvent == "" {
		requestedEvent = strings.TrimSpace(eventName)
	}
	route, ok := MatchHookEventRoute(hermesHookRoutes, requestedEvent)
	if !ok {
		return model.AgentEvent{}, false, fmt.Errorf("unsupported Hermes hook event %q", requestedEvent)
	}
	if route.Canonical == model.AgentEventSessionEnded {
		return model.AgentEvent{}, true, nil
	}
	eventType := route.Canonical

	sessionID := firstNonEmpty(input.Extra.SessionID, input.SessionID)
	if sessionID == "" {
		return model.AgentEvent{}, false, fmt.Errorf("Hermes hook %s payload is missing session_id", requestedEvent)
	}
	turnID := input.Extra.TurnID
	if eventType == model.AgentEventTurnStarted || eventType == model.AgentEventTurnCompleted {
		if turnID == "" {
			turnID = stableHermesTurnID(sessionID, input.Extra.UserMessage)
		}
	}

	agentName = firstNonEmpty(agentName, "hermes")
	hostID := HostID()
	payload := map[string]any{}
	for key, value := range map[string]string{
		"task_id":            input.Extra.ShenduTaskID,
		"user_message":       input.Extra.UserMessage,
		"assistant_response": input.Extra.AssistantResponse,
		"profile":            input.Profile,
		"model":              input.Extra.Model,
		"platform":           input.Extra.Platform,
	} {
		if strings.TrimSpace(value) != "" {
			payload[key] = strings.TrimSpace(value)
		}
	}
	if eventType == model.AgentEventTurnStarted && input.Extra.UserMessage != "" {
		if summary := summarizeHookText(input.Extra.UserMessage); summary != "" {
			payload["summary"] = summary
		}
	}
	if eventType == model.AgentEventTurnCompleted && input.Extra.AssistantResponse != "" {
		if summary := summarizeHookText(input.Extra.AssistantResponse); summary != "" {
			payload["summary"] = summary
		}
	}
	if input.Extra.IsFirstTurn {
		payload["is_first_turn"] = true
	}
	key, err := IdempotencyKeyWithPayload(agentName, "hermes-hooks", hostID, sessionID, turnID, eventType, payload)
	if err != nil {
		return model.AgentEvent{}, false, err
	}

	return model.AgentEvent{
		SchemaVersion:  "1.0",
		EventID:        EventID(key),
		IdempotencyKey: key,
		EventType:      eventType,
		OccurredAt:     time.Now().UTC(),
		Source: model.AgentEventSource{
			Adapter:      "hermes-hooks",
			Agent:        agentName,
			HostID:       hostID,
			Platform:     firstNonEmpty(input.Extra.Platform, input.Profile),
			Capabilities: []string{"hooks", "shell"},
		},
		Workspace: WorkspaceFromAnchor(anchor),
		Session: model.AgentEventSession{
			ExternalSessionID: sessionID,
			ExternalTurnID:    turnID,
		},
		Payload: payload,
	}, false, nil
}

func stableHermesTurnID(sessionID, userMessage string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(sessionID) + "\x00" + strings.TrimSpace(userMessage)))
	return "turn-" + hex.EncodeToString(sum[:12])
}
