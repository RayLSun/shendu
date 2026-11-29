package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/RayLSun/shendu/internal/api"
	"github.com/RayLSun/shendu/internal/domain"
	"github.com/RayLSun/shendu/internal/store"
	"github.com/RayLSun/shendu/internal/webui"
)

const defaultBaseURL = "http://127.0.0.1:8787"

type agentConfig struct {
	AgentID   string    `json:"agent_id"`
	Name      string    `json:"name"`
	Kind      string    `json:"kind"`
	BaseURL   string    `json:"base_url"`
	Token     string    `json:"token"`
	CreatedAt time.Time `json:"created_at"`
}

func Run(args []string) int {
	if len(args) == 0 || args[0] == "help" || args[0] == "--help" || args[0] == "-h" {
		printHelp()
		return 0
	}
	var err error
	switch args[0] {
	case "serve":
		err = runServe(args[1:])
	case "connect":
		err = runConnect(args[1:])
	case "task":
		err = runTask(args[1:])
	case "heartbeat":
		err = runHeartbeat(args[1:])
	case "checkpoint":
		err = runCheckpoint(args[1:])
	case "handoff":
		err = runHandoff(args[1:])
	case "workspace":
		err = runWorkspace(args[1:])
	case "version":
		fmt.Println("shendu 0.1.0-local")
	default:
		err = fmt.Errorf("unknown command %q (run `shendu help`)", args[0])
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return 1
	}
	return 0
}

func printHelp() {
	fmt.Print(`神都 CLI — 本地 Agent 持久任务城邦

用法:
  shendu serve [--addr 127.0.0.1:8787] [--db PATH] [--no-seed]
  shendu connect --agent codex --kind codex [--platform darwin] [--no-start]
  shendu task list --agent codex [--json]
  shendu task create --title TITLE [--agent codex] [--summary TEXT] [--subtasks "A,B"]
  shendu task context TASK_ID --agent codex [--json]
  shendu task claim TASK_ID --agent codex [--json]
  shendu task release TASK_ID --agent codex
  shendu task complete TASK_ID --agent codex
  shendu heartbeat TASK_ID --agent codex
  shendu checkpoint TASK_ID --agent codex --summary "..." [--next "..."] [--progress 50]
  shendu handoff TASK_ID --agent codex --goal "..." --status "..." [--next "..."]
  shendu workspace export [--output FILE]
  shendu workspace import FILE

Agent 凭证保存在本机配置目录，权限为 0600；不要把 token 粘进提示词或 shell 历史。
`)
}

func runServe(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	addr := fs.String("addr", "127.0.0.1:8787", "listen address (loopback only)")
	dbPath := fs.String("db", defaultDBPath(), "SQLite database path")
	noSeed := fs.Bool("no-seed", false, "do not seed the first city")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	if !isLoopbackListen(*addr) {
		return fmt.Errorf("local shendu-core may only listen on loopback, got %s", *addr)
	}
	if err := os.MkdirAll(filepath.Dir(*dbPath), 0o700); err != nil {
		return fmt.Errorf("create data directory: %w", err)
	}
	st, err := store.Open(*dbPath)
	if err != nil {
		return err
	}
	defer st.Close()
	ctx := context.Background()
	if err := st.Migrate(ctx); err != nil {
		return err
	}
	if _, err := st.EnsureWorkspace(ctx, "local-owner", "我的神都"); err != nil {
		return err
	}
	if !*noSeed {
		if err := st.Seed(ctx); err != nil {
			return err
		}
	}
	fsys, err := webui.FS()
	if err != nil {
		return err
	}
	handler := api.New(st, fsys, baseURLFor(*addr)).Handler()
	server := &http.Server{
		Addr:              *addr,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	fmt.Printf("神都已启动: http://%s\n", *addr)
	fmt.Println("只监听本机回环地址；Agent 只可通过本机 CLI/REST 接入。")
	return server.ListenAndServe()
}

func runConnect(args []string) error {
	fs := flag.NewFlagSet("connect", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	name := fs.String("agent", "codex", "agent name, e.g. codex/hermes/deepseek/workbuddy")
	kind := fs.String("kind", "generic", "agent kind")
	platform := fs.String("platform", currentPlatform(), "platform label")
	baseURL := fs.String("url", "", "神都 server URL (default: $SHENDU_URL or http://127.0.0.1:8787)")
	noStart := fs.Bool("no-start", false, "do not auto-start a local server")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	*baseURL = strings.TrimRight(*baseURL, "/")
	if *baseURL == "" {
		*baseURL = defaultBaseURLEnv()
	}
	if !*noStart {
		if err := ensureServer(*baseURL); err != nil {
			return err
		}
	}
	req := domain.AgentConnectRequest{Name: *name, Kind: *kind, Platform: *platform}
	var response domain.AgentConnectResponse
	if err := doJSON(http.MethodPost, *baseURL+"/api/v1/agents/connect", "", "", req, &response); err != nil {
		return err
	}
	config := agentConfig{
		AgentID:   response.Agent.ID,
		Name:      response.Agent.Name,
		Kind:      response.Agent.Kind,
		BaseURL:   response.BaseURL,
		Token:     response.Token,
		CreatedAt: time.Now().UTC(),
	}
	path, err := saveAgentConfig(config)
	if err != nil {
		return err
	}
	fmt.Printf("Agent %q 已接入神都。\n", config.Name)
	fmt.Printf("凭证: %s\n", path)
	fmt.Println("下一步：在 Agent 中使用下面提示词。")
	fmt.Println()
	fmt.Println(personalizeGuide(response.Guide))
	return nil
}

func personalizeGuide(guide string) string {
	exe, err := os.Executable()
	if err != nil || exe == "" {
		return guide
	}
	return strings.ReplaceAll(guide, "`shendu ", "`"+quotedExecutable(exe)+" ")
}

func quotedExecutable(path string) string {
	if !strings.ContainsAny(path, " \t\"'") {
		return path
	}
	if runtime.GOOS == "windows" {
		return `"` + strings.ReplaceAll(path, `"`, `""`) + `"`
	}
	return "'" + strings.ReplaceAll(path, "'", `'"'"'`) + "'"
}

func runTask(args []string) error {
	if len(args) == 0 {
		return errors.New("task requires a subcommand: list, create, context, claim, release, complete")
	}
	switch args[0] {
	case "list":
		return runTaskList(args[1:])
	case "create":
		return runTaskCreate(args[1:])
	case "context":
		return runTaskContext(args[1:])
	case "claim":
		return runTaskClaim(args[1:])
	case "release":
		return runTaskLifecycle(args[1:], "release")
	case "complete":
		return runTaskLifecycle(args[1:], "complete")
	default:
		return fmt.Errorf("unknown task subcommand %q", args[0])
	}
}

func runTaskList(args []string) error {
	fs := flag.NewFlagSet("task list", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	agent := fs.String("agent", "codex", "agent name")
	baseURL := fs.String("url", "", "override server URL")
	asJSON := fs.Bool("json", false, "print JSON")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	cfg, err := loadAgent(*agent, *baseURL)
	if err != nil {
		return err
	}
	var response struct {
		Tasks []domain.Task `json:"tasks"`
	}
	if err := doJSON(http.MethodGet, cfg.BaseURL+"/api/v1/tasks", cfg.Token, "", nil, &response); err != nil {
		return err
	}
	if *asJSON {
		return printJSON(response)
	}
	if len(response.Tasks) == 0 {
		fmt.Println("城中还没有任务大楼。")
		return nil
	}
	fmt.Printf("%-36s  %-9s  %5s  %s\n", "TASK ID", "STATUS", "PROGRESS", "TITLE")
	for _, task := range response.Tasks {
		fmt.Printf("%-36s  %-9s  %4d%%  %s\n", task.ID, task.Status, task.Progress, task.Title)
	}
	return nil
}

func runTaskCreate(args []string) error {
	fs := flag.NewFlagSet("task create", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	title := fs.String("title", "", "task title")
	summary := fs.String("summary", "", "short summary")
	brief := fs.String("brief", "", "task brief")
	criteria := fs.String("acceptance", "", "acceptance criteria")
	priority := fs.String("priority", "medium", "low/medium/high/critical")
	district := fs.String("district", "technology", "technology/research/content/private/storage")
	scale := fs.String("scale", "standard", "small/standard/large/landmark")
	subtasks := fs.String("subtasks", "", "comma-separated subtask titles")
	agent := fs.String("agent", "", "agent name; omit for local user")
	baseURL := fs.String("url", "", "override server URL")
	asJSON := fs.Bool("json", false, "print JSON")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	if strings.TrimSpace(*title) == "" {
		return errors.New("--title is required")
	}
	cfg := agentConfig{BaseURL: defaultBaseURL}
	if *baseURL != "" {
		cfg.BaseURL = strings.TrimRight(*baseURL, "/")
	}
	if *agent != "" {
		loaded, err := loadAgent(*agent, *baseURL)
		if err != nil {
			return err
		}
		cfg = loaded
	}
	req := domain.CreateTaskRequest{
		Title: *title, Summary: *summary, Brief: *brief, AcceptanceCriteria: *criteria,
		Priority: *priority, District: *district, Scale: *scale,
	}
	if *subtasks != "" {
		for _, item := range strings.Split(*subtasks, ",") {
			if item = strings.TrimSpace(item); item != "" {
				req.Subtasks = append(req.Subtasks, item)
			}
		}
	}
	var task domain.Task
	if err := doJSON(http.MethodPost, cfg.BaseURL+"/api/v1/tasks", cfg.Token, "", req, &task); err != nil {
		return err
	}
	if *asJSON {
		return printJSON(task)
	}
	fmt.Printf("已创建大楼: %s\nTask ID: %s\n", task.Title, task.ID)
	return nil
}

func runTaskContext(args []string) error {
	fs := flag.NewFlagSet("task context", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	agent := fs.String("agent", "codex", "agent name")
	baseURL := fs.String("url", "", "override server URL")
	asJSON := fs.Bool("json", false, "print JSON")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("usage: shendu task context TASK_ID --agent codex")
	}
	cfg, err := loadAgent(*agent, *baseURL)
	if err != nil {
		return err
	}
	var result domain.TaskContext
	if err := doJSON(http.MethodGet, cfg.BaseURL+"/api/v1/tasks/"+url.PathEscape(fs.Arg(0))+"/context", cfg.Token, "", nil, &result); err != nil {
		return err
	}
	if *asJSON {
		return printJSON(result)
	}
	fmt.Printf("%s\n状态: %s  进度: %d%%  楼层: %d\n\n", result.Task.Title, result.Task.Status, result.Task.Progress, len(result.Subtasks))
	if result.LatestHandoff != nil {
		fmt.Printf("最新交接: %s\n%s\n\n", result.LatestHandoff.Goal, result.LatestHandoff.StatusSummary)
		if len(result.LatestHandoff.NextActions) > 0 {
			fmt.Println("下一步:")
			for _, item := range result.LatestHandoff.NextActions {
				fmt.Println("-", item)
			}
			fmt.Println()
		}
	}
	fmt.Println("楼层:")
	for _, floor := range result.Subtasks {
		fmt.Printf("- [%s] %s\n", floor.Status, floor.Title)
	}
	return nil
}

func runTaskClaim(args []string) error {
	fs := flag.NewFlagSet("task claim", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	agent := fs.String("agent", "codex", "agent name")
	baseURL := fs.String("url", "", "override server URL")
	leaseSeconds := fs.Int("lease-seconds", 1800, "lease duration")
	asJSON := fs.Bool("json", false, "print JSON")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("usage: shendu task claim TASK_ID --agent codex")
	}
	cfg, err := loadAgent(*agent, *baseURL)
	if err != nil {
		return err
	}
	var result domain.ClaimResult
	body := map[string]int{"lease_seconds": *leaseSeconds}
	if err := doJSON(http.MethodPost, cfg.BaseURL+"/api/v1/tasks/"+url.PathEscape(fs.Arg(0))+"/claim", cfg.Token, newRequestID(), body, &result); err != nil {
		return err
	}
	if *asJSON {
		return printJSON(result)
	}
	fmt.Printf("已领取 %s\nExecution: %s\n租约到期: %s\n", result.Task.Title, result.Execution.ID, result.Lease.LeaseUntil.Format(time.RFC3339))
	return nil
}

func runTaskLifecycle(args []string, action string) error {
	fs := flag.NewFlagSet("task "+action, flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	agent := fs.String("agent", "codex", "agent name")
	baseURL := fs.String("url", "", "override server URL")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return fmt.Errorf("usage: shendu task %s TASK_ID --agent codex", action)
	}
	cfg, err := loadAgent(*agent, *baseURL)
	if err != nil {
		return err
	}
	var result map[string]bool
	if err := doJSON(http.MethodPost, cfg.BaseURL+"/api/v1/tasks/"+url.PathEscape(fs.Arg(0))+"/"+action, cfg.Token, newRequestID(), nil, &result); err != nil {
		return err
	}
	fmt.Printf("%s 完成。\n", action)
	return nil
}

func runHeartbeat(args []string) error {
	fs := flag.NewFlagSet("heartbeat", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	agent := fs.String("agent", "codex", "agent name")
	baseURL := fs.String("url", "", "override server URL")
	leaseSeconds := fs.Int("lease-seconds", 1800, "new lease duration")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("usage: shendu heartbeat TASK_ID --agent codex")
	}
	cfg, err := loadAgent(*agent, *baseURL)
	if err != nil {
		return err
	}
	var lease domain.Lease
	if err := doJSON(http.MethodPost, cfg.BaseURL+"/api/v1/tasks/"+url.PathEscape(fs.Arg(0))+"/heartbeat", cfg.Token, "", map[string]int{"lease_seconds": *leaseSeconds}, &lease); err != nil {
		return err
	}
	fmt.Printf("心跳已更新，租约到期: %s\n", lease.LeaseUntil.Format(time.RFC3339))
	return nil
}

func runCheckpoint(args []string) error {
	fs := flag.NewFlagSet("checkpoint", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	agent := fs.String("agent", "codex", "agent name")
	baseURL := fs.String("url", "", "override server URL")
	summary := fs.String("summary", "", "checkpoint summary")
	next := fs.String("next", "", "next action")
	status := fs.String("status", "", "optional task status")
	progress := fs.Int("progress", -1, "optional progress 0-100")
	asJSON := fs.Bool("json", false, "print JSON")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("usage: shendu checkpoint TASK_ID --agent codex --summary ...")
	}
	if strings.TrimSpace(*summary) == "" {
		return errors.New("--summary is required")
	}
	cfg, err := loadAgent(*agent, *baseURL)
	if err != nil {
		return err
	}
	req := domain.CheckpointRequest{Summary: *summary, Next: *next, Status: *status}
	if *progress >= 0 {
		req.Progress = progress
	}
	var event domain.Event
	if err := doJSON(http.MethodPost, cfg.BaseURL+"/api/v1/tasks/"+url.PathEscape(fs.Arg(0))+"/checkpoints", cfg.Token, newRequestID(), req, &event); err != nil {
		return err
	}
	if *asJSON {
		return printJSON(event)
	}
	fmt.Printf("检查点已写入: %s\n", event.ID)
	return nil
}

func runHandoff(args []string) error {
	fs := flag.NewFlagSet("handoff", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	agent := fs.String("agent", "codex", "agent name")
	baseURL := fs.String("url", "", "override server URL")
	goal := fs.String("goal", "", "handoff goal")
	status := fs.String("status", "", "current status summary")
	completed := fs.String("completed", "", "comma-separated completed items")
	inProgress := fs.String("in-progress", "", "comma-separated in-progress items")
	blockers := fs.String("blockers", "", "comma-separated blockers")
	next := fs.String("next", "", "comma-separated next actions")
	files := fs.String("files", "", "comma-separated important files")
	risks := fs.String("risks", "", "comma-separated risks")
	noRelease := fs.Bool("no-release", false, "keep the lease after creating the handoff")
	asJSON := fs.Bool("json", false, "print JSON")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("usage: shendu handoff TASK_ID --agent codex --goal ... --status ...")
	}
	if strings.TrimSpace(*goal) == "" || strings.TrimSpace(*status) == "" {
		return errors.New("--goal and --status are required")
	}
	cfg, err := loadAgent(*agent, *baseURL)
	if err != nil {
		return err
	}
	release := !*noRelease
	req := domain.HandoffRequest{
		Goal: *goal, StatusSummary: *status,
		Completed: splitCSV(*completed), InProgress: splitCSV(*inProgress),
		Blockers: splitCSV(*blockers), NextActions: splitCSV(*next),
		ImportantFiles: splitCSV(*files), Risks: splitCSV(*risks), Release: &release,
	}
	var handoff domain.Handoff
	if err := doJSON(http.MethodPost, cfg.BaseURL+"/api/v1/tasks/"+url.PathEscape(fs.Arg(0))+"/handoffs", cfg.Token, newRequestID(), req, &handoff); err != nil {
		return err
	}
	if *asJSON {
		return printJSON(handoff)
	}
	fmt.Printf("交接包已创建: %s\n", handoff.ID)
	return nil
}

func runWorkspace(args []string) error {
	if len(args) == 0 {
		return errors.New("workspace requires export or import")
	}
	switch args[0] {
	case "export":
		fs := flag.NewFlagSet("workspace export", flag.ContinueOnError)
		fs.SetOutput(os.Stderr)
		output := fs.String("output", "-", "output file, or - for stdout")
		server := fs.String("url", defaultBaseURL, "server URL")
		if err := parseFlags(fs, args[1:]); err != nil {
			return err
		}
		data, err := doRaw(http.MethodGet, strings.TrimRight(*server, "/")+"/api/v1/workspace/export", "", "")
		if err != nil {
			return err
		}
		if *output == "-" {
			_, err = os.Stdout.Write(data)
			return err
		}
		return os.WriteFile(*output, data, 0o600)
	case "import":
		fs := flag.NewFlagSet("workspace import", flag.ContinueOnError)
		fs.SetOutput(os.Stderr)
		server := fs.String("url", defaultBaseURL, "server URL")
		if err := parseFlags(fs, args[1:]); err != nil {
			return err
		}
		if fs.NArg() != 1 {
			return errors.New("usage: shendu workspace import FILE")
		}
		data, err := os.ReadFile(fs.Arg(0))
		if err != nil {
			return err
		}
		var pkg domain.ExportPackage
		if err := json.Unmarshal(data, &pkg); err != nil {
			return fmt.Errorf("parse export: %w", err)
		}
		var result map[string]bool
		if err := doJSON(http.MethodPost, strings.TrimRight(*server, "/")+"/api/v1/workspace/import", "", "", pkg, &result); err != nil {
			return err
		}
		fmt.Println("Workspace 已导入。")
		return nil
	default:
		return fmt.Errorf("unknown workspace subcommand %q", args[0])
	}
}

func ensureServer(baseURL string) error {
	if healthOK(baseURL) {
		return nil
	}
	parsed, err := url.Parse(baseURL)
	if err != nil {
		return fmt.Errorf("parse 神都 server URL: %w", err)
	}
	if parsed.Scheme != "http" || parsed.Host == "" {
		return fmt.Errorf("local server URL must use http and include a host: %s", baseURL)
	}
	if !isLoopbackListen(parsed.Host) {
		return fmt.Errorf("cannot auto-start a non-loopback 神都 server: %s", baseURL)
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(configDir(), 0o700); err != nil {
		return fmt.Errorf("create config directory: %w", err)
	}
	logFile, err := os.OpenFile(filepath.Join(configDir(), "shendu.log"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer logFile.Close()
	cmd := exec.Command(exe, "serve", "--addr", parsed.Host, "--db", defaultDBPath())
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start local shendu server: %w", err)
	}
	_ = cmd.Process.Release()
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		if healthOK(baseURL) {
			return nil
		}
		time.Sleep(150 * time.Millisecond)
	}
	return fmt.Errorf("local shendu server did not become ready; see %s", filepath.Join(configDir(), "shendu.log"))
}

func healthOK(baseURL string) bool {
	client := &http.Client{Timeout: 400 * time.Millisecond}
	response, err := client.Get(strings.TrimRight(baseURL, "/") + "/healthz")
	if err != nil {
		return false
	}
	defer response.Body.Close()
	return response.StatusCode == http.StatusOK
}

func doJSON(method, endpoint, token, idempotencyKey string, body any, result any) error {
	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(encoded)
	}
	request, err := http.NewRequest(method, endpoint, reader)
	if err != nil {
		return err
	}
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	if idempotencyKey != "" {
		request.Header.Set("Idempotency-Key", idempotencyKey)
	}
	client := &http.Client{Timeout: 30 * time.Second}
	response, err := client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, 16<<20))
	if err != nil {
		return err
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return fmt.Errorf("神都返回 %s: %s", response.Status, strings.TrimSpace(string(data)))
	}
	if result != nil && len(data) > 0 {
		if err := json.Unmarshal(data, result); err != nil {
			return fmt.Errorf("parse response: %w", err)
		}
	}
	return nil
}

func doRaw(method, endpoint, token, idempotencyKey string) ([]byte, error) {
	request, err := http.NewRequest(method, endpoint, nil)
	if err != nil {
		return nil, err
	}
	if token != "" {
		request.Header.Set("Authorization", "Bearer "+token)
	}
	if idempotencyKey != "" {
		request.Header.Set("Idempotency-Key", idempotencyKey)
	}
	response, err := (&http.Client{Timeout: 30 * time.Second}).Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, 32<<20))
	if err != nil {
		return nil, err
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, fmt.Errorf("神都返回 %s: %s", response.Status, strings.TrimSpace(string(data)))
	}
	return data, nil
}

func loadAgent(name, overrideURL string) (agentConfig, error) {
	if token := os.Getenv("SHENDU_TOKEN"); token != "" {
		baseURL := os.Getenv("SHENDU_URL")
		if overrideURL != "" {
			baseURL = overrideURL
		}
		if baseURL == "" {
			baseURL = defaultBaseURL
		}
		return agentConfig{Name: name, BaseURL: strings.TrimRight(baseURL, "/"), Token: token}, nil
	}
	path := agentConfigPath(name)
	data, err := os.ReadFile(path)
	if err != nil {
		return agentConfig{}, fmt.Errorf("agent %q is not connected; run `shendu connect --agent %s`: %w", name, name, err)
	}
	var cfg agentConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		return agentConfig{}, err
	}
	if overrideURL != "" {
		cfg.BaseURL = strings.TrimRight(overrideURL, "/")
	} else if envURL := os.Getenv("SHENDU_URL"); envURL != "" {
		cfg.BaseURL = strings.TrimRight(envURL, "/")
	}
	return cfg, nil
}

func saveAgentConfig(cfg agentConfig) (string, error) {
	path := agentConfigPath(cfg.Name)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", err
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return "", err
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return "", err
	}
	_ = os.Chmod(path, 0o600)
	return path, nil
}

func agentConfigPath(name string) string {
	return filepath.Join(configDir(), "agents", safeName(name)+".json")
}

func configDir() string {
	if value := os.Getenv("SHENDU_CONFIG_DIR"); value != "" {
		return value
	}
	base, err := os.UserConfigDir()
	if err != nil {
		base = "."
	}
	return filepath.Join(base, "shendu")
}

func defaultDBPath() string {
	if value := os.Getenv("SHENDU_DB"); value != "" {
		return value
	}
	base, err := os.UserConfigDir()
	if err != nil {
		base = "."
	}
	return filepath.Join(base, "shendu", "shendu.db")
}

func defaultBaseURLEnv() string {
	if value := os.Getenv("SHENDU_URL"); value != "" {
		return strings.TrimRight(value, "/")
	}
	return defaultBaseURL
}

func baseURLFor(addr string) string {
	host, port, err := netSplitHostPort(addr)
	if err != nil {
		return "http://" + addr
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	return "http://" + host + ":" + port
}

func netSplitHostPort(addr string) (string, string, error) {
	last := strings.LastIndex(addr, ":")
	if last < 0 {
		return "", "", errors.New("missing port")
	}
	host := strings.Trim(addr[:last], "[]")
	port := addr[last+1:]
	return host, port, nil
}

func isLoopbackListen(addr string) bool {
	host, _, err := netSplitHostPort(addr)
	if err != nil {
		host = addr
	}
	host = strings.Trim(host, "[]")
	if host == "" || host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func currentPlatform() string {
	switch os.Getenv("OS") {
	case "Windows_NT":
		return "windows"
	}
	if strings.Contains(strings.ToLower(os.Getenv("OSTYPE")), "darwin") {
		return "macos"
	}
	if strings.Contains(strings.ToLower(os.Getenv("OSTYPE")), "linux") {
		return "linux"
	}
	return "unknown"
}

// parseFlags allows the natural CLI form where options can appear before or
// after positional arguments, for example `task context <id> --agent codex`.
// The standard flag package stops parsing at the first positional argument.
func parseFlags(fs *flag.FlagSet, args []string) error {
	return fs.Parse(normalizeFlagArgs(fs, args))
}

func normalizeFlagArgs(fs *flag.FlagSet, args []string) []string {
	flags := make([]string, 0, len(args))
	positionals := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			positionals = append(positionals, args[i+1:]...)
			break
		}
		if !strings.HasPrefix(arg, "-") || arg == "-" {
			positionals = append(positionals, arg)
			continue
		}

		flags = append(flags, arg)
		name := strings.TrimLeft(arg, "-")
		if index := strings.IndexByte(name, '='); index >= 0 {
			continue
		}
		defined := fs.Lookup(name)
		if defined == nil {
			continue
		}
		isBool := false
		if value, ok := defined.Value.(interface{ IsBoolFlag() bool }); ok {
			isBool = value.IsBoolFlag()
		}
		if !isBool && i+1 < len(args) {
			flags = append(flags, args[i+1])
			i++
		}
	}
	return append(flags, positionals...)
}

func splitCSV(value string) []string {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	items := strings.Split(value, ",")
	result := make([]string, 0, len(items))
	for _, item := range items {
		if item = strings.TrimSpace(item); item != "" {
			result = append(result, item)
		}
	}
	return result
}

func safeName(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return "agent"
	}
	var b strings.Builder
	for _, r := range value {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	return b.String()
}

func newRequestID() string {
	return fmt.Sprintf("cli-%d", time.Now().UnixNano())
}

func printJSON(value any) error {
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetIndent("", "  ")
	return encoder.Encode(value)
}
