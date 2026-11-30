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

const exportFormatVersion = 1

func (s *Store) ExportWorkspace(ctx context.Context) (domain.ExportPackage, error) {
	workspace, err := s.Workspace(ctx)
	if err != nil {
		return domain.ExportPackage{}, err
	}
	agents, err := s.listAgents(ctx)
	if err != nil {
		return domain.ExportPackage{}, err
	}
	tasks, err := s.ListTasks(ctx)
	if err != nil {
		return domain.ExportPackage{}, err
	}

	pkg := domain.ExportPackage{
		FormatVersion: exportFormatVersion,
		ExportedAt:    time.Now().UTC(),
		Workspace:     workspace,
		Agents:        agents,
		Tasks:         tasks,
		Subtasks:      make([]domain.Subtask, 0),
		Executions:    make([]domain.Execution, 0),
		Events:        make([]domain.Event, 0),
		Decisions:     make([]domain.Decision, 0),
		Artifacts:     make([]domain.Artifact, 0),
		Handoffs:      make([]domain.Handoff, 0),
		Dependencies:  make([]domain.TaskDependency, 0),
		ProjectLinks:  make([]domain.ProjectLink, 0),
		AgentSessions: make([]domain.AgentSession, 0),
		AgentEvents:   make([]domain.AgentEventRecord, 0),
	}

	for _, task := range tasks {
		subtasks, err := s.ListSubtasks(ctx, task.ID)
		if err != nil {
			return domain.ExportPackage{}, err
		}
		pkg.Subtasks = append(pkg.Subtasks, subtasks...)

		executions, err := s.ListExecutions(ctx, task.ID)
		if err != nil {
			return domain.ExportPackage{}, err
		}
		pkg.Executions = append(pkg.Executions, executions...)

		events, err := s.ListAllEvents(ctx, task.ID)
		if err != nil {
			return domain.ExportPackage{}, err
		}
		pkg.Events = append(pkg.Events, events...)

		decisions, err := s.ListDecisions(ctx, task.ID)
		if err != nil {
			return domain.ExportPackage{}, err
		}
		pkg.Decisions = append(pkg.Decisions, decisions...)

		artifacts, err := s.ListArtifacts(ctx, task.ID)
		if err != nil {
			return domain.ExportPackage{}, err
		}
		pkg.Artifacts = append(pkg.Artifacts, artifacts...)

		handoffs, err := s.listHandoffs(ctx, task.ID)
		if err != nil {
			return domain.ExportPackage{}, err
		}
		pkg.Handoffs = append(pkg.Handoffs, handoffs...)
	}

	dependencies, err := s.ListDependencies(ctx)
	if err != nil {
		return domain.ExportPackage{}, err
	}
	pkg.Dependencies = dependencies

	projectLinks, err := s.listProjectLinks(ctx)
	if err != nil {
		return domain.ExportPackage{}, err
	}
	pkg.ProjectLinks = projectLinks

	agentSessions, err := s.listAgentSessions(ctx)
	if err != nil {
		return domain.ExportPackage{}, err
	}
	pkg.AgentSessions = agentSessions

	agentEvents, err := s.listAgentEventRecords(ctx)
	if err != nil {
		return domain.ExportPackage{}, err
	}
	pkg.AgentEvents = agentEvents
	return pkg, nil
}

func (s *Store) listProjectLinks(ctx context.Context) ([]domain.ProjectLink, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, workspace_id, task_id, project_key, root_path, canonical_remote,
		       title, created_at, updated_at
		FROM project_links
		WHERE workspace_id = ?
		ORDER BY created_at ASC, id ASC`, s.workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	result := make([]domain.ProjectLink, 0)
	for rows.Next() {
		var item domain.ProjectLink
		if err := rows.Scan(&item.ID, &item.WorkspaceID, &item.TaskID, &item.ProjectKey,
			&item.RootPath, &item.CanonicalRemote, &item.Title, &item.CreatedAt,
			&item.UpdatedAt); err != nil {
			return nil, err
		}
		result = append(result, item)
	}
	return result, rows.Err()
}

func (s *Store) listAgentSessions(ctx context.Context) ([]domain.AgentSession, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, workspace_id, task_id, execution_id, agent_id, host_id,
		       external_session_id, status, started_at, last_seen_at, ended_at
		FROM agent_sessions
		WHERE workspace_id = ?
		ORDER BY started_at ASC, id ASC`, s.workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	result := make([]domain.AgentSession, 0)
	for rows.Next() {
		var item domain.AgentSession
		var taskID, executionID sql.NullString
		var startedAt, lastSeenAt, endedAt sql.NullTime
		if err := rows.Scan(&item.ID, &item.WorkspaceID, &taskID, &executionID,
			&item.AgentID, &item.HostID, &item.ExternalSessionID, &item.Status,
			&startedAt, &lastSeenAt, &endedAt); err != nil {
			return nil, err
		}
		item.TaskID = nullStringPtr(taskID)
		item.ExecutionID = nullStringPtr(executionID)
		if startedAt.Valid {
			item.StartedAt = startedAt.Time
		}
		if lastSeenAt.Valid {
			item.LastSeenAt = lastSeenAt.Time
		}
		if endedAt.Valid {
			value := endedAt.Time
			item.EndedAt = &value
		}
		result = append(result, item)
	}
	return result, rows.Err()
}

func (s *Store) listAgentEventRecords(ctx context.Context) ([]domain.AgentEventRecord, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, workspace_id, task_id, execution_id, agent_session_id, agent_id,
		       event_type, idempotency_key, source, payload, occurred_at, created_at
		FROM agent_events
		WHERE workspace_id = ?
		ORDER BY created_at ASC, id ASC`, s.workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	result := make([]domain.AgentEventRecord, 0)
	for rows.Next() {
		var item domain.AgentEventRecord
		var taskID, executionID, sessionID sql.NullString
		var source, payload string
		if err := rows.Scan(&item.ID, &item.WorkspaceID, &taskID, &executionID,
			&sessionID, &item.AgentID, &item.EventType, &item.IdempotencyKey,
			&source, &payload, &item.OccurredAt, &item.CreatedAt); err != nil {
			return nil, err
		}
		item.TaskID = nullStringPtr(taskID)
		item.ExecutionID = nullStringPtr(executionID)
		item.AgentSessionID = nullStringPtr(sessionID)
		if err := json.Unmarshal([]byte(source), &item.Source); err != nil {
			return nil, fmt.Errorf("decode agent event %s source: %w", item.ID, err)
		}
		if err := json.Unmarshal([]byte(payload), &item.Payload); err != nil {
			return nil, fmt.Errorf("decode agent event %s payload: %w", item.ID, err)
		}
		if item.Payload == nil {
			item.Payload = map[string]any{}
		}
		result = append(result, item)
	}
	return result, rows.Err()
}

func nullStringPtr(value sql.NullString) *string {
	if !value.Valid {
		return nil
	}
	result := value.String
	return &result
}

func (s *Store) listAgents(ctx context.Context) ([]domain.Agent, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, workspace_id, name, kind, platform, scopes, last_seen_at, created_at
		FROM agents WHERE workspace_id = ? ORDER BY created_at ASC, id ASC`, s.workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	result := make([]domain.Agent, 0)
	for rows.Next() {
		agent, err := scanAgent(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, agent)
	}
	return result, rows.Err()
}

func (s *Store) listHandoffs(ctx context.Context, taskID string) ([]domain.Handoff, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, workspace_id, task_id, execution_id, goal, status_summary,
		       completed, in_progress, blockers, failed_attempts, next_actions,
		       important_files, risks, created_by, created_at
		FROM handoffs
		WHERE workspace_id = ? AND task_id = ?
		ORDER BY created_at ASC, id ASC`, s.workspaceID, taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	result := make([]domain.Handoff, 0)
	for rows.Next() {
		handoff, err := scanHandoff(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, handoff)
	}
	return result, rows.Err()
}

// ImportWorkspace replaces the active workspace with the exported package.
// Agent tokens and leases are intentionally excluded from exports. Agents must
// reconnect after an import, which prevents stale credentials from migrating
// between machines.
func (s *Store) ImportWorkspace(ctx context.Context, pkg domain.ExportPackage) error {
	if pkg.FormatVersion != exportFormatVersion {
		return fmt.Errorf("%w: unsupported export format version %d", ErrConflict, pkg.FormatVersion)
	}
	if s.workspaceID == "" {
		return fmt.Errorf("workspace is not initialized")
	}
	if err := validateExportPackage(pkg); err != nil {
		return fmt.Errorf("%w: %v", ErrConflict, err)
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	for _, query := range []string{
		`DELETE FROM leases WHERE workspace_id = ?`,
		`DELETE FROM agent_tokens WHERE workspace_id = ?`,
		`DELETE FROM agent_events WHERE workspace_id = ?`,
		`DELETE FROM agent_sessions WHERE workspace_id = ?`,
		`DELETE FROM project_links WHERE workspace_id = ?`,
		`DELETE FROM events WHERE workspace_id = ?`,
		`DELETE FROM artifacts WHERE workspace_id = ?`,
		`DELETE FROM decisions WHERE workspace_id = ?`,
		`DELETE FROM handoffs WHERE workspace_id = ?`,
		`DELETE FROM executions WHERE workspace_id = ?`,
		`DELETE FROM subtasks WHERE workspace_id = ?`,
		`DELETE FROM task_dependencies WHERE workspace_id = ?`,
		`DELETE FROM tasks WHERE workspace_id = ?`,
		`DELETE FROM agents WHERE workspace_id = ?`,
	} {
		if _, err := tx.ExecContext(ctx, query, s.workspaceID); err != nil {
			return fmt.Errorf("clear workspace: %w", err)
		}
	}

	now := time.Now().UTC()
	workspaceName := pkg.Workspace.Name
	if workspaceName == "" {
		workspaceName = "神都"
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE workspaces SET owner_id = ?, kind = ?, name = ?, description = ?, updated_at = ?
		WHERE id = ?`,
		fallback(pkg.Workspace.OwnerID, s.ownerID), domain.WorkspaceKindLocal,
		workspaceName, pkg.Workspace.Description, now, s.workspaceID,
	); err != nil {
		return fmt.Errorf("update workspace: %w", err)
	}

	for _, agent := range pkg.Agents {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO agents (id, workspace_id, name, kind, platform, scopes, last_seen_at, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
			agent.ID, s.workspaceID, agent.Name, fallback(agent.Kind, "generic"),
			fallback(agent.Platform, "unknown"), mustJSON(nonNilStrings(agent.Scopes)),
			agent.LastSeenAt, zeroTime(agent.CreatedAt, now),
		); err != nil {
			return fmt.Errorf("import agent %s: %w", agent.ID, err)
		}
	}

	for _, task := range pkg.Tasks {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO tasks (
				id, workspace_id, title, slug, summary, brief, acceptance_criteria,
				status, priority, district, scale, progress, version, owner_agent_id,
				current_handoff_id, created_at, updated_at, archived_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			task.ID, s.workspaceID, task.Title, task.Slug, task.Summary, task.Brief,
			task.AcceptanceCriteria, fallback(task.Status, domain.TaskStatusPlanned),
			fallback(task.Priority, "medium"), fallback(task.District, "technology"),
			fallback(task.Scale, "standard"), clampProgress(task.Progress),
			maxInt(task.Version, 1), task.OwnerAgentID, task.CurrentHandoffID,
			zeroTime(task.CreatedAt, now), zeroTime(task.UpdatedAt, now), task.ArchivedAt,
		); err != nil {
			return fmt.Errorf("import task %s: %w", task.ID, err)
		}
	}

	for _, dependency := range pkg.Dependencies {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO task_dependencies (workspace_id, task_id, depends_on_id, created_at)
			VALUES (?, ?, ?, ?)`,
			s.workspaceID, dependency.TaskID, dependency.DependsOnID, zeroTime(dependency.CreatedAt, now),
		); err != nil {
			return fmt.Errorf("import dependency %s -> %s: %w", dependency.TaskID, dependency.DependsOnID, err)
		}
	}

	for _, subtask := range pkg.Subtasks {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO subtasks (
				id, workspace_id, task_id, title, description, status, sort_order,
				created_at, updated_at, completed_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			subtask.ID, s.workspaceID, subtask.TaskID, subtask.Title, subtask.Description,
			fallback(subtask.Status, domain.TaskStatusPlanned), subtask.Order,
			zeroTime(subtask.CreatedAt, now), zeroTime(subtask.UpdatedAt, now), subtask.CompletedAt,
		); err != nil {
			return fmt.Errorf("import subtask %s: %w", subtask.ID, err)
		}
	}

	for _, execution := range pkg.Executions {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO executions (
				id, workspace_id, task_id, subtask_id, agent_id, session_external_id,
				title, summary, status, started_at, ended_at, created_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			execution.ID, s.workspaceID, execution.TaskID, execution.SubtaskID,
			execution.AgentID, execution.SessionExternalID, execution.Title, execution.Summary,
			execution.Status, zeroTime(execution.StartedAt, now), execution.EndedAt,
			zeroTime(execution.CreatedAt, now),
		); err != nil {
			return fmt.Errorf("import execution %s: %w", execution.ID, err)
		}
	}

	for _, link := range pkg.ProjectLinks {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO project_links (
				id, workspace_id, task_id, project_key, root_path, canonical_remote,
				title, created_at, updated_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			link.ID, s.workspaceID, link.TaskID, link.ProjectKey, link.RootPath,
			link.CanonicalRemote, link.Title, zeroTime(link.CreatedAt, now),
			zeroTime(link.UpdatedAt, now),
		); err != nil {
			return fmt.Errorf("import project link %s: %w", link.ID, err)
		}
	}

	for _, session := range pkg.AgentSessions {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO agent_sessions (
				id, workspace_id, task_id, execution_id, agent_id, host_id,
				external_session_id, status, started_at, last_seen_at, ended_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			session.ID, s.workspaceID, session.TaskID, session.ExecutionID,
			session.AgentID, session.HostID, session.ExternalSessionID,
			fallback(session.Status, domain.ExecutionRunning),
			zeroTime(session.StartedAt, now), zeroTime(session.LastSeenAt, now), session.EndedAt,
		); err != nil {
			return fmt.Errorf("import agent session %s: %w", session.ID, err)
		}
	}

	for _, event := range pkg.AgentEvents {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO agent_events (
				id, workspace_id, task_id, execution_id, agent_session_id, agent_id,
				event_type, idempotency_key, source, payload, occurred_at, created_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			event.ID, s.workspaceID, event.TaskID, event.ExecutionID, event.AgentSessionID,
			event.AgentID, event.EventType, event.IdempotencyKey, mustJSON(event.Source),
			mustJSON(nonNilMap(event.Payload)), zeroTime(event.OccurredAt, now),
			zeroTime(event.CreatedAt, now),
		); err != nil {
			return fmt.Errorf("import agent event %s: %w", event.ID, err)
		}
	}

	for _, event := range pkg.Events {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO events (
				id, workspace_id, task_id, execution_id, actor_type, actor_id,
				type, payload, request_id, created_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			event.ID, s.workspaceID, event.TaskID, event.ExecutionID, event.ActorType,
			event.ActorID, event.Type, mustJSON(event.Payload), event.RequestID,
			zeroTime(event.CreatedAt, now),
		); err != nil {
			return fmt.Errorf("import event %s: %w", event.ID, err)
		}
	}

	for _, decision := range pkg.Decisions {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO decisions (
				id, workspace_id, task_id, title, context, decision, rationale, created_by, created_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			decision.ID, s.workspaceID, decision.TaskID, decision.Title, decision.Context,
			decision.Decision, decision.Rationale, decision.CreatedBy,
			zeroTime(decision.CreatedAt, now),
		); err != nil {
			return fmt.Errorf("import decision %s: %w", decision.ID, err)
		}
	}

	for _, artifact := range pkg.Artifacts {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO artifacts (
				id, workspace_id, task_id, execution_id, kind, title, uri, metadata, created_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			artifact.ID, s.workspaceID, artifact.TaskID, artifact.ExecutionID,
			artifact.Kind, artifact.Title, artifact.URI, artifact.Metadata,
			zeroTime(artifact.CreatedAt, now),
		); err != nil {
			return fmt.Errorf("import artifact %s: %w", artifact.ID, err)
		}
	}

	for _, handoff := range pkg.Handoffs {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO handoffs (
				id, workspace_id, task_id, execution_id, goal, status_summary,
				completed, in_progress, blockers, failed_attempts, next_actions,
				important_files, risks, created_by, created_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			handoff.ID, s.workspaceID, handoff.TaskID, handoff.ExecutionID,
			handoff.Goal, handoff.StatusSummary, mustJSON(nonNilStrings(handoff.Completed)),
			mustJSON(nonNilStrings(handoff.InProgress)), mustJSON(nonNilStrings(handoff.Blockers)),
			mustJSON(nonNilStrings(handoff.FailedAttempts)), mustJSON(nonNilStrings(handoff.NextActions)),
			mustJSON(nonNilStrings(handoff.ImportantFiles)), mustJSON(nonNilStrings(handoff.Risks)),
			handoff.CreatedBy, zeroTime(handoff.CreatedAt, now),
		); err != nil {
			return fmt.Errorf("import handoff %s: %w", handoff.ID, err)
		}
	}

	if err := tx.Commit(); err != nil {
		return err
	}
	if pkg.Workspace.OwnerID != "" {
		s.ownerID = pkg.Workspace.OwnerID
	}
	return nil
}

func validateExportPackage(pkg domain.ExportPackage) error {
	agentIDs := make(map[string]struct{}, len(pkg.Agents))
	agentNames := make(map[string]struct{}, len(pkg.Agents))
	taskIDs := make(map[string]struct{}, len(pkg.Tasks))
	taskSlugs := make(map[string]struct{}, len(pkg.Tasks))
	subtaskIDs := make(map[string]struct{}, len(pkg.Subtasks))
	executionIDs := make(map[string]struct{}, len(pkg.Executions))
	executionsByID := make(map[string]domain.Execution, len(pkg.Executions))
	handoffIDs := make(map[string]struct{}, len(pkg.Handoffs))
	eventIDs := make(map[string]struct{}, len(pkg.Events))
	decisionIDs := make(map[string]struct{}, len(pkg.Decisions))
	artifactIDs := make(map[string]struct{}, len(pkg.Artifacts))
	projectLinkIDs := make(map[string]struct{}, len(pkg.ProjectLinks))
	projectKeys := make(map[string]struct{}, len(pkg.ProjectLinks))
	agentSessionIDs := make(map[string]struct{}, len(pkg.AgentSessions))
	agentSessionKeys := make(map[string]struct{}, len(pkg.AgentSessions))
	agentSessionsByID := make(map[string]domain.AgentSession, len(pkg.AgentSessions))
	agentEventIDs := make(map[string]struct{}, len(pkg.AgentEvents))
	agentEventKeys := make(map[string]struct{}, len(pkg.AgentEvents))

	for _, agent := range pkg.Agents {
		if agent.ID == "" {
			return errors.New("agent id is empty")
		}
		if _, exists := agentIDs[agent.ID]; exists {
			return fmt.Errorf("duplicate agent id %s", agent.ID)
		}
		if agent.Name == "" {
			return fmt.Errorf("agent %s name is empty", agent.ID)
		}
		if _, exists := agentNames[agent.Name]; exists {
			return fmt.Errorf("duplicate agent name %s", agent.Name)
		}
		agentIDs[agent.ID] = struct{}{}
		agentNames[agent.Name] = struct{}{}
	}
	for _, task := range pkg.Tasks {
		if task.ID == "" || task.Title == "" || task.Slug == "" {
			return errors.New("task id, title, and slug are required")
		}
		if _, exists := taskIDs[task.ID]; exists {
			return fmt.Errorf("duplicate task id %s", task.ID)
		}
		if _, exists := taskSlugs[task.Slug]; exists {
			return fmt.Errorf("duplicate task slug %s", task.Slug)
		}
		taskIDs[task.ID] = struct{}{}
		taskSlugs[task.Slug] = struct{}{}
	}
	for _, dependency := range pkg.Dependencies {
		if dependency.TaskID == "" || dependency.DependsOnID == "" {
			return errors.New("task dependency endpoints are required")
		}
		if dependency.TaskID == dependency.DependsOnID {
			return fmt.Errorf("task %s cannot depend on itself", dependency.TaskID)
		}
		if _, exists := taskIDs[dependency.TaskID]; !exists {
			return fmt.Errorf("dependency references unknown task %s", dependency.TaskID)
		}
		if _, exists := taskIDs[dependency.DependsOnID]; !exists {
			return fmt.Errorf("dependency references unknown task %s", dependency.DependsOnID)
		}
	}
	for _, subtask := range pkg.Subtasks {
		if subtask.ID == "" {
			return errors.New("subtask id is empty")
		}
		if _, exists := taskIDs[subtask.TaskID]; !exists {
			return fmt.Errorf("subtask %s references unknown task %s", subtask.ID, subtask.TaskID)
		}
		if _, exists := subtaskIDs[subtask.ID]; exists {
			return fmt.Errorf("duplicate subtask id %s", subtask.ID)
		}
		subtaskIDs[subtask.ID] = struct{}{}
	}
	for _, execution := range pkg.Executions {
		if execution.ID == "" {
			return errors.New("execution id is empty")
		}
		if _, exists := taskIDs[execution.TaskID]; !exists {
			return fmt.Errorf("execution %s references unknown task %s", execution.ID, execution.TaskID)
		}
		if _, exists := agentIDs[execution.AgentID]; !exists {
			return fmt.Errorf("execution %s references unknown agent %s", execution.ID, execution.AgentID)
		}
		if execution.SubtaskID != nil {
			if _, exists := subtaskIDs[*execution.SubtaskID]; !exists {
				return fmt.Errorf("execution %s references unknown subtask %s", execution.ID, *execution.SubtaskID)
			}
		}
		if _, exists := executionIDs[execution.ID]; exists {
			return fmt.Errorf("duplicate execution id %s", execution.ID)
		}
		executionIDs[execution.ID] = struct{}{}
		executionsByID[execution.ID] = execution
	}
	for _, link := range pkg.ProjectLinks {
		if link.ID == "" || link.ProjectKey == "" {
			return errors.New("project link id and project_key are required")
		}
		if _, exists := taskIDs[link.TaskID]; !exists {
			return fmt.Errorf("project link %s references unknown task %s", link.ID, link.TaskID)
		}
		if _, exists := projectLinkIDs[link.ID]; exists {
			return fmt.Errorf("duplicate project link id %s", link.ID)
		}
		if _, exists := projectKeys[link.ProjectKey]; exists {
			return fmt.Errorf("duplicate project key %s", link.ProjectKey)
		}
		projectLinkIDs[link.ID] = struct{}{}
		projectKeys[link.ProjectKey] = struct{}{}
	}
	for _, session := range pkg.AgentSessions {
		if session.ID == "" || session.ExternalSessionID == "" {
			return fmt.Errorf("agent session id and external_session_id are required")
		}
		if _, exists := agentIDs[session.AgentID]; !exists {
			return fmt.Errorf("agent session %s references unknown agent %s", session.ID, session.AgentID)
		}
		if session.TaskID != nil {
			if _, exists := taskIDs[*session.TaskID]; !exists {
				return fmt.Errorf("agent session %s references unknown task %s", session.ID, *session.TaskID)
			}
		}
		if session.ExecutionID != nil {
			execution, exists := executionsByID[*session.ExecutionID]
			if !exists {
				return fmt.Errorf("agent session %s references unknown execution %s", session.ID, *session.ExecutionID)
			}
			if session.TaskID == nil {
				return fmt.Errorf("agent session %s has an execution but no task", session.ID)
			}
			if execution.TaskID != *session.TaskID {
				return fmt.Errorf("agent session %s task does not match execution task", session.ID)
			}
			if execution.AgentID != session.AgentID {
				return fmt.Errorf("agent session %s agent does not match execution agent", session.ID)
			}
		}
		if _, exists := agentSessionIDs[session.ID]; exists {
			return fmt.Errorf("duplicate agent session id %s", session.ID)
		}
		sessionKey := session.AgentID + "\x00" + session.HostID + "\x00" + session.ExternalSessionID
		if _, exists := agentSessionKeys[sessionKey]; exists {
			return fmt.Errorf("duplicate external agent session %s", session.ExternalSessionID)
		}
		agentSessionIDs[session.ID] = struct{}{}
		agentSessionKeys[sessionKey] = struct{}{}
		agentSessionsByID[session.ID] = session
	}
	for _, event := range pkg.AgentEvents {
		if event.ID == "" || event.IdempotencyKey == "" {
			return errors.New("agent event id and idempotency_key are required")
		}
		if _, exists := agentEventIDs[event.ID]; exists {
			return fmt.Errorf("duplicate agent event id %s", event.ID)
		}
		if _, exists := agentEventKeys[event.IdempotencyKey]; exists {
			return fmt.Errorf("duplicate agent event idempotency key %s", event.IdempotencyKey)
		}
		if _, exists := agentIDs[event.AgentID]; !exists {
			return fmt.Errorf("agent event %s references unknown agent %s", event.ID, event.AgentID)
		}
		if !validAgentEventType(event.EventType) {
			return fmt.Errorf("agent event %s has unsupported event_type %q", event.ID, event.EventType)
		}
		if event.TaskID != nil {
			if _, exists := taskIDs[*event.TaskID]; !exists {
				return fmt.Errorf("agent event %s references unknown task %s", event.ID, *event.TaskID)
			}
		}
		if event.ExecutionID != nil {
			execution, exists := executionsByID[*event.ExecutionID]
			if !exists {
				return fmt.Errorf("agent event %s references unknown execution %s", event.ID, *event.ExecutionID)
			}
			if event.TaskID != nil && execution.TaskID != *event.TaskID {
				return fmt.Errorf("agent event %s task does not match execution task", event.ID)
			}
			if execution.AgentID != event.AgentID {
				return fmt.Errorf("agent event %s agent does not match execution agent", event.ID)
			}
		}
		if event.AgentSessionID != nil {
			session, exists := agentSessionsByID[*event.AgentSessionID]
			if !exists {
				return fmt.Errorf("agent event %s references unknown agent session %s", event.ID, *event.AgentSessionID)
			}
			if session.AgentID != event.AgentID {
				return fmt.Errorf("agent event %s agent does not match session agent", event.ID)
			}
			if event.TaskID != nil && session.TaskID != nil && *event.TaskID != *session.TaskID {
				return fmt.Errorf("agent event %s task does not match session task", event.ID)
			}
			if event.ExecutionID != nil && session.ExecutionID != nil && *event.ExecutionID != *session.ExecutionID {
				return fmt.Errorf("agent event %s execution does not match session execution", event.ID)
			}
		}
		if _, err := json.Marshal(event.Source); err != nil {
			return fmt.Errorf("agent event %s source is not encodable: %w", event.ID, err)
		}
		payload, err := json.Marshal(nonNilMap(event.Payload))
		if err != nil {
			return fmt.Errorf("agent event %s payload is not encodable: %w", event.ID, err)
		}
		var decoded map[string]any
		if err := json.Unmarshal(payload, &decoded); err != nil {
			return fmt.Errorf("agent event %s payload is not decodable: %w", event.ID, err)
		}
		agentEventIDs[event.ID] = struct{}{}
		agentEventKeys[event.IdempotencyKey] = struct{}{}
	}
	for _, handoff := range pkg.Handoffs {
		if handoff.ID == "" {
			return errors.New("handoff id is empty")
		}
		if _, exists := taskIDs[handoff.TaskID]; !exists {
			return fmt.Errorf("handoff %s references unknown task %s", handoff.ID, handoff.TaskID)
		}
		if handoff.ExecutionID != nil {
			if _, exists := executionIDs[*handoff.ExecutionID]; !exists {
				return fmt.Errorf("handoff %s references unknown execution %s", handoff.ID, *handoff.ExecutionID)
			}
		}
		if _, exists := handoffIDs[handoff.ID]; exists {
			return fmt.Errorf("duplicate handoff id %s", handoff.ID)
		}
		handoffIDs[handoff.ID] = struct{}{}
	}
	for _, event := range pkg.Events {
		if event.ID == "" {
			return errors.New("event id is empty")
		}
		if _, exists := eventIDs[event.ID]; exists {
			return fmt.Errorf("duplicate event id %s", event.ID)
		}
		if _, exists := taskIDs[event.TaskID]; !exists {
			return fmt.Errorf("event %s references unknown task %s", event.ID, event.TaskID)
		}
		if event.ExecutionID != nil {
			if _, exists := executionIDs[*event.ExecutionID]; !exists {
				return fmt.Errorf("event %s references unknown execution %s", event.ID, *event.ExecutionID)
			}
		}
		eventIDs[event.ID] = struct{}{}
	}
	for _, decision := range pkg.Decisions {
		if decision.ID == "" {
			return errors.New("decision id is empty")
		}
		if _, exists := decisionIDs[decision.ID]; exists {
			return fmt.Errorf("duplicate decision id %s", decision.ID)
		}
		if _, exists := taskIDs[decision.TaskID]; !exists {
			return fmt.Errorf("decision %s references unknown task %s", decision.ID, decision.TaskID)
		}
		decisionIDs[decision.ID] = struct{}{}
	}
	for _, artifact := range pkg.Artifacts {
		if artifact.ID == "" {
			return errors.New("artifact id is empty")
		}
		if _, exists := artifactIDs[artifact.ID]; exists {
			return fmt.Errorf("duplicate artifact id %s", artifact.ID)
		}
		if _, exists := taskIDs[artifact.TaskID]; !exists {
			return fmt.Errorf("artifact %s references unknown task %s", artifact.ID, artifact.TaskID)
		}
		if artifact.ExecutionID != nil {
			if _, exists := executionIDs[*artifact.ExecutionID]; !exists {
				return fmt.Errorf("artifact %s references unknown execution %s", artifact.ID, *artifact.ExecutionID)
			}
		}
		artifactIDs[artifact.ID] = struct{}{}
	}
	for _, task := range pkg.Tasks {
		if task.CurrentHandoffID == nil {
			continue
		}
		if _, exists := handoffIDs[*task.CurrentHandoffID]; !exists {
			return fmt.Errorf("task %s references unknown handoff %s", task.ID, *task.CurrentHandoffID)
		}
	}
	return nil
}

func nonNilMap(value map[string]any) map[string]any {
	if value == nil {
		return map[string]any{}
	}
	return value
}

func fallback(value, defaultValue string) string {
	if value == "" {
		return defaultValue
	}
	return value
}

func zeroTime(value, defaultValue time.Time) time.Time {
	if value.IsZero() {
		return defaultValue
	}
	return value
}

func clampProgress(value int) int {
	if value < 0 {
		return 0
	}
	if value > 100 {
		return 100
	}
	return value
}

func maxInt(value, minimum int) int {
	if value < minimum {
		return minimum
	}
	return value
}
