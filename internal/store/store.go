package store

import (
	"context"
	"database/sql"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/RayLSun/shendu/internal/domain"
	_ "modernc.org/sqlite"
)

var (
	ErrNotFound      = errors.New("not found")
	ErrConflict      = errors.New("conflict")
	ErrUnauthorized  = errors.New("unauthorized")
	ErrLeaseRequired = errors.New("active lease required")
)

//go:embed schema.sql
var schemaFS embed.FS

type Store struct {
	db          *sql.DB
	path        string
	workspaceID string
	ownerID     string
}

func Open(path string) (*Store, error) {
	if path != ":memory:" {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return nil, fmt.Errorf("create data directory: %w", err)
		}
	}

	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	// A local single-user process is intentionally serialized at the database
	// connection level. This removes SQLITE_BUSY edge cases while the API handles
	// logical concurrency through task leases and versions.
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)

	if err := db.Ping(); err != nil {
		db.Close()
		return nil, fmt.Errorf("ping sqlite: %w", err)
	}
	for _, pragma := range []string{
		"PRAGMA foreign_keys = ON",
		"PRAGMA busy_timeout = 5000",
		"PRAGMA journal_mode = WAL",
	} {
		if _, err := db.Exec(pragma); err != nil {
			db.Close()
			return nil, fmt.Errorf("%s: %w", pragma, err)
		}
	}
	if path != ":memory:" {
		_ = os.Chmod(path, 0o600)
	}
	return &Store{db: db, path: path}, nil
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) DB() *sql.DB { return s.db }

func (s *Store) Path() string { return s.path }

func (s *Store) DataDir() string {
	if s.path == "" || s.path == ":memory:" {
		return ""
	}
	return filepath.Dir(s.path)
}

func (s *Store) WorkspaceID() string { return s.workspaceID }
func (s *Store) OwnerID() string     { return s.ownerID }

func (s *Store) Migrate(ctx context.Context) error {
	if err := s.migrateAgentSessionHost(ctx); err != nil {
		return err
	}
	schema, err := schemaFS.ReadFile("schema.sql")
	if err != nil {
		return fmt.Errorf("read schema: %w", err)
	}
	if _, err := s.db.ExecContext(ctx, string(schema)); err != nil {
		return fmt.Errorf("migrate schema: %w", err)
	}
	return nil
}

func (s *Store) EnsureWorkspace(ctx context.Context, ownerID, name string) (domain.Workspace, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, owner_id, kind, name, description, created_at, updated_at
		FROM workspaces
		ORDER BY created_at ASC
		LIMIT 1`)
	ws, err := scanWorkspace(row)
	if err == nil {
		s.workspaceID = ws.ID
		s.ownerID = ws.OwnerID
		return ws, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return domain.Workspace{}, fmt.Errorf("find workspace: %w", err)
	}

	now := time.Now().UTC()
	ws = domain.Workspace{
		ID:        domain.NewID(),
		OwnerID:   ownerID,
		Kind:      domain.WorkspaceKindLocal,
		Name:      name,
		CreatedAt: now,
		UpdatedAt: now,
	}
	_, err = s.db.ExecContext(ctx, `
		INSERT INTO workspaces (id, owner_id, kind, name, description, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)`,
		ws.ID, ws.OwnerID, ws.Kind, ws.Name, ws.Description, ws.CreatedAt, ws.UpdatedAt,
	)
	if err != nil {
		return domain.Workspace{}, fmt.Errorf("create workspace: %w", err)
	}
	s.workspaceID = ws.ID
	s.ownerID = ws.OwnerID
	return ws, nil
}

func (s *Store) Workspace(ctx context.Context) (domain.Workspace, error) {
	if s.workspaceID == "" {
		return domain.Workspace{}, ErrNotFound
	}
	return getWorkspace(ctx, s.db, s.workspaceID)
}

func getWorkspace(ctx context.Context, q queryer, id string) (domain.Workspace, error) {
	row := q.QueryRowContext(ctx, `
		SELECT id, owner_id, kind, name, description, created_at, updated_at
		FROM workspaces WHERE id = ?`, id)
	return scanWorkspace(row)
}

func (s *Store) UpsertAgent(ctx context.Context, workspaceID string, req domain.AgentConnectRequest) (domain.Agent, error) {
	name := strings.TrimSpace(req.Name)
	if name == "" {
		name = "agent"
	}
	kind := strings.TrimSpace(req.Kind)
	if kind == "" {
		kind = "generic"
	}
	platform := strings.TrimSpace(req.Platform)
	if platform == "" {
		platform = "unknown"
	}
	now := time.Now().UTC()
	scopes := []string{"task:read", "task:write", "task:claim", "artifact:write", "handoff:write"}
	scopesJSON, _ := json.Marshal(scopes)

	_, err := s.db.ExecContext(ctx, `
		INSERT INTO agents (id, workspace_id, name, kind, platform, scopes, last_seen_at, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(workspace_id, name) DO UPDATE SET
			kind = excluded.kind,
			platform = excluded.platform,
			last_seen_at = excluded.last_seen_at`,
		domain.NewID(), workspaceID, name, kind, platform, string(scopesJSON), now, now,
	)
	if err != nil {
		return domain.Agent{}, fmt.Errorf("upsert agent: %w", err)
	}
	return s.GetAgentByName(ctx, workspaceID, name)
}

func (s *Store) GetAgentByName(ctx context.Context, workspaceID, name string) (domain.Agent, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, workspace_id, name, kind, platform, scopes, last_seen_at, created_at
		FROM agents WHERE workspace_id = ? AND name = ?`, workspaceID, name)
	return scanAgent(row)
}

func (s *Store) GetAgentByID(ctx context.Context, workspaceID, id string) (domain.Agent, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, workspace_id, name, kind, platform, scopes, last_seen_at, created_at
		FROM agents WHERE workspace_id = ? AND id = ?`, workspaceID, id)
	return scanAgent(row)
}

func (s *Store) ReplaceAgentToken(ctx context.Context, workspaceID, agentID, tokenHash string, expiresAt *time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	now := time.Now().UTC()
	if _, err := tx.ExecContext(ctx, `
		UPDATE agent_tokens SET revoked_at = ?
		WHERE workspace_id = ? AND agent_id = ? AND revoked_at IS NULL`, now, workspaceID, agentID); err != nil {
		return fmt.Errorf("revoke old agent tokens: %w", err)
	}
	scopesJSON, _ := json.Marshal([]string{"task:read", "task:write", "task:claim", "artifact:write", "handoff:write"})
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO agent_tokens (id, workspace_id, agent_id, token_hash, scopes, expires_at, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)`,
		domain.NewID(), workspaceID, agentID, tokenHash, string(scopesJSON), expiresAt, now,
	); err != nil {
		return fmt.Errorf("create agent token: %w", err)
	}
	return tx.Commit()
}

func (s *Store) AuthenticateAgentToken(ctx context.Context, tokenHash string) (domain.Agent, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT a.id, a.workspace_id, a.name, a.kind, a.platform, a.scopes,
		       a.last_seen_at, a.created_at
		FROM agent_tokens t
		JOIN agents a ON a.id = t.agent_id AND a.workspace_id = t.workspace_id
		WHERE t.workspace_id = ?
		  AND t.token_hash = ?
		  AND t.revoked_at IS NULL
		  AND (t.expires_at IS NULL OR t.expires_at > ?)`,
		s.workspaceID, tokenHash, time.Now().UTC(),
	)
	agent, err := scanAgent(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return domain.Agent{}, ErrUnauthorized
		}
		return domain.Agent{}, err
	}
	now := time.Now().UTC()
	_, _ = s.db.ExecContext(ctx, `UPDATE agents SET last_seen_at = ? WHERE id = ?`, now, agent.ID)
	_, _ = s.db.ExecContext(ctx, `UPDATE agent_tokens SET last_used_at = ? WHERE token_hash = ?`, now, tokenHash)
	agent.LastSeenAt = &now
	return agent, nil
}

func (s *Store) Seed(ctx context.Context) error {
	if s.workspaceID == "" {
		return fmt.Errorf("workspace is not initialized")
	}
	var count int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM tasks WHERE workspace_id = ?`, s.workspaceID).Scan(&count); err != nil {
		return err
	}
	if count > 0 {
		return nil
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	now := time.Now().UTC()
	taskID := domain.NewID()
	task := domain.Task{
		ID:                 taskID,
		WorkspaceID:        s.workspaceID,
		Title:              "神都 v1.0",
		Slug:               "shendu-v1",
		Summary:            "建设 Agent 无关的任务记录、交接与本机城市沙盘。",
		Brief:              "神都自身既是第一个持续性任务，也是交接协议的验收案例。本轮目标是跑通本地任务、执行、交接、城市展示和导出导入闭环。",
		AcceptanceCriteria: "Agent 可以通过本机 CLI/REST 领取任务、写入检查点、提交交接；城市显示神都大楼；数据可导出并重新导入。",
		Status:             domain.TaskStatusActive,
		Priority:           "high",
		District:           "technology",
		Scale:              "landmark",
		Progress:           18,
		Version:            1,
		CreatedAt:          now,
		UpdatedAt:          now,
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO tasks (
			id, workspace_id, title, slug, summary, brief, acceptance_criteria,
			status, priority, district, scale, progress, version, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		task.ID, task.WorkspaceID, task.Title, task.Slug, task.Summary, task.Brief,
		task.AcceptanceCriteria, task.Status, task.Priority, task.District, task.Scale,
		task.Progress, task.Version, task.CreatedAt, task.UpdatedAt,
	); err != nil {
		return fmt.Errorf("seed task: %w", err)
	}

	floorTitles := []string{
		"领域模型与状态机",
		"任务记录与交接包",
		"Agent 接入协议",
		"城市生成引擎",
		"3D 沙盘与 Web UI",
		"本地版与云端服务版交付",
	}
	for i, title := range floorTitles {
		status := "planned"
		if i < 2 {
			status = "done"
		} else if i == 2 {
			status = "active"
		}
		var completedAt any
		if status == "done" {
			completedAt = now
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO subtasks (id, workspace_id, task_id, title, status, sort_order, created_at, updated_at, completed_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			domain.NewID(), s.workspaceID, taskID, title, status, i, now, now, completedAt,
		); err != nil {
			return fmt.Errorf("seed subtask: %w", err)
		}
	}

	agentID := domain.NewID()
	agentName := "shendu-bootstrap"
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO agents (id, workspace_id, name, kind, platform, scopes, last_seen_at, created_at)
		VALUES (?, ?, ?, ?, ?, '[]', ?, ?)`,
		agentID, s.workspaceID, agentName, "system", "local", now, now,
	); err != nil {
		return fmt.Errorf("seed agent: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO executions (
			id, workspace_id, task_id, agent_id, title, summary, status, started_at, ended_at, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		domain.NewID(), s.workspaceID, taskID, agentID,
		"第一版设计与视觉方案", "完成产品边界、领域模型、Agent 接入协议和视觉方案封板。",
		domain.ExecutionCompleted, now.Add(-2*time.Hour), now.Add(-time.Hour), now.Add(-2*time.Hour),
	); err != nil {
		return fmt.Errorf("seed execution: %w", err)
	}

	handoffID := domain.NewID()
	completed := mustJSON([]string{"确定产品边界", "确定领域模型", "确定 Agent 主动写入协议", "视觉方案 v1.3 封板"})
	next := mustJSON([]string{"跑通本地任务闭环", "实现 CLI/REST 与城市展示", "验证导出导入", "接入第一个真实 Agent"})
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO handoffs (
			id, workspace_id, task_id, goal, status_summary, completed, in_progress,
			blockers, failed_attempts, next_actions, important_files, risks, created_by, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		handoffID, s.workspaceID, taskID,
		"完成神都本地版第一个可运行垂直切片",
		"设计与视觉已收口，开始实现 Go + SQLite 本地核心。",
		completed, "[]", "[]", "[]", next,
		mustJSON([]string{"docs/product.md", "docs/architecture.md", "docs/agent-onboarding.md", "internal/domain", "internal/store", "internal/api", "web/src"}),
		mustJSON([]string{"不要提前实现云端账号与同步", "本地版只能监听 loopback"}),
		"system", now,
	); err != nil {
		return fmt.Errorf("seed handoff: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE tasks SET current_handoff_id = ?, updated_at = ? WHERE id = ?`,
		handoffID, now, taskID,
	); err != nil {
		return fmt.Errorf("attach seed handoff: %w", err)
	}

	eventID := domain.NewID()
	payload, _ := json.Marshal(map[string]any{
		"title":    task.Title,
		"district": task.District,
		"scale":    task.Scale,
	})
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO events (id, workspace_id, task_id, actor_type, actor_id, type, payload, request_id, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		eventID, s.workspaceID, taskID, domain.ActorSystem, "seed", "task.created", string(payload), "", now,
	); err != nil {
		return fmt.Errorf("seed event: %w", err)
	}

	return tx.Commit()
}

func scanWorkspace(row scanner) (domain.Workspace, error) {
	var ws domain.Workspace
	err := row.Scan(&ws.ID, &ws.OwnerID, &ws.Kind, &ws.Name, &ws.Description, &ws.CreatedAt, &ws.UpdatedAt)
	return ws, err
}

func scanAgent(row scanner) (domain.Agent, error) {
	var a domain.Agent
	var scopes string
	err := row.Scan(&a.ID, &a.WorkspaceID, &a.Name, &a.Kind, &a.Platform, &scopes, &a.LastSeenAt, &a.CreatedAt)
	if err != nil {
		return domain.Agent{}, err
	}
	_ = json.Unmarshal([]byte(scopes), &a.Scopes)
	return a, nil
}

type scanner interface {
	Scan(dest ...any) error
}

type queryer interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func mustJSON(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}
