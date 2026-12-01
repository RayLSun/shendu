package adapter

import (
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"reflect"
	"strings"
)

type codexMCPRegistration struct {
	Name      string `json:"name"`
	Transport struct {
		Type    string   `json:"type"`
		Command string   `json:"command"`
		Args    []string `json:"args"`
	} `json:"transport"`
}

func InstallCodexMCP(ctx context.Context, executable, agentName string, dryRun bool) (InstallResult, error) {
	codexExecutable, err := exec.LookPath("codex")
	if err != nil {
		return InstallResult{}, fmt.Errorf("codex command not found; cannot inspect or install MCP registration")
	}
	return InstallCodexMCPWithBinary(ctx, codexExecutable, executable, agentName, dryRun)
}

// InstallCodexMCPWithBinary uses the runtime candidate that was actually
// verified by capability detection. This prevents a second ambient `codex`
// lookup from silently selecting a different installation.
func InstallCodexMCPWithBinary(ctx context.Context, codexExecutable, executable, agentName string, dryRun bool) (InstallResult, error) {
	agentName = firstNonEmpty(agentName, "codex")
	if err := ValidateAgentName(agentName); err != nil {
		return InstallResult{}, err
	}
	codexExecutable = strings.TrimSpace(codexExecutable)
	if codexExecutable == "" {
		return InstallResult{}, fmt.Errorf("explicit Codex executable is required for MCP registration")
	}
	addCommand := []string{codexExecutable, "mcp", "add", "shendu", "--", executable, "mcp", "--agent", agentName}
	addDisplay, err := shellJoin(addCommand)
	if err != nil {
		return InstallResult{}, err
	}
	result := InstallResult{
		Commands:    []string{addDisplay},
		Description: "Codex stdio MCP registration (C-level active reporting)",
	}
	existing, found, err := getCodexMCPRegistration(ctx, codexExecutable)
	if err != nil {
		return result, err
	}
	if found {
		expectedArgs := []string{"mcp", "--agent", agentName}
		if existing.Transport.Type == "stdio" && existing.Transport.Command == executable && reflect.DeepEqual(existing.Transport.Args, expectedArgs) {
			result.Description = "Codex already has a shendu MCP registration"
			return result, nil
		}
		result.Changed = true
		removeDisplay, err := shellJoin([]string{codexExecutable, "mcp", "remove", "shendu"})
		if err != nil {
			return result, err
		}
		result.Commands = []string{
			removeDisplay,
			addDisplay,
		}
	} else {
		result.Changed = true
	}
	if dryRun {
		return result, nil
	}
	if found {
		removeCommand := exec.CommandContext(ctx, codexExecutable, "mcp", "remove", "shendu")
		if output, err := removeCommand.CombinedOutput(); err != nil {
			return result, fmt.Errorf("remove stale Codex MCP registration: %w: %s", err, strings.TrimSpace(string(output)))
		}
	}
	output, err := exec.CommandContext(ctx, addCommand[0], addCommand[1:]...).CombinedOutput()
	if err != nil {
		return result, fmt.Errorf("register Codex MCP: %w: %s", err, strings.TrimSpace(string(output)))
	}
	result.Changed = true
	return result, nil
}

func getCodexMCPRegistration(ctx context.Context, codexExecutable string) (codexMCPRegistration, bool, error) {
	command := exec.CommandContext(ctx, codexExecutable, "mcp", "get", "shendu", "--json")
	output, err := command.CombinedOutput()
	if err != nil {
		message := strings.ToLower(string(output))
		if strings.Contains(message, "no mcp server") || strings.Contains(message, "not found") {
			return codexMCPRegistration{}, false, nil
		}
		return codexMCPRegistration{}, false, fmt.Errorf("inspect Codex MCP registration: %w: %s", err, strings.TrimSpace(string(output)))
	}
	var registration codexMCPRegistration
	if err := json.Unmarshal(output, &registration); err != nil {
		return codexMCPRegistration{}, false, fmt.Errorf("parse Codex MCP registration: %w", err)
	}
	return registration, true, nil
}

func shellJoin(values []string) (string, error) {
	joined := make([]string, 0, len(values))
	for _, value := range values {
		quoted, err := ShellQuote(value)
		if err != nil {
			return "", err
		}
		joined = append(joined, quoted)
	}
	return joinWords(joined), nil
}

func joinWords(values []string) string {
	result := ""
	for index, value := range values {
		if index > 0 {
			result += " "
		}
		result += value
	}
	return result
}
