// Package schemagen derives the language-neutral JSON Schema for the Agent
// Event contract from the Go types in pkg/model.
package schemagen

import (
	"encoding/json"
	"fmt"

	"github.com/RayLSun/shendu/pkg/model"
	"github.com/invopop/jsonschema"
)

//go:generate go run ../../cmd/shendu-schemagen

// SchemaID identifies the Agent Event contract independent of any transport.
const SchemaID = "urn:shendu:schema:agent-event:v1"

// EventTypes is the closed set of event types the server accepts. Every entry
// must have a payload contract below; schemagen_test guards both directions.
var EventTypes = []string{
	model.AgentEventSessionStarted,
	model.AgentEventTurnStarted,
	model.AgentEventTurnCompleted,
	model.AgentEventSessionEnded,
	model.AgentEventCheckpoint,
	model.AgentEventSubtaskCreated,
	model.AgentEventSubtaskUpdated,
	model.AgentEventDecisionRecorded,
	model.AgentEventArtifactRegistered,
	model.AgentEventHandoffCreated,
}

// Generate returns the Agent Event JSON Schema. The envelope is reflected from
// model.AgentEvent so it cannot drift from the Go contract; event_type and
// status enums are derived from model constants; the per-event payload keys are
// declared here because the server reads them from an untyped map.
func Generate() ([]byte, error) {
	reflector := jsonschema.Reflector{ExpandedStruct: true, BaseSchemaID: SchemaID}
	raw, err := json.Marshal(reflector.Reflect(model.AgentEvent{}))
	if err != nil {
		return nil, fmt.Errorf("reflect AgentEvent: %w", err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("decode reflected schema: %w", err)
	}
	doc["$id"] = SchemaID
	doc["title"] = "Shendu Agent Event"
	doc["description"] = "Unified lifecycle event written by an Agent through hooks, CLI, REST or MCP. " +
		"session.started only opens a session; the first other event creates or reuses the Task building unless payload.task_id names an existing one."

	properties, _ := doc["properties"].(map[string]any)
	properties["event_type"] = map[string]any{
		"type":        "string",
		"enum":        toAnySlice(EventTypes),
		"description": "Closed set of accepted event types.",
	}
	// The server fills schema_version, event_id, idempotency_key and occurred_at
	// when absent, so the contract only demands what the server rejects without.
	doc["required"] = []any{"event_type", "source", "session"}
	properties["schema_version"] = map[string]any{"type": "string", "enum": []any{"1", "1.0"}, "description": "Defaults to 1.0."}
	doc["allOf"] = conditionalPayloadContracts()
	encoded, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("encode schema: %w", err)
	}
	return append(encoded, '\n'), nil
}

// conditionalPayloadContracts binds each event_type to the payload keys the
// server reads. Only keys the server rejects when missing are marked required.
func conditionalPayloadContracts() []any {
	contracts := []any{}
	for _, eventType := range EventTypes {
		contracts = append(contracts, map[string]any{
			"if": map[string]any{
				"properties": map[string]any{"event_type": map[string]any{"const": eventType}},
			},
			"then": map[string]any{"properties": map[string]any{"payload": payloadContract(eventType)}},
		})
	}
	return contracts
}

func payloadContract(eventType string) map[string]any {
	taskStatus := toAnySlice([]string{
		model.TaskStatusPlanned, model.TaskStatusReady, model.TaskStatusActive,
		model.TaskStatusBlocked, model.TaskStatusReview, model.TaskStatusDone, model.TaskStatusArchived,
	})
	subtaskStatus := toAnySlice([]string{
		model.TaskStatusPlanned, model.TaskStatusReady, model.TaskStatusActive,
		model.TaskStatusBlocked, model.TaskStatusReview, model.TaskStatusDone,
	})
	str := func(maxLen int, desc string) map[string]any {
		s := map[string]any{"type": "string", "description": desc}
		if maxLen > 0 {
			s["maxLength"] = maxLen
		}
		return s
	}
	strList := func(desc string) map[string]any {
		return map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": desc}
	}
	props := func(extra map[string]any) map[string]any {
		p := map[string]any{
			"task_id": str(0, "Existing Task to attach to. Without it the server creates or reuses a Task from the project anchor."),
		}
		for key, value := range extra {
			p[key] = value
		}
		return p
	}
	progress := map[string]any{"type": "integer", "minimum": 0, "maximum": 100, "description": "Task progress percentage."}

	switch eventType {
	case model.AgentEventSessionStarted:
		return map[string]any{"type": "object", "description": "No keys are read. Opens an AgentSession without creating a building or room.", "additionalProperties": true}
	case model.AgentEventSessionEnded:
		return props(map[string]any{
			"error":     str(0, "Wrapper/hook failure description, kept on the timeline."),
			"exit_code": map[string]any{"type": "integer", "description": "Wrapped process exit code, kept on the timeline."},
		})
	case model.AgentEventTurnStarted:
		return props(map[string]any{
			"summary":       str(0, "First turn: becomes the building summary when the Task is auto-created."),
			"project_title": str(0, "Building title override (checked first)."),
			"task_title":    str(0, "Building title override (checked second)."),
			"title":         str(0, "Building title override (checked third). Falls back to the project directory name."),
			"district":      str(0, "City district for the auto-created building."),
			"scale":         str(0, "Building scale for the auto-created building."),
			"command":       map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Process wrapper only: the wrapped command."},
			"started_at":    str(0, "Process wrapper only: start timestamp."),
		})
	case model.AgentEventTurnCompleted:
		return props(map[string]any{
			"summary":            str(0, "Execution summary. Falls back to assistant_response."),
			"assistant_response": str(0, "Fallback for summary."),
			"progress":           progress,
			"status":             map[string]any{"type": "string", "enum": taskStatus, "description": "Task status; only applied together with progress."},
		})
	case model.AgentEventCheckpoint:
		return props(map[string]any{
			"summary":  str(0, "Execution summary."),
			"progress": progress,
			"status":   map[string]any{"type": "string", "enum": taskStatus, "description": "Task status. Applied with progress, or alone when progress is absent."},
		})
	case model.AgentEventSubtaskCreated:
		return map[string]any{
			"type": "object",
			"properties": props(map[string]any{
				"title":       str(240, "Subtask title."),
				"description": str(4000, "Subtask description."),
				"status":      map[string]any{"type": "string", "enum": subtaskStatus, "description": "Defaults to planned."},
			}),
			"required": []any{"title"},
		}
	case model.AgentEventSubtaskUpdated:
		return map[string]any{
			"type": "object",
			"properties": props(map[string]any{
				"subtask_id":  str(0, "Subtask to update."),
				"title":       str(240, "New title."),
				"description": str(4000, "New description."),
				"status":      map[string]any{"type": "string", "enum": subtaskStatus, "description": "done stamps completed_at."},
			}),
			"required": []any{"subtask_id"},
		}
	case model.AgentEventDecisionRecorded:
		return props(map[string]any{
			"title":     str(240, "Decision title."),
			"decision":  str(8000, "What was decided."),
			"context":   str(8000, "Why it mattered."),
			"rationale": str(8000, "Why this option."),
			"kind":      str(0, "Decision kind."),
		})
	case model.AgentEventArtifactRegistered:
		return props(map[string]any{
			"title": str(240, "Artifact title."),
			"uri":   str(4000, "File path or URL."),
			"kind":  str(0, "Artifact kind."),
		})
	case model.AgentEventHandoffCreated:
		return map[string]any{
			"type": "object",
			"properties": props(map[string]any{
				"goal":            str(4000, "Task goal for the next Agent."),
				"status_summary":  str(8000, "Where the work stands."),
				"completed":       strList("Finished items."),
				"in_progress":     strList("Items underway."),
				"blockers":        strList("Current blockers."),
				"failed_attempts": strList("Approaches already tried and rejected."),
				"next_actions":    strList("Concrete next steps."),
				"important_files": strList("Entry points and files."),
				"risks":           strList("Known risks."),
			}),
			"required": []any{"goal", "status_summary"},
		}
	default:
		panic("schemagen: no payload contract for event type " + eventType)
	}
}

func toAnySlice(values []string) []any {
	out := make([]any, len(values))
	for i, value := range values {
		out[i] = value
	}
	return out
}
