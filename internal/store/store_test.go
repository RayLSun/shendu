package store

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/RayLSun/shendu/internal/domain"
)

func newTestStore(t *testing.T) (*Store, context.Context) {
	t.Helper()
	st, err := Open(filepath.Join(t.TempDir(), "shendu.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	ctx := context.Background()
	if err := st.Migrate(ctx); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if _, err := st.EnsureWorkspace(ctx, "test-owner", "测试神都"); err != nil {
		t.Fatalf("ensure workspace: %v", err)
	}
	return st, ctx
}

func testAgent(t *testing.T, st *Store, name string) domain.Agent {
	t.Helper()
	agent, err := st.UpsertAgent(context.Background(), st.WorkspaceID(), domain.AgentConnectRequest{
		Name: name, Kind: name, Platform: "test",
	})
	if err != nil {
		t.Fatalf("upsert agent %s: %v", name, err)
	}
	return agent
}

func testTask(t *testing.T, st *Store, title string) domain.Task {
	t.Helper()
	task, err := st.CreateTask(context.Background(), domain.Actor{Type: domain.ActorUser, ID: st.OwnerID()}, domain.CreateTaskRequest{
		Title: title, Summary: "test task", Subtasks: []string{"first floor", "second floor"},
	}, "")
	if err != nil {
		t.Fatalf("create task: %v", err)
	}
	return task
}

func userActor(st *Store) domain.Actor {
	return domain.Actor{Type: domain.ActorUser, ID: st.OwnerID()}
}

func agentActor(agent domain.Agent) domain.Actor {
	return domain.Actor{Type: domain.ActorAgent, ID: agent.ID}
}

func countRows(t *testing.T, st *Store, query string, args ...any) int {
	t.Helper()
	var count int
	if err := st.DB().QueryRow(query, args...).Scan(&count); err != nil {
		t.Fatalf("count rows: %v", err)
	}
	return count
}

func TestWorkspaceIsolation(t *testing.T) {
	st, ctx := newTestStore(t)
	visible := testTask(t, st, "可见大楼")

	now := time.Now().UTC()
	otherWorkspaceID := domain.NewID()
	otherTaskID := domain.NewID()
	if _, err := st.DB().ExecContext(ctx, `
		INSERT INTO workspaces (id, owner_id, kind, name, description, created_at, updated_at)
		VALUES (?, ?, ?, ?, '', ?, ?)`,
		otherWorkspaceID, "other-owner", domain.WorkspaceKindLocal, "其他神都", now, now,
	); err != nil {
		t.Fatalf("insert other workspace: %v", err)
	}
	if _, err := st.DB().ExecContext(ctx, `
		INSERT INTO tasks (
			id, workspace_id, title, slug, summary, brief, acceptance_criteria,
			status, priority, district, scale, progress, version, created_at, updated_at
		) VALUES (?, ?, ?, ?, '', '', '', ?, 'medium', 'technology', 'standard', 0, 1, ?, ?)`,
		otherTaskID, otherWorkspaceID, "不可见大楼", "other-task", domain.TaskStatusPlanned, now, now,
	); err != nil {
		t.Fatalf("insert other task: %v", err)
	}

	tasks, err := st.ListTasks(ctx)
	if err != nil {
		t.Fatalf("list tasks: %v", err)
	}
	if len(tasks) != 1 || tasks[0].ID != visible.ID {
		t.Fatalf("workspace leaked tasks: %+v", tasks)
	}
	if _, err := st.GetTask(ctx, otherTaskID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross-workspace task should be hidden, got %v", err)
	}
	if _, err := st.GetTaskContext(ctx, otherTaskID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("cross-workspace context should be hidden, got %v", err)
	}
}

func TestCreateTaskIdempotency(t *testing.T) {
	st, ctx := newTestStore(t)
	first, err := st.CreateTask(ctx, userActor(st), domain.CreateTaskRequest{Title: "幂等大楼"}, "create-key")
	if err != nil {
		t.Fatalf("first create: %v", err)
	}
	second, err := st.CreateTask(ctx, userActor(st), domain.CreateTaskRequest{Title: "不应再建一栋"}, "create-key")
	if err != nil {
		t.Fatalf("replay create: %v", err)
	}
	if first.ID != second.ID {
		t.Fatalf("idempotent create returned different tasks: %s vs %s", first.ID, second.ID)
	}
	if got := countRows(t, st, `SELECT COUNT(*) FROM tasks WHERE workspace_id = ?`, st.WorkspaceID()); got != 1 {
		t.Fatalf("task count = %d, want 1", got)
	}
	if got := countRows(t, st, `SELECT COUNT(*) FROM events WHERE request_id = ?`, "create-key"); got != 1 {
		t.Fatalf("creation event count = %d, want 1", got)
	}
}

func TestClaimAndCheckpointIdempotency(t *testing.T) {
	st, ctx := newTestStore(t)
	task := testTask(t, st, "施工中的大楼")
	agent := testAgent(t, st, "codex")

	first, err := st.ClaimTask(ctx, task.ID, agent.ID, time.Minute, "claim-key")
	if err != nil {
		t.Fatalf("first claim: %v", err)
	}
	second, err := st.ClaimTask(ctx, task.ID, agent.ID, time.Minute, "claim-key")
	if err != nil {
		t.Fatalf("replay claim: %v", err)
	}
	if first.Execution.ID != second.Execution.ID || first.Lease.ID != second.Lease.ID {
		t.Fatalf("claim replay changed result: %+v vs %+v", first, second)
	}
	if got := countRows(t, st, `SELECT COUNT(*) FROM executions WHERE task_id = ?`, task.ID); got != 1 {
		t.Fatalf("execution count = %d, want 1", got)
	}
	if got := countRows(t, st, `SELECT COUNT(*) FROM leases WHERE task_id = ?`, task.ID); got != 1 {
		t.Fatalf("lease count = %d, want 1", got)
	}

	progress := 40
	checkpoint := domain.CheckpointRequest{Summary: "完成 API", Next: "补测试", Progress: &progress}
	firstEvent, err := st.Checkpoint(ctx, task.ID, agentActor(agent), checkpoint, "checkpoint-key")
	if err != nil {
		t.Fatalf("first checkpoint: %v", err)
	}
	progress = 90
	secondEvent, err := st.Checkpoint(ctx, task.ID, agentActor(agent), checkpoint, "checkpoint-key")
	if err != nil {
		t.Fatalf("replay checkpoint: %v", err)
	}
	if firstEvent.ID != secondEvent.ID {
		t.Fatalf("checkpoint replay changed event: %s vs %s", firstEvent.ID, secondEvent.ID)
	}
	updated, err := st.GetTask(ctx, task.ID)
	if err != nil {
		t.Fatalf("get checkpointed task: %v", err)
	}
	if updated.Progress != 40 {
		t.Fatalf("progress = %d, want replayed value 40", updated.Progress)
	}
	if got := countRows(t, st, `SELECT COUNT(*) FROM events WHERE request_id = ?`, "checkpoint-key"); got != 1 {
		t.Fatalf("checkpoint event count = %d, want 1", got)
	}
}

func TestClaimConflictAndHandoffTakeover(t *testing.T) {
	st, ctx := newTestStore(t)
	task := testTask(t, st, "可交接大楼")
	agentA := testAgent(t, st, "agent-a")
	agentB := testAgent(t, st, "agent-b")

	if _, err := st.ClaimTask(ctx, task.ID, agentA.ID, time.Minute, "claim-a"); err != nil {
		t.Fatalf("claim A: %v", err)
	}
	if _, err := st.ClaimTask(ctx, task.ID, agentB.ID, time.Minute, "claim-b"); !errors.Is(err, ErrConflict) {
		t.Fatalf("claim B error = %v, want conflict", err)
	}

	handoff, err := st.CreateHandoff(ctx, task.ID, agentActor(agentA), domain.HandoffRequest{
		Goal: "完成第二版", StatusSummary: "第一版已完成", NextActions: []string{"接着实现"},
	}, "handoff-key")
	if err != nil {
		t.Fatalf("create handoff: %v", err)
	}
	if handoff.ExecutionID == nil || *handoff.ExecutionID == "" {
		t.Fatal("handoff should reference the execution that created it")
	}
	latest, err := st.LatestHandoff(ctx, task.ID)
	if err != nil || latest.ID != handoff.ID {
		t.Fatalf("latest handoff = %+v, err=%v", latest, err)
	}

	result, err := st.ClaimTask(ctx, task.ID, agentB.ID, time.Minute, "claim-b-after-handoff")
	if err != nil {
		t.Fatalf("claim after handoff: %v", err)
	}
	if result.Task.OwnerAgentID == nil || *result.Task.OwnerAgentID != agentB.ID {
		t.Fatalf("owner after takeover = %+v", result.Task.OwnerAgentID)
	}
	if result.Task.Status != domain.TaskStatusActive {
		t.Fatalf("status after takeover = %s, want active", result.Task.Status)
	}
}

func TestExpiredLeaseCanBeRecovered(t *testing.T) {
	st, ctx := newTestStore(t)
	task := testTask(t, st, "租约恢复大楼")
	oldAgent := testAgent(t, st, "old-agent")
	newAgent := testAgent(t, st, "new-agent")

	oldClaim, err := st.ClaimTask(ctx, task.ID, oldAgent.ID, 20*time.Millisecond, "old-claim")
	if err != nil {
		t.Fatalf("old claim: %v", err)
	}
	time.Sleep(50 * time.Millisecond)

	newClaim, err := st.ClaimTask(ctx, task.ID, newAgent.ID, time.Minute, "new-claim")
	if err != nil {
		t.Fatalf("claim after expiry: %v", err)
	}
	if newClaim.Execution.ID == oldClaim.Execution.ID {
		t.Fatal("expired execution was reused")
	}
	if got := countRows(t, st, `SELECT COUNT(*) FROM leases WHERE id = ? AND status = ?`, oldClaim.Lease.ID, domain.LeaseExpired); got != 1 {
		t.Fatalf("old lease was not marked expired")
	}
	if got := countRows(t, st, `SELECT COUNT(*) FROM executions WHERE id = ? AND status = ?`, oldClaim.Execution.ID, domain.ExecutionAbandoned); got != 1 {
		t.Fatalf("old execution was not marked abandoned")
	}
}

func TestReleaseAndCompleteIdempotency(t *testing.T) {
	t.Run("release", func(t *testing.T) {
		st, ctx := newTestStore(t)
		task := testTask(t, st, "释放大楼")
		agent := testAgent(t, st, "releaser")
		if _, err := st.ClaimTask(ctx, task.ID, agent.ID, time.Minute, "claim-release"); err != nil {
			t.Fatalf("claim: %v", err)
		}
		if err := st.ReleaseTask(ctx, task.ID, agentActor(agent), "release-key"); err != nil {
			t.Fatalf("release: %v", err)
		}
		if err := st.ReleaseTask(ctx, task.ID, agentActor(agent), "release-key"); err != nil {
			t.Fatalf("replay release: %v", err)
		}
		updated, err := st.GetTask(ctx, task.ID)
		if err != nil {
			t.Fatalf("get released task: %v", err)
		}
		if updated.Status != domain.TaskStatusReady {
			t.Fatalf("released status = %s, want ready", updated.Status)
		}
		if got := countRows(t, st, `SELECT COUNT(*) FROM events WHERE request_id = ?`, "release-key"); got != 1 {
			t.Fatalf("release event count = %d, want 1", got)
		}
	})

	t.Run("complete", func(t *testing.T) {
		st, ctx := newTestStore(t)
		task := testTask(t, st, "竣工大楼")
		agent := testAgent(t, st, "completer")
		if _, err := st.ClaimTask(ctx, task.ID, agent.ID, time.Minute, "claim-complete"); err != nil {
			t.Fatalf("claim: %v", err)
		}
		if err := st.CompleteTask(ctx, task.ID, agentActor(agent), "complete-key"); err != nil {
			t.Fatalf("complete: %v", err)
		}
		if err := st.CompleteTask(ctx, task.ID, agentActor(agent), "complete-key"); err != nil {
			t.Fatalf("replay complete: %v", err)
		}
		updated, err := st.GetTask(ctx, task.ID)
		if err != nil {
			t.Fatalf("get completed task: %v", err)
		}
		if updated.Status != domain.TaskStatusDone || updated.Progress != 100 {
			t.Fatalf("completed task = status %s progress %d", updated.Status, updated.Progress)
		}
		if got := countRows(t, st, `SELECT COUNT(*) FROM events WHERE request_id = ?`, "complete-key"); got != 1 {
			t.Fatalf("complete event count = %d, want 1", got)
		}
	})
}

func TestHandoffWithoutExecutionDoesNotWriteEmptyReference(t *testing.T) {
	st, ctx := newTestStore(t)
	task := testTask(t, st, "用户交接大楼")
	handoff, err := st.CreateHandoff(ctx, task.ID, userActor(st), domain.HandoffRequest{
		Goal: "用户直接交接", StatusSummary: "没有 Agent 执行", NextActions: []string{"下一个 Agent 继续"},
	}, "user-handoff")
	if err != nil {
		t.Fatalf("user handoff: %v", err)
	}
	if handoff.ExecutionID != nil {
		t.Fatalf("user handoff execution = %q, want nil", *handoff.ExecutionID)
	}
}

func TestExportImportPreservesAllEventsAndDropsCredentials(t *testing.T) {
	source, ctx := newTestStore(t)
	task := testTask(t, source, "导出大楼")
	agent := testAgent(t, source, "exporter")
	if err := source.ReplaceAgentToken(ctx, source.WorkspaceID(), agent.ID, "test-token-hash", nil); err != nil {
		t.Fatalf("replace token: %v", err)
	}
	if _, err := source.ClaimTask(ctx, task.ID, agent.ID, time.Minute, "export-claim"); err != nil {
		t.Fatalf("claim: %v", err)
	}
	progress := 55
	if _, err := source.Checkpoint(ctx, task.ID, agentActor(agent), domain.CheckpointRequest{
		Summary: "导出前检查点", Progress: &progress,
	}, "export-checkpoint"); err != nil {
		t.Fatalf("checkpoint: %v", err)
	}
	if _, err := source.CreateHandoff(ctx, task.ID, agentActor(agent), domain.HandoffRequest{
		Goal: "导出后继续", StatusSummary: "已验证导出", NextActions: []string{"导入并继续"},
	}, "export-handoff"); err != nil {
		t.Fatalf("handoff: %v", err)
	}

	now := time.Now().UTC()
	for i := 0; i < 205; i++ {
		if _, err := source.DB().ExecContext(ctx, `
			INSERT INTO events (id, workspace_id, task_id, actor_type, actor_id, type, payload, request_id, created_at)
			VALUES (?, ?, ?, 'system', 'test', 'test.event', '{}', ?, ?)`,
			fmt.Sprintf("history-event-%03d", i), source.WorkspaceID(), task.ID,
			fmt.Sprintf("history-%03d", i), now.Add(time.Duration(i)*time.Millisecond),
		); err != nil {
			t.Fatalf("insert history event %d: %v", i, err)
		}
	}

	pkg, err := source.ExportWorkspace(ctx)
	if err != nil {
		t.Fatalf("export: %v", err)
	}
	if len(pkg.Events) < 205 {
		t.Fatalf("exported %d events, want at least 205", len(pkg.Events))
	}
	if len(pkg.Executions) == 0 || len(pkg.Handoffs) == 0 {
		t.Fatalf("export missing execution/handoff history: executions=%d handoffs=%d", len(pkg.Executions), len(pkg.Handoffs))
	}

	destination, destCtx := newTestStore(t)
	if err := destination.ImportWorkspace(destCtx, pkg); err != nil {
		t.Fatalf("import: %v", err)
	}
	if got := len(mustEvents(t, destination, destCtx, task.ID)); got != len(pkg.Events) {
		t.Fatalf("imported event count = %d, want %d", got, len(pkg.Events))
	}
	if got := countRows(t, destination, `SELECT COUNT(*) FROM agent_tokens WHERE workspace_id = ?`, destination.WorkspaceID()); got != 0 {
		t.Fatalf("agent tokens after import = %d, want 0", got)
	}
	if got := countRows(t, destination, `SELECT COUNT(*) FROM leases WHERE workspace_id = ?`, destination.WorkspaceID()); got != 0 {
		t.Fatalf("leases after import = %d, want 0", got)
	}
}

func mustEvents(t *testing.T, st *Store, ctx context.Context, taskID string) []domain.Event {
	t.Helper()
	events, err := st.ListAllEvents(ctx, taskID)
	if err != nil {
		t.Fatalf("list all events: %v", err)
	}
	return events
}

func TestImportRejectsBrokenReferencesBeforeClearingWorkspace(t *testing.T) {
	source, ctx := newTestStore(t)
	task := testTask(t, source, "校验引用大楼")
	pkg, err := source.ExportWorkspace(ctx)
	if err != nil {
		t.Fatalf("export: %v", err)
	}
	if len(pkg.Subtasks) == 0 {
		t.Fatal("test fixture should contain subtasks")
	}
	pkg.Subtasks[0].TaskID = "missing-task"

	destination, destCtx := newTestStore(t)
	if err := destination.ImportWorkspace(destCtx, pkg); !errors.Is(err, ErrConflict) {
		t.Fatalf("import error = %v, want conflict", err)
	}
	if _, err := destination.GetTask(destCtx, task.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("destination should remain empty after rejected import, got %v", err)
	}
}
