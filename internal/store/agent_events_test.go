package store

import (
	"errors"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/RayLSun/shendu/internal/domain"
)

func eventFixture(agent domain.Agent, eventType, sessionID, turnID, hostID, projectKey string, payload map[string]any) domain.AgentEvent {
	return domain.AgentEvent{
		SchemaVersion: "1.0",
		EventID:       domain.NewID(),
		EventType:     eventType,
		OccurredAt:    time.Now().UTC(),
		Source: domain.AgentEventSource{
			Adapter: "test-adapter",
			Agent:   agent.Name,
			HostID:  hostID,
		},
		Workspace: domain.AgentEventWorkspace{
			ProjectKey: projectKey,
		},
		Session: domain.AgentEventSession{
			ExternalSessionID: sessionID,
			ExternalTurnID:    turnID,
		},
		Payload: payload,
	}
}

func TestAgentEventSessionStartCreatesNoBuilding(t *testing.T) {
	st, ctx := newTestStore(t)
	agent := testAgent(t, st, "lifecycle-agent")

	result, err := st.ProcessAgentEvent(ctx, agent, eventFixture(
		agent, domain.AgentEventSessionStarted, "session-start", "", "host-a", "project-start", nil,
	))
	if err != nil {
		t.Fatalf("process session.started: %v", err)
	}
	if result.TaskID != "" || result.ExecutionID != "" {
		t.Fatalf("session.started created building/room: %+v", result)
	}
	if got := countRows(t, st, `SELECT COUNT(*) FROM tasks`); got != 0 {
		t.Fatalf("tasks after session.started = %d, want 0", got)
	}
	if got := countRows(t, st, `SELECT COUNT(*) FROM executions`); got != 0 {
		t.Fatalf("executions after session.started = %d, want 0", got)
	}
	if got := countRows(t, st, `SELECT COUNT(*) FROM agent_sessions`); got != 1 {
		t.Fatalf("agent sessions after session.started = %d, want 1", got)
	}
}

func TestAgentEventCheckpointIdempotencyIncludesPayload(t *testing.T) {
	st, ctx := newTestStore(t)
	agent := testAgent(t, st, "checkpoint-agent")
	projectKey := "git:https://example.com/checkpoint.git"

	first := eventFixture(agent, domain.AgentEventCheckpoint, "checkpoint-session", "turn-1", "host-a", projectKey, map[string]any{
		"project_title": "检查点大楼",
		"summary":       "第一步完成",
		"progress":      10,
	})
	firstResult, err := st.ProcessAgentEvent(ctx, agent, first)
	if err != nil {
		t.Fatalf("process first checkpoint: %v", err)
	}
	if firstResult.TaskID == "" || firstResult.ExecutionID == "" || firstResult.Replay {
		t.Fatalf("unexpected first checkpoint result: %+v", firstResult)
	}

	replay := first
	replay.EventID = domain.NewID()
	replay.OccurredAt = first.OccurredAt.Add(time.Minute)
	replayResult, err := st.ProcessAgentEvent(ctx, agent, replay)
	if err != nil {
		t.Fatalf("replay first checkpoint: %v", err)
	}
	if !replayResult.Replay || replayResult.EventID != firstResult.EventID ||
		replayResult.TaskID != firstResult.TaskID || replayResult.ExecutionID != firstResult.ExecutionID {
		t.Fatalf("same payload should replay original event: first=%+v replay=%+v", firstResult, replayResult)
	}

	second := eventFixture(agent, domain.AgentEventCheckpoint, "checkpoint-session", "turn-1", "host-a", projectKey, map[string]any{
		"summary":  "第二步完成",
		"progress": 20,
	})
	secondResult, err := st.ProcessAgentEvent(ctx, agent, second)
	if err != nil {
		t.Fatalf("process second checkpoint: %v", err)
	}
	if secondResult.Replay {
		t.Fatalf("different checkpoint payload was incorrectly swallowed as replay: %+v", secondResult)
	}
	if secondResult.TaskID != firstResult.TaskID || secondResult.ExecutionID != firstResult.ExecutionID {
		t.Fatalf("checkpoints should share building and room: first=%+v second=%+v", firstResult, secondResult)
	}
	if got := countRows(t, st, `SELECT COUNT(*) FROM agent_events`); got != 2 {
		t.Fatalf("agent event ledger rows = %d, want 2", got)
	}
	if got := countRows(t, st, `SELECT COUNT(*) FROM tasks`); got != 1 {
		t.Fatalf("tasks = %d, want 1", got)
	}
	if got := countRows(t, st, `SELECT COUNT(*) FROM executions`); got != 1 {
		t.Fatalf("executions = %d, want 1", got)
	}
}

func TestAgentEventSameProjectNewSessionReusesTaskOnly(t *testing.T) {
	st, ctx := newTestStore(t)
	agent := testAgent(t, st, "project-agent")
	projectKey := "git:https://example.com/reused-project.git"

	first, err := st.ProcessAgentEvent(ctx, agent, eventFixture(
		agent, domain.AgentEventTurnStarted, "session-one", "turn-one", "host-a", projectKey,
		map[string]any{"project_title": "持续项目"},
	))
	if err != nil {
		t.Fatalf("process first session: %v", err)
	}
	second, err := st.ProcessAgentEvent(ctx, agent, eventFixture(
		agent, domain.AgentEventTurnStarted, "session-two", "turn-two", "host-a", projectKey,
		map[string]any{"project_title": "持续项目"},
	))
	if err != nil {
		t.Fatalf("process second session: %v", err)
	}
	if first.TaskID != second.TaskID {
		t.Fatalf("same project should reuse task: first=%s second=%s", first.TaskID, second.TaskID)
	}
	if first.ExecutionID == second.ExecutionID {
		t.Fatalf("new session should create a new room, both got %s", first.ExecutionID)
	}
	if got := countRows(t, st, `SELECT COUNT(*) FROM tasks`); got != 1 {
		t.Fatalf("tasks = %d, want 1", got)
	}
	if got := countRows(t, st, `SELECT COUNT(*) FROM executions`); got != 2 {
		t.Fatalf("executions = %d, want 2", got)
	}
}

func TestAgentEventSameExternalSessionIDIsIsolatedByHost(t *testing.T) {
	st, ctx := newTestStore(t)
	agent := testAgent(t, st, "multi-host-agent")
	projectKey := "git:https://example.com/multi-host.git"

	first, err := st.ProcessAgentEvent(ctx, agent, eventFixture(
		agent, domain.AgentEventTurnStarted, "shared-session-id", "turn-a", "host-a", projectKey,
		map[string]any{"project_title": "多主机项目"},
	))
	if err != nil {
		t.Fatalf("process host-a event: %v", err)
	}
	second, err := st.ProcessAgentEvent(ctx, agent, eventFixture(
		agent, domain.AgentEventTurnStarted, "shared-session-id", "turn-b", "host-b", projectKey,
		map[string]any{"project_title": "多主机项目"},
	))
	if err != nil {
		t.Fatalf("process host-b event: %v", err)
	}
	if first.TaskID != second.TaskID {
		t.Fatalf("same project should share task across hosts: first=%s second=%s", first.TaskID, second.TaskID)
	}
	if first.ExecutionID == second.ExecutionID {
		t.Fatalf("cross-host external session incorrectly reused execution %s", first.ExecutionID)
	}
	if got := countRows(t, st, `SELECT COUNT(*) FROM agent_sessions`); got != 2 {
		t.Fatalf("agent sessions = %d, want 2", got)
	}
	var hosts int
	if err := st.DB().QueryRow(`SELECT COUNT(DISTINCT host_id) FROM agent_sessions`).Scan(&hosts); err != nil {
		t.Fatalf("count session hosts: %v", err)
	}
	if hosts != 2 {
		t.Fatalf("session host count = %d, want 2", hosts)
	}
}

func TestAgentEventSessionEndedClosesOnlyExistingRoom(t *testing.T) {
	st, ctx := newTestStore(t)
	agent := testAgent(t, st, "closing-agent")

	unused, err := st.ProcessAgentEvent(ctx, agent, eventFixture(
		agent, domain.AgentEventSessionEnded, "never-started", "", "host-a", "project-never", nil,
	))
	if err != nil {
		t.Fatalf("close empty session: %v", err)
	}
	if unused.TaskID != "" || unused.ExecutionID != "" {
		t.Fatalf("empty session close created business entities: %+v", unused)
	}
	if got := countRows(t, st, `SELECT COUNT(*) FROM tasks`); got != 0 {
		t.Fatalf("tasks after empty close = %d, want 0", got)
	}

	started, err := st.ProcessAgentEvent(ctx, agent, eventFixture(
		agent, domain.AgentEventTurnStarted, "active-session", "turn-1", "host-a", "project-active",
		map[string]any{"project_title": "可关闭大楼"},
	))
	if err != nil {
		t.Fatalf("start active session: %v", err)
	}
	closed, err := st.ProcessAgentEvent(ctx, agent, eventFixture(
		agent, domain.AgentEventSessionEnded, "active-session", "turn-1", "host-a", "project-active", nil,
	))
	if err != nil {
		t.Fatalf("close active session: %v", err)
	}
	if closed.TaskID != started.TaskID || closed.ExecutionID != started.ExecutionID {
		t.Fatalf("close result does not reference existing room: started=%+v closed=%+v", started, closed)
	}
	executions, err := st.ListExecutions(ctx, started.TaskID)
	if err != nil {
		t.Fatalf("list executions: %v", err)
	}
	if len(executions) != 1 || executions[0].Status != domain.ExecutionCompleted || executions[0].EndedAt == nil {
		t.Fatalf("execution was not closed: %+v", executions)
	}
}

func TestAgentEventChineseSummaryIsTruncatedWithoutBreakingUTF8(t *testing.T) {
	st, ctx := newTestStore(t)
	agent := testAgent(t, st, "utf8-agent")
	summary := strings.Repeat("神", agentEventSummaryLimit+100)
	result, err := st.ProcessAgentEvent(ctx, agent, eventFixture(
		agent, domain.AgentEventCheckpoint, "utf8-session", "turn", "host-a", "project-utf8",
		map[string]any{"project_title": "中文摘要", "summary": summary},
	))
	if err != nil {
		t.Fatalf("process UTF-8 checkpoint: %v", err)
	}
	executions, err := st.ListExecutions(ctx, result.TaskID)
	if err != nil || len(executions) != 1 {
		t.Fatalf("list executions: %+v, err=%v", executions, err)
	}
	got := executions[0].Summary
	if !utf8.ValidString(got) {
		t.Fatal("truncated summary is not valid UTF-8")
	}
	if utf8.RuneCountInString(got) > agentEventSummaryLimit {
		t.Fatalf("summary rune length = %d, want <= %d", utf8.RuneCountInString(got), agentEventSummaryLimit)
	}
}

func TestLinkProjectRejectsDifferentTaskForSameProjectKey(t *testing.T) {
	st, ctx := newTestStore(t)
	firstTask := testTask(t, st, "第一栋楼")
	secondTask := testTask(t, st, "第二栋楼")
	actor := userActor(st)

	link, err := st.LinkProject(ctx, actor, domain.ProjectLinkRequest{
		ProjectKey: "git:https://example.com/conflict.git",
		TaskID:     firstTask.ID,
		Title:      "第一栋楼",
	}, "")
	if err != nil {
		t.Fatalf("link first task: %v", err)
	}
	reused, err := st.LinkProject(ctx, actor, domain.ProjectLinkRequest{
		ProjectKey: "git:https://example.com/conflict.git",
		TaskID:     firstTask.ID,
	}, "")
	if err != nil || reused.ID != link.ID {
		t.Fatalf("same task link should be idempotent: link=%+v reused=%+v err=%v", link, reused, err)
	}
	_, err = st.LinkProject(ctx, actor, domain.ProjectLinkRequest{
		ProjectKey: "git:https://example.com/conflict.git",
		TaskID:     secondTask.ID,
	}, "")
	if !errors.Is(err, ErrConflict) {
		t.Fatalf("different task link error = %v, want conflict", err)
	}
}

func TestExportImportPreservesProjectLinksAgentSessionsAndEvents(t *testing.T) {
	source, ctx := newTestStore(t)
	agent := testAgent(t, source, "export-agent")
	projectKey := "git:https://example.com/export.git"
	started, err := source.ProcessAgentEvent(ctx, agent, eventFixture(
		agent, domain.AgentEventTurnStarted, "export-session", "turn-export", "host-export", projectKey,
		map[string]any{"project_title": "导出大楼", "summary": "export"},
	))
	if err != nil {
		t.Fatalf("process turn.started: %v", err)
	}
	if _, err := source.ProcessAgentEvent(ctx, agent, eventFixture(
		agent, domain.AgentEventSessionEnded, "export-session", "turn-export", "host-export", projectKey, nil,
	)); err != nil {
		t.Fatalf("process session.ended: %v", err)
	}

	pkg, err := source.ExportWorkspace(ctx)
	if err != nil {
		t.Fatalf("export workspace: %v", err)
	}
	if len(pkg.ProjectLinks) != 1 || len(pkg.AgentSessions) != 1 || len(pkg.AgentEvents) != 2 {
		t.Fatalf("exported new entities: links=%d sessions=%d events=%d", len(pkg.ProjectLinks), len(pkg.AgentSessions), len(pkg.AgentEvents))
	}
	session := pkg.AgentSessions[0]
	if session.HostID != "host-export" || session.EndedAt == nil || session.Status != domain.ExecutionCompleted {
		t.Fatalf("exported session lost host/ended state: %+v", session)
	}
	if session.TaskID == nil || *session.TaskID != started.TaskID || session.ExecutionID == nil || *session.ExecutionID != started.ExecutionID {
		t.Fatalf("exported session references wrong room: %+v", session)
	}

	destination, destCtx := newTestStore(t)
	if err := destination.ImportWorkspace(destCtx, pkg); err != nil {
		t.Fatalf("import workspace: %v", err)
	}
	roundTrip, err := destination.ExportWorkspace(destCtx)
	if err != nil {
		t.Fatalf("re-export workspace: %v", err)
	}
	if len(roundTrip.ProjectLinks) != 1 || len(roundTrip.AgentSessions) != 1 || len(roundTrip.AgentEvents) != 2 {
		t.Fatalf("round-trip new entities: links=%d sessions=%d events=%d", len(roundTrip.ProjectLinks), len(roundTrip.AgentSessions), len(roundTrip.AgentEvents))
	}
	if roundTrip.AgentSessions[0].HostID != "host-export" || roundTrip.AgentSessions[0].EndedAt == nil {
		t.Fatalf("round-trip session lost host/ended_at: %+v", roundTrip.AgentSessions[0])
	}
}
