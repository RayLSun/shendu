// Package mcp exposes Shendu as a stdio Model Context Protocol server.
package mcp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"

	"github.com/RayLSun/shendu/pkg/client"
	"github.com/RayLSun/shendu/pkg/model"
	"reflect"
)

const protocolVersion = "2024-11-05"

type Server struct {
	Client  *client.Client
	Version string
	// OnInitialize runs once when a host completes the MCP handshake. It is
	// the only proof that a real host spawned this server, so callers use it
	// to record that MCP registration actually works end to end.
	OnInitialize func()

	initializeOnce sync.Once
}

func New(apiClient *client.Client, version string) *Server {
	return &Server{Client: apiClient, Version: version}
}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcResponse struct {
	JSONRPC string    `json:"jsonrpc"`
	ID      any       `json:"id,omitempty"`
	Result  any       `json:"result,omitempty"`
	Error   *rpcError `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

// Serve runs the newline-delimited JSON-RPC transport used by stdio MCP
// clients. Nothing except protocol messages is ever written to stdout.
func (s *Server) Serve(ctx context.Context, input io.Reader, output io.Writer) error {
	if s == nil || s.Client == nil {
		return errors.New("mcp server requires an API client")
	}
	scanner := bufio.NewScanner(input)
	scanner.Buffer(make([]byte, 64<<10), 8<<20)
	encoder := json.NewEncoder(output)
	for scanner.Scan() {
		if err := ctx.Err(); err != nil {
			return err
		}
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var request rpcRequest
		if err := json.Unmarshal([]byte(line), &request); err != nil {
			if err := encoder.Encode(rpcResponse{JSONRPC: "2.0", Error: &rpcError{Code: -32700, Message: "parse error", Data: err.Error()}}); err != nil {
				return err
			}
			continue
		}
		response, respond := s.dispatch(ctx, request)
		if respond {
			if err := encoder.Encode(response); err != nil {
				return err
			}
		}
	}
	return scanner.Err()
}

func (s *Server) dispatch(ctx context.Context, request rpcRequest) (rpcResponse, bool) {
	response := rpcResponse{JSONRPC: "2.0", ID: rawID(request.ID)}
	respond := len(request.ID) > 0 && string(request.ID) != "null"
	if request.JSONRPC != "2.0" {
		response.Error = &rpcError{Code: -32600, Message: "invalid request: jsonrpc must be 2.0"}
		return response, respond
	}
	switch request.Method {
	case "initialize":
		s.initializeOnce.Do(func() {
			if s.OnInitialize != nil {
				s.OnInitialize()
			}
		})
		response.Result = map[string]any{
			"protocolVersion": protocolVersion,
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]string{"name": "shendu", "version": s.Version},
		}
	case "notifications/initialized", "notifications/cancelled":
		return rpcResponse{}, false
	case "ping":
		response.Result = map[string]any{}
	case "tools/list":
		response.Result = map[string]any{"tools": toolDefinitions()}
	case "tools/call":
		result, err := s.callTool(ctx, request.Params)
		if err != nil {
			response.Result = toolErrorResult(err)
		} else {
			response.Result = toolSuccessResult(result)
		}
	default:
		response.Error = &rpcError{Code: -32601, Message: "method not found", Data: request.Method}
	}
	return response, respond
}

func (s *Server) callTool(ctx context.Context, raw json.RawMessage) (any, error) {
	var params struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := json.Unmarshal(raw, &params); err != nil {
		return nil, fmt.Errorf("invalid tools/call params: %w", err)
	}
	switch params.Name {
	case "agent_event":
		var event model.AgentEvent
		if err := decodeArgs(params.Arguments, &event); err != nil {
			return nil, err
		}
		return s.Client.SendAgentEvent(ctx, event)
	case "task_list":
		tasks, err := s.Client.ListTasks(ctx)
		// MCP requires structuredContent to be an object; several clients
		// reject a bare array.
		return map[string]any{"tasks": tasks}, err
	case "task_context":
		var args struct {
			TaskID string `json:"task_id"`
		}
		if err := decodeArgs(params.Arguments, &args); err != nil {
			return nil, err
		}
		return s.Client.GetTaskContext(ctx, args.TaskID)
	case "task_create":
		var args struct {
			Title              string   `json:"title"`
			Summary            string   `json:"summary"`
			Brief              string   `json:"brief"`
			AcceptanceCriteria string   `json:"acceptance_criteria"`
			Priority           string   `json:"priority"`
			District           string   `json:"district"`
			Scale              string   `json:"scale"`
			Subtasks           []string `json:"subtasks"`
			Dependencies       []string `json:"dependencies"`
		}
		if err := decodeArgs(params.Arguments, &args); err != nil {
			return nil, err
		}
		return s.Client.CreateTask(ctx, model.CreateTaskRequest{
			Title: args.Title, Summary: args.Summary, Brief: args.Brief,
			AcceptanceCriteria: args.AcceptanceCriteria, Priority: args.Priority,
			District: args.District, Scale: args.Scale, Subtasks: args.Subtasks,
			Dependencies: args.Dependencies,
		})
	case "task_claim":
		var args struct {
			TaskID       string `json:"task_id"`
			LeaseSeconds int    `json:"lease_seconds"`
		}
		if err := decodeArgs(params.Arguments, &args); err != nil {
			return nil, err
		}
		if args.LeaseSeconds <= 0 {
			args.LeaseSeconds = 1800
		}
		return s.Client.ClaimTask(ctx, args.TaskID, args.LeaseSeconds)
	case "task_checkpoint":
		var args struct {
			TaskID    string         `json:"task_id"`
			Summary   string         `json:"summary"`
			Next      string         `json:"next"`
			Status    string         `json:"status"`
			Progress  *int           `json:"progress"`
			Artifacts []string       `json:"artifacts"`
			Metadata  map[string]any `json:"metadata"`
		}
		if err := decodeArgs(params.Arguments, &args); err != nil {
			return nil, err
		}
		return s.Client.Checkpoint(ctx, args.TaskID, model.CheckpointRequest{
			Summary: args.Summary, Next: args.Next, Status: args.Status,
			Progress: args.Progress, Artifacts: args.Artifacts, Metadata: args.Metadata,
		})
	case "task_handoff":
		var args struct {
			TaskID         string   `json:"task_id"`
			Goal           string   `json:"goal"`
			StatusSummary  string   `json:"status_summary"`
			Completed      []string `json:"completed"`
			InProgress     []string `json:"in_progress"`
			Blockers       []string `json:"blockers"`
			FailedAttempts []string `json:"failed_attempts"`
			NextActions    []string `json:"next_actions"`
			ImportantFiles []string `json:"important_files"`
			Risks          []string `json:"risks"`
			Release        *bool    `json:"release"`
		}
		if err := decodeArgs(params.Arguments, &args); err != nil {
			return nil, err
		}
		return s.Client.CreateHandoff(ctx, args.TaskID, model.HandoffRequest{
			Goal: args.Goal, StatusSummary: args.StatusSummary, Completed: args.Completed,
			InProgress: args.InProgress, Blockers: args.Blockers,
			FailedAttempts: args.FailedAttempts, NextActions: args.NextActions,
			ImportantFiles: args.ImportantFiles, Risks: args.Risks, Release: args.Release,
		})
	case "task_complete":
		var args struct {
			TaskID string `json:"task_id"`
		}
		if err := decodeArgs(params.Arguments, &args); err != nil {
			return nil, err
		}
		if err := s.Client.CompleteTask(ctx, args.TaskID); err != nil {
			return nil, err
		}
		return map[string]bool{"ok": true}, nil
	case "subtask_create":
		var args struct {
			TaskID      string `json:"task_id"`
			Title       string `json:"title"`
			Description string `json:"description"`
			Status      string `json:"status"`
			Order       *int   `json:"order"`
		}
		if err := decodeArgs(params.Arguments, &args); err != nil {
			return nil, err
		}
		return s.Client.CreateSubtask(ctx, args.TaskID, model.CreateSubtaskRequest{
			Title: args.Title, Description: args.Description, Status: args.Status, Order: args.Order,
		})
	case "subtask_update":
		var args struct {
			TaskID      string  `json:"task_id"`
			SubtaskID   string  `json:"subtask_id"`
			Title       *string `json:"title"`
			Description *string `json:"description"`
			Status      *string `json:"status"`
			Order       *int    `json:"order"`
		}
		if err := decodeArgs(params.Arguments, &args); err != nil {
			return nil, err
		}
		return s.Client.UpdateSubtask(ctx, args.TaskID, args.SubtaskID, model.UpdateSubtaskRequest{
			Title: args.Title, Description: args.Description, Status: args.Status, Order: args.Order,
		})
	case "decision_record":
		var args struct {
			TaskID    string `json:"task_id"`
			Title     string `json:"title"`
			Context   string `json:"context"`
			Decision  string `json:"decision"`
			Rationale string `json:"rationale"`
		}
		if err := decodeArgs(params.Arguments, &args); err != nil {
			return nil, err
		}
		return s.Client.CreateDecision(ctx, args.TaskID, model.CreateDecisionRequest{
			Title: args.Title, Context: args.Context, Decision: args.Decision, Rationale: args.Rationale,
		})
	case "artifact_register":
		var args struct {
			TaskID      string         `json:"task_id"`
			Kind        string         `json:"kind"`
			Title       string         `json:"title"`
			URI         string         `json:"uri"`
			ExecutionID *string        `json:"execution_id"`
			Metadata    map[string]any `json:"metadata"`
		}
		if err := decodeArgs(params.Arguments, &args); err != nil {
			return nil, err
		}
		artifact, event, err := s.Client.RegisterArtifact(ctx, args.TaskID, model.CreateArtifactRequest{
			Kind: args.Kind, Title: args.Title, URI: args.URI,
			ExecutionID: args.ExecutionID, Metadata: args.Metadata,
		})
		if err != nil {
			return nil, err
		}
		return map[string]any{"artifact": artifact, "event": event}, nil
	case "transcript_import":
		var args struct {
			TaskID            string `json:"task_id"`
			Format            string `json:"format"`
			Source            string `json:"source"`
			Title             string `json:"title"`
			SessionExternalID string `json:"session_external_id"`
			Content           string `json:"content"`
		}
		if err := decodeArgs(params.Arguments, &args); err != nil {
			return nil, err
		}
		return s.Client.ImportTranscript(ctx, args.TaskID, model.ImportTranscriptRequest{
			Format: args.Format, Source: args.Source, Title: args.Title,
			SessionExternalID: args.SessionExternalID, Content: args.Content,
		})
	case "attachment_upload":
		var args struct {
			TaskID        string `json:"task_id"`
			Title         string `json:"title"`
			Filename      string `json:"filename"`
			ContentType   string `json:"content_type"`
			ContentBase64 string `json:"content_base64"`
		}
		if err := decodeArgs(params.Arguments, &args); err != nil {
			return nil, err
		}
		data, err := base64.StdEncoding.DecodeString(args.ContentBase64)
		if err != nil {
			return nil, fmt.Errorf("content_base64 is invalid: %w", err)
		}
		artifact, event, err := s.Client.UploadAttachment(ctx, args.TaskID, args.Title, args.Filename, args.ContentType, bytes.NewReader(data))
		if err != nil {
			return nil, err
		}
		return map[string]any{"artifact": artifact, "event": event}, nil
	default:
		return nil, fmt.Errorf("unknown tool %q", params.Name)
	}
}

func decodeArgs(raw json.RawMessage, target any) error {
	if len(raw) == 0 || string(raw) == "null" {
		raw = []byte("{}")
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return fmt.Errorf("invalid tool arguments: %w", err)
	}
	return nil
}

func toolSuccessResult(value any) map[string]any {
	data, _ := json.MarshalIndent(value, "", "  ")
	structured := value
	// structuredContent must be a JSON object per the MCP spec; wrap any
	// bare list so a new tool cannot reintroduce the task_list bug.
	switch reflect.ValueOf(value).Kind() {
	case reflect.Slice, reflect.Array:
		structured = map[string]any{"items": value}
	}
	return map[string]any{
		"content":           []map[string]string{{"type": "text", "text": string(data)}},
		"structuredContent": structured,
	}
}

func toolErrorResult(err error) map[string]any {
	return map[string]any{
		"content": []map[string]string{{"type": "text", "text": err.Error()}},
		"isError": true,
	}
}

func rawID(raw json.RawMessage) any {
	if len(raw) == 0 {
		return nil
	}
	var id any
	if err := json.Unmarshal(raw, &id); err != nil {
		return string(raw)
	}
	return id
}

func toolDefinitions() []map[string]any {
	return []map[string]any{
		tool("agent_event", "写入与 Agent 无关的标准生命周期事件；session.started 不建楼，首次实质事件才创建或复用建筑", objectSchema(map[string]any{
			"schema_version":  enumProperty("事件 schema 版本，默认 1.0", "1", "1.0"),
			"event_id":        stringProperty("事件 UUID；重放时可复用"),
			"idempotency_key": stringProperty("稳定幂等键；同一事件重放必须保持一致"),
			"event_type":      enumProperty("事件类型", model.AgentEventSessionStarted, model.AgentEventTurnStarted, model.AgentEventTurnCompleted, model.AgentEventSessionEnded, model.AgentEventCheckpoint, model.AgentEventSubtaskCreated, model.AgentEventSubtaskUpdated, model.AgentEventDecisionRecorded, model.AgentEventArtifactRegistered, model.AgentEventHandoffCreated),
			"occurred_at":     stringProperty("RFC3339 时间"),
			"source": objectSchema(map[string]any{
				"adapter":       stringProperty("Adapter 名称"),
				"agent":         stringProperty("Agent 名称"),
				"agent_version": stringProperty("Agent 版本"),
				"host_id":       stringProperty("主机标识"),
				"platform":      stringProperty("操作系统"),
				"capabilities":  arrayProperty("能力列表"),
			}),
			"workspace": objectSchema(map[string]any{
				"cwd":           stringProperty("当前工作目录"),
				"project_root":  stringProperty("项目根目录"),
				"project_key":   stringProperty("稳定项目锚点，如 git:github.com/owner/repo"),
				"project_title": stringProperty("项目显示名称"),
			}),
			"session": objectSchema(map[string]any{
				"external_session_id": stringProperty("Agent 宿主的会话 ID"),
				"external_turn_id":    stringProperty("Agent 宿主的回合 ID"),
			}, "external_session_id"),
			"payload": map[string]any{"type": "object", "description": "标准事件载荷", "additionalProperties": true},
		}, "event_type", "session")),
		tool("task_list", "列出神都任务大楼", objectSchema(map[string]any{})),
		tool("task_context", "读取任务、楼层、决策、产物、执行和交接上下文", objectSchema(map[string]any{
			"task_id": stringProperty("任务 ID"),
		}, "task_id")),
		tool("task_create", "创建任务大楼", objectSchema(map[string]any{
			"title":               stringProperty("任务标题"),
			"summary":             stringProperty("任务摘要"),
			"brief":               stringProperty("任务说明"),
			"acceptance_criteria": stringProperty("验收标准"),
			"priority":            enumProperty("优先级", "low", "medium", "high", "critical"),
			"district":            enumProperty("城区", "technology", "research", "content", "private", "storage"),
			"scale":               enumProperty("建筑规模", "small", "standard", "large", "landmark"),
			"subtasks":            arrayProperty("初始楼层标题"),
			"dependencies":        arrayProperty("依赖的任务 ID"),
		}, "title")),
		tool("task_claim", "领取任务施工权", objectSchema(map[string]any{
			"task_id":       stringProperty("任务 ID"),
			"lease_seconds": map[string]any{"type": "integer", "description": "租约秒数"},
		}, "task_id")),
		tool("task_checkpoint", "主动写入进度检查点", objectSchema(map[string]any{
			"task_id":   stringProperty("任务 ID"),
			"summary":   stringProperty("已完成内容"),
			"next":      stringProperty("下一步"),
			"status":    stringProperty("任务状态"),
			"progress":  map[string]any{"type": "integer", "minimum": 0, "maximum": 100},
			"artifacts": arrayProperty("关联产物"),
			"metadata":  map[string]any{"type": "object", "additionalProperties": true},
		}, "task_id", "summary")),
		tool("task_handoff", "创建可供下一位 Agent 无缝继续的交接包", objectSchema(map[string]any{
			"task_id":         stringProperty("任务 ID"),
			"goal":            stringProperty("任务目标"),
			"status_summary":  stringProperty("当前状态"),
			"completed":       arrayProperty("已完成事项"),
			"in_progress":     arrayProperty("进行中事项"),
			"blockers":        arrayProperty("阻塞项"),
			"failed_attempts": arrayProperty("失败尝试"),
			"next_actions":    arrayProperty("下一步操作"),
			"important_files": arrayProperty("重要文件"),
			"risks":           arrayProperty("风险"),
			"release":         map[string]any{"type": "boolean", "description": "是否同时释放租约"},
		}, "task_id", "goal", "status_summary")),
		tool("task_complete", "标记任务竣工", objectSchema(map[string]any{
			"task_id": stringProperty("任务 ID"),
		}, "task_id")),
		tool("subtask_create", "新建楼层", objectSchema(map[string]any{
			"task_id":     stringProperty("任务 ID"),
			"title":       stringProperty("楼层标题"),
			"description": stringProperty("楼层说明"),
			"status":      stringProperty("状态"),
			"order":       map[string]any{"type": "integer"},
		}, "task_id", "title")),
		tool("subtask_update", "更新楼层", objectSchema(map[string]any{
			"task_id":     stringProperty("任务 ID"),
			"subtask_id":  stringProperty("楼层 ID"),
			"title":       stringProperty("楼层标题"),
			"description": stringProperty("楼层说明"),
			"status":      stringProperty("状态"),
			"order":       map[string]any{"type": "integer"},
		}, "task_id", "subtask_id")),
		tool("decision_record", "记录影响后续施工的关键决策", objectSchema(map[string]any{
			"task_id":   stringProperty("任务 ID"),
			"title":     stringProperty("决策标题"),
			"context":   stringProperty("背景"),
			"decision":  stringProperty("决策内容"),
			"rationale": stringProperty("理由"),
		}, "task_id", "title", "decision")),
		tool("artifact_register", "登记外部产物 URI", objectSchema(map[string]any{
			"task_id":      stringProperty("任务 ID"),
			"kind":         stringProperty("产物类型"),
			"title":        stringProperty("产物标题"),
			"uri":          stringProperty("产物 URI"),
			"execution_id": stringProperty("关联执行 ID"),
			"metadata":     map[string]any{"type": "object", "additionalProperties": true},
		}, "task_id", "kind", "title", "uri")),
		tool("transcript_import", "显式导入 JSON/JSONL 会话转录，不自动抓取会话", objectSchema(map[string]any{
			"task_id":             stringProperty("任务 ID"),
			"format":              enumProperty("转录格式", "json", "jsonl"),
			"source":              stringProperty("来源 Agent/工具"),
			"title":               stringProperty("标题"),
			"session_external_id": stringProperty("外部会话 ID"),
			"content":             stringProperty("完整 JSON/JSONL 内容"),
		}, "task_id", "source", "content")),
		tool("attachment_upload", "上传小于 32 MiB 的附件", objectSchema(map[string]any{
			"task_id":        stringProperty("任务 ID"),
			"title":          stringProperty("附件标题"),
			"filename":       stringProperty("原始文件名"),
			"content_type":   stringProperty("MIME 类型"),
			"content_base64": stringProperty("Base64 编码的文件内容"),
		}, "task_id", "filename", "content_base64")),
	}
}

func tool(name, description string, schema map[string]any) map[string]any {
	return map[string]any{"name": name, "description": description, "inputSchema": schema}
}

func objectSchema(properties map[string]any, required ...string) map[string]any {
	schema := map[string]any{"type": "object", "properties": properties, "additionalProperties": false}
	if len(required) > 0 {
		schema["required"] = required
	}
	return schema
}

func stringProperty(description string) map[string]any {
	return map[string]any{"type": "string", "description": description}
}

func enumProperty(description string, values ...string) map[string]any {
	return map[string]any{"type": "string", "description": description, "enum": values}
}

func arrayProperty(description string) map[string]any {
	return map[string]any{"type": "array", "description": description, "items": map[string]any{"type": "string"}}
}
