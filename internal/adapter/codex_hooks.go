package adapter

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const codexManagedMarker = "--managed-by shendu"

var codexHookEvents = []struct {
	hook  string
	event string
}{
	{hook: "SessionStart", event: "session.started"},
	{hook: "UserPromptSubmit", event: "turn.started"},
	{hook: "Stop", event: "turn.completed"},
	{hook: "SessionEnd", event: "session.ended"},
}

// CodexHooksPath respects CODEX_HOME and otherwise points at the default
// user-level Codex hooks file.
func CodexHooksPath() string {
	if value := strings.TrimSpace(os.Getenv("CODEX_HOME")); value != "" {
		return filepath.Join(value, "hooks.json")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		home = "."
	}
	return filepath.Join(home, ".codex", "hooks.json")
}

// InstallCodexHooks merges Shendu lifecycle handlers into Codex hooks.json.
// It only owns handlers carrying the explicit Shendu marker and preserves all
// other hooks and unknown JSON fields.
func InstallCodexHooks(configPath, agentName, executable string, dryRun bool) (InstallResult, error) {
	configPath = firstNonEmpty(configPath, CodexHooksPath())
	return installCodexHooks(configPath, agentName, executable, dryRun, codexHookEvents, 3, "Codex lifecycle hooks -> shendu hook codex")
}

// installCodexHooks writes a Codex-dialect hooks file. DSH consumes the same
// dialect through its hooks bridge, with its own event set and timeout.
func installCodexHooks(configPath, agentName, executable string, dryRun bool, events []struct {
	hook  string
	event string
}, timeout int, description string) (InstallResult, error) {
	agentName = firstNonEmpty(agentName, "codex")
	if err := ValidateAgentName(agentName); err != nil {
		return InstallResult{}, err
	}
	result := InstallResult{ConfigPath: configPath}

	original, err := os.ReadFile(configPath)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return result, err
	}
	document := map[string]any{}
	if len(bytes.TrimSpace(original)) > 0 {
		decoder := json.NewDecoder(bytes.NewReader(original))
		decoder.UseNumber()
		if err := decoder.Decode(&document); err != nil {
			return result, fmt.Errorf("parse Codex hooks config: %w", err)
		}
		if decoder.More() {
			return result, errors.New("parse Codex hooks config: trailing JSON content")
		}
	}
	hooks, err := ensureJSONObject(document, "hooks")
	if err != nil {
		return result, err
	}

	posixExecutable, err := shellQuoteForOS(executable, "darwin")
	if err != nil {
		return result, err
	}
	windowsExecutable, err := shellQuoteForOS(executable, "windows")
	if err != nil {
		return result, err
	}
	posixAgent, err := shellQuoteForOS(agentName, "darwin")
	if err != nil {
		return result, err
	}
	windowsAgent, err := shellQuoteForOS(agentName, "windows")
	if err != nil {
		return result, err
	}

	for _, mapping := range events {
		posixCommand := posixExecutable + " hook codex --agent " + posixAgent + " " + codexManagedMarker + " --event " + mapping.event
		windowsCommand := windowsExecutable + " hook codex --agent " + windowsAgent + " " + codexManagedMarker + " --event " + mapping.event
		desired := map[string]any{
			"type":           "command",
			"command":        posixCommand,
			"commandWindows": windowsCommand,
			// Codex clamps SessionEnd to 3 seconds; DSH gets a larger budget
			// because a cold hook may have to start the local server first.
			"timeout":       json.Number(strconv.Itoa(timeout)),
			"statusMessage": "Recording to ShenDu",
		}
		changed, err := upsertCodexHook(hooks, mapping.hook, desired)
		if err != nil {
			return result, err
		}
		result.Changed = result.Changed || changed
		result.Commands = append(result.Commands, posixCommand)
	}
	result.Description = description
	if !result.Changed || dryRun {
		return result, nil
	}

	encoded, err := json.MarshalIndent(document, "", "  ")
	if err != nil {
		return result, err
	}
	encoded = append(encoded, '\n')
	if err := os.MkdirAll(filepath.Dir(configPath), 0o700); err != nil {
		return result, err
	}
	backupPath := configPath + ".shendu-backup-" + time.Now().UTC().Format("20060102T150405.000000000Z")
	if len(original) > 0 {
		if err := os.WriteFile(backupPath, original, 0o600); err != nil {
			return result, fmt.Errorf("backup Codex hooks config: %w", err)
		}
		result.BackupPath = backupPath
	}
	if err := atomicReplace(configPath, encoded, 0o600); err != nil {
		return result, err
	}
	return result, nil
}

type codexHookListResponse struct {
	Data []struct {
		Hooks []struct {
			Key         string `json:"key"`
			EventName   string `json:"eventName"`
			Command     string `json:"command"`
			Enabled     bool   `json:"enabled"`
			TrustStatus string `json:"trustStatus"`
		} `json:"hooks"`
		Warnings []string `json:"warnings"`
		Errors   []any    `json:"errors"`
	} `json:"data"`
}

// InspectCodexHookTrust reads Codex's own hook inventory through the official
// app-server protocol. It never writes config or trusts hooks on the user's
// behalf; Codex remains the authority for persisted hook approval.
func InspectCodexHookTrust(binary, cwd string) (bool, string) {
	if strings.TrimSpace(binary) == "" {
		return false, "无法检查 Codex hook 信任状态：未找到 Codex 可执行文件"
	}
	if strings.TrimSpace(cwd) == "" {
		cwd, _ = os.Getwd()
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, binary, "app-server", "--stdio") //nolint:gosec // binary was resolved by the caller's capability probe.
	stdin, err := command.StdinPipe()
	if err != nil {
		return false, "启动 Codex app-server 失败: " + err.Error()
	}
	stdout, err := command.StdoutPipe()
	if err != nil {
		return false, "读取 Codex app-server 输出失败: " + err.Error()
	}
	command.Stderr = io.Discard
	if err := command.Start(); err != nil {
		return false, "启动 Codex app-server 失败: " + err.Error()
	}
	defer func() {
		_ = stdin.Close()
		if command.Process != nil {
			_ = command.Process.Kill()
		}
		_ = command.Wait()
	}()

	encoder := json.NewEncoder(stdin)
	if err := encoder.Encode(map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "initialize",
		"params": map[string]any{
			"clientInfo": map[string]string{"name": "shendu-doctor", "version": "0.1"},
		},
	}); err != nil {
		return false, "写入 Codex app-server initialize 请求失败: " + err.Error()
	}
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	if err := readJSONRPCResponse(scanner, 1); err != nil {
		return false, "Codex app-server 初始化失败: " + err.Error()
	}

	if err := encoder.Encode(map[string]any{
		"jsonrpc": "2.0",
		"method":  "initialized",
		"params":  map[string]any{},
	}); err != nil {
		return false, "通知 Codex app-server 初始化完成失败: " + err.Error()
	}
	if err := encoder.Encode(map[string]any{
		"jsonrpc": "2.0",
		"id":      2,
		"method":  "hooks/list",
		"params":  map[string]any{"cwds": []string{cwd}},
	}); err != nil {
		return false, "请求 Codex hook 清单失败: " + err.Error()
	}
	result, err := readJSONRPCResult(scanner, 2)
	if err != nil {
		return false, "读取 Codex hook 清单失败: " + err.Error()
	}
	var response codexHookListResponse
	if err := json.Unmarshal(result, &response); err != nil {
		return false, "解析 Codex hook 清单失败: " + err.Error()
	}
	return summarizeCodexHookTrust(response)
}

func readJSONRPCResponse(scanner *bufio.Scanner, id int) error {
	_, err := readJSONRPCResult(scanner, id)
	return err
}

func readJSONRPCResult(scanner *bufio.Scanner, id int) (json.RawMessage, error) {
	for scanner.Scan() {
		var envelope struct {
			ID     int             `json:"id"`
			Result json.RawMessage `json:"result"`
			Error  json.RawMessage `json:"error"`
		}
		if err := json.Unmarshal(scanner.Bytes(), &envelope); err != nil {
			continue
		}
		if envelope.ID != id {
			continue
		}
		if len(envelope.Error) > 0 && string(envelope.Error) != "null" {
			return nil, fmt.Errorf("JSON-RPC error: %s", strings.TrimSpace(string(envelope.Error)))
		}
		return envelope.Result, nil
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return nil, errors.New("app-server closed before returning a response")
}

func summarizeCodexHookTrust(response codexHookListResponse) (bool, string) {
	type trustFact struct {
		event  string
		status string
	}
	found := map[string]trustFact{}
	for _, entry := range response.Data {
		for _, hook := range entry.Hooks {
			if !strings.Contains(hook.Command, codexManagedMarker) {
				continue
			}
			found[hook.EventName] = trustFact{event: hook.EventName, status: hook.TrustStatus}
		}
	}
	want := map[string]bool{
		"sessionStart":     false,
		"userPromptSubmit": false,
		"stop":             false,
		"sessionEnd":       false,
	}
	for event := range want {
		fact, ok := found[event]
		if !ok {
			continue
		}
		if fact.status != "trusted" && fact.status != "managed" {
			return false, fmt.Sprintf("神都 hooks 已安装，但 %s 当前状态为 %s，需要在 Codex 中审查并批准", event, fact.status)
		}
		want[event] = true
	}
	for event, ready := range want {
		if !ready {
			return false, fmt.Sprintf("未发现可用的神都 %s hook；请先运行 shendu attach --auto 并新建 Codex 会话完成信任审批", event)
		}
	}
	return true, "Codex 已加载神都 4 个生命周期 hooks，且全部处于 trusted 状态"
}

func ensureJSONObject(document map[string]any, key string) (map[string]any, error) {
	value, found := document[key]
	if !found {
		object := map[string]any{}
		document[key] = object
		return object, nil
	}
	object, ok := value.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("Codex hooks config %s must be a JSON object", key)
	}
	return object, nil
}

func upsertCodexHook(hooks map[string]any, hookName string, desired map[string]any) (bool, error) {
	value, found := hooks[hookName]
	if !found {
		hooks[hookName] = []any{newCodexHookGroup(desired)}
		return true, nil
	}
	groups, ok := value.([]any)
	if !ok {
		return false, fmt.Errorf("Codex hooks config hooks.%s must be a JSON array", hookName)
	}

	var managed []*map[string]any
	for _, rawGroup := range groups {
		group, ok := rawGroup.(map[string]any)
		if !ok {
			return false, fmt.Errorf("Codex hooks config hooks.%s contains a non-object group", hookName)
		}
		rawHooks, found := group["hooks"]
		if !found {
			return false, fmt.Errorf("Codex hooks config hooks.%s group is missing hooks", hookName)
		}
		handlers, ok := rawHooks.([]any)
		if !ok {
			return false, fmt.Errorf("Codex hooks config hooks.%s group hooks must be a JSON array", hookName)
		}
		for _, rawHandler := range handlers {
			handler, ok := rawHandler.(map[string]any)
			if !ok {
				return false, fmt.Errorf("Codex hooks config hooks.%s contains a non-object handler", hookName)
			}
			if isManagedCodexHandler(handler) {
				handlerCopy := handler
				managed = append(managed, &handlerCopy)
			}
		}
	}
	if len(managed) == 1 && codexHandlerMatches(*managed[0], desired) {
		return false, nil
	}

	keptGroups := make([]any, 0, len(groups)+1)
	for _, rawGroup := range groups {
		group := rawGroup.(map[string]any)
		handlers := group["hooks"].([]any)
		keptHandlers := make([]any, 0, len(handlers))
		for _, rawHandler := range handlers {
			handler := rawHandler.(map[string]any)
			if isManagedCodexHandler(handler) {
				continue
			}
			keptHandlers = append(keptHandlers, handler)
		}
		if len(keptHandlers) == 0 && len(group) == 1 {
			continue
		}
		group["hooks"] = keptHandlers
		keptGroups = append(keptGroups, group)
	}
	hooks[hookName] = append(keptGroups, newCodexHookGroup(desired))
	return true, nil
}

func newCodexHookGroup(handler map[string]any) map[string]any {
	return map[string]any{"hooks": []any{handler}}
}

func isManagedCodexHandler(handler map[string]any) bool {
	for _, key := range []string{"command", "commandWindows"} {
		command, _ := handler[key].(string)
		if strings.Contains(command, codexManagedMarker) ||
			strings.Contains(command, "--managed-by 'shendu'") ||
			strings.Contains(command, "--managed-by \"shendu\"") {
			return true
		}
	}
	return false
}

func codexHandlerMatches(actual, desired map[string]any) bool {
	for _, key := range []string{"type", "command", "commandWindows", "timeout", "statusMessage"} {
		if fmt.Sprint(actual[key]) != fmt.Sprint(desired[key]) {
			return false
		}
	}
	return true
}
