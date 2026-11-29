package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/RayLSun/shendu/internal/domain"
)

const maxAttachmentBytes = 32 << 20

var artifactIDPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

// RegisterAttachment stores bytes in the workspace attachment directory and
// records an Artifact whose URI is bound to the generated artifact ID. The
// original filename is metadata only and is never used as a filesystem path.
func (s *Store) RegisterAttachment(
	ctx context.Context,
	taskID string,
	actor domain.Actor,
	title string,
	originalName string,
	mimeType string,
	data []byte,
	requestID string,
) (domain.Artifact, domain.Event, error) {
	if len(data) == 0 {
		return domain.Artifact{}, domain.Event{}, fmt.Errorf("%w: attachment is empty", ErrConflict)
	}
	if len(data) > maxAttachmentBytes {
		return domain.Artifact{}, domain.Event{}, fmt.Errorf("%w: attachment exceeds %d bytes", ErrConflict, maxAttachmentBytes)
	}
	if s.DataDir() == "" {
		return domain.Artifact{}, domain.Event{}, fmt.Errorf("%w: persistent data directory required for attachments", ErrConflict)
	}
	title = strings.TrimSpace(title)
	if title == "" {
		return domain.Artifact{}, domain.Event{}, fmt.Errorf("%w: attachment title is required", ErrConflict)
	}
	originalName = filepath.Base(strings.TrimSpace(originalName))
	if originalName == "." || originalName == string(filepath.Separator) || originalName == "" {
		originalName = "attachment.bin"
	}
	if actor.ID == "" {
		actor = domain.Actor{Type: domain.ActorUser, ID: s.ownerID}
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.Artifact{}, domain.Event{}, err
	}
	defer tx.Rollback()
	if existing, found, err := idempotentEvent(ctx, tx, s.workspaceID, taskID, requestID, "attachment.uploaded"); err != nil {
		return domain.Artifact{}, domain.Event{}, err
	} else if found {
		artifact, err := s.getArtifactInTx(ctx, tx, taskID, payloadString(existing, "artifact_id"))
		return artifact, existing, err
	}
	if _, err := getTask(ctx, tx, s.workspaceID, taskID); err != nil {
		return domain.Artifact{}, domain.Event{}, err
	}

	now := time.Now().UTC()
	artifactID := domain.NewID()
	directory := filepath.Join(s.DataDir(), "attachments")
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return domain.Artifact{}, domain.Event{}, fmt.Errorf("create attachment directory: %w", err)
	}
	if err := os.Chmod(directory, 0o700); err != nil {
		return domain.Artifact{}, domain.Event{}, fmt.Errorf("secure attachment directory: %w", err)
	}
	finalPath := filepath.Join(directory, artifactID+".bin")
	temporary, err := os.CreateTemp(directory, ".upload-*")
	if err != nil {
		return domain.Artifact{}, domain.Event{}, fmt.Errorf("create attachment staging file: %w", err)
	}
	temporaryPath := temporary.Name()
	defer os.Remove(temporaryPath)
	if err := temporary.Chmod(0o600); err != nil {
		temporary.Close()
		return domain.Artifact{}, domain.Event{}, err
	}
	if _, err := temporary.Write(data); err != nil {
		temporary.Close()
		return domain.Artifact{}, domain.Event{}, fmt.Errorf("write attachment: %w", err)
	}
	if err := temporary.Sync(); err != nil {
		temporary.Close()
		return domain.Artifact{}, domain.Event{}, fmt.Errorf("sync attachment: %w", err)
	}
	if err := temporary.Close(); err != nil {
		return domain.Artifact{}, domain.Event{}, err
	}
	if err := os.Rename(temporaryPath, finalPath); err != nil {
		return domain.Artifact{}, domain.Event{}, fmt.Errorf("commit attachment file: %w", err)
	}
	removeFile := true
	defer func() {
		if removeFile {
			_ = os.Remove(finalPath)
		}
	}()

	sum := sha256.Sum256(data)
	metadata := mustJSON(map[string]any{
		"original_name": originalName,
		"size":          len(data),
		"sha256":        hex.EncodeToString(sum[:]),
		"mime_type":     mimeType,
	})
	artifact := domain.Artifact{
		ID:          artifactID,
		WorkspaceID: s.workspaceID,
		TaskID:      taskID,
		Kind:        "attachment",
		Title:       title,
		URI:         "attachment://" + artifactID,
		Metadata:    metadata,
		CreatedAt:   now,
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO artifacts (id, workspace_id, task_id, execution_id, kind, title, uri, metadata, created_at)
		VALUES (?, ?, ?, NULL, ?, ?, ?, ?, ?)`,
		artifact.ID, artifact.WorkspaceID, artifact.TaskID, artifact.Kind,
		artifact.Title, artifact.URI, artifact.Metadata, artifact.CreatedAt,
	); err != nil {
		return domain.Artifact{}, domain.Event{}, fmt.Errorf("record attachment: %w", err)
	}
	event := domain.Event{
		ID:          domain.NewID(),
		WorkspaceID: s.workspaceID,
		TaskID:      taskID,
		ActorType:   actor.Type,
		ActorID:     actor.ID,
		Type:        "attachment.uploaded",
		Payload: map[string]any{
			"artifact_id":   artifact.ID,
			"kind":          artifact.Kind,
			"title":         artifact.Title,
			"original_name": originalName,
			"size":          len(data),
			"sha256":        hex.EncodeToString(sum[:]),
			"mime_type":     mimeType,
		},
		RequestID: requestID,
		CreatedAt: now,
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO events (id, workspace_id, task_id, execution_id, actor_type, actor_id, type, payload, request_id, created_at)
		VALUES (?, ?, ?, NULL, ?, ?, ?, ?, ?, ?)`,
		event.ID, event.WorkspaceID, event.TaskID, event.ActorType, event.ActorID,
		event.Type, mustJSON(event.Payload), event.RequestID, event.CreatedAt,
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
	removeFile = false
	return artifact, event, nil
}

func (s *Store) GetArtifactByID(ctx context.Context, artifactID string) (domain.Artifact, error) {
	var artifact domain.Artifact
	err := s.db.QueryRowContext(ctx, `
		SELECT id, workspace_id, task_id, execution_id, kind, title, uri, metadata, created_at
		FROM artifacts WHERE workspace_id = ? AND id = ?`, s.workspaceID, artifactID,
	).Scan(&artifact.ID, &artifact.WorkspaceID, &artifact.TaskID, &artifact.ExecutionID,
		&artifact.Kind, &artifact.Title, &artifact.URI, &artifact.Metadata, &artifact.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.Artifact{}, ErrNotFound
	}
	return artifact, err
}

// AttachmentPath validates the opaque artifact ID before constructing a path.
// Callers must still verify that the artifact kind is attachment.
func (s *Store) AttachmentPath(artifactID string) (string, error) {
	if !artifactIDPattern.MatchString(artifactID) {
		return "", ErrNotFound
	}
	if s.DataDir() == "" {
		return "", ErrNotFound
	}
	return filepath.Join(s.DataDir(), "attachments", artifactID+".bin"), nil
}
