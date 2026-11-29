package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/RayLSun/shendu/internal/domain"
)

// idempotentEvent returns the event previously recorded for a request key.
// Reusing a key for another operation or task is a client error rather than a
// surprising replay of an unrelated response.
func idempotentEvent(ctx context.Context, q queryer, workspaceID, taskID, requestID, expectedType string) (domain.Event, bool, error) {
	if requestID == "" {
		return domain.Event{}, false, nil
	}
	row := q.QueryRowContext(ctx, `
		SELECT id, workspace_id, task_id, execution_id, actor_type, actor_id,
		       type, payload, request_id, created_at
		FROM events WHERE workspace_id = ? AND request_id = ?`, workspaceID, requestID)
	event, err := scanEvent(row)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Event{}, false, nil
	}
	if err != nil {
		return domain.Event{}, false, err
	}
	if event.Type != expectedType {
		return domain.Event{}, false, fmt.Errorf("%w: idempotency key already used by %s", ErrConflict, event.Type)
	}
	if taskID != "" && event.TaskID != taskID {
		return domain.Event{}, false, fmt.Errorf("%w: idempotency key belongs to another task", ErrConflict)
	}
	return event, true, nil
}

func payloadString(event domain.Event, key string) string {
	value, _ := event.Payload[key].(string)
	return value
}

func getExecutionByID(ctx context.Context, q queryer, workspaceID, executionID string) (domain.Execution, error) {
	row := q.QueryRowContext(ctx, `
		SELECT id, workspace_id, task_id, subtask_id, agent_id, session_external_id,
		       title, summary, status, started_at, ended_at, created_at
		FROM executions WHERE workspace_id = ? AND id = ?`, workspaceID, executionID)
	execution, err := scanExecution(row)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Execution{}, ErrNotFound
	}
	return execution, err
}

func getLeaseByID(ctx context.Context, q queryer, workspaceID, leaseID string) (domain.Lease, error) {
	var lease domain.Lease
	err := q.QueryRowContext(ctx, `
		SELECT id, workspace_id, task_id, execution_id, agent_id, lease_until,
		       heartbeat_at, status, created_at
		FROM leases WHERE workspace_id = ? AND id = ?`, workspaceID, leaseID,
	).Scan(&lease.ID, &lease.WorkspaceID, &lease.TaskID, &lease.ExecutionID,
		&lease.AgentID, &lease.LeaseUntil, &lease.HeartbeatAt, &lease.Status, &lease.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Lease{}, ErrNotFound
	}
	return lease, err
}

func getHandoff(ctx context.Context, q queryer, workspaceID, taskID, handoffID string) (domain.Handoff, error) {
	row := q.QueryRowContext(ctx, `
		SELECT id, workspace_id, task_id, execution_id, goal, status_summary,
		       completed, in_progress, blockers, failed_attempts, next_actions,
		       important_files, risks, created_by, created_at
		FROM handoffs WHERE workspace_id = ? AND task_id = ? AND id = ?`,
		workspaceID, taskID, handoffID)
	handoff, err := scanHandoff(row)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Handoff{}, ErrNotFound
	}
	return handoff, err
}
