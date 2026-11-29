package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/RayLSun/shendu/internal/domain"
)

func (s *Store) ListEvents(ctx context.Context, taskID string, limit int) ([]domain.Event, error) {
	if limit <= 0 || limit > 200 {
		limit = 20
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, workspace_id, task_id, execution_id, actor_type, actor_id,
		       type, payload, request_id, created_at
		FROM events
		WHERE workspace_id = ? AND task_id = ?
		ORDER BY created_at DESC, id DESC
		LIMIT ?`, s.workspaceID, taskID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	result := make([]domain.Event, 0)
	for rows.Next() {
		event, err := scanEvent(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, event)
	}
	return result, rows.Err()
}

// ListAllEvents is used by backups. Normal context reads intentionally stay
// bounded, while exports must never silently drop older construction history.
func (s *Store) ListAllEvents(ctx context.Context, taskID string) ([]domain.Event, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, workspace_id, task_id, execution_id, actor_type, actor_id,
		       type, payload, request_id, created_at
		FROM events
		WHERE workspace_id = ? AND task_id = ?
		ORDER BY created_at ASC, id ASC`, s.workspaceID, taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	result := make([]domain.Event, 0)
	for rows.Next() {
		event, err := scanEvent(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, event)
	}
	return result, rows.Err()
}

func (s *Store) LatestHandoff(ctx context.Context, taskID string) (domain.Handoff, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, workspace_id, task_id, execution_id, goal, status_summary,
		       completed, in_progress, blockers, failed_attempts, next_actions,
		       important_files, risks, created_by, created_at
		FROM handoffs
		WHERE workspace_id = ? AND task_id = ?
		ORDER BY created_at DESC, id DESC
		LIMIT 1`, s.workspaceID, taskID)
	h, err := scanHandoff(row)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Handoff{}, ErrNotFound
	}
	return h, err
}

func (s *Store) GetHandoff(ctx context.Context, taskID, handoffID string) (domain.Handoff, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, workspace_id, task_id, execution_id, goal, status_summary,
		       completed, in_progress, blockers, failed_attempts, next_actions,
		       important_files, risks, created_by, created_at
		FROM handoffs
		WHERE workspace_id = ? AND task_id = ? AND id = ?`, s.workspaceID, taskID, handoffID)
	h, err := scanHandoff(row)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Handoff{}, ErrNotFound
	}
	return h, err
}

func (s *Store) ListDecisions(ctx context.Context, taskID string) ([]domain.Decision, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, workspace_id, task_id, title, context, decision, rationale, created_by, created_at
		FROM decisions
		WHERE workspace_id = ? AND task_id = ?
		ORDER BY created_at DESC, id DESC`, s.workspaceID, taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	result := make([]domain.Decision, 0)
	for rows.Next() {
		var d domain.Decision
		if err := rows.Scan(&d.ID, &d.WorkspaceID, &d.TaskID, &d.Title, &d.Context,
			&d.Decision, &d.Rationale, &d.CreatedBy, &d.CreatedAt); err != nil {
			return nil, err
		}
		result = append(result, d)
	}
	return result, rows.Err()
}

func (s *Store) ListArtifacts(ctx context.Context, taskID string) ([]domain.Artifact, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, workspace_id, task_id, execution_id, kind, title, uri, metadata, created_at
		FROM artifacts
		WHERE workspace_id = ? AND task_id = ?
		ORDER BY created_at DESC, id DESC`, s.workspaceID, taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	result := make([]domain.Artifact, 0)
	for rows.Next() {
		var a domain.Artifact
		if err := rows.Scan(&a.ID, &a.WorkspaceID, &a.TaskID, &a.ExecutionID,
			&a.Kind, &a.Title, &a.URI, &a.Metadata, &a.CreatedAt); err != nil {
			return nil, err
		}
		result = append(result, a)
	}
	return result, rows.Err()
}

func scanHandoff(row scanner) (domain.Handoff, error) {
	var h domain.Handoff
	var completed, inProgress, blockers, failedAttempts string
	var nextActions, importantFiles, risks string
	err := row.Scan(
		&h.ID, &h.WorkspaceID, &h.TaskID, &h.ExecutionID, &h.Goal, &h.StatusSummary,
		&completed, &inProgress, &blockers, &failedAttempts, &nextActions,
		&importantFiles, &risks, &h.CreatedBy, &h.CreatedAt,
	)
	if err != nil {
		return domain.Handoff{}, err
	}
	_ = json.Unmarshal([]byte(completed), &h.Completed)
	_ = json.Unmarshal([]byte(inProgress), &h.InProgress)
	_ = json.Unmarshal([]byte(blockers), &h.Blockers)
	_ = json.Unmarshal([]byte(failedAttempts), &h.FailedAttempts)
	_ = json.Unmarshal([]byte(nextActions), &h.NextActions)
	_ = json.Unmarshal([]byte(importantFiles), &h.ImportantFiles)
	_ = json.Unmarshal([]byte(risks), &h.Risks)
	h.Completed = nonNilStrings(h.Completed)
	h.InProgress = nonNilStrings(h.InProgress)
	h.Blockers = nonNilStrings(h.Blockers)
	h.FailedAttempts = nonNilStrings(h.FailedAttempts)
	h.NextActions = nonNilStrings(h.NextActions)
	h.ImportantFiles = nonNilStrings(h.ImportantFiles)
	h.Risks = nonNilStrings(h.Risks)
	return h, nil
}

func scanExecution(row scanner) (domain.Execution, error) {
	var e domain.Execution
	err := row.Scan(
		&e.ID, &e.WorkspaceID, &e.TaskID, &e.SubtaskID, &e.AgentID,
		&e.SessionExternalID, &e.Title, &e.Summary, &e.Status,
		&e.StartedAt, &e.EndedAt, &e.CreatedAt,
	)
	return e, err
}

func (s *Store) ListExecutions(ctx context.Context, taskID string) ([]domain.Execution, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, workspace_id, task_id, subtask_id, agent_id, session_external_id,
		       title, summary, status, started_at, ended_at, created_at
		FROM executions
		WHERE workspace_id = ? AND task_id = ?
		ORDER BY started_at DESC, id DESC`, s.workspaceID, taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	result := make([]domain.Execution, 0)
	for rows.Next() {
		execution, err := scanExecution(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, execution)
	}
	return result, rows.Err()
}

func (s *Store) ExpireLeases(ctx context.Context) error {
	now := timeNowUTC()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	rows, err := tx.QueryContext(ctx, `
		SELECT id, execution_id FROM leases
		WHERE workspace_id = ? AND status = ? AND lease_until <= ?`,
		s.workspaceID, domain.LeaseActive, now)
	if err != nil {
		return err
	}
	type expired struct {
		id          string
		executionID string
	}
	var leases []expired
	for rows.Next() {
		var item expired
		if err := rows.Scan(&item.id, &item.executionID); err != nil {
			rows.Close()
			return err
		}
		leases = append(leases, item)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	for _, item := range leases {
		if _, err := tx.ExecContext(ctx, `UPDATE leases SET status = ? WHERE id = ?`, domain.LeaseExpired, item.id); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `
			UPDATE executions SET status = ?, ended_at = ?
			WHERE id = ? AND status = ?`, domain.ExecutionAbandoned, now, item.executionID, domain.ExecutionRunning); err != nil {
			return err
		}
	}
	if len(leases) > 0 {
		if _, err := tx.ExecContext(ctx, `
			UPDATE tasks SET status = ?, owner_agent_id = NULL, version = version + 1, updated_at = ?
			WHERE workspace_id = ? AND status = ? AND NOT EXISTS (
				SELECT 1 FROM leases
				WHERE leases.task_id = tasks.id AND leases.workspace_id = tasks.workspace_id
				  AND leases.status = ? AND leases.lease_until > ?
			)`, domain.TaskStatusReady, now, s.workspaceID, domain.TaskStatusActive,
			domain.LeaseActive, now); err != nil {
			return err
		}
	}
	return tx.Commit()
}

var timeNowUTC = func() time.Time { return time.Now().UTC() }
