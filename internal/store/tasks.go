package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/RayLSun/shendu/internal/domain"
)

func (s *Store) ListTasks(ctx context.Context) ([]domain.Task, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, workspace_id, title, slug, summary, brief, acceptance_criteria,
		       status, priority, district, scale, progress, version, owner_agent_id,
		       current_handoff_id, created_at, updated_at, archived_at
		FROM tasks WHERE workspace_id = ?
		ORDER BY CASE status
			WHEN 'active' THEN 0 WHEN 'blocked' THEN 1 WHEN 'ready' THEN 2
			WHEN 'review' THEN 3 WHEN 'planned' THEN 4 WHEN 'done' THEN 5 ELSE 6 END,
			updated_at DESC`, s.workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	tasks := make([]domain.Task, 0)
	for rows.Next() {
		t, err := scanTask(rows)
		if err != nil {
			return nil, err
		}
		tasks = append(tasks, t)
	}
	return tasks, rows.Err()
}

func (s *Store) GetTask(ctx context.Context, taskID string) (domain.Task, error) {
	return getTask(ctx, s.db, s.workspaceID, taskID)
}

func getTask(ctx context.Context, q queryer, workspaceID, taskID string) (domain.Task, error) {
	row := q.QueryRowContext(ctx, `
		SELECT id, workspace_id, title, slug, summary, brief, acceptance_criteria,
		       status, priority, district, scale, progress, version, owner_agent_id,
		       current_handoff_id, created_at, updated_at, archived_at
		FROM tasks WHERE workspace_id = ? AND id = ?`, workspaceID, taskID)
	t, err := scanTask(row)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Task{}, ErrNotFound
	}
	return t, err
}

func scanTask(row scanner) (domain.Task, error) {
	var t domain.Task
	err := row.Scan(
		&t.ID, &t.WorkspaceID, &t.Title, &t.Slug, &t.Summary, &t.Brief,
		&t.AcceptanceCriteria, &t.Status, &t.Priority, &t.District, &t.Scale,
		&t.Progress, &t.Version, &t.OwnerAgentID, &t.CurrentHandoffID,
		&t.CreatedAt, &t.UpdatedAt, &t.ArchivedAt,
	)
	return t, err
}

func (s *Store) GetTaskContext(ctx context.Context, taskID string) (domain.TaskContext, error) {
	task, err := s.GetTask(ctx, taskID)
	if err != nil {
		return domain.TaskContext{}, err
	}
	subtasks, err := s.ListSubtasks(ctx, taskID)
	if err != nil {
		return domain.TaskContext{}, err
	}
	handoff, err := s.LatestHandoff(ctx, taskID)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return domain.TaskContext{}, err
	}
	decisions, err := s.ListDecisions(ctx, taskID)
	if err != nil {
		return domain.TaskContext{}, err
	}
	artifacts, err := s.ListArtifacts(ctx, taskID)
	if err != nil {
		return domain.TaskContext{}, err
	}
	events, err := s.ListEvents(ctx, taskID, 20)
	if err != nil {
		return domain.TaskContext{}, err
	}
	handoffs, err := s.listHandoffs(ctx, taskID)
	if err != nil {
		return domain.TaskContext{}, err
	}
	executions, err := s.ListExecutions(ctx, taskID)
	if err != nil {
		return domain.TaskContext{}, err
	}
	activeExecution, activeLease, err := s.ActiveExecution(ctx, taskID)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return domain.TaskContext{}, err
	}
	result := domain.TaskContext{
		Task:         task,
		Subtasks:     subtasks,
		Handoffs:     handoffs,
		Decisions:    decisions,
		Artifacts:    artifacts,
		Executions:   executions,
		RecentEvents: events,
	}
	if err == nil {
		result.ActiveExecution = &activeExecution
		result.ActiveLease = &activeLease
	}
	if handoff.ID != "" {
		result.LatestHandoff = &handoff
	}
	return result, nil
}

func (s *Store) ListSubtasks(ctx context.Context, taskID string) ([]domain.Subtask, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, workspace_id, task_id, title, description, status, sort_order,
		       created_at, updated_at, completed_at
		FROM subtasks WHERE workspace_id = ? AND task_id = ?
		ORDER BY sort_order ASC, created_at ASC`, s.workspaceID, taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]domain.Subtask, 0)
	for rows.Next() {
		var st domain.Subtask
		if err := rows.Scan(&st.ID, &st.WorkspaceID, &st.TaskID, &st.Title, &st.Description,
			&st.Status, &st.Order, &st.CreatedAt, &st.UpdatedAt, &st.CompletedAt); err != nil {
			return nil, err
		}
		result = append(result, st)
	}
	return result, rows.Err()
}

func (s *Store) SubtaskCounts(ctx context.Context) (map[string]int, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT task_id, COUNT(*) FROM subtasks WHERE workspace_id = ? GROUP BY task_id`, s.workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make(map[string]int)
	for rows.Next() {
		var taskID string
		var count int
		if err := rows.Scan(&taskID, &count); err != nil {
			return nil, err
		}
		result[taskID] = count
	}
	return result, rows.Err()
}

func (s *Store) ClaimTask(ctx context.Context, taskID, agentID string, leaseDuration time.Duration, requestID string) (domain.ClaimResult, error) {
	if leaseDuration <= 0 {
		leaseDuration = 30 * time.Minute
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.ClaimResult{}, err
	}
	defer tx.Rollback()

	if existing, found, err := idempotentEvent(ctx, tx, s.workspaceID, taskID, requestID, "execution.started"); err != nil {
		return domain.ClaimResult{}, err
	} else if found {
		executionID := payloadString(existing, "execution_id")
		leaseID := payloadString(existing, "lease_id")
		if executionID == "" || leaseID == "" {
			return domain.ClaimResult{}, fmt.Errorf("%w: malformed claim replay", ErrConflict)
		}
		task, err := getTask(ctx, tx, s.workspaceID, taskID)
		if err != nil {
			return domain.ClaimResult{}, err
		}
		execution, err := getExecutionByID(ctx, tx, s.workspaceID, executionID)
		if err != nil {
			return domain.ClaimResult{}, err
		}
		lease, err := getLeaseByID(ctx, tx, s.workspaceID, leaseID)
		if err != nil {
			return domain.ClaimResult{}, err
		}
		return domain.ClaimResult{Task: task, Execution: execution, Lease: lease}, nil
	}

	now := time.Now().UTC()
	if _, err := tx.ExecContext(ctx, `
		UPDATE executions SET status = ?, ended_at = ?
		WHERE workspace_id = ? AND status = ? AND id IN (
			SELECT execution_id FROM leases
			WHERE workspace_id = ? AND task_id = ? AND status = ? AND lease_until <= ?
		)`, domain.ExecutionAbandoned, now, s.workspaceID, domain.ExecutionRunning,
		s.workspaceID, taskID, domain.LeaseActive, now,
	); err != nil {
		return domain.ClaimResult{}, err
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE leases SET status = ?
		WHERE workspace_id = ? AND task_id = ? AND status = ? AND lease_until <= ?`,
		domain.LeaseExpired, s.workspaceID, taskID, domain.LeaseActive, now,
	); err != nil {
		return domain.ClaimResult{}, err
	}

	var activeLeaseID string
	err = tx.QueryRowContext(ctx, `
		SELECT id FROM leases
		WHERE workspace_id = ? AND task_id = ? AND status = ?
		LIMIT 1`, s.workspaceID, taskID, domain.LeaseActive).Scan(&activeLeaseID)
	if err == nil {
		return domain.ClaimResult{}, ErrConflict
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return domain.ClaimResult{}, err
	}

	task, err := getTask(ctx, tx, s.workspaceID, taskID)
	if err != nil {
		return domain.ClaimResult{}, err
	}
	if task.Status == domain.TaskStatusDone || task.Status == domain.TaskStatusArchived {
		return domain.ClaimResult{}, fmt.Errorf("%w: task cannot be claimed", ErrConflict)
	}

	execution := domain.Execution{
		ID:          domain.NewID(),
		WorkspaceID: s.workspaceID,
		TaskID:      taskID,
		AgentID:     agentID,
		Title:       "Agent 执行",
		Status:      domain.ExecutionRunning,
		StartedAt:   now,
		CreatedAt:   now,
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO executions (
			id, workspace_id, task_id, agent_id, title, summary, status, started_at, created_at
		) VALUES (?, ?, ?, ?, ?, '', ?, ?, ?)`,
		execution.ID, execution.WorkspaceID, execution.TaskID, execution.AgentID,
		execution.Title, execution.Status, execution.StartedAt, execution.CreatedAt,
	); err != nil {
		return domain.ClaimResult{}, fmt.Errorf("create execution: %w", err)
	}

	lease := domain.Lease{
		ID:          domain.NewID(),
		WorkspaceID: s.workspaceID,
		TaskID:      taskID,
		ExecutionID: execution.ID,
		AgentID:     agentID,
		LeaseUntil:  now.Add(leaseDuration),
		HeartbeatAt: now,
		Status:      domain.LeaseActive,
		CreatedAt:   now,
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO leases (id, workspace_id, task_id, execution_id, agent_id, lease_until, heartbeat_at, status, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		lease.ID, lease.WorkspaceID, lease.TaskID, lease.ExecutionID, lease.AgentID,
		lease.LeaseUntil, lease.HeartbeatAt, lease.Status, lease.CreatedAt,
	); err != nil {
		return domain.ClaimResult{}, fmt.Errorf("create lease: %w", err)
	}

	if _, err := tx.ExecContext(ctx, `
		UPDATE tasks SET status = ?, owner_agent_id = ?, version = version + 1, updated_at = ?
		WHERE workspace_id = ? AND id = ?`,
		domain.TaskStatusActive, agentID, now, s.workspaceID, taskID,
	); err != nil {
		return domain.ClaimResult{}, err
	}

	payload := mustJSON(map[string]any{"execution_id": execution.ID, "lease_id": lease.ID, "lease_until": lease.LeaseUntil})
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO events (id, workspace_id, task_id, execution_id, actor_type, actor_id, type, payload, request_id, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		domain.NewID(), s.workspaceID, taskID, execution.ID, domain.ActorAgent, agentID,
		"execution.started", payload, requestID, now,
	); err != nil {
		return domain.ClaimResult{}, fmt.Errorf("record claim event: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return domain.ClaimResult{}, err
	}

	task, err = s.GetTask(ctx, taskID)
	if err != nil {
		return domain.ClaimResult{}, err
	}
	return domain.ClaimResult{Task: task, Execution: execution, Lease: lease}, nil
}

func (s *Store) Heartbeat(ctx context.Context, taskID, agentID string, leaseDuration time.Duration) (domain.Lease, error) {
	if leaseDuration <= 0 {
		leaseDuration = 30 * time.Minute
	}
	now := time.Now().UTC()
	var lease domain.Lease
	err := s.db.QueryRowContext(ctx, `
		SELECT id, workspace_id, task_id, execution_id, agent_id, lease_until, heartbeat_at, status, created_at
		FROM leases
		WHERE workspace_id = ? AND task_id = ? AND agent_id = ? AND status = ?
		ORDER BY created_at DESC LIMIT 1`,
		s.workspaceID, taskID, agentID, domain.LeaseActive,
	).Scan(&lease.ID, &lease.WorkspaceID, &lease.TaskID, &lease.ExecutionID, &lease.AgentID,
		&lease.LeaseUntil, &lease.HeartbeatAt, &lease.Status, &lease.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Lease{}, ErrLeaseRequired
	}
	if err != nil {
		return domain.Lease{}, err
	}
	if lease.LeaseUntil.Before(now) {
		tx, txErr := s.db.BeginTx(ctx, nil)
		if txErr != nil {
			return domain.Lease{}, txErr
		}
		defer tx.Rollback()
		if _, txErr = tx.ExecContext(ctx, `
			UPDATE executions SET status = ?, ended_at = ?
			WHERE id = ? AND status = ?`,
			domain.ExecutionAbandoned, now, lease.ExecutionID, domain.ExecutionRunning,
		); txErr != nil {
			return domain.Lease{}, txErr
		}
		if _, txErr = tx.ExecContext(ctx, `UPDATE leases SET status = ? WHERE id = ?`, domain.LeaseExpired, lease.ID); txErr != nil {
			return domain.Lease{}, txErr
		}
		if _, txErr = tx.ExecContext(ctx, `
			UPDATE tasks SET status = ?, owner_agent_id = NULL, version = version + 1, updated_at = ?
			WHERE workspace_id = ? AND id = ? AND status = ? AND NOT EXISTS (
				SELECT 1 FROM leases
				WHERE leases.task_id = tasks.id AND leases.workspace_id = tasks.workspace_id
				  AND leases.status = ? AND leases.lease_until > ?
			)`, domain.TaskStatusReady, now, s.workspaceID, taskID, domain.TaskStatusActive,
			domain.LeaseActive, now,
		); txErr != nil {
			return domain.Lease{}, txErr
		}
		if txErr = tx.Commit(); txErr != nil {
			return domain.Lease{}, txErr
		}
		return domain.Lease{}, ErrLeaseRequired
	}
	lease.HeartbeatAt = now
	lease.LeaseUntil = now.Add(leaseDuration)
	if _, err := s.db.ExecContext(ctx, `
		UPDATE leases SET heartbeat_at = ?, lease_until = ? WHERE id = ?`,
		lease.HeartbeatAt, lease.LeaseUntil, lease.ID,
	); err != nil {
		return domain.Lease{}, err
	}
	_, _ = s.db.ExecContext(ctx, `UPDATE tasks SET updated_at = ? WHERE id = ?`, now, taskID)
	return lease, nil
}

func (s *Store) Checkpoint(ctx context.Context, taskID string, actor domain.Actor, req domain.CheckpointRequest, requestID string) (domain.Event, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.Event{}, err
	}
	defer tx.Rollback()
	if existing, found, err := idempotentEvent(ctx, tx, s.workspaceID, taskID, requestID, "execution.checkpointed"); err != nil {
		return domain.Event{}, err
	} else if found {
		return existing, nil
	}

	lease, err := activeLeaseForActor(ctx, tx, s.workspaceID, taskID, actor)
	if err != nil {
		return domain.Event{}, err
	}
	now := time.Now().UTC()
	payload := map[string]any{
		"summary":   req.Summary,
		"next":      req.Next,
		"status":    req.Status,
		"artifacts": req.Artifacts,
	}
	for k, v := range req.Metadata {
		payload[k] = v
	}
	payloadJSON := mustJSON(payload)
	event := domain.Event{
		ID:          domain.NewID(),
		WorkspaceID: s.workspaceID,
		TaskID:      taskID,
		ExecutionID: &lease.ExecutionID,
		ActorType:   actor.Type,
		ActorID:     actor.ID,
		Type:        "execution.checkpointed",
		Payload:     payload,
		RequestID:   requestID,
		CreatedAt:   now,
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO events (id, workspace_id, task_id, execution_id, actor_type, actor_id, type, payload, request_id, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		event.ID, event.WorkspaceID, event.TaskID, event.ExecutionID, event.ActorType,
		event.ActorID, event.Type, payloadJSON, event.RequestID, event.CreatedAt,
	); err != nil {
		return domain.Event{}, fmt.Errorf("create checkpoint: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE executions SET summary = ? WHERE id = ?`, req.Summary, lease.ExecutionID); err != nil {
		return domain.Event{}, err
	}

	status := ""
	if req.Status == domain.TaskStatusBlocked {
		status = domain.TaskStatusBlocked
	}
	if req.Progress != nil {
		p := *req.Progress
		if p < 0 {
			p = 0
		}
		if p > 100 {
			p = 100
		}
		if status == "" {
			_, err = tx.ExecContext(ctx, `
				UPDATE tasks SET progress = ?, version = version + 1, updated_at = ?
				WHERE workspace_id = ? AND id = ?`, p, now, s.workspaceID, taskID)
		} else {
			_, err = tx.ExecContext(ctx, `
				UPDATE tasks SET progress = ?, status = ?, version = version + 1, updated_at = ?
				WHERE workspace_id = ? AND id = ?`, p, status, now, s.workspaceID, taskID)
		}
	} else if status != "" {
		_, err = tx.ExecContext(ctx, `
			UPDATE tasks SET status = ?, version = version + 1, updated_at = ?
			WHERE workspace_id = ? AND id = ?`, status, now, s.workspaceID, taskID)
	} else {
		_, err = tx.ExecContext(ctx, `
			UPDATE tasks SET version = version + 1, updated_at = ? WHERE workspace_id = ? AND id = ?`,
			now, s.workspaceID, taskID)
	}
	if err != nil {
		return domain.Event{}, err
	}
	if err := tx.Commit(); err != nil {
		return domain.Event{}, err
	}
	return event, nil
}

func (s *Store) CreateHandoff(ctx context.Context, taskID string, actor domain.Actor, req domain.HandoffRequest, requestID string) (domain.Handoff, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.Handoff{}, err
	}
	defer tx.Rollback()
	if existing, found, err := idempotentEvent(ctx, tx, s.workspaceID, taskID, requestID, "handoff.created"); err != nil {
		return domain.Handoff{}, err
	} else if found {
		handoffID := payloadString(existing, "handoff_id")
		if handoffID == "" {
			return domain.Handoff{}, fmt.Errorf("%w: malformed handoff replay", ErrConflict)
		}
		return getHandoff(ctx, tx, s.workspaceID, taskID, handoffID)
	}

	lease, err := activeLeaseForActor(ctx, tx, s.workspaceID, taskID, actor)
	if err != nil && actor.Type == domain.ActorAgent {
		return domain.Handoff{}, err
	}
	var executionID *string
	if err == nil && lease.ExecutionID != "" {
		executionID = &lease.ExecutionID
	}
	now := time.Now().UTC()
	h := domain.Handoff{
		ID:             domain.NewID(),
		WorkspaceID:    s.workspaceID,
		TaskID:         taskID,
		ExecutionID:    executionID,
		Goal:           req.Goal,
		StatusSummary:  req.StatusSummary,
		Completed:      nonNilStrings(req.Completed),
		InProgress:     nonNilStrings(req.InProgress),
		Blockers:       nonNilStrings(req.Blockers),
		FailedAttempts: nonNilStrings(req.FailedAttempts),
		NextActions:    nonNilStrings(req.NextActions),
		ImportantFiles: nonNilStrings(req.ImportantFiles),
		Risks:          nonNilStrings(req.Risks),
		CreatedBy:      actor.ID,
		CreatedAt:      now,
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO handoffs (
			id, workspace_id, task_id, execution_id, goal, status_summary, completed,
			in_progress, blockers, failed_attempts, next_actions, important_files, risks, created_by, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		h.ID, h.WorkspaceID, h.TaskID, h.ExecutionID, h.Goal, h.StatusSummary,
		mustJSON(h.Completed), mustJSON(h.InProgress), mustJSON(h.Blockers),
		mustJSON(h.FailedAttempts), mustJSON(h.NextActions), mustJSON(h.ImportantFiles),
		mustJSON(h.Risks), h.CreatedBy, h.CreatedAt,
	); err != nil {
		return domain.Handoff{}, fmt.Errorf("create handoff: %w", err)
	}

	status := domain.TaskStatusReady
	if len(h.Blockers) > 0 {
		status = domain.TaskStatusBlocked
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE tasks SET current_handoff_id = ?, status = ?, owner_agent_id = NULL,
			version = version + 1, updated_at = ?
		WHERE workspace_id = ? AND id = ?`,
		h.ID, status, now, s.workspaceID, taskID,
	); err != nil {
		return domain.Handoff{}, err
	}

	release := true
	if req.Release != nil {
		release = *req.Release
	}
	if release && lease.ID != "" {
		if _, err := tx.ExecContext(ctx, `UPDATE leases SET status = ? WHERE id = ?`, domain.LeaseReleased, lease.ID); err != nil {
			return domain.Handoff{}, err
		}
		if _, err := tx.ExecContext(ctx, `
			UPDATE executions SET status = ?, ended_at = ?, summary = ? WHERE id = ?`,
			domain.ExecutionCompleted, now, h.StatusSummary, lease.ExecutionID); err != nil {
			return domain.Handoff{}, err
		}
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO events (id, workspace_id, task_id, execution_id, actor_type, actor_id, type, payload, request_id, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		domain.NewID(), s.workspaceID, taskID, executionID, actor.Type, actor.ID,
		"handoff.created", mustJSON(map[string]any{"handoff_id": h.ID, "status": status}), requestID, now,
	); err != nil {
		return domain.Handoff{}, err
	}
	if err := tx.Commit(); err != nil {
		return domain.Handoff{}, err
	}
	return h, nil
}

func (s *Store) ReleaseTask(ctx context.Context, taskID string, actor domain.Actor, requestID string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, found, err := idempotentEvent(ctx, tx, s.workspaceID, taskID, requestID, "task.released"); err != nil {
		return err
	} else if found {
		return nil
	}
	lease, err := activeLeaseForActor(ctx, tx, s.workspaceID, taskID, actor)
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	if lease.ID != "" {
		if _, err := tx.ExecContext(ctx, `UPDATE leases SET status = ? WHERE id = ?`, domain.LeaseReleased, lease.ID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `
			UPDATE executions SET status = ?, ended_at = ? WHERE id = ?`,
			domain.ExecutionCompleted, now, lease.ExecutionID); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE tasks SET status = ?, owner_agent_id = NULL, updated_at = ?, version = version + 1
		WHERE workspace_id = ? AND id = ?`,
		domain.TaskStatusReady, now, s.workspaceID, taskID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO events (id, workspace_id, task_id, execution_id, actor_type, actor_id, type, payload, request_id, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, '{}', ?, ?)`,
		domain.NewID(), s.workspaceID, taskID, nullableString(lease.ExecutionID), actor.Type, actor.ID,
		"task.released", requestID, now); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) CompleteTask(ctx context.Context, taskID string, actor domain.Actor, requestID string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, found, err := idempotentEvent(ctx, tx, s.workspaceID, taskID, requestID, "task.completed"); err != nil {
		return err
	} else if found {
		return nil
	}
	lease, err := activeLeaseForActor(ctx, tx, s.workspaceID, taskID, actor)
	if err != nil && actor.Type == domain.ActorAgent {
		return err
	}
	now := time.Now().UTC()
	if lease.ID != "" {
		if _, err := tx.ExecContext(ctx, `UPDATE leases SET status = ? WHERE id = ?`, domain.LeaseReleased, lease.ID); err != nil {
			return fmt.Errorf("complete task: release active lease: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `UPDATE executions SET status = ?, ended_at = ? WHERE id = ?`, domain.ExecutionCompleted, now, lease.ExecutionID); err != nil {
			return fmt.Errorf("complete task: finish execution: %w", err)
		}
	}
	res, err := tx.ExecContext(ctx, `
		UPDATE tasks SET status = ?, progress = 100, owner_agent_id = NULL,
			version = version + 1, updated_at = ?
		WHERE workspace_id = ? AND id = ?`,
		domain.TaskStatusDone, now, s.workspaceID, taskID)
	if err != nil {
		return err
	}
	if err := requireRowsAffected(res); err != nil {
		if errors.Is(err, ErrNotFound) {
			return ErrNotFound
		}
		return fmt.Errorf("complete task: verify task update: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO events (id, workspace_id, task_id, execution_id, actor_type, actor_id, type, payload, request_id, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, '{}', ?, ?)`,
		domain.NewID(), s.workspaceID, taskID, nullableString(lease.ExecutionID), actor.Type, actor.ID,
		"task.completed", requestID, now); err != nil {
		return err
	}
	return tx.Commit()
}

func requireRowsAffected(result sql.Result) error {
	affected, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if affected == 0 {
		return ErrNotFound
	}
	return nil
}

func activeLeaseForActor(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, workspaceID, taskID string, actor domain.Actor) (domain.Lease, error) {
	if actor.Type != domain.ActorAgent {
		return domain.Lease{}, nil
	}
	now := time.Now().UTC()
	var lease domain.Lease
	err := q.QueryRowContext(ctx, `
		SELECT id, workspace_id, task_id, execution_id, agent_id, lease_until, heartbeat_at, status, created_at
		FROM leases
		WHERE workspace_id = ? AND task_id = ? AND agent_id = ? AND status = ?
		ORDER BY created_at DESC LIMIT 1`,
		workspaceID, taskID, actor.ID, domain.LeaseActive,
	).Scan(&lease.ID, &lease.WorkspaceID, &lease.TaskID, &lease.ExecutionID, &lease.AgentID,
		&lease.LeaseUntil, &lease.HeartbeatAt, &lease.Status, &lease.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Lease{}, ErrLeaseRequired
	}
	if err != nil {
		return domain.Lease{}, err
	}
	if lease.LeaseUntil.Before(now) {
		return domain.Lease{}, ErrLeaseRequired
	}
	return lease, nil
}

func nullableString(v string) any {
	if v == "" {
		return nil
	}
	return v
}

func nonNilStrings(v []string) []string {
	if v == nil {
		return []string{}
	}
	return v
}

func (s *Store) ActiveExecution(ctx context.Context, taskID string) (domain.Execution, domain.Lease, error) {
	var lease domain.Lease
	err := s.db.QueryRowContext(ctx, `
		SELECT id, workspace_id, task_id, execution_id, agent_id, lease_until, heartbeat_at, status, created_at
		FROM leases WHERE workspace_id = ? AND task_id = ? AND status = ? AND lease_until > ?
		ORDER BY created_at DESC LIMIT 1`,
		s.workspaceID, taskID, domain.LeaseActive, time.Now().UTC(),
	).Scan(&lease.ID, &lease.WorkspaceID, &lease.TaskID, &lease.ExecutionID, &lease.AgentID,
		&lease.LeaseUntil, &lease.HeartbeatAt, &lease.Status, &lease.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Execution{}, domain.Lease{}, ErrNotFound
	}
	if err != nil {
		return domain.Execution{}, domain.Lease{}, err
	}
	var e domain.Execution
	err = s.db.QueryRowContext(ctx, `
		SELECT id, workspace_id, task_id, subtask_id, agent_id, session_external_id,
		       title, summary, status, started_at, ended_at, created_at
		FROM executions WHERE id = ?`, lease.ExecutionID,
	).Scan(&e.ID, &e.WorkspaceID, &e.TaskID, &e.SubtaskID, &e.AgentID, &e.SessionExternalID,
		&e.Title, &e.Summary, &e.Status, &e.StartedAt, &e.EndedAt, &e.CreatedAt)
	return e, lease, err
}

func (s *Store) eventByRequestID(ctx context.Context, requestID string) (domain.Event, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, workspace_id, task_id, execution_id, actor_type, actor_id, type, payload, request_id, created_at
		FROM events WHERE workspace_id = ? AND request_id = ?`, s.workspaceID, requestID)
	e, err := scanEvent(row)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Event{}, ErrNotFound
	}
	return e, err
}

func scanEvent(row scanner) (domain.Event, error) {
	var e domain.Event
	var payload string
	err := row.Scan(&e.ID, &e.WorkspaceID, &e.TaskID, &e.ExecutionID, &e.ActorType,
		&e.ActorID, &e.Type, &payload, &e.RequestID, &e.CreatedAt)
	if err != nil {
		return domain.Event{}, err
	}
	_ = json.Unmarshal([]byte(payload), &e.Payload)
	return e, nil
}
