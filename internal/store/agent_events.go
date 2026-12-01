package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/RayLSun/shendu/internal/domain"
)

const agentEventSummaryLimit = 2000

type storedAgentSession struct {
	ID          string
	TaskID      sql.NullString
	ExecutionID sql.NullString
	Status      string
	StartedAt   time.Time
}

// ProcessAgentEvent is the single idempotent write path for adapter-neutral
// Agent lifecycle events. Side effects and the event ledger commit together.
func (s *Store) ProcessAgentEvent(ctx context.Context, agent domain.Agent, event domain.AgentEvent) (domain.AgentEventResult, error) {
	if agent.ID == "" || agent.WorkspaceID != s.workspaceID {
		return domain.AgentEventResult{}, ErrUnauthorized
	}
	event, err := normalizeAgentEvent(agent, event)
	if err != nil {
		return domain.AgentEventResult{}, err
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.AgentEventResult{}, err
	}
	defer tx.Rollback()

	if replay, found, err := replayAgentEvent(ctx, tx, s.workspaceID, event.IdempotencyKey); err != nil {
		return domain.AgentEventResult{}, err
	} else if found {
		return replay, nil
	}

	session, err := ensureAgentSession(ctx, tx, s.workspaceID, agent.ID, event)
	if err != nil {
		return domain.AgentEventResult{}, err
	}

	result := domain.AgentEventResult{
		Accepted:  true,
		EventID:   event.EventID,
		SessionID: session.ID,
		EventType: event.EventType,
	}

	switch event.EventType {
	case domain.AgentEventSessionStarted:
		// Starting a session intentionally creates neither a building nor a room.
	case domain.AgentEventSessionEnded:
		// Ending a session must never create a building. If the session has an
		// execution, close that room and record the close on its task timeline;
		// otherwise only the session row is closed.
		if err := closeAgentSession(ctx, tx, s.workspaceID, agent, event, &session, &result); err != nil {
			return domain.AgentEventResult{}, err
		}
	default:
		task, execution, err := ensureAgentTaskAndExecution(ctx, tx, s.workspaceID, agent, event, &session)
		if err != nil {
			return domain.AgentEventResult{}, err
		}
		result.TaskID = task.ID
		result.ExecutionID = execution.ID
		if err := applyAgentEventSideEffects(ctx, tx, s.workspaceID, agent, event, task, execution, &session); err != nil {
			return domain.AgentEventResult{}, err
		}
	}

	if err := insertAgentEventLedger(ctx, tx, s.workspaceID, agent.ID, event, result); err != nil {
		return domain.AgentEventResult{}, err
	}
	if err := tx.Commit(); err != nil {
		return domain.AgentEventResult{}, err
	}
	return result, nil
}

// LatestAgentRuntimeObservation returns the newest real lifecycle event that
// matches both the selected Agent and adapter. Synthetic attach probes use a
// different adapter name and therefore cannot unlock runtime verification.
func (s *Store) LatestAgentRuntimeObservation(ctx context.Context, agentName, adapterName, externalSessionID string, since time.Time) (domain.AgentRuntimeObservation, error) {
	agentName = strings.TrimSpace(agentName)
	adapterName = strings.TrimSpace(adapterName)
	externalSessionID = strings.TrimSpace(externalSessionID)
	if agentName == "" || adapterName == "" {
		return domain.AgentRuntimeObservation{}, fmt.Errorf("%w: agent and adapter are required", ErrConflict)
	}
	if since.IsZero() {
		since = time.Now().UTC().Add(-10 * time.Minute)
	}
	result := domain.AgentRuntimeObservation{
		Agent:     agentName,
		Adapter:   adapterName,
		SessionID: externalSessionID,
		Since:     since,
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT ae.id, ae.workspace_id, ae.task_id, ae.execution_id, ae.agent_session_id,
		       ae.agent_id, ae.event_type, ae.idempotency_key, ae.source, ae.payload,
		       ae.occurred_at, ae.created_at, ags.external_session_id
		FROM agent_events ae
		JOIN agents a ON a.id = ae.agent_id
		JOIN agent_sessions ags ON ags.id = ae.agent_session_id
		WHERE ae.workspace_id = ? AND a.name = ? AND ae.occurred_at >= ?
		ORDER BY ae.occurred_at DESC, ae.created_at DESC
		LIMIT 50`, s.workspaceID, agentName, since)
	if err != nil {
		return domain.AgentRuntimeObservation{}, err
	}
	defer rows.Close()
	for rows.Next() {
		var record domain.AgentEventRecord
		var taskID, executionID, internalSessionID sql.NullString
		var source, payload, eventExternalSessionID string
		if err := rows.Scan(&record.ID, &record.WorkspaceID, &taskID, &executionID, &internalSessionID,
			&record.AgentID, &record.EventType, &record.IdempotencyKey, &source, &payload,
			&record.OccurredAt, &record.CreatedAt, &eventExternalSessionID); err != nil {
			return domain.AgentRuntimeObservation{}, err
		}
		record.TaskID = nullStringPtr(taskID)
		record.ExecutionID = nullStringPtr(executionID)
		record.AgentSessionID = nullStringPtr(internalSessionID)
		if err := json.Unmarshal([]byte(source), &record.Source); err != nil {
			return domain.AgentRuntimeObservation{}, fmt.Errorf("decode runtime event source: %w", err)
		}
		if record.Source.Adapter != adapterName || record.Source.Agent != agentName {
			continue
		}
		if externalSessionID != "" && eventExternalSessionID != externalSessionID {
			continue
		}
		if err := json.Unmarshal([]byte(payload), &record.Payload); err != nil {
			return domain.AgentRuntimeObservation{}, fmt.Errorf("decode runtime event payload: %w", err)
		}
		if record.Payload == nil {
			record.Payload = map[string]any{}
		}
		result.Observed = true
		result.Event = &record
		result.SessionMatched = externalSessionID != "" && eventExternalSessionID == externalSessionID
		if externalSessionID == "" {
			result.Reason = "matching_fresh_runtime_event_session_unbound"
		} else {
			result.Reason = "matching_fresh_runtime_event_session_matched"
		}
		return result, nil
	}
	if err := rows.Err(); err != nil {
		return domain.AgentRuntimeObservation{}, err
	}
	result.Reason = "no_matching_fresh_runtime_event"
	return result, nil
}

func (s *Store) LinkProject(ctx context.Context, actor domain.Actor, req domain.ProjectLinkRequest, requestID string) (domain.ProjectLink, error) {
	req.ProjectKey = strings.TrimSpace(req.ProjectKey)
	if req.ProjectKey == "" {
		return domain.ProjectLink{}, fmt.Errorf("%w: project_key is required", ErrConflict)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.ProjectLink{}, err
	}
	defer tx.Rollback()

	if link, found, err := getProjectLink(ctx, tx, s.workspaceID, req.ProjectKey); err != nil {
		return domain.ProjectLink{}, err
	} else if found {
		if req.TaskID != "" && req.TaskID != link.TaskID {
			return domain.ProjectLink{}, fmt.Errorf("%w: project_key is already linked to task %s", ErrConflict, link.TaskID)
		}
		if err := tx.Commit(); err != nil {
			return domain.ProjectLink{}, err
		}
		return link, nil
	}

	taskID := strings.TrimSpace(req.TaskID)
	if taskID != "" {
		if _, err := getTask(ctx, tx, s.workspaceID, taskID); err != nil {
			return domain.ProjectLink{}, err
		}
	} else {
		taskID, err = createAgentTask(ctx, tx, s.workspaceID, actor, req.ProjectKey, req.Title, req.Summary, req.District, req.Scale)
		if err != nil {
			return domain.ProjectLink{}, err
		}
	}
	now := time.Now().UTC()
	link := domain.ProjectLink{
		ID:              domain.NewID(),
		WorkspaceID:     s.workspaceID,
		TaskID:          taskID,
		ProjectKey:      req.ProjectKey,
		RootPath:        strings.TrimSpace(req.RootPath),
		CanonicalRemote: strings.TrimSpace(req.CanonicalRemote),
		Title:           strings.TrimSpace(req.Title),
		CreatedAt:       now,
		UpdatedAt:       now,
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO project_links (
			id, workspace_id, task_id, project_key, root_path, canonical_remote,
			title, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		link.ID, link.WorkspaceID, link.TaskID, link.ProjectKey, link.RootPath,
		link.CanonicalRemote, link.Title, link.CreatedAt, link.UpdatedAt,
	); err != nil {
		return domain.ProjectLink{}, fmt.Errorf("link project: %w", err)
	}
	if requestID != "" {
		payload := mustJSON(map[string]any{
			"project_key": link.ProjectKey,
			"task_id":     link.TaskID,
			"title":       link.Title,
		})
		if _, err := tx.ExecContext(ctx, `
			INSERT OR IGNORE INTO events (
				id, workspace_id, task_id, actor_type, actor_id, type, payload, request_id, created_at
			) VALUES (?, ?, ?, ?, ?, 'project.linked', ?, ?, ?)`,
			domain.NewID(), s.workspaceID, taskID, actor.Type, actor.ID, payload,
			"project-link:"+requestID, now,
		); err != nil {
			return domain.ProjectLink{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return domain.ProjectLink{}, err
	}
	return link, nil
}

func (s *Store) ListProjectLinks(ctx context.Context) ([]domain.ProjectLink, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, workspace_id, task_id, project_key, root_path, canonical_remote,
		       title, created_at, updated_at
		FROM project_links WHERE workspace_id = ? ORDER BY created_at ASC`, s.workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]domain.ProjectLink, 0)
	for rows.Next() {
		var link domain.ProjectLink
		if err := rows.Scan(&link.ID, &link.WorkspaceID, &link.TaskID, &link.ProjectKey,
			&link.RootPath, &link.CanonicalRemote, &link.Title, &link.CreatedAt,
			&link.UpdatedAt); err != nil {
			return nil, err
		}
		result = append(result, link)
	}
	return result, rows.Err()
}

func normalizeAgentEvent(agent domain.Agent, event domain.AgentEvent) (domain.AgentEvent, error) {
	event.EventType = strings.TrimSpace(event.EventType)
	if !validAgentEventType(event.EventType) {
		return domain.AgentEvent{}, fmt.Errorf("%w: unsupported event_type %q", ErrConflict, event.EventType)
	}
	event.SchemaVersion = strings.TrimSpace(event.SchemaVersion)
	if event.SchemaVersion == "" || event.SchemaVersion == "1" {
		event.SchemaVersion = "1.0"
	}
	if event.SchemaVersion != "1.0" {
		return domain.AgentEvent{}, fmt.Errorf("%w: unsupported schema_version %q", ErrConflict, event.SchemaVersion)
	}
	event.Source.Adapter = strings.TrimSpace(event.Source.Adapter)
	if event.Source.Adapter == "" {
		event.Source.Adapter = "rest"
	}
	event.Source.Agent = strings.TrimSpace(event.Source.Agent)
	if event.Source.Agent == "" {
		event.Source.Agent = agent.Name
	}
	event.Source.HostID = strings.TrimSpace(event.Source.HostID)
	event.Session.ExternalSessionID = strings.TrimSpace(event.Session.ExternalSessionID)
	if event.Session.ExternalSessionID == "" {
		return domain.AgentEvent{}, fmt.Errorf("%w: session.external_session_id is required", ErrConflict)
	}
	event.Session.ExternalTurnID = strings.TrimSpace(event.Session.ExternalTurnID)
	event.Workspace.ProjectKey = strings.TrimSpace(event.Workspace.ProjectKey)
	event.Workspace.ProjectRoot = strings.TrimSpace(event.Workspace.ProjectRoot)
	event.Workspace.CWD = strings.TrimSpace(event.Workspace.CWD)
	event.Workspace.ProjectTitle = strings.TrimSpace(event.Workspace.ProjectTitle)
	if event.OccurredAt.IsZero() {
		event.OccurredAt = time.Now().UTC()
	} else {
		event.OccurredAt = event.OccurredAt.UTC()
	}
	if event.EventID == "" {
		event.EventID = domain.NewID()
	}
	if event.Payload == nil {
		event.Payload = map[string]any{}
	}
	if event.IdempotencyKey == "" {
		key, err := defaultAgentEventKey(agent, event)
		if err != nil {
			return domain.AgentEvent{}, err
		}
		event.IdempotencyKey = key
	}
	event.IdempotencyKey = truncateText(strings.TrimSpace(event.IdempotencyKey), 512)
	return event, nil
}

func validAgentEventType(eventType string) bool {
	switch eventType {
	case domain.AgentEventSessionStarted, domain.AgentEventTurnStarted,
		domain.AgentEventTurnCompleted, domain.AgentEventSessionEnded,
		domain.AgentEventCheckpoint, domain.AgentEventSubtaskCreated,
		domain.AgentEventSubtaskUpdated, domain.AgentEventDecisionRecorded,
		domain.AgentEventArtifactRegistered, domain.AgentEventHandoffCreated:
		return true
	default:
		return false
	}
}

func defaultAgentEventKey(agent domain.Agent, event domain.AgentEvent) (string, error) {
	payload, err := json.Marshal(event.Payload)
	if err != nil {
		return "", fmt.Errorf("%w: encode event payload for idempotency: %v", ErrConflict, err)
	}
	parts := []string{
		agent.ID,
		event.Source.Adapter,
		event.Source.HostID,
		event.Session.ExternalSessionID,
		event.Session.ExternalTurnID,
		event.EventType,
		string(payload),
	}
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return "evt_" + hex.EncodeToString(sum[:16]), nil
}

func replayAgentEvent(ctx context.Context, tx *sql.Tx, workspaceID, key string) (domain.AgentEventResult, bool, error) {
	var result domain.AgentEventResult
	var taskID, executionID, sessionID sql.NullString
	err := tx.QueryRowContext(ctx, `
		SELECT id, event_type, task_id, execution_id, agent_session_id
		FROM agent_events WHERE workspace_id = ? AND idempotency_key = ?`,
		workspaceID, key,
	).Scan(&result.EventID, &result.EventType, &taskID, &executionID, &sessionID)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.AgentEventResult{}, false, nil
	}
	if err != nil {
		return domain.AgentEventResult{}, false, err
	}
	result.Accepted = true
	result.Replay = true
	if taskID.Valid {
		result.TaskID = taskID.String
	}
	if executionID.Valid {
		result.ExecutionID = executionID.String
	}
	if sessionID.Valid {
		result.SessionID = sessionID.String
	}
	return result, true, nil
}

func ensureAgentSession(ctx context.Context, tx *sql.Tx, workspaceID, agentID string, event domain.AgentEvent) (storedAgentSession, error) {
	var session storedAgentSession
	var taskID, executionID sql.NullString
	err := tx.QueryRowContext(ctx, `
		SELECT id, task_id, execution_id, status, started_at
		FROM agent_sessions
		WHERE workspace_id = ? AND agent_id = ? AND host_id = ? AND external_session_id = ?`,
		workspaceID, agentID, event.Source.HostID, event.Session.ExternalSessionID,
	).Scan(&session.ID, &taskID, &executionID, &session.Status, &session.StartedAt)
	if errors.Is(err, sql.ErrNoRows) {
		session = storedAgentSession{
			ID:        domain.NewID(),
			Status:    domain.ExecutionRunning,
			StartedAt: event.OccurredAt,
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO agent_sessions (
				id, workspace_id, task_id, execution_id, agent_id, host_id,
				external_session_id, status, started_at, last_seen_at
			) VALUES (?, ?, NULL, NULL, ?, ?, ?, ?, ?, ?)`,
			session.ID, workspaceID, agentID, event.Source.HostID,
			event.Session.ExternalSessionID, session.Status, session.StartedAt,
			event.OccurredAt,
		); err != nil {
			return storedAgentSession{}, fmt.Errorf("create agent session: %w", err)
		}
		return session, nil
	}
	if err != nil {
		return storedAgentSession{}, err
	}
	session.TaskID = taskID
	session.ExecutionID = executionID
	if _, err := tx.ExecContext(ctx, `
		UPDATE agent_sessions SET last_seen_at = ? WHERE id = ?`,
		event.OccurredAt, session.ID,
	); err != nil {
		return storedAgentSession{}, err
	}
	return session, nil
}

func ensureAgentTaskAndExecution(
	ctx context.Context,
	tx *sql.Tx,
	workspaceID string,
	agent domain.Agent,
	event domain.AgentEvent,
	session *storedAgentSession,
) (domain.Task, domain.Execution, error) {
	var task domain.Task
	var err error
	payloadTaskID := agentPayloadString(event.Payload, "task_id")
	if payloadTaskID != "" {
		task, err = getTask(ctx, tx, workspaceID, payloadTaskID)
		if err != nil {
			return domain.Task{}, domain.Execution{}, err
		}
	} else if session.TaskID.Valid {
		task, err = getTask(ctx, tx, workspaceID, session.TaskID.String)
		if err != nil {
			return domain.Task{}, domain.Execution{}, err
		}
	} else {
		projectKey := event.Workspace.ProjectKey
		if projectKey != "" {
			if link, found, err := getProjectLink(ctx, tx, workspaceID, projectKey); err != nil {
				return domain.Task{}, domain.Execution{}, err
			} else if found {
				task, err = getTask(ctx, tx, workspaceID, link.TaskID)
				if err != nil {
					return domain.Task{}, domain.Execution{}, err
				}
			}
		}
		if task.ID == "" {
			title := agentTaskTitle(event)
			taskID, err := createAgentTask(ctx, tx, workspaceID, domain.Actor{
				Type: domain.ActorAgent, ID: agent.ID,
			}, projectKey, title, agentPayloadString(event.Payload, "summary"),
				agentPayloadString(event.Payload, "district"), agentPayloadString(event.Payload, "scale"))
			if err != nil {
				return domain.Task{}, domain.Execution{}, err
			}
			task, err = getTask(ctx, tx, workspaceID, taskID)
			if err != nil {
				return domain.Task{}, domain.Execution{}, err
			}
			if projectKey != "" {
				canonicalRemote := ""
				if strings.HasPrefix(projectKey, "git:") {
					canonicalRemote = strings.TrimPrefix(projectKey, "git:")
				}
				now := time.Now().UTC()
				if _, err := tx.ExecContext(ctx, `
					INSERT INTO project_links (
						id, workspace_id, task_id, project_key, root_path, canonical_remote,
						title, created_at, updated_at
					) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
					domain.NewID(), workspaceID, task.ID, projectKey,
					event.Workspace.ProjectRoot, canonicalRemote,
					task.Title, now, now,
				); err != nil {
					return domain.Task{}, domain.Execution{}, fmt.Errorf("link agent project: %w", err)
				}
			}
		}
	}

	if session.ExecutionID.Valid {
		execution, err := getExecution(ctx, tx, workspaceID, session.ExecutionID.String)
		if err != nil {
			return domain.Task{}, domain.Execution{}, err
		}
		if execution.TaskID != task.ID {
			return domain.Task{}, domain.Execution{}, fmt.Errorf("%w: session belongs to a different task", ErrConflict)
		}
		// A host may resume an external session after it was ended. Treat the
		// first later event as a new active phase of the same room.
		if execution.Status != domain.ExecutionRunning {
			if _, err := tx.ExecContext(ctx, `UPDATE executions SET status = ?, ended_at = NULL WHERE id = ?`, domain.ExecutionRunning, execution.ID); err != nil {
				return domain.Task{}, domain.Execution{}, err
			}
			execution.Status = domain.ExecutionRunning
			execution.EndedAt = nil
		}
		session.TaskID = sql.NullString{String: task.ID, Valid: true}
		session.Status = domain.ExecutionRunning
		if _, err := tx.ExecContext(ctx, `UPDATE agent_sessions SET task_id = ?, status = ?, last_seen_at = ? WHERE id = ?`, task.ID, domain.ExecutionRunning, event.OccurredAt, session.ID); err != nil {
			return domain.Task{}, domain.Execution{}, err
		}
		return task, execution, nil
	}

	execution, found, err := findExecutionByExternalSession(ctx, tx, workspaceID, agent.ID, event.Source.HostID, task.ID, event.Session.ExternalSessionID)
	if err != nil {
		return domain.Task{}, domain.Execution{}, err
	}
	now := event.OccurredAt
	if !found {
		execution = domain.Execution{
			ID:                domain.NewID(),
			WorkspaceID:       workspaceID,
			TaskID:            task.ID,
			AgentID:           agent.ID,
			SessionExternalID: event.Session.ExternalSessionID,
			Title:             truncateText(task.Title+" · "+agent.Name, 160),
			Status:            domain.ExecutionRunning,
			StartedAt:         now,
			CreatedAt:         now,
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO executions (
				id, workspace_id, task_id, agent_id, session_external_id, title,
				summary, status, started_at, created_at
			) VALUES (?, ?, ?, ?, ?, ?, '', ?, ?, ?)`,
			execution.ID, workspaceID, task.ID, agent.ID, event.Session.ExternalSessionID,
			execution.Title, execution.Status, execution.StartedAt, execution.CreatedAt,
		); err != nil {
			return domain.Task{}, domain.Execution{}, fmt.Errorf("create agent execution: %w", err)
		}
	} else if execution.Status != domain.ExecutionRunning {
		if _, err := tx.ExecContext(ctx, `
			UPDATE executions SET status = ?, ended_at = NULL WHERE id = ?`,
			domain.ExecutionRunning, execution.ID,
		); err != nil {
			return domain.Task{}, domain.Execution{}, err
		}
		execution.Status = domain.ExecutionRunning
		execution.EndedAt = nil
	}

	session.TaskID = sql.NullString{String: task.ID, Valid: true}
	session.ExecutionID = sql.NullString{String: execution.ID, Valid: true}
	session.Status = domain.ExecutionRunning
	if _, err := tx.ExecContext(ctx, `
		UPDATE agent_sessions
		SET task_id = ?, execution_id = ?, status = ?, last_seen_at = ?
		WHERE id = ?`,
		task.ID, execution.ID, domain.ExecutionRunning, now, session.ID,
	); err != nil {
		return domain.Task{}, domain.Execution{}, err
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE tasks
		SET status = CASE WHEN status IN ('planned', 'ready') THEN 'active' ELSE status END,
		    owner_agent_id = ?, version = version + 1, updated_at = ?
		WHERE workspace_id = ? AND id = ?`,
		agent.ID, now, workspaceID, task.ID,
	); err != nil {
		return domain.Task{}, domain.Execution{}, err
	}
	task, err = getTask(ctx, tx, workspaceID, task.ID)
	return task, execution, err
}

func closeAgentSession(
	ctx context.Context,
	tx *sql.Tx,
	workspaceID string,
	agent domain.Agent,
	event domain.AgentEvent,
	session *storedAgentSession,
	result *domain.AgentEventResult,
) error {
	now := event.OccurredAt
	if session.TaskID.Valid {
		result.TaskID = session.TaskID.String
	}
	if session.ExecutionID.Valid {
		result.ExecutionID = session.ExecutionID.String
		if _, err := tx.ExecContext(ctx, `
			UPDATE executions SET status = ?, ended_at = COALESCE(ended_at, ?)
			WHERE workspace_id = ? AND id = ?`,
			domain.ExecutionCompleted, now, workspaceID, session.ExecutionID.String,
		); err != nil {
			return err
		}
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE agent_sessions SET status = ?, ended_at = COALESCE(ended_at, ?), last_seen_at = ?
		WHERE workspace_id = ? AND id = ?`,
		domain.ExecutionCompleted, now, now, workspaceID, session.ID,
	); err != nil {
		return err
	}
	session.Status = domain.ExecutionCompleted

	// A room close belongs to the task timeline. A session that never began a
	// turn has no Task or Execution and therefore produces no business event.
	if result.TaskID == "" || result.ExecutionID == "" {
		return nil
	}
	timelinePayload := clonePayload(event.Payload)
	timelinePayload["source_adapter"] = event.Source.Adapter
	timelinePayload["source_agent"] = event.Source.Agent
	timelinePayload["external_session_id"] = event.Session.ExternalSessionID
	timelinePayload["external_turn_id"] = event.Session.ExternalTurnID
	executionID := result.ExecutionID
	return insertBusinessEvent(ctx, tx, workspaceID, result.TaskID, &executionID,
		domain.ActorAgent, agent.ID, "agent."+event.EventType, timelinePayload,
		"agent-event:"+event.IdempotencyKey, now)
}

func applyAgentEventSideEffects(
	ctx context.Context,
	tx *sql.Tx,
	workspaceID string,
	agent domain.Agent,
	event domain.AgentEvent,
	task domain.Task,
	execution domain.Execution,
	session *storedAgentSession,
) error {
	now := event.OccurredAt
	timelineType := "agent." + event.EventType
	timelinePayload := clonePayload(event.Payload)
	timelinePayload["source_adapter"] = event.Source.Adapter
	timelinePayload["source_agent"] = event.Source.Agent
	timelinePayload["external_session_id"] = event.Session.ExternalSessionID
	timelinePayload["external_turn_id"] = event.Session.ExternalTurnID

	switch event.EventType {
	case domain.AgentEventTurnCompleted:
		summary := truncateText(agentPayloadString(event.Payload, "summary"), agentEventSummaryLimit)
		if summary == "" {
			summary = truncateText(agentPayloadString(event.Payload, "assistant_response"), agentEventSummaryLimit)
		}
		if _, err := tx.ExecContext(ctx, `UPDATE executions SET summary = ? WHERE id = ?`, summary, execution.ID); err != nil {
			return err
		}
		if progress, ok := payloadInt(event.Payload, "progress"); ok {
			if err := updateAgentTaskProgress(ctx, tx, workspaceID, task.ID, progress, agentPayloadString(event.Payload, "status"), now); err != nil {
				return err
			}
		}
	case domain.AgentEventSessionEnded:
		if _, err := tx.ExecContext(ctx, `
			UPDATE executions SET status = ?, ended_at = ?
			WHERE id = ? AND status = ?`,
			domain.ExecutionCompleted, now, execution.ID, domain.ExecutionRunning,
		); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `
			UPDATE agent_sessions SET status = ?, ended_at = ?, last_seen_at = ? WHERE id = ?`,
			domain.ExecutionCompleted, now, now, session.ID,
		); err != nil {
			return err
		}
	case domain.AgentEventCheckpoint:
		summary := truncateText(agentPayloadString(event.Payload, "summary"), agentEventSummaryLimit)
		if _, err := tx.ExecContext(ctx, `UPDATE executions SET summary = ? WHERE id = ?`, summary, execution.ID); err != nil {
			return err
		}
		progress, hasProgress := payloadInt(event.Payload, "progress")
		if hasProgress {
			if err := updateAgentTaskProgress(ctx, tx, workspaceID, task.ID, progress, agentPayloadString(event.Payload, "status"), now); err != nil {
				return err
			}
		} else if status := agentPayloadString(event.Payload, "status"); status != "" {
			if !validTaskStatus(status) {
				return fmt.Errorf("%w: invalid task status %q", ErrConflict, status)
			}
			if _, err := tx.ExecContext(ctx, `
				UPDATE tasks SET status = ?, version = version + 1, updated_at = ?
				WHERE workspace_id = ? AND id = ?`, status, now, workspaceID, task.ID); err != nil {
				return err
			}
		}
	case domain.AgentEventSubtaskCreated:
		title := truncateText(agentPayloadString(event.Payload, "title"), 240)
		if title == "" {
			return fmt.Errorf("%w: subtask.created payload.title is required", ErrConflict)
		}
		subtaskID := domain.NewID()
		var order int
		if err := tx.QueryRowContext(ctx, `
			SELECT COALESCE(MAX(sort_order), -1) + 1 FROM subtasks
			WHERE workspace_id = ? AND task_id = ?`, workspaceID, task.ID).Scan(&order); err != nil {
			return err
		}
		status := agentPayloadString(event.Payload, "status")
		if status == "" {
			status = domain.TaskStatusPlanned
		}
		if !validSubtaskStatus(status) {
			return fmt.Errorf("%w: invalid subtask status %q", ErrConflict, status)
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO subtasks (
				id, workspace_id, task_id, title, description, status, sort_order,
				created_at, updated_at, completed_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, NULL)`,
			subtaskID, workspaceID, task.ID, title, truncateText(agentPayloadString(event.Payload, "description"), 4000),
			status, order, now, now,
		); err != nil {
			return err
		}
		timelinePayload["subtask_id"] = subtaskID
	case domain.AgentEventSubtaskUpdated:
		subtaskID := agentPayloadString(event.Payload, "subtask_id")
		if subtaskID == "" {
			return fmt.Errorf("%w: subtask.updated payload.subtask_id is required", ErrConflict)
		}
		subtask, err := getSubtask(ctx, tx, workspaceID, task.ID, subtaskID)
		if err != nil {
			return err
		}
		if title := agentPayloadString(event.Payload, "title"); title != "" {
			subtask.Title = truncateText(title, 240)
		}
		if description := agentPayloadString(event.Payload, "description"); description != "" {
			subtask.Description = truncateText(description, 4000)
		}
		if status := agentPayloadString(event.Payload, "status"); status != "" {
			if !validSubtaskStatus(status) {
				return fmt.Errorf("%w: invalid subtask status %q", ErrConflict, status)
			}
			subtask.Status = status
			if status == domain.TaskStatusDone {
				subtask.CompletedAt = &now
			} else {
				subtask.CompletedAt = nil
			}
		}
		if _, err := tx.ExecContext(ctx, `
			UPDATE subtasks SET title = ?, description = ?, status = ?, updated_at = ?, completed_at = ?
			WHERE workspace_id = ? AND task_id = ? AND id = ?`,
			subtask.Title, subtask.Description, subtask.Status, now, subtask.CompletedAt,
			workspaceID, task.ID, subtask.ID,
		); err != nil {
			return err
		}
	case domain.AgentEventDecisionRecorded:
		title := truncateText(agentPayloadString(event.Payload, "title"), 240)
		decision := truncateText(agentPayloadString(event.Payload, "decision"), 8000)
		if title == "" || decision == "" {
			return fmt.Errorf("%w: decision.recorded requires payload.title and payload.decision", ErrConflict)
		}
		decisionID := domain.NewID()
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO decisions (
				id, workspace_id, task_id, title, context, decision, rationale,
				created_by, created_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			decisionID, workspaceID, task.ID, title,
			truncateText(agentPayloadString(event.Payload, "context"), 8000), decision,
			truncateText(agentPayloadString(event.Payload, "rationale"), 8000), agent.ID, now,
		); err != nil {
			return err
		}
		timelinePayload["decision_id"] = decisionID
	case domain.AgentEventArtifactRegistered:
		kind := agentPayloadString(event.Payload, "kind")
		title := truncateText(agentPayloadString(event.Payload, "title"), 240)
		uri := truncateText(agentPayloadString(event.Payload, "uri"), 4000)
		if kind == "" || title == "" || uri == "" {
			return fmt.Errorf("%w: artifact.registered requires payload.kind, title and uri", ErrConflict)
		}
		artifactID := domain.NewID()
		metadata := mustJSON(payloadMap(event.Payload, "metadata"))
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO artifacts (
				id, workspace_id, task_id, execution_id, kind, title, uri, metadata, created_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			artifactID, workspaceID, task.ID, execution.ID, kind, title, uri, metadata, now,
		); err != nil {
			return err
		}
		timelinePayload["artifact_id"] = artifactID
	case domain.AgentEventHandoffCreated:
		goal := truncateText(agentPayloadString(event.Payload, "goal"), 4000)
		summary := truncateText(agentPayloadString(event.Payload, "status_summary"), 8000)
		if goal == "" || summary == "" {
			return fmt.Errorf("%w: handoff.created requires payload.goal and payload.status_summary", ErrConflict)
		}
		handoffID := domain.NewID()
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO handoffs (
				id, workspace_id, task_id, execution_id, goal, status_summary,
				completed, in_progress, blockers, failed_attempts, next_actions,
				important_files, risks, created_by, created_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			handoffID, workspaceID, task.ID, execution.ID, goal, summary,
			mustJSON(payloadStrings(event.Payload, "completed")),
			mustJSON(payloadStrings(event.Payload, "in_progress")),
			mustJSON(payloadStrings(event.Payload, "blockers")),
			mustJSON(payloadStrings(event.Payload, "failed_attempts")),
			mustJSON(payloadStrings(event.Payload, "next_actions")),
			mustJSON(payloadStrings(event.Payload, "important_files")),
			mustJSON(payloadStrings(event.Payload, "risks")),
			agent.ID, now,
		); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `
			UPDATE tasks SET current_handoff_id = ?, version = version + 1, updated_at = ?
			WHERE workspace_id = ? AND id = ?`, handoffID, now, workspaceID, task.ID); err != nil {
			return err
		}
		timelinePayload["handoff_id"] = handoffID
	}

	executionID := execution.ID
	return insertBusinessEvent(ctx, tx, workspaceID, task.ID, &executionID,
		domain.ActorAgent, agent.ID, timelineType, timelinePayload,
		"agent-event:"+event.IdempotencyKey, now)
}

func insertAgentEventLedger(ctx context.Context, tx *sql.Tx, workspaceID, agentID string, event domain.AgentEvent, result domain.AgentEventResult) error {
	sourceJSON, _ := json.Marshal(event.Source)
	payloadJSON, _ := json.Marshal(event.Payload)
	var taskID, executionID any
	if result.TaskID != "" {
		taskID = result.TaskID
	}
	if result.ExecutionID != "" {
		executionID = result.ExecutionID
	}
	_, err := tx.ExecContext(ctx, `
		INSERT INTO agent_events (
			id, workspace_id, task_id, execution_id, agent_session_id, agent_id,
			event_type, idempotency_key, source, payload, occurred_at, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		event.EventID, workspaceID, taskID, executionID, result.SessionID, agentID,
		event.EventType, event.IdempotencyKey, string(sourceJSON), string(payloadJSON),
		event.OccurredAt, time.Now().UTC(),
	)
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			return fmt.Errorf("%w: duplicate agent event id or idempotency key", ErrConflict)
		}
		return fmt.Errorf("record agent event: %w", err)
	}
	return nil
}

func createAgentTask(ctx context.Context, tx *sql.Tx, workspaceID string, actor domain.Actor, projectKey, title, summary, district, scale string) (string, error) {
	title = truncateText(strings.TrimSpace(title), 240)
	if title == "" {
		title = "未命名项目"
	}
	summary = truncateText(strings.TrimSpace(summary), 4000)
	district = strings.TrimSpace(district)
	if district == "" {
		district = "technology"
	}
	scale = strings.TrimSpace(scale)
	if scale == "" {
		scale = "standard"
	}
	taskID := domain.NewID()
	now := time.Now().UTC()
	if actor.ID == "" {
		actor = domain.Actor{Type: domain.ActorSystem, ID: "agent-event"}
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO tasks (
			id, workspace_id, title, slug, summary, brief, acceptance_criteria,
			status, priority, district, scale, progress, version, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, '', '', ?, 'medium', ?, ?, 0, 1, ?, ?)`,
		taskID, workspaceID, title, "task-"+taskID[:8], summary,
		domain.TaskStatusActive, district, scale, now, now,
	); err != nil {
		return "", fmt.Errorf("create agent task: %w", err)
	}
	payload := mustJSON(map[string]any{
		"task_id": taskID, "title": title, "project_key": projectKey,
		"district": district, "scale": scale,
	})
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO events (
			id, workspace_id, task_id, actor_type, actor_id, type, payload, request_id, created_at
		) VALUES (?, ?, ?, ?, ?, 'task.created', ?, '', ?)`,
		domain.NewID(), workspaceID, taskID, actor.Type, actor.ID, payload, now,
	); err != nil {
		return "", err
	}
	return taskID, nil
}

func getProjectLink(ctx context.Context, q queryer, workspaceID, projectKey string) (domain.ProjectLink, bool, error) {
	var link domain.ProjectLink
	err := q.QueryRowContext(ctx, `
		SELECT id, workspace_id, task_id, project_key, root_path, canonical_remote,
		       title, created_at, updated_at
		FROM project_links WHERE workspace_id = ? AND project_key = ?`,
		workspaceID, projectKey,
	).Scan(&link.ID, &link.WorkspaceID, &link.TaskID, &link.ProjectKey, &link.RootPath,
		&link.CanonicalRemote, &link.Title, &link.CreatedAt, &link.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.ProjectLink{}, false, nil
	}
	if err != nil {
		return domain.ProjectLink{}, false, err
	}
	return link, true, nil
}

func getExecution(ctx context.Context, q queryer, workspaceID, executionID string) (domain.Execution, error) {
	var execution domain.Execution
	err := q.QueryRowContext(ctx, `
		SELECT id, workspace_id, task_id, subtask_id, agent_id, session_external_id,
		       title, summary, status, started_at, ended_at, created_at
		FROM executions WHERE workspace_id = ? AND id = ?`, workspaceID, executionID,
	).Scan(&execution.ID, &execution.WorkspaceID, &execution.TaskID, &execution.SubtaskID,
		&execution.AgentID, &execution.SessionExternalID, &execution.Title,
		&execution.Summary, &execution.Status, &execution.StartedAt, &execution.EndedAt,
		&execution.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Execution{}, ErrNotFound
	}
	return execution, err
}

func findExecutionByExternalSession(ctx context.Context, q queryer, workspaceID, agentID, hostID, taskID, externalSessionID string) (domain.Execution, bool, error) {
	var executionID string
	err := q.QueryRowContext(ctx, `
		SELECT e.id
		FROM executions e
		JOIN agent_sessions s
		  ON s.workspace_id = e.workspace_id AND s.execution_id = e.id
		WHERE e.workspace_id = ? AND e.agent_id = ? AND e.task_id = ?
		  AND e.session_external_id = ? AND s.agent_id = ? AND s.host_id = ?
		ORDER BY e.created_at ASC LIMIT 1`,
		workspaceID, agentID, taskID, externalSessionID, agentID, hostID,
	).Scan(&executionID)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Execution{}, false, nil
	}
	if err != nil {
		return domain.Execution{}, false, err
	}
	execution, err := getExecution(ctx, q, workspaceID, executionID)
	return execution, err == nil, err
}

func insertBusinessEvent(
	ctx context.Context,
	tx *sql.Tx,
	workspaceID, taskID string,
	executionID *string,
	actorType, actorID, eventType string,
	payload map[string]any,
	requestID string,
	createdAt time.Time,
) error {
	_, err := tx.ExecContext(ctx, `
		INSERT INTO events (
			id, workspace_id, task_id, execution_id, actor_type, actor_id,
			type, payload, request_id, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		domain.NewID(), workspaceID, taskID, executionID, actorType, actorID,
		eventType, mustJSON(payload), requestID, createdAt,
	)
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			return nil
		}
		return err
	}
	return nil
}

func updateAgentTaskProgress(ctx context.Context, tx *sql.Tx, workspaceID, taskID string, progress int, status string, now time.Time) error {
	if progress < 0 {
		progress = 0
	}
	if progress > 100 {
		progress = 100
	}
	if status != "" && !validTaskStatus(status) {
		return fmt.Errorf("%w: invalid task status %q", ErrConflict, status)
	}
	if status == "" {
		_, err := tx.ExecContext(ctx, `
			UPDATE tasks SET progress = ?, version = version + 1, updated_at = ?
			WHERE workspace_id = ? AND id = ?`, progress, now, workspaceID, taskID)
		return err
	}
	_, err := tx.ExecContext(ctx, `
		UPDATE tasks SET progress = ?, status = ?, version = version + 1, updated_at = ?
		WHERE workspace_id = ? AND id = ?`, progress, status, now, workspaceID, taskID)
	return err
}

func agentTaskTitle(event domain.AgentEvent) string {
	for _, key := range []string{"project_title", "task_title", "title"} {
		if value := agentPayloadString(event.Payload, key); value != "" {
			return value
		}
	}
	if event.Workspace.ProjectTitle != "" {
		return event.Workspace.ProjectTitle
	}
	if event.Workspace.ProjectRoot != "" {
		root := strings.TrimRight(event.Workspace.ProjectRoot, `/\`)
		if index := strings.LastIndexAny(root, `/\`); index >= 0 && index+1 < len(root) {
			return root[index+1:]
		}
		return root
	}
	if event.Workspace.ProjectKey != "" {
		value := event.Workspace.ProjectKey
		if index := strings.LastIndex(value, "/"); index >= 0 {
			value = value[index+1:]
		}
		if index := strings.LastIndex(value, ":"); index >= 0 {
			value = value[index+1:]
		}
		return value
	}
	return "Agent 项目"
}

func clonePayload(value map[string]any) map[string]any {
	result := make(map[string]any, len(value)+4)
	for key, item := range value {
		result[key] = item
	}
	return result
}

func agentPayloadString(payload map[string]any, key string) string {
	value, ok := payload[key]
	if !ok || value == nil {
		return ""
	}
	switch item := value.(type) {
	case string:
		return strings.TrimSpace(item)
	case fmt.Stringer:
		return strings.TrimSpace(item.String())
	default:
		return ""
	}
}

func payloadInt(payload map[string]any, key string) (int, bool) {
	value, ok := payload[key]
	if !ok {
		return 0, false
	}
	switch item := value.(type) {
	case int:
		return item, true
	case int64:
		return int(item), true
	case float64:
		return int(item), true
	case json.Number:
		parsed, err := item.Int64()
		return int(parsed), err == nil
	default:
		return 0, false
	}
}

func payloadMap(payload map[string]any, key string) map[string]any {
	value, ok := payload[key].(map[string]any)
	if !ok {
		return map[string]any{}
	}
	return value
}

func payloadStrings(payload map[string]any, key string) []string {
	value, ok := payload[key]
	if !ok || value == nil {
		return []string{}
	}
	result := make([]string, 0)
	switch items := value.(type) {
	case []string:
		for _, item := range items {
			if item = strings.TrimSpace(item); item != "" {
				result = append(result, truncateText(item, 2000))
			}
		}
	case []any:
		for _, item := range items {
			if text, ok := item.(string); ok {
				if text = strings.TrimSpace(text); text != "" {
					result = append(result, truncateText(text, 2000))
				}
			}
		}
	}
	return result
}

func truncateText(value string, limit int) string {
	if limit <= 0 {
		return value
	}
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	const suffix = "…[truncated]"
	suffixLen := len([]rune(suffix))
	if limit <= suffixLen {
		return string(runes[:limit])
	}
	return strings.TrimSpace(string(runes[:limit-suffixLen])) + suffix
}
