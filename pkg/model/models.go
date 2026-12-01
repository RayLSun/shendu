package model

import "time"

const (
	WorkspaceKindLocal = "local"
	WorkspaceKindCloud = "cloud"

	TaskStatusPlanned  = "planned"
	TaskStatusReady    = "ready"
	TaskStatusActive   = "active"
	TaskStatusBlocked  = "blocked"
	TaskStatusReview   = "review"
	TaskStatusDone     = "done"
	TaskStatusArchived = "archived"

	ExecutionRunning   = "running"
	ExecutionCompleted = "completed"
	ExecutionFailed    = "failed"
	ExecutionAbandoned = "abandoned"

	LeaseActive   = "active"
	LeaseExpired  = "expired"
	LeaseReleased = "released"

	ActorUser   = "user"
	ActorAgent  = "agent"
	ActorSystem = "system"
)

type Workspace struct {
	ID          string    `json:"id"`
	OwnerID     string    `json:"owner_id"`
	Kind        string    `json:"kind"`
	Name        string    `json:"name"`
	Description string    `json:"description,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

type Agent struct {
	ID          string     `json:"id"`
	WorkspaceID string     `json:"workspace_id"`
	Name        string     `json:"name"`
	Kind        string     `json:"kind"`
	Platform    string     `json:"platform"`
	Scopes      []string   `json:"scopes"`
	LastSeenAt  *time.Time `json:"last_seen_at,omitempty"`
	CreatedAt   time.Time  `json:"created_at"`
}

type AgentConnectRequest struct {
	Name     string `json:"name"`
	Kind     string `json:"kind"`
	Platform string `json:"platform"`
}

type AgentConnectResponse struct {
	Agent       Agent  `json:"agent"`
	Token       string `json:"token"`
	WorkspaceID string `json:"workspace_id"`
	BaseURL     string `json:"base_url"`
	Guide       string `json:"guide"`
}

type Task struct {
	ID                 string     `json:"id"`
	WorkspaceID        string     `json:"workspace_id"`
	Title              string     `json:"title"`
	Slug               string     `json:"slug"`
	Summary            string     `json:"summary"`
	Brief              string     `json:"brief,omitempty"`
	AcceptanceCriteria string     `json:"acceptance_criteria,omitempty"`
	Status             string     `json:"status"`
	Priority           string     `json:"priority"`
	District           string     `json:"district"`
	Scale              string     `json:"scale"`
	Progress           int        `json:"progress"`
	Version            int        `json:"version"`
	OwnerAgentID       *string    `json:"owner_agent_id,omitempty"`
	CurrentHandoffID   *string    `json:"current_handoff_id,omitempty"`
	CreatedAt          time.Time  `json:"created_at"`
	UpdatedAt          time.Time  `json:"updated_at"`
	ArchivedAt         *time.Time `json:"archived_at,omitempty"`
}

type Subtask struct {
	ID          string     `json:"id"`
	WorkspaceID string     `json:"workspace_id"`
	TaskID      string     `json:"task_id"`
	Title       string     `json:"title"`
	Description string     `json:"description,omitempty"`
	Status      string     `json:"status"`
	Order       int        `json:"order"`
	CreatedAt   time.Time  `json:"created_at"`
	UpdatedAt   time.Time  `json:"updated_at"`
	CompletedAt *time.Time `json:"completed_at,omitempty"`
}

type Execution struct {
	ID                string     `json:"id"`
	WorkspaceID       string     `json:"workspace_id"`
	TaskID            string     `json:"task_id"`
	SubtaskID         *string    `json:"subtask_id,omitempty"`
	AgentID           string     `json:"agent_id"`
	SessionExternalID string     `json:"session_external_id,omitempty"`
	Title             string     `json:"title"`
	Summary           string     `json:"summary,omitempty"`
	Status            string     `json:"status"`
	StartedAt         time.Time  `json:"started_at"`
	EndedAt           *time.Time `json:"ended_at,omitempty"`
	CreatedAt         time.Time  `json:"created_at"`
}

type Lease struct {
	ID          string    `json:"id"`
	WorkspaceID string    `json:"workspace_id"`
	TaskID      string    `json:"task_id"`
	ExecutionID string    `json:"execution_id"`
	AgentID     string    `json:"agent_id"`
	LeaseUntil  time.Time `json:"lease_until"`
	HeartbeatAt time.Time `json:"heartbeat_at"`
	Status      string    `json:"status"`
	CreatedAt   time.Time `json:"created_at"`
}

type ClaimResult struct {
	Task      Task      `json:"task"`
	Execution Execution `json:"execution"`
	Lease     Lease     `json:"lease"`
}

type Event struct {
	ID          string         `json:"id"`
	WorkspaceID string         `json:"workspace_id"`
	TaskID      string         `json:"task_id"`
	ExecutionID *string        `json:"execution_id,omitempty"`
	ActorType   string         `json:"actor_type"`
	ActorID     string         `json:"actor_id"`
	Type        string         `json:"type"`
	Payload     map[string]any `json:"payload"`
	RequestID   string         `json:"request_id,omitempty"`
	CreatedAt   time.Time      `json:"created_at"`
}

type Decision struct {
	ID          string    `json:"id"`
	WorkspaceID string    `json:"workspace_id"`
	TaskID      string    `json:"task_id"`
	Title       string    `json:"title"`
	Context     string    `json:"context,omitempty"`
	Decision    string    `json:"decision"`
	Rationale   string    `json:"rationale,omitempty"`
	CreatedBy   string    `json:"created_by"`
	CreatedAt   time.Time `json:"created_at"`
}

type Artifact struct {
	ID          string    `json:"id"`
	WorkspaceID string    `json:"workspace_id"`
	TaskID      string    `json:"task_id"`
	ExecutionID *string   `json:"execution_id,omitempty"`
	Kind        string    `json:"kind"`
	Title       string    `json:"title"`
	URI         string    `json:"uri"`
	Metadata    string    `json:"metadata,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
}

type Handoff struct {
	ID             string    `json:"id"`
	WorkspaceID    string    `json:"workspace_id"`
	TaskID         string    `json:"task_id"`
	ExecutionID    *string   `json:"execution_id,omitempty"`
	Goal           string    `json:"goal"`
	StatusSummary  string    `json:"status_summary"`
	Completed      []string  `json:"completed"`
	InProgress     []string  `json:"in_progress"`
	Blockers       []string  `json:"blockers"`
	FailedAttempts []string  `json:"failed_attempts"`
	NextActions    []string  `json:"next_actions"`
	ImportantFiles []string  `json:"important_files"`
	Risks          []string  `json:"risks"`
	CreatedBy      string    `json:"created_by"`
	CreatedAt      time.Time `json:"created_at"`
}

type HandoffRequest struct {
	Goal           string   `json:"goal"`
	StatusSummary  string   `json:"status_summary"`
	Completed      []string `json:"completed,omitempty"`
	InProgress     []string `json:"in_progress,omitempty"`
	Blockers       []string `json:"blockers,omitempty"`
	FailedAttempts []string `json:"failed_attempts,omitempty"`
	NextActions    []string `json:"next_actions,omitempty"`
	ImportantFiles []string `json:"important_files,omitempty"`
	Risks          []string `json:"risks,omitempty"`
	Release        *bool    `json:"release,omitempty"`
}

type CreateTaskRequest struct {
	Title              string   `json:"title"`
	Summary            string   `json:"summary,omitempty"`
	Brief              string   `json:"brief,omitempty"`
	AcceptanceCriteria string   `json:"acceptance_criteria,omitempty"`
	Priority           string   `json:"priority,omitempty"`
	District           string   `json:"district,omitempty"`
	Scale              string   `json:"scale,omitempty"`
	Status             string   `json:"status,omitempty"`
	Subtasks           []string `json:"subtasks,omitempty"`
	Dependencies       []string `json:"dependencies,omitempty"`
}

type CreateSubtaskRequest struct {
	Title       string `json:"title"`
	Description string `json:"description,omitempty"`
	Status      string `json:"status,omitempty"`
	Order       *int   `json:"order,omitempty"`
}

type UpdateSubtaskRequest struct {
	Title       *string `json:"title,omitempty"`
	Description *string `json:"description,omitempty"`
	Status      *string `json:"status,omitempty"`
	Order       *int    `json:"order,omitempty"`
}

type CreateDecisionRequest struct {
	Title     string `json:"title"`
	Context   string `json:"context,omitempty"`
	Decision  string `json:"decision"`
	Rationale string `json:"rationale,omitempty"`
}

type CreateArtifactRequest struct {
	Kind        string         `json:"kind"`
	Title       string         `json:"title"`
	URI         string         `json:"uri"`
	ExecutionID *string        `json:"execution_id,omitempty"`
	Metadata    map[string]any `json:"metadata,omitempty"`
}

type ImportTranscriptRequest struct {
	Format            string `json:"format"`
	Source            string `json:"source"`
	Title             string `json:"title,omitempty"`
	SessionExternalID string `json:"session_external_id,omitempty"`
	Content           string `json:"content"`
}

type ImportTranscriptResult struct {
	Artifact Artifact `json:"artifact"`
	Event    Event    `json:"event"`
}

type CheckpointRequest struct {
	Summary   string         `json:"summary"`
	Next      string         `json:"next,omitempty"`
	Status    string         `json:"status,omitempty"`
	Progress  *int           `json:"progress,omitempty"`
	Artifacts []string       `json:"artifacts,omitempty"`
	Metadata  map[string]any `json:"metadata,omitempty"`
}

type TaskContext struct {
	Task            Task        `json:"task"`
	Subtasks        []Subtask   `json:"subtasks"`
	LatestHandoff   *Handoff    `json:"latest_handoff,omitempty"`
	Handoffs        []Handoff   `json:"handoffs"`
	Decisions       []Decision  `json:"decisions"`
	Artifacts       []Artifact  `json:"artifacts"`
	Executions      []Execution `json:"executions"`
	RecentEvents    []Event     `json:"recent_events"`
	ActiveExecution *Execution  `json:"active_execution,omitempty"`
	ActiveLease     *Lease      `json:"active_lease,omitempty"`
}

type TaskDependency struct {
	TaskID      string    `json:"task_id"`
	DependsOnID string    `json:"depends_on_id"`
	CreatedAt   time.Time `json:"created_at"`
}

type StreamEvent struct {
	Sequence int64 `json:"sequence"`
	Event    Event `json:"event"`
}

type ExportPackage struct {
	FormatVersion int                `json:"format_version"`
	ExportedAt    time.Time          `json:"exported_at"`
	Workspace     Workspace          `json:"workspace"`
	Agents        []Agent            `json:"agents"`
	Tasks         []Task             `json:"tasks"`
	Subtasks      []Subtask          `json:"subtasks"`
	Executions    []Execution        `json:"executions"`
	Events        []Event            `json:"events"`
	Decisions     []Decision         `json:"decisions"`
	Artifacts     []Artifact         `json:"artifacts"`
	Handoffs      []Handoff          `json:"handoffs"`
	Dependencies  []TaskDependency   `json:"dependencies"`
	ProjectLinks  []ProjectLink      `json:"project_links"`
	AgentSessions []AgentSession     `json:"agent_sessions"`
	AgentEvents   []AgentEventRecord `json:"agent_events"`
}

type CityTask struct {
	ID           string   `json:"id"`
	Title        string   `json:"title"`
	Status       string   `json:"status"`
	District     string   `json:"district"`
	Archetype    string   `json:"archetype"`
	Priority     string   `json:"priority"`
	Progress     int      `json:"progress"`
	Floors       int      `json:"floors"`
	Width        float64  `json:"width"`
	Depth        float64  `json:"depth"`
	Height       float64  `json:"height"`
	X            float64  `json:"x"`
	Z            float64  `json:"z"`
	IsLandmark   bool     `json:"is_landmark"`
	Dependencies []string `json:"dependencies,omitempty"`
}

type City struct {
	Palace    CityPalace `json:"palace"`
	Buildings []CityTask `json:"buildings"`
	Buffer    float64    `json:"buffer"`
}

type CityPalace struct {
	Name   string  `json:"name"`
	X      float64 `json:"x"`
	Z      float64 `json:"z"`
	Width  float64 `json:"width"`
	Depth  float64 `json:"depth"`
	Height float64 `json:"height"`
}

const (
	AgentEventSessionStarted     = "session.started"
	AgentEventTurnStarted        = "turn.started"
	AgentEventTurnCompleted      = "turn.completed"
	AgentEventSessionEnded       = "session.ended"
	AgentEventCheckpoint         = "checkpoint.recorded"
	AgentEventSubtaskCreated     = "subtask.created"
	AgentEventSubtaskUpdated     = "subtask.updated"
	AgentEventDecisionRecorded   = "decision.recorded"
	AgentEventArtifactRegistered = "artifact.registered"
	AgentEventHandoffCreated     = "handoff.created"
)

// AgentEventSource identifies the adapter and host that produced an event.
type AgentEventSource struct {
	Adapter      string   `json:"adapter"`
	Agent        string   `json:"agent"`
	AgentVersion string   `json:"agent_version,omitempty"`
	HostID       string   `json:"host_id,omitempty"`
	Platform     string   `json:"platform,omitempty"`
	Capabilities []string `json:"capabilities,omitempty"`
}

type AgentEventWorkspace struct {
	CWD          string `json:"cwd,omitempty"`
	ProjectRoot  string `json:"project_root,omitempty"`
	ProjectKey   string `json:"project_key,omitempty"`
	ProjectTitle string `json:"project_title,omitempty"`
}

type AgentEventSession struct {
	ExternalSessionID string `json:"external_session_id"`
	ExternalTurnID    string `json:"external_turn_id,omitempty"`
}

// AgentEvent is the adapter-neutral event envelope written by an Agent.
type AgentEvent struct {
	SchemaVersion  string              `json:"schema_version"`
	EventID        string              `json:"event_id"`
	IdempotencyKey string              `json:"idempotency_key"`
	EventType      string              `json:"event_type"`
	OccurredAt     time.Time           `json:"occurred_at"`
	Source         AgentEventSource    `json:"source"`
	Workspace      AgentEventWorkspace `json:"workspace"`
	Session        AgentEventSession   `json:"session"`
	Payload        map[string]any      `json:"payload,omitempty"`
}

type AgentEventResult struct {
	Accepted    bool   `json:"accepted"`
	Replay      bool   `json:"replay"`
	EventID     string `json:"event_id"`
	TaskID      string `json:"task_id,omitempty"`
	ExecutionID string `json:"execution_id,omitempty"`
	SessionID   string `json:"session_id,omitempty"`
	EventType   string `json:"event_type"`
}

// ProjectLink binds a stable workspace anchor to a Task/building.
type ProjectLink struct {
	ID              string    `json:"id"`
	WorkspaceID     string    `json:"workspace_id"`
	TaskID          string    `json:"task_id"`
	ProjectKey      string    `json:"project_key"`
	RootPath        string    `json:"root_path,omitempty"`
	CanonicalRemote string    `json:"canonical_remote,omitempty"`
	Title           string    `json:"title,omitempty"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
}

type ProjectLinkRequest struct {
	ProjectKey      string `json:"project_key"`
	TaskID          string `json:"task_id,omitempty"`
	RootPath        string `json:"root_path,omitempty"`
	CanonicalRemote string `json:"canonical_remote,omitempty"`
	Title           string `json:"title,omitempty"`
	Summary         string `json:"summary,omitempty"`
	District        string `json:"district,omitempty"`
	Scale           string `json:"scale,omitempty"`
}

type AgentSession struct {
	ID                string     `json:"id"`
	WorkspaceID       string     `json:"workspace_id"`
	TaskID            *string    `json:"task_id,omitempty"`
	ExecutionID       *string    `json:"execution_id,omitempty"`
	AgentID           string     `json:"agent_id"`
	HostID            string     `json:"host_id"`
	ExternalSessionID string     `json:"external_session_id"`
	Status            string     `json:"status"`
	StartedAt         time.Time  `json:"started_at"`
	LastSeenAt        time.Time  `json:"last_seen_at"`
	EndedAt           *time.Time `json:"ended_at,omitempty"`
}

// AgentEventRecord is the durable event-ledger representation used by Workspace
// export/import. AgentEvent carries the wire envelope; this record additionally
// records which local session and agent processed it.
type AgentEventRecord struct {
	ID             string           `json:"id"`
	WorkspaceID    string           `json:"workspace_id"`
	TaskID         *string          `json:"task_id,omitempty"`
	ExecutionID    *string          `json:"execution_id,omitempty"`
	AgentSessionID *string          `json:"agent_session_id,omitempty"`
	AgentID        string           `json:"agent_id"`
	EventType      string           `json:"event_type"`
	IdempotencyKey string           `json:"idempotency_key"`
	Source         AgentEventSource `json:"source"`
	Payload        map[string]any   `json:"payload"`
	OccurredAt     time.Time        `json:"occurred_at"`
	CreatedAt      time.Time        `json:"created_at"`
}

// AgentRuntimeObservation answers whether a fresh lifecycle event from the
// selected adapter has actually reached this workspace. Configuration and a
// synthetic attach probe are deliberately insufficient.
type AgentRuntimeObservation struct {
	Observed       bool              `json:"observed"`
	Agent          string            `json:"agent"`
	Adapter        string            `json:"adapter"`
	SessionID      string            `json:"session_id,omitempty"`
	SessionMatched bool              `json:"session_matched"`
	Since          time.Time         `json:"since"`
	Event          *AgentEventRecord `json:"event,omitempty"`
	Reason         string            `json:"reason,omitempty"`
}

type Actor struct {
	Type string
	ID   string
}
