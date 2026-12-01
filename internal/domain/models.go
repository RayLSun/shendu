// Package domain keeps the historical internal import path while the public
// protocol model lives in pkg/model so external SDKs can use the same types.
package domain

import "github.com/RayLSun/shendu/pkg/model"

const (
	WorkspaceKindLocal = model.WorkspaceKindLocal
	WorkspaceKindCloud = model.WorkspaceKindCloud

	TaskStatusPlanned  = model.TaskStatusPlanned
	TaskStatusReady    = model.TaskStatusReady
	TaskStatusActive   = model.TaskStatusActive
	TaskStatusBlocked  = model.TaskStatusBlocked
	TaskStatusReview   = model.TaskStatusReview
	TaskStatusDone     = model.TaskStatusDone
	TaskStatusArchived = model.TaskStatusArchived

	ExecutionRunning   = model.ExecutionRunning
	ExecutionCompleted = model.ExecutionCompleted
	ExecutionFailed    = model.ExecutionFailed
	ExecutionAbandoned = model.ExecutionAbandoned

	LeaseActive   = model.LeaseActive
	LeaseExpired  = model.LeaseExpired
	LeaseReleased = model.LeaseReleased

	ActorUser   = model.ActorUser
	ActorAgent  = model.ActorAgent
	ActorSystem = model.ActorSystem

	AgentEventSessionStarted     = model.AgentEventSessionStarted
	AgentEventTurnStarted        = model.AgentEventTurnStarted
	AgentEventTurnCompleted      = model.AgentEventTurnCompleted
	AgentEventSessionEnded       = model.AgentEventSessionEnded
	AgentEventCheckpoint         = model.AgentEventCheckpoint
	AgentEventSubtaskCreated     = model.AgentEventSubtaskCreated
	AgentEventSubtaskUpdated     = model.AgentEventSubtaskUpdated
	AgentEventDecisionRecorded   = model.AgentEventDecisionRecorded
	AgentEventArtifactRegistered = model.AgentEventArtifactRegistered
	AgentEventHandoffCreated     = model.AgentEventHandoffCreated
)

type Workspace = model.Workspace
type Agent = model.Agent
type AgentConnectRequest = model.AgentConnectRequest
type AgentConnectResponse = model.AgentConnectResponse
type Task = model.Task
type Subtask = model.Subtask
type Execution = model.Execution
type Lease = model.Lease
type ClaimResult = model.ClaimResult
type Event = model.Event
type Decision = model.Decision
type Artifact = model.Artifact
type Handoff = model.Handoff
type HandoffRequest = model.HandoffRequest
type CreateTaskRequest = model.CreateTaskRequest
type CheckpointRequest = model.CheckpointRequest
type CreateSubtaskRequest = model.CreateSubtaskRequest
type UpdateSubtaskRequest = model.UpdateSubtaskRequest
type CreateDecisionRequest = model.CreateDecisionRequest
type CreateArtifactRequest = model.CreateArtifactRequest
type ImportTranscriptRequest = model.ImportTranscriptRequest
type ImportTranscriptResult = model.ImportTranscriptResult
type TaskContext = model.TaskContext
type TaskDependency = model.TaskDependency
type StreamEvent = model.StreamEvent
type ExportPackage = model.ExportPackage
type CityTask = model.CityTask
type City = model.City
type CityPalace = model.CityPalace
type AgentEventSource = model.AgentEventSource
type AgentEventWorkspace = model.AgentEventWorkspace
type AgentEventSession = model.AgentEventSession
type AgentEvent = model.AgentEvent
type AgentEventResult = model.AgentEventResult
type ProjectLink = model.ProjectLink
type ProjectLinkRequest = model.ProjectLinkRequest
type AgentSession = model.AgentSession
type AgentEventRecord = model.AgentEventRecord
type AgentRuntimeObservation = model.AgentRuntimeObservation
type Actor = model.Actor
