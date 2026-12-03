package api

import (
	"context"
	"time"

	"github.com/RayLSun/shendu/internal/domain"
	"github.com/RayLSun/shendu/internal/store"
)

// Store is the persistence contract consumed by the HTTP API. *store.Store
// (SQLite) is the only implementation today; a future shendu-cloud store must
// implement exactly this surface. File-level SQLite operations such as backup,
// restore and prune are deliberately outside it and stay on *store.Store.
type Store interface {
	AddSubtask(ctx context.Context, taskID string, actor domain.Actor, req domain.CreateSubtaskRequest, requestID string) (domain.Subtask, error)
	AttachmentPath(artifactID string) (string, error)
	AuthenticateAgentToken(ctx context.Context, tokenHash string) (domain.Agent, error)
	Checkpoint(ctx context.Context, taskID string, actor domain.Actor, req domain.CheckpointRequest, requestID string) (domain.Event, error)
	ClaimTask(ctx context.Context, taskID, agentID string, leaseDuration time.Duration, requestID string) (domain.ClaimResult, error)
	CompleteTask(ctx context.Context, taskID string, actor domain.Actor, requestID string) error
	CreateDecision(ctx context.Context, taskID string, actor domain.Actor, req domain.CreateDecisionRequest, requestID string) (domain.Decision, error)
	CreateHandoff(ctx context.Context, taskID string, actor domain.Actor, req domain.HandoffRequest, requestID string) (domain.Handoff, error)
	CreateTask(ctx context.Context, actor domain.Actor, req domain.CreateTaskRequest, requestID string) (domain.Task, error)
	DependencyMap(ctx context.Context) (map[string][]string, error)
	ExportWorkspace(ctx context.Context) (domain.ExportPackage, error)
	GetArtifactByID(ctx context.Context, artifactID string) (domain.Artifact, error)
	GetTask(ctx context.Context, taskID string) (domain.Task, error)
	GetTaskContext(ctx context.Context, taskID string) (domain.TaskContext, error)
	Heartbeat(ctx context.Context, taskID, agentID string, leaseDuration time.Duration) (domain.Lease, error)
	ImportTranscriptContent(ctx context.Context, taskID string, actor domain.Actor, req domain.ImportTranscriptRequest, requestID string) (domain.ImportTranscriptResult, error)
	ImportWorkspace(ctx context.Context, pkg domain.ExportPackage) error
	LatestAgentRuntimeObservation(ctx context.Context, agentName, adapterName, externalSessionID string, since time.Time) (domain.AgentRuntimeObservation, error)
	LinkProject(ctx context.Context, actor domain.Actor, req domain.ProjectLinkRequest, requestID string) (domain.ProjectLink, error)
	ListEventsAfter(ctx context.Context, sequence int64, limit int) ([]domain.StreamEvent, error)
	ListProjectLinks(ctx context.Context) ([]domain.ProjectLink, error)
	ListSubtasks(ctx context.Context, taskID string) ([]domain.Subtask, error)
	ListTasks(ctx context.Context) ([]domain.Task, error)
	OwnerID() string
	ProcessAgentEvent(ctx context.Context, agent domain.Agent, event domain.AgentEvent) (domain.AgentEventResult, error)
	RegisterArtifact(ctx context.Context, taskID string, actor domain.Actor, req domain.CreateArtifactRequest, requestID string) (domain.Artifact, domain.Event, error)
	RegisterAttachment(ctx context.Context, taskID string, actor domain.Actor, title string, originalName string, mimeType string, data []byte, requestID string) (domain.Artifact, domain.Event, error)
	ReleaseTask(ctx context.Context, taskID string, actor domain.Actor, requestID string) error
	ReplaceAgentToken(ctx context.Context, workspaceID, agentID, tokenHash string, expiresAt *time.Time) error
	SubtaskCounts(ctx context.Context) (map[string]int, error)
	TranscriptPath(artifactID, format string) (string, error)
	UpdateSubtask(ctx context.Context, taskID, subtaskID string, actor domain.Actor, req domain.UpdateSubtaskRequest, requestID string) (domain.Subtask, error)
	UpsertAgent(ctx context.Context, workspaceID string, req domain.AgentConnectRequest) (domain.Agent, error)
	Workspace(ctx context.Context) (domain.Workspace, error)
	WorkspaceID() string
}

var _ Store = (*store.Store)(nil)
