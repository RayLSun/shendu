package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/RayLSun/shendu/internal/domain"
)

const maxTranscriptBytes = 16 << 20

// ImportTranscriptContent stores an explicitly supplied transcript snapshot.
// Shendu never reads an agent's session files on its own. The imported bytes
// are kept beside the SQLite database and referenced by an opaque artifact ID.
func (s *Store) ImportTranscriptContent(
	ctx context.Context,
	taskID string,
	actor domain.Actor,
	req domain.ImportTranscriptRequest,
	requestID string,
) (domain.ImportTranscriptResult, error) {
	format := strings.ToLower(strings.TrimSpace(req.Format))
	if format == "" {
		format = "json"
	}
	if format != "json" && format != "jsonl" {
		return domain.ImportTranscriptResult{}, fmt.Errorf("%w: transcript format must be json or jsonl", ErrConflict)
	}
	source := strings.TrimSpace(req.Source)
	if source == "" {
		return domain.ImportTranscriptResult{}, fmt.Errorf("%w: transcript source is required", ErrConflict)
	}
	content := req.Content
	if strings.TrimSpace(content) == "" {
		return domain.ImportTranscriptResult{}, fmt.Errorf("%w: transcript content is empty", ErrConflict)
	}
	if len(content) > maxTranscriptBytes {
		return domain.ImportTranscriptResult{}, fmt.Errorf("%w: transcript exceeds %d bytes", ErrConflict, maxTranscriptBytes)
	}
	if err := validateTranscript(content, format); err != nil {
		return domain.ImportTranscriptResult{}, fmt.Errorf("%w: invalid %s transcript: %v", ErrConflict, format, err)
	}
	if s.DataDir() == "" {
		return domain.ImportTranscriptResult{}, fmt.Errorf("%w: persistent data directory required for transcripts", ErrConflict)
	}
	if actor.ID == "" {
		actor = domain.Actor{Type: domain.ActorUser, ID: s.ownerID}
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return domain.ImportTranscriptResult{}, err
	}
	defer tx.Rollback()
	if existing, found, err := idempotentEvent(ctx, tx, s.workspaceID, taskID, requestID, "transcript.imported"); err != nil {
		return domain.ImportTranscriptResult{}, err
	} else if found {
		artifact, err := s.getArtifactInTx(ctx, tx, taskID, payloadString(existing, "artifact_id"))
		return domain.ImportTranscriptResult{Artifact: artifact, Event: existing}, err
	}
	if _, err := getTask(ctx, tx, s.workspaceID, taskID); err != nil {
		return domain.ImportTranscriptResult{}, err
	}

	now := time.Now().UTC()
	artifactID := domain.NewID()
	directory := filepath.Join(s.DataDir(), "transcripts")
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return domain.ImportTranscriptResult{}, fmt.Errorf("create transcript directory: %w", err)
	}
	if err := os.Chmod(directory, 0o700); err != nil {
		return domain.ImportTranscriptResult{}, fmt.Errorf("secure transcript directory: %w", err)
	}
	extension := "." + format
	finalPath := filepath.Join(directory, artifactID+extension)
	temporary, err := os.CreateTemp(directory, ".import-*")
	if err != nil {
		return domain.ImportTranscriptResult{}, err
	}
	temporaryPath := temporary.Name()
	defer os.Remove(temporaryPath)
	if err := temporary.Chmod(0o600); err != nil {
		temporary.Close()
		return domain.ImportTranscriptResult{}, err
	}
	if _, err := temporary.WriteString(content); err != nil {
		temporary.Close()
		return domain.ImportTranscriptResult{}, fmt.Errorf("write transcript: %w", err)
	}
	if err := temporary.Sync(); err != nil {
		temporary.Close()
		return domain.ImportTranscriptResult{}, err
	}
	if err := temporary.Close(); err != nil {
		return domain.ImportTranscriptResult{}, err
	}
	if err := os.Rename(temporaryPath, finalPath); err != nil {
		return domain.ImportTranscriptResult{}, fmt.Errorf("commit transcript: %w", err)
	}
	removeFile := true
	defer func() {
		if removeFile {
			_ = os.Remove(finalPath)
		}
	}()

	sum := sha256.Sum256([]byte(content))
	title := strings.TrimSpace(req.Title)
	if title == "" {
		title = "会话转录 " + now.Format("2006-01-02 15:04")
	}
	metadata := mustJSON(map[string]any{
		"format":              format,
		"source":              source,
		"session_external_id": strings.TrimSpace(req.SessionExternalID),
		"content_size":        len(content),
		"sha256":              hex.EncodeToString(sum[:]),
	})
	artifact := domain.Artifact{
		ID:          artifactID,
		WorkspaceID: s.workspaceID,
		TaskID:      taskID,
		Kind:        "transcript",
		Title:       title,
		URI:         "transcript://" + artifactID,
		Metadata:    metadata,
		CreatedAt:   now,
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO artifacts (id, workspace_id, task_id, execution_id, kind, title, uri, metadata, created_at)
		VALUES (?, ?, ?, NULL, ?, ?, ?, ?, ?)`,
		artifact.ID, artifact.WorkspaceID, artifact.TaskID, artifact.Kind,
		artifact.Title, artifact.URI, artifact.Metadata, artifact.CreatedAt,
	); err != nil {
		return domain.ImportTranscriptResult{}, err
	}
	event := domain.Event{
		ID:          domain.NewID(),
		WorkspaceID: s.workspaceID,
		TaskID:      taskID,
		ActorType:   actor.Type,
		ActorID:     actor.ID,
		Type:        "transcript.imported",
		Payload: map[string]any{
			"artifact_id":         artifact.ID,
			"kind":                artifact.Kind,
			"title":               artifact.Title,
			"format":              format,
			"source":              source,
			"session_external_id": strings.TrimSpace(req.SessionExternalID),
			"content_size":        len(content),
			"sha256":              hex.EncodeToString(sum[:]),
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
		return domain.ImportTranscriptResult{}, err
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE tasks SET version = version + 1, updated_at = ? WHERE workspace_id = ? AND id = ?`,
		now, s.workspaceID, taskID); err != nil {
		return domain.ImportTranscriptResult{}, err
	}
	if err := tx.Commit(); err != nil {
		return domain.ImportTranscriptResult{}, err
	}
	removeFile = false
	return domain.ImportTranscriptResult{Artifact: artifact, Event: event}, nil
}

// TranscriptPath returns the validated on-disk location for an imported
// transcript. Callers must verify the artifact kind before serving it.
func (s *Store) TranscriptPath(artifactID, format string) (string, error) {
	if !artifactIDPattern.MatchString(artifactID) || s.DataDir() == "" {
		return "", ErrNotFound
	}
	format = strings.ToLower(strings.TrimSpace(format))
	if format != "json" && format != "jsonl" {
		return "", ErrNotFound
	}
	return filepath.Join(s.DataDir(), "transcripts", artifactID+"."+format), nil
}

func validateTranscript(content, format string) error {
	if format == "json" {
		var value any
		decoder := json.NewDecoder(strings.NewReader(content))
		if err := decoder.Decode(&value); err != nil {
			return err
		}
		var extra any
		switch err := decoder.Decode(&extra); {
		case err == nil:
			return errors.New("multiple JSON values; use jsonl format")
		case !errors.Is(err, io.EOF):
			return fmt.Errorf("invalid trailing JSON: %w", err)
		}
		return nil
	}
	line := 0
	for _, raw := range strings.Split(content, "\n") {
		line++
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		var value any
		if err := json.Unmarshal([]byte(raw), &value); err != nil {
			return fmt.Errorf("line %d: %w", line, err)
		}
	}
	return nil
}
