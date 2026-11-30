package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// migrateAgentSessionHost rebuilds the legacy agent_sessions table because
// SQLite cannot drop the old three-column UNIQUE constraint in place. The
// event ledger references this table, so the replacement is built under a
// temporary name and swapped while foreign-key enforcement is paused.
func (s *Store) migrateAgentSessionHost(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx, `PRAGMA table_info(agent_sessions)`)
	if err != nil {
		return fmt.Errorf("inspect agent_sessions schema: %w", err)
	}
	hasTable := false
	hasHostID := false
	for rows.Next() {
		var cid int
		var name, columnType string
		var notNull int
		var defaultValue sql.NullString
		var primaryKey int
		if err := rows.Scan(&cid, &name, &columnType, &notNull, &defaultValue, &primaryKey); err != nil {
			rows.Close()
			return fmt.Errorf("inspect agent_sessions column: %w", err)
		}
		hasTable = true
		if name == "host_id" {
			hasHostID = true
		}
	}
	if err := rows.Close(); err != nil {
		return fmt.Errorf("close agent_sessions schema rows: %w", err)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("inspect agent_sessions schema rows: %w", err)
	}
	if !hasTable || hasHostID {
		return nil
	}

	if _, err := s.db.ExecContext(ctx, `PRAGMA foreign_keys = OFF`); err != nil {
		return fmt.Errorf("disable foreign keys for agent session migration: %w", err)
	}
	defer func() {
		_, _ = s.db.ExecContext(context.Background(), `PRAGMA foreign_keys = ON`)
	}()

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	for _, statement := range []string{
		`DROP TABLE IF EXISTS agent_sessions_v2`,
		`CREATE TABLE agent_sessions_v2 (
			id                   TEXT PRIMARY KEY,
			workspace_id         TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
			task_id              TEXT REFERENCES tasks(id) ON DELETE SET NULL,
			execution_id         TEXT REFERENCES executions(id) ON DELETE SET NULL,
			agent_id             TEXT NOT NULL REFERENCES agents(id) ON DELETE RESTRICT,
			host_id              TEXT NOT NULL DEFAULT '',
			external_session_id  TEXT NOT NULL,
			status               TEXT NOT NULL,
			started_at           TIMESTAMP NOT NULL,
			last_seen_at         TIMESTAMP NOT NULL,
			ended_at             TIMESTAMP,
			UNIQUE (workspace_id, agent_id, host_id, external_session_id)
		)`,
		`INSERT INTO agent_sessions_v2 (
			id, workspace_id, task_id, execution_id, agent_id, host_id,
			external_session_id, status, started_at, last_seen_at, ended_at
		)
		SELECT id, workspace_id, task_id, execution_id, agent_id, '',
		       external_session_id, status, started_at, last_seen_at, ended_at
		FROM agent_sessions`,
		`DROP TABLE agent_sessions`,
		`ALTER TABLE agent_sessions_v2 RENAME TO agent_sessions`,
	} {
		if _, err := tx.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("migrate agent_sessions host dimension: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}

	var violations int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM pragma_foreign_key_check`).Scan(&violations); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		return fmt.Errorf("check foreign keys after agent session migration: %w", err)
	}
	if violations != 0 {
		return fmt.Errorf("agent session migration left %d foreign key violations", violations)
	}
	return nil
}
