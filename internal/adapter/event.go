package adapter

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/RayLSun/shendu/pkg/model"
)

func IdempotencyKey(agentName, adapterName, hostID, sessionID, turnID, eventType string) string {
	parts := []string{
		strings.TrimSpace(agentName), strings.TrimSpace(adapterName), strings.TrimSpace(hostID),
		strings.TrimSpace(sessionID), strings.TrimSpace(turnID), strings.TrimSpace(eventType),
	}
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return "evt_" + hex.EncodeToString(sum[:16])
}

// IdempotencyKeyWithPayload includes the normalized JSON payload in the
// event identity. Some lifecycle slots (notably checkpoint.recorded) may
// legitimately occur many times within one session and turn; payload content
// distinguishes those records while preserving replay safety for exact
// duplicates.
func IdempotencyKeyWithPayload(agentName, adapterName, hostID, sessionID, turnID, eventType string, payload any) (string, error) {
	data, err := json.Marshal(payload)
	if err != nil {
		return "", fmt.Errorf("encode event payload for idempotency: %w", err)
	}
	base := IdempotencyKey(agentName, adapterName, hostID, sessionID, turnID, eventType)
	sum := sha256.Sum256(append([]byte(base+"\x00"), data...))
	return "evt_" + hex.EncodeToString(sum[:16]), nil
}

func EventID(key string) string {
	sum := sha256.Sum256([]byte("event\x00" + key))
	return "agent-" + hex.EncodeToString(sum[:16])
}

func WorkspaceFromAnchor(anchor ProjectAnchor) model.AgentEventWorkspace {
	return model.AgentEventWorkspace{
		CWD: anchor.CWD, ProjectRoot: anchor.Root, ProjectKey: anchor.ProjectKey, ProjectTitle: anchor.Title,
	}
}
