package schemagen

import (
	"bytes"
	"encoding/json"
	"os"
	"sort"
	"testing"

	"github.com/RayLSun/shendu/pkg/model"
)

// The committed schema is a generated artifact. This test fails whenever
// pkg/model or the payload contracts change without regenerating it.
func TestCommittedSchemaMatchesGenerated(t *testing.T) {
	generated, err := Generate()
	if err != nil {
		t.Fatalf("Generate() error: %v", err)
	}
	committed, err := os.ReadFile("../../schema/agent-event.schema.json")
	if err != nil {
		t.Fatalf("read committed schema: %v", err)
	}
	// git may check the file out with CRLF on Windows.
	want := bytes.ReplaceAll(generated, []byte("\r\n"), []byte("\n"))
	got := bytes.ReplaceAll(committed, []byte("\r\n"), []byte("\n"))
	if !bytes.Equal(bytes.TrimRight(want, "\n"), bytes.TrimRight(got, "\n")) {
		t.Fatal("schema/agent-event.schema.json is stale; run `go generate ./internal/schemagen`")
	}
}

// A new model.AgentEvent* constant without a payload contract would be
// accepted by the server but undocumented in the schema.
func TestEventTypesCoverEveryModelConstant(t *testing.T) {
	want := []string{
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
	got := append([]string(nil), EventTypes...)
	sort.Strings(got)
	sort.Strings(want)
	if len(got) != len(want) {
		t.Fatalf("EventTypes = %v, want exactly the model constants %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("EventTypes = %v, want %v", got, want)
		}
	}
}

type schemaBranch struct {
	If struct {
		Properties struct {
			EventType struct {
				Const string `json:"const"`
			} `json:"event_type"`
		} `json:"properties"`
	} `json:"if"`
	Then struct {
		Properties struct {
			Payload struct {
				Required []string `json:"required"`
			} `json:"payload"`
		} `json:"properties"`
	} `json:"then"`
}

// The schema must require exactly the payload keys the server rejects when
// missing, so clients are neither rejected early nor surprised late.
func TestRequiredPayloadKeysMatchServerEnforcement(t *testing.T) {
	serverRequired := map[string][]string{
		model.AgentEventSubtaskCreated: {"title"},
		model.AgentEventSubtaskUpdated: {"subtask_id"},
		model.AgentEventHandoffCreated: {"goal", "status_summary"},
	}
	generated, err := Generate()
	if err != nil {
		t.Fatalf("Generate() error: %v", err)
	}
	var doc struct {
		AllOf []schemaBranch `json:"allOf"`
	}
	if err := json.Unmarshal(generated, &doc); err != nil {
		t.Fatalf("decode generated schema: %v", err)
	}
	seen := map[string]bool{}
	for _, branch := range doc.AllOf {
		eventType := branch.If.Properties.EventType.Const
		seen[eventType] = true
		want := serverRequired[eventType]
		got := append([]string(nil), branch.Then.Properties.Payload.Required...)
		sort.Strings(want)
		sort.Strings(got)
		if len(want) != len(got) {
			t.Fatalf("%s payload required = %v, want %v", eventType, got, want)
		}
		for i := range want {
			if want[i] != got[i] {
				t.Fatalf("%s payload required = %v, want %v", eventType, got, want)
			}
		}
	}
	for eventType := range serverRequired {
		if !seen[eventType] {
			t.Fatalf("schema has no payload contract for %s", eventType)
		}
	}
}
