package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMigrateAddsAgentSessionHostDimensionWithoutLosingData(t *testing.T) {
	path := filepath.Join(t.TempDir(), "legacy.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatalf("open legacy sqlite: %v", err)
	}
	now := time.Now().UTC()
	for _, statement := range []string{
		`CREATE TABLE workspaces (
			id TEXT PRIMARY KEY, owner_id TEXT NOT NULL, kind TEXT NOT NULL,
			name TEXT NOT NULL, description TEXT NOT NULL DEFAULT '',
			created_at TIMESTAMP NOT NULL, updated_at TIMESTAMP NOT NULL
		)`,
		`CREATE TABLE agents (
			id TEXT PRIMARY KEY, workspace_id TEXT NOT NULL, name TEXT NOT NULL,
			kind TEXT NOT NULL, platform TEXT NOT NULL, scopes TEXT NOT NULL DEFAULT '[]',
			last_seen_at TIMESTAMP, created_at TIMESTAMP NOT NULL
		)`,
		`CREATE TABLE tasks (
			id TEXT PRIMARY KEY, workspace_id TEXT NOT NULL, title TEXT NOT NULL,
			slug TEXT NOT NULL, summary TEXT NOT NULL DEFAULT '', brief TEXT NOT NULL DEFAULT '',
			acceptance_criteria TEXT NOT NULL DEFAULT '', status TEXT NOT NULL,
			priority TEXT NOT NULL DEFAULT 'medium', district TEXT NOT NULL DEFAULT 'technology',
			scale TEXT NOT NULL DEFAULT 'standard', progress INTEGER NOT NULL DEFAULT 0,
			version INTEGER NOT NULL DEFAULT 1, owner_agent_id TEXT, current_handoff_id TEXT,
			created_at TIMESTAMP NOT NULL, updated_at TIMESTAMP NOT NULL, archived_at TIMESTAMP
		)`,
		`CREATE TABLE executions (
			id TEXT PRIMARY KEY, workspace_id TEXT NOT NULL, task_id TEXT NOT NULL,
			subtask_id TEXT, agent_id TEXT NOT NULL, session_external_id TEXT NOT NULL DEFAULT '',
			title TEXT NOT NULL, summary TEXT NOT NULL DEFAULT '', status TEXT NOT NULL,
			started_at TIMESTAMP NOT NULL, ended_at TIMESTAMP, created_at TIMESTAMP NOT NULL
		)`,
		`CREATE TABLE agent_sessions (
			id TEXT PRIMARY KEY, workspace_id TEXT NOT NULL, task_id TEXT, execution_id TEXT,
			agent_id TEXT NOT NULL, external_session_id TEXT NOT NULL, status TEXT NOT NULL,
			started_at TIMESTAMP NOT NULL, last_seen_at TIMESTAMP NOT NULL, ended_at TIMESTAMP,
			UNIQUE (workspace_id, agent_id, external_session_id)
		)`,
	} {
		if _, err := db.Exec(statement); err != nil {
			db.Close()
			t.Fatalf("create legacy schema: %v", err)
		}
	}
	if _, err := db.Exec(`INSERT INTO workspaces VALUES (?, ?, 'local', 'legacy', '', ?, ?)`,
		"workspace-1", "owner-1", now, now); err != nil {
		t.Fatalf("insert workspace: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO agents VALUES (?, ?, 'legacy-agent', 'generic', 'test', '[]', ?, ?)`,
		"agent-1", "workspace-1", now, now); err != nil {
		t.Fatalf("insert agent: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO tasks VALUES (?, ?, 'legacy task', 'legacy-task', '', '', '', 'active', 'medium', 'technology', 'standard', 0, 1, NULL, NULL, ?, ?, NULL)`,
		"task-1", "workspace-1", now, now); err != nil {
		t.Fatalf("insert task: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO executions VALUES (?, ?, ?, NULL, ?, 'session-legacy', 'legacy room', '', 'completed', ?, ?, ?)`,
		"execution-1", "workspace-1", "task-1", "agent-1", now, now, now); err != nil {
		t.Fatalf("insert execution: %v", err)
	}
	if _, err := db.Exec(`INSERT INTO agent_sessions VALUES (?, ?, ?, ?, ?, 'session-legacy', 'completed', ?, ?, ?)`,
		"session-1", "workspace-1", "task-1", "execution-1", "agent-1", now, now, now); err != nil {
		t.Fatalf("insert legacy session: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("close legacy db: %v", err)
	}

	st, err := Open(path)
	if err != nil {
		t.Fatalf("open migrated store: %v", err)
	}
	defer st.Close()
	ctx := context.Background()
	if err := st.Migrate(ctx); err != nil {
		t.Fatalf("migrate: %v", err)
	}

	var hostID, status string
	var endedAt sql.NullTime
	if err := st.DB().QueryRowContext(ctx, `SELECT host_id, status, ended_at FROM agent_sessions WHERE id = 'session-1'`).
		Scan(&hostID, &status, &endedAt); err != nil {
		t.Fatalf("read migrated session: %v", err)
	}
	if hostID != "" || status != "completed" || !endedAt.Valid {
		t.Fatalf("legacy session not preserved: host=%q status=%q ended=%v", hostID, status, endedAt)
	}

	for _, host := range []string{"host-a", "host-b"} {
		if _, err := st.DB().ExecContext(ctx, `
			INSERT INTO agent_sessions (
				id, workspace_id, task_id, execution_id, agent_id, host_id,
				external_session_id, status, started_at, last_seen_at
			) VALUES (?, 'workspace-1', 'task-1', 'execution-1', 'agent-1', ?, 'same-id', 'running', ?, ?)`,
			"session-"+host, host, now, now,
		); err != nil {
			t.Fatalf("insert session for %s: %v", host, err)
		}
	}
	_, err = st.DB().ExecContext(ctx, `
		INSERT INTO agent_sessions (
			id, workspace_id, task_id, execution_id, agent_id, host_id,
			external_session_id, status, started_at, last_seen_at
		) VALUES ('session-duplicate', 'workspace-1', 'task-1', 'execution-1', 'agent-1', 'host-a', 'same-id', 'running', ?, ?)`,
		now, now,
	)
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "unique") {
		t.Fatalf("duplicate host/session insert error = %v, want unique constraint", err)
	}
}
