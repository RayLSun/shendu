package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/RayLSun/shendu/internal/domain"
)

func (s *Store) CreateTask(ctx context.Context, actor domain.Actor, req domain.CreateTaskRequest, requestID string) (domain.Task, error) {
	title := strings.TrimSpace(req.Title)
	if title == "" {
		return domain.Task{}, fmt.Errorf("%w: title is required", ErrConflict)
	}
	status := req.Status
	if status == "" {
		status = domain.TaskStatusPlanned
	}
	if !validTaskStatus(status) {
		return domain.Task{}, fmt.Errorf("%w: invalid task status %q", ErrConflict, status)
	}
	priority := req.Priority
	if priority == "" {
		priority = "medium"
	}
	district := req.District
	if district == "" {
		district = "technology"
	}
	scale := req.Scale
	if scale == "" {
		scale = "standard"
	}
	if actor.ID == "" {
		actor.ID = s.ownerID
	}
	if actor.Type == "" {
		actor.Type = domain.ActorUser
	}

	now := time.Now().UTC()
	taskID := domain.NewID()
	task := domain.Task{
		ID:                 taskID,
		WorkspaceID:        s.workspaceID,
		Title:              title,
		Slug:               "task-" + taskID[:8],
		Summary:            strings.TrimSpace(req.Summary),
		Brief:              strings.TrimSpace(req.Brief),
		AcceptanceCriteria: strings.TrimSpace(req.AcceptanceCriteria),
		Status:             status,
		Priority:           priority,
		District:           district,
		Scale:              scale,
		Progress:           0,
		Version:            1,
		CreatedAt:          now,
		UpdatedAt:          now,
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.Task{}, err
	}
	defer tx.Rollback()
	if existing, found, err := idempotentEvent(ctx, tx, s.workspaceID, "", requestID, "task.created"); err != nil {
		return domain.Task{}, err
	} else if found {
		taskID := payloadString(existing, "task_id")
		if taskID == "" {
			return domain.Task{}, fmt.Errorf("%w: malformed task creation replay", ErrConflict)
		}
		return getTask(ctx, tx, s.workspaceID, taskID)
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
		return domain.Task{}, fmt.Errorf("create task: %w", err)
	}
	for index, item := range req.Subtasks {
		title := strings.TrimSpace(item)
		if title == "" {
			continue
		}
		subtaskID := domain.NewID()
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO subtasks (
				id, workspace_id, task_id, title, status, sort_order, created_at, updated_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
			subtaskID, s.workspaceID, task.ID, title, domain.TaskStatusPlanned, index, now, now,
		); err != nil {
			return domain.Task{}, fmt.Errorf("create subtask: %w", err)
		}
	}
	seenDependencies := make(map[string]struct{})
	for _, dependencyID := range req.Dependencies {
		dependencyID = strings.TrimSpace(dependencyID)
		if dependencyID == "" {
			continue
		}
		if dependencyID == task.ID {
			return domain.Task{}, fmt.Errorf("%w: task cannot depend on itself", ErrConflict)
		}
		if _, duplicate := seenDependencies[dependencyID]; duplicate {
			continue
		}
		if _, err := getTask(ctx, tx, s.workspaceID, dependencyID); err != nil {
			if errors.Is(err, ErrNotFound) {
				return domain.Task{}, fmt.Errorf("%w: dependency %s does not exist", ErrConflict, dependencyID)
			}
			return domain.Task{}, err
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO task_dependencies (workspace_id, task_id, depends_on_id, created_at)
			VALUES (?, ?, ?, ?)`, s.workspaceID, task.ID, dependencyID, now); err != nil {
			return domain.Task{}, fmt.Errorf("create task dependency: %w", err)
		}
		seenDependencies[dependencyID] = struct{}{}
	}

	payload := map[string]any{
		"task_id": task.ID, "title": task.Title, "district": task.District, "scale": task.Scale,
		"dependencies": req.Dependencies,
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO events (id, workspace_id, task_id, actor_type, actor_id, type, payload, request_id, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		domain.NewID(), s.workspaceID, task.ID, actor.Type, actor.ID, "task.created",
		mustJSON(payload), requestID, now,
	); err != nil {
		return domain.Task{}, fmt.Errorf("record task creation: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return domain.Task{}, err
	}
	return task, nil
}

func validTaskStatus(status string) bool {
	switch status {
	case domain.TaskStatusPlanned, domain.TaskStatusReady, domain.TaskStatusActive,
		domain.TaskStatusBlocked, domain.TaskStatusReview, domain.TaskStatusDone,
		domain.TaskStatusArchived:
		return true
	default:
		return false
	}
}
