package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/RayLSun/shendu/internal/domain"
)

func validSubtaskStatus(status string) bool {
	switch status {
	case domain.TaskStatusPlanned, domain.TaskStatusReady, domain.TaskStatusActive,
		domain.TaskStatusBlocked, domain.TaskStatusReview, domain.TaskStatusDone:
		return true
	default:
		return false
	}
}

func (s *Store) AddSubtask(ctx context.Context, taskID string, actor domain.Actor, req domain.CreateSubtaskRequest, requestID string) (domain.Subtask, error) {
	title := strings.TrimSpace(req.Title)
	if title == "" {
		return domain.Subtask{}, fmt.Errorf("%w: subtask title is required", ErrConflict)
	}
	status := req.Status
	if status == "" {
		status = domain.TaskStatusPlanned
	}
	if !validSubtaskStatus(status) {
		return domain.Subtask{}, fmt.Errorf("%w: invalid subtask status %q", ErrConflict, status)
	}
	if actor.ID == "" {
		actor = domain.Actor{Type: domain.ActorUser, ID: s.ownerID}
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.Subtask{}, err
	}
	defer tx.Rollback()
	if existing, found, err := idempotentEvent(ctx, tx, s.workspaceID, taskID, requestID, "subtask.created"); err != nil {
		return domain.Subtask{}, err
	} else if found {
		return getSubtask(ctx, tx, s.workspaceID, taskID, payloadString(existing, "subtask_id"))
	}
	if _, err := getTask(ctx, tx, s.workspaceID, taskID); err != nil {
		return domain.Subtask{}, err
	}

	order := 0
	if req.Order != nil {
		order = *req.Order
	} else {
		if err := tx.QueryRowContext(ctx, `
			SELECT COALESCE(MAX(sort_order), -1) + 1 FROM subtasks
			WHERE workspace_id = ? AND task_id = ?`, s.workspaceID, taskID).Scan(&order); err != nil {
			return domain.Subtask{}, err
		}
	}
	now := time.Now().UTC()
	subtask := domain.Subtask{
		ID:          domain.NewID(),
		WorkspaceID: s.workspaceID,
		TaskID:      taskID,
		Title:       title,
		Description: strings.TrimSpace(req.Description),
		Status:      status,
		Order:       order,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	if status == domain.TaskStatusDone {
		subtask.CompletedAt = &now
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO subtasks (
			id, workspace_id, task_id, title, description, status, sort_order,
			created_at, updated_at, completed_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		subtask.ID, subtask.WorkspaceID, subtask.TaskID, subtask.Title, subtask.Description,
		subtask.Status, subtask.Order, subtask.CreatedAt, subtask.UpdatedAt, subtask.CompletedAt,
	); err != nil {
		return domain.Subtask{}, fmt.Errorf("create subtask: %w", err)
	}
	payload := mustJSON(map[string]any{"subtask_id": subtask.ID, "title": subtask.Title, "status": subtask.Status})
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO events (id, workspace_id, task_id, actor_type, actor_id, type, payload, request_id, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		domain.NewID(), s.workspaceID, taskID, actor.Type, actor.ID, "subtask.created", payload, requestID, now,
	); err != nil {
		return domain.Subtask{}, err
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE tasks SET version = version + 1, updated_at = ? WHERE workspace_id = ? AND id = ?`,
		now, s.workspaceID, taskID); err != nil {
		return domain.Subtask{}, err
	}
	if err := tx.Commit(); err != nil {
		return domain.Subtask{}, err
	}
	return subtask, nil
}

func (s *Store) UpdateSubtask(ctx context.Context, taskID, subtaskID string, actor domain.Actor, req domain.UpdateSubtaskRequest, requestID string) (domain.Subtask, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.Subtask{}, err
	}
	defer tx.Rollback()
	if existing, found, err := idempotentEvent(ctx, tx, s.workspaceID, taskID, requestID, "subtask.updated"); err != nil {
		return domain.Subtask{}, err
	} else if found {
		return getSubtask(ctx, tx, s.workspaceID, taskID, payloadString(existing, "subtask_id"))
	}
	subtask, err := getSubtask(ctx, tx, s.workspaceID, taskID, subtaskID)
	if err != nil {
		return domain.Subtask{}, err
	}
	if req.Title != nil {
		subtask.Title = strings.TrimSpace(*req.Title)
		if subtask.Title == "" {
			return domain.Subtask{}, fmt.Errorf("%w: subtask title is required", ErrConflict)
		}
	}
	if req.Description != nil {
		subtask.Description = strings.TrimSpace(*req.Description)
	}
	if req.Order != nil {
		subtask.Order = *req.Order
	}
	if req.Status != nil {
		if !validSubtaskStatus(*req.Status) {
			return domain.Subtask{}, fmt.Errorf("%w: invalid subtask status %q", ErrConflict, *req.Status)
		}
		subtask.Status = *req.Status
	}
	now := time.Now().UTC()
	if subtask.Status == domain.TaskStatusDone {
		if subtask.CompletedAt == nil {
			subtask.CompletedAt = &now
		}
	} else {
		subtask.CompletedAt = nil
	}
	subtask.UpdatedAt = now
	if _, err := tx.ExecContext(ctx, `
		UPDATE subtasks SET title = ?, description = ?, status = ?, sort_order = ?,
			updated_at = ?, completed_at = ? WHERE workspace_id = ? AND id = ?`,
		subtask.Title, subtask.Description, subtask.Status, subtask.Order, subtask.UpdatedAt,
		subtask.CompletedAt, s.workspaceID, subtask.ID,
	); err != nil {
		return domain.Subtask{}, err
	}
	payload := mustJSON(map[string]any{"subtask_id": subtask.ID, "title": subtask.Title, "status": subtask.Status})
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO events (id, workspace_id, task_id, actor_type, actor_id, type, payload, request_id, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		domain.NewID(), s.workspaceID, taskID, actor.Type, actor.ID, "subtask.updated", payload, requestID, now,
	); err != nil {
		return domain.Subtask{}, err
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE tasks SET version = version + 1, updated_at = ? WHERE workspace_id = ? AND id = ?`,
		now, s.workspaceID, taskID); err != nil {
		return domain.Subtask{}, err
	}
	if err := tx.Commit(); err != nil {
		return domain.Subtask{}, err
	}
	return subtask, nil
}

func getSubtask(ctx context.Context, q queryer, workspaceID, taskID, subtaskID string) (domain.Subtask, error) {
	var st domain.Subtask
	err := q.QueryRowContext(ctx, `
		SELECT id, workspace_id, task_id, title, description, status, sort_order,
		       created_at, updated_at, completed_at
		FROM subtasks WHERE workspace_id = ? AND task_id = ? AND id = ?`,
		workspaceID, taskID, subtaskID,
	).Scan(&st.ID, &st.WorkspaceID, &st.TaskID, &st.Title, &st.Description, &st.Status,
		&st.Order, &st.CreatedAt, &st.UpdatedAt, &st.CompletedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Subtask{}, ErrNotFound
	}
	return st, err
}

func (s *Store) CreateDecision(ctx context.Context, taskID string, actor domain.Actor, req domain.CreateDecisionRequest, requestID string) (domain.Decision, error) {
	title := strings.TrimSpace(req.Title)
	decisionText := strings.TrimSpace(req.Decision)
	if title == "" || decisionText == "" {
		return domain.Decision{}, fmt.Errorf("%w: decision title and decision are required", ErrConflict)
	}
	if actor.ID == "" {
		actor = domain.Actor{Type: domain.ActorUser, ID: s.ownerID}
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.Decision{}, err
	}
	defer tx.Rollback()
	if existing, found, err := idempotentEvent(ctx, tx, s.workspaceID, taskID, requestID, "decision.recorded"); err != nil {
		return domain.Decision{}, err
	} else if found {
		return getDecision(ctx, tx, s.workspaceID, taskID, payloadString(existing, "decision_id"))
	}
	if _, err := getTask(ctx, tx, s.workspaceID, taskID); err != nil {
		return domain.Decision{}, err
	}
	now := time.Now().UTC()
	decision := domain.Decision{
		ID:          domain.NewID(),
		WorkspaceID: s.workspaceID,
		TaskID:      taskID,
		Title:       title,
		Context:     strings.TrimSpace(req.Context),
		Decision:    decisionText,
		Rationale:   strings.TrimSpace(req.Rationale),
		CreatedBy:   actor.ID,
		CreatedAt:   now,
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO decisions (id, workspace_id, task_id, title, context, decision, rationale, created_by, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		decision.ID, decision.WorkspaceID, decision.TaskID, decision.Title, decision.Context,
		decision.Decision, decision.Rationale, decision.CreatedBy, decision.CreatedAt,
	); err != nil {
		return domain.Decision{}, err
	}
	payload := mustJSON(map[string]any{"decision_id": decision.ID, "title": decision.Title})
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO events (id, workspace_id, task_id, actor_type, actor_id, type, payload, request_id, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		domain.NewID(), s.workspaceID, taskID, actor.Type, actor.ID, "decision.recorded", payload, requestID, now,
	); err != nil {
		return domain.Decision{}, err
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE tasks SET version = version + 1, updated_at = ? WHERE workspace_id = ? AND id = ?`,
		now, s.workspaceID, taskID); err != nil {
		return domain.Decision{}, err
	}
	if err := tx.Commit(); err != nil {
		return domain.Decision{}, err
	}
	return decision, nil
}

func getDecision(ctx context.Context, q queryer, workspaceID, taskID, decisionID string) (domain.Decision, error) {
	var d domain.Decision
	err := q.QueryRowContext(ctx, `
		SELECT id, workspace_id, task_id, title, context, decision, rationale, created_by, created_at
		FROM decisions WHERE workspace_id = ? AND task_id = ? AND id = ?`,
		workspaceID, taskID, decisionID,
	).Scan(&d.ID, &d.WorkspaceID, &d.TaskID, &d.Title, &d.Context, &d.Decision,
		&d.Rationale, &d.CreatedBy, &d.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Decision{}, ErrNotFound
	}
	return d, err
}

func (s *Store) RegisterArtifact(ctx context.Context, taskID string, actor domain.Actor, req domain.CreateArtifactRequest, requestID string) (domain.Artifact, domain.Event, error) {
	return s.registerArtifact(ctx, taskID, actor, req, requestID, "artifact.registered")
}

func (s *Store) RegisterTranscript(ctx context.Context, taskID string, actor domain.Actor, req domain.CreateArtifactRequest, requestID string) (domain.Artifact, domain.Event, error) {
	return s.registerArtifact(ctx, taskID, actor, req, requestID, "transcript.imported")
}

func (s *Store) registerArtifact(ctx context.Context, taskID string, actor domain.Actor, req domain.CreateArtifactRequest, requestID, eventType string) (domain.Artifact, domain.Event, error) {
	kind := strings.TrimSpace(req.Kind)
	title := strings.TrimSpace(req.Title)
	uri := strings.TrimSpace(req.URI)
	if kind == "" || title == "" || uri == "" {
		return domain.Artifact{}, domain.Event{}, fmt.Errorf("%w: artifact kind, title, and uri are required", ErrConflict)
	}
	if actor.ID == "" {
		actor = domain.Actor{Type: domain.ActorUser, ID: s.ownerID}
	}
	metadata := "{}"
	if req.Metadata != nil {
		data, err := json.Marshal(req.Metadata)
		if err != nil {
			return domain.Artifact{}, domain.Event{}, fmt.Errorf("%w: artifact metadata: %v", ErrConflict, err)
		}
		metadata = string(data)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.Artifact{}, domain.Event{}, err
	}
	defer tx.Rollback()
	if existing, found, err := idempotentEvent(ctx, tx, s.workspaceID, taskID, requestID, eventType); err != nil {
		return domain.Artifact{}, domain.Event{}, err
	} else if found {
		artifact, err := s.getArtifactInTx(ctx, tx, taskID, payloadString(existing, "artifact_id"))
		return artifact, existing, err
	}
	if _, err := getTask(ctx, tx, s.workspaceID, taskID); err != nil {
		return domain.Artifact{}, domain.Event{}, err
	}
	if req.ExecutionID != nil && *req.ExecutionID != "" {
		var count int
		if err := tx.QueryRowContext(ctx, `
			SELECT COUNT(*) FROM executions WHERE workspace_id = ? AND task_id = ? AND id = ?`,
			s.workspaceID, taskID, *req.ExecutionID).Scan(&count); err != nil {
			return domain.Artifact{}, domain.Event{}, err
		}
		if count == 0 {
			return domain.Artifact{}, domain.Event{}, fmt.Errorf("%w: execution does not belong to task", ErrConflict)
		}
	}
	now := time.Now().UTC()
	artifact := domain.Artifact{
		ID:          domain.NewID(),
		WorkspaceID: s.workspaceID,
		TaskID:      taskID,
		ExecutionID: req.ExecutionID,
		Kind:        kind,
		Title:       title,
		URI:         uri,
		Metadata:    metadata,
		CreatedAt:   now,
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO artifacts (id, workspace_id, task_id, execution_id, kind, title, uri, metadata, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		artifact.ID, artifact.WorkspaceID, artifact.TaskID, artifact.ExecutionID,
		artifact.Kind, artifact.Title, artifact.URI, artifact.Metadata, artifact.CreatedAt,
	); err != nil {
		return domain.Artifact{}, domain.Event{}, err
	}
	event := domain.Event{
		ID:          domain.NewID(),
		WorkspaceID: s.workspaceID,
		TaskID:      taskID,
		ExecutionID: req.ExecutionID,
		ActorType:   actor.Type,
		ActorID:     actor.ID,
		Type:        eventType,
		Payload:     map[string]any{"artifact_id": artifact.ID, "kind": artifact.Kind, "title": artifact.Title, "uri": artifact.URI},
		RequestID:   requestID,
		CreatedAt:   now,
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO events (id, workspace_id, task_id, execution_id, actor_type, actor_id, type, payload, request_id, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		event.ID, event.WorkspaceID, event.TaskID, event.ExecutionID, event.ActorType,
		event.ActorID, event.Type, mustJSON(event.Payload), event.RequestID, event.CreatedAt,
	); err != nil {
		return domain.Artifact{}, domain.Event{}, err
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE tasks SET version = version + 1, updated_at = ? WHERE workspace_id = ? AND id = ?`,
		now, s.workspaceID, taskID); err != nil {
		return domain.Artifact{}, domain.Event{}, err
	}
	if err := tx.Commit(); err != nil {
		return domain.Artifact{}, domain.Event{}, err
	}
	return artifact, event, nil
}

func (s *Store) GetArtifact(ctx context.Context, taskID, artifactID string) (domain.Artifact, error) {
	return s.getArtifact(ctx, s.db, taskID, artifactID)
}

func (s *Store) getArtifactInTx(ctx context.Context, q queryer, taskID, artifactID string) (domain.Artifact, error) {
	return s.getArtifact(ctx, q, taskID, artifactID)
}

func (s *Store) getArtifact(ctx context.Context, q queryer, taskID, artifactID string) (domain.Artifact, error) {
	var a domain.Artifact
	err := q.QueryRowContext(ctx, `
		SELECT id, workspace_id, task_id, execution_id, kind, title, uri, metadata, created_at
		FROM artifacts WHERE workspace_id = ? AND task_id = ? AND id = ?`,
		s.workspaceID, taskID, artifactID,
	).Scan(&a.ID, &a.WorkspaceID, &a.TaskID, &a.ExecutionID, &a.Kind, &a.Title,
		&a.URI, &a.Metadata, &a.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Artifact{}, ErrNotFound
	}
	return a, err
}

func (s *Store) EventByRequestID(ctx context.Context, requestID string) (domain.Event, error) {
	if strings.TrimSpace(requestID) == "" {
		return domain.Event{}, ErrNotFound
	}
	return s.eventByRequestID(ctx, requestID)
}

func (s *Store) ListEventsAfter(ctx context.Context, sequence int64, limit int) ([]domain.StreamEvent, error) {
	if sequence < 0 {
		sequence = 0
	}
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT rowid, id, workspace_id, task_id, execution_id, actor_type, actor_id,
		       type, payload, request_id, created_at
		FROM events WHERE workspace_id = ? AND rowid > ?
		ORDER BY rowid ASC LIMIT ?`, s.workspaceID, sequence, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]domain.StreamEvent, 0)
	for rows.Next() {
		var item domain.StreamEvent
		var payload string
		if err := rows.Scan(&item.Sequence, &item.Event.ID, &item.Event.WorkspaceID,
			&item.Event.TaskID, &item.Event.ExecutionID, &item.Event.ActorType,
			&item.Event.ActorID, &item.Event.Type, &payload, &item.Event.RequestID,
			&item.Event.CreatedAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(payload), &item.Event.Payload)
		if item.Event.Payload == nil {
			item.Event.Payload = map[string]any{}
		}
		result = append(result, item)
	}
	return result, rows.Err()
}

func (s *Store) AddDependencies(ctx context.Context, taskID string, dependencies []string, createdBy string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := getTask(ctx, tx, s.workspaceID, taskID); err != nil {
		return err
	}
	now := time.Now().UTC()
	seen := map[string]struct{}{}
	for _, dep := range dependencies {
		dep = strings.TrimSpace(dep)
		if dep == "" || dep == taskID {
			if dep == taskID {
				return fmt.Errorf("%w: task cannot depend on itself", ErrConflict)
			}
			continue
		}
		if _, exists := seen[dep]; exists {
			continue
		}
		seen[dep] = struct{}{}
		if _, err := getTask(ctx, tx, s.workspaceID, dep); err != nil {
			if errors.Is(err, ErrNotFound) {
				return fmt.Errorf("%w: dependency %s does not exist", ErrConflict, dep)
			}
			return err
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT OR IGNORE INTO task_dependencies (workspace_id, task_id, depends_on_id, created_at)
			VALUES (?, ?, ?, ?)`, s.workspaceID, taskID, dep, now); err != nil {
			return err
		}
	}
	if len(seen) > 0 {
		if _, err := tx.ExecContext(ctx, `
			UPDATE tasks SET version = version + 1, updated_at = ? WHERE workspace_id = ? AND id = ?`,
			now, s.workspaceID, taskID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) ListDependencies(ctx context.Context) ([]domain.TaskDependency, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT task_id, depends_on_id, created_at FROM task_dependencies
		WHERE workspace_id = ? ORDER BY created_at ASC, task_id ASC, depends_on_id ASC`, s.workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]domain.TaskDependency, 0)
	for rows.Next() {
		var item domain.TaskDependency
		if err := rows.Scan(&item.TaskID, &item.DependsOnID, &item.CreatedAt); err != nil {
			return nil, err
		}
		result = append(result, item)
	}
	return result, rows.Err()
}

func (s *Store) DependencyMap(ctx context.Context) (map[string][]string, error) {
	items, err := s.ListDependencies(ctx)
	if err != nil {
		return nil, err
	}
	result := make(map[string][]string)
	for _, item := range items {
		result[item.TaskID] = append(result[item.TaskID], item.DependsOnID)
	}
	return result, nil
}
