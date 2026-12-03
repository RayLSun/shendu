package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/RayLSun/shendu/internal/outbox"
	sdclient "github.com/RayLSun/shendu/pkg/client"
	"github.com/RayLSun/shendu/pkg/model"
)

func outboxDir() string { return filepath.Join(configDir(), "outbox") }

// isTransportFailure reports whether a send error is worth replaying: the
// server was unreachable, timed out, or answered 5xx. A 4xx is the client's
// own mistake and would fail again, so it is surfaced instead of spooled.
func isTransportFailure(err error) bool {
	var httpErr *sdclient.HTTPError
	if errors.As(err, &httpErr) {
		return httpErr.StatusCode >= 500
	}
	return true
}

// deliverAgentEvent sends the event now, or spools it for replay when the
// server could not be reached. sendErr carries an earlier failure to reach
// the server (ensureServer / credential lookup); the event is then spooled
// without another attempt. spooled reports that the event was not accepted
// yet but is safely on disk.
func deliverAgentEvent(baseURL, agentName, token string, event model.AgentEvent, sendErr error) (result model.AgentEventResult, spooled bool, err error) {
	if sendErr == nil {
		result, sendErr = sdclient.New(baseURL, token).SendAgentEvent(context.Background(), event)
		if sendErr == nil {
			return result, false, nil
		}
		if !isTransportFailure(sendErr) {
			return result, false, sendErr
		}
	}
	box := outbox.Open(outboxDir())
	if _, spoolErr := box.Add(outbox.Entry{BaseURL: strings.TrimRight(baseURL, "/"), AgentName: agentName, Event: event}); spoolErr != nil {
		return result, false, fmt.Errorf("deliver event (%v) and spool it: %w", sendErr, spoolErr)
	}
	fmt.Fprintf(os.Stderr, "shendu: server unreachable (%v); event %s spooled for replay\n", sendErr, event.EventType)
	return model.AgentEventResult{EventID: event.EventID, EventType: event.EventType}, true, nil
}

// flushOutbox replays spooled events now that the server is reachable.
// Entries whose agent credentials are gone are kept; ones the server rejects
// permanently are dropped. The first transport failure stops the replay and
// leaves the rest for the next attempt.
func flushOutbox() error {
	box := outbox.Open(outboxDir())
	if box.Count() == 0 {
		return nil
	}
	err := box.Flush(func(entry outbox.Entry) error {
		cfg, err := loadAgent(entry.AgentName, entry.BaseURL)
		if err != nil || strings.TrimSpace(cfg.Token) == "" {
			return outbox.ErrKeep
		}
		if _, err := sdclient.New(cfg.BaseURL, cfg.Token).SendAgentEvent(context.Background(), entry.Event); err != nil {
			if isTransportFailure(err) {
				return err
			}
			fmt.Fprintf(os.Stderr, "shendu: dropping spooled %s event rejected by server: %v\n", entry.Event.EventType, err)
			return outbox.ErrDrop
		}
		return nil
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "shendu: outbox replay stopped, %d events still spooled: %v\n", box.Count(), err)
	}
	return err
}

// mcpInitializedRecord is written when a host completes the MCP handshake
// with `shendu mcp`. Its presence is the server-side proof that the Agent
// actually spawned and initialised the MCP server.
type mcpInitializedRecord struct {
	Agent         string    `json:"agent"`
	BaseURL       string    `json:"base_url"`
	InitializedAt time.Time `json:"initialized_at"`
	PID           int       `json:"pid"`
}

func mcpInitializedPath(agentName string) string {
	return filepath.Join(configDir(), "agents", agentName+".mcp-initialized.json")
}

func markMCPInitialized(agentName, baseURL string) error {
	if err := os.MkdirAll(filepath.Dir(mcpInitializedPath(agentName)), 0o700); err != nil {
		return err
	}
	data, err := json.Marshal(mcpInitializedRecord{Agent: agentName, BaseURL: strings.TrimRight(baseURL, "/"), InitializedAt: time.Now().UTC(), PID: os.Getpid()})
	if err != nil {
		return err
	}
	return os.WriteFile(mcpInitializedPath(agentName), data, 0o600)
}

func readMCPInitialized(agentName string) (time.Time, bool) {
	data, err := os.ReadFile(mcpInitializedPath(agentName))
	if err != nil {
		return time.Time{}, false
	}
	var record mcpInitializedRecord
	if err := json.Unmarshal(data, &record); err != nil || record.InitializedAt.IsZero() {
		return time.Time{}, false
	}
	return record.InitializedAt, true
}
