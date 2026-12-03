package cli

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/RayLSun/shendu/internal/adapter"
)

// doctor must only report an MCP handshake after a host actually performed
// one; the marker is what turns "user says it is configured" into evidence.
func TestDoctorReportsMCPHandshakeOnlyWhenObserved(t *testing.T) {
	setupAttachTestEnvironment(t)
	detection := adapter.Detection{AgentName: "desktop-agent", Kind: "generic", IdentityStatus: "confirmed"}

	before := buildDoctorReportForDetection(detection, "http://127.0.0.1:1")
	if before.MCPInitializedAt != nil {
		t.Fatalf("MCPInitializedAt reported without a handshake: %v", before.MCPInitializedAt)
	}

	if err := markMCPInitialized("desktop-agent", "http://127.0.0.1:1/"); err != nil {
		t.Fatal(err)
	}
	after := buildDoctorReportForDetection(detection, "http://127.0.0.1:1")
	if after.MCPInitializedAt == nil || time.Since(*after.MCPInitializedAt) > time.Minute {
		t.Fatalf("MCPInitializedAt not reported after handshake: %+v", after.MCPInitializedAt)
	}
	encoded, _ := json.Marshal(after)
	if !json.Valid(encoded) || !strings.Contains(string(encoded), `"mcp_initialized_at"`) {
		t.Fatalf("doctor JSON lacks mcp_initialized_at: %s", encoded)
	}
}
