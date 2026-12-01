// Package client is the Go SDK for the local Shendu Agent API.
package client

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/RayLSun/shendu/pkg/model"
)

const defaultTimeout = 30 * time.Second

type Client struct {
	BaseURL string
	Token   string
	HTTP    *http.Client
}

func New(baseURL, token string) *Client {
	return &Client{
		BaseURL: strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		Token:   strings.TrimSpace(token),
		HTTP:    &http.Client{Timeout: defaultTimeout},
	}
}

func (c *Client) ListTasks(ctx context.Context) ([]model.Task, error) {
	var response struct {
		Tasks []model.Task `json:"tasks"`
	}
	if err := c.doJSON(ctx, http.MethodGet, "/api/v1/tasks", nil, &response); err != nil {
		return nil, err
	}
	if response.Tasks == nil {
		response.Tasks = []model.Task{}
	}
	return response.Tasks, nil
}

func (c *Client) Me(ctx context.Context) (model.Agent, error) {
	var result model.Agent
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/agents/me", nil, &result)
	return result, err
}

func (c *Client) SendAgentEvent(ctx context.Context, event model.AgentEvent) (model.AgentEventResult, error) {
	var result model.AgentEventResult
	err := c.doJSONWithIdempotency(ctx, http.MethodPost, "/api/v1/agent-events", event.IdempotencyKey, event, &result)
	return result, err
}

func (c *Client) GetAgentRuntimeObservation(ctx context.Context, agentName, adapterName, sessionID string, since time.Time) (model.AgentRuntimeObservation, error) {
	var result model.AgentRuntimeObservation
	query := url.Values{}
	query.Set("agent", strings.TrimSpace(agentName))
	query.Set("adapter", strings.TrimSpace(adapterName))
	if strings.TrimSpace(sessionID) != "" {
		query.Set("session", strings.TrimSpace(sessionID))
	}
	if !since.IsZero() {
		query.Set("since", since.UTC().Format(time.RFC3339Nano))
	}
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/agent-runtime-observation?"+query.Encode(), nil, &result)
	return result, err
}

func (c *Client) LinkProject(ctx context.Context, request model.ProjectLinkRequest) (model.ProjectLink, error) {
	var result model.ProjectLink
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/project-links", request, &result)
	return result, err
}

func (c *Client) ListProjectLinks(ctx context.Context) ([]model.ProjectLink, error) {
	var response struct {
		ProjectLinks []model.ProjectLink `json:"project_links"`
	}
	if err := c.doJSON(ctx, http.MethodGet, "/api/v1/project-links", nil, &response); err != nil {
		return nil, err
	}
	if response.ProjectLinks == nil {
		response.ProjectLinks = []model.ProjectLink{}
	}
	return response.ProjectLinks, nil
}

func (c *Client) CreateTask(ctx context.Context, request model.CreateTaskRequest) (model.Task, error) {
	var task model.Task
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/tasks", request, &task)
	return task, err
}

func (c *Client) GetTaskContext(ctx context.Context, taskID string) (model.TaskContext, error) {
	var result model.TaskContext
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/tasks/"+url.PathEscape(taskID)+"/context", nil, &result)
	return result, err
}

func (c *Client) ListSubtasks(ctx context.Context, taskID string) ([]model.Subtask, error) {
	var response struct {
		Subtasks []model.Subtask `json:"subtasks"`
	}
	if err := c.doJSON(ctx, http.MethodGet, "/api/v1/tasks/"+url.PathEscape(taskID)+"/subtasks", nil, &response); err != nil {
		return nil, err
	}
	if response.Subtasks == nil {
		response.Subtasks = []model.Subtask{}
	}
	return response.Subtasks, nil
}

func (c *Client) CreateSubtask(ctx context.Context, taskID string, request model.CreateSubtaskRequest) (model.Subtask, error) {
	var result model.Subtask
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/tasks/"+url.PathEscape(taskID)+"/subtasks", request, &result)
	return result, err
}

func (c *Client) UpdateSubtask(ctx context.Context, taskID, subtaskID string, request model.UpdateSubtaskRequest) (model.Subtask, error) {
	var result model.Subtask
	err := c.doJSON(ctx, http.MethodPatch, "/api/v1/tasks/"+url.PathEscape(taskID)+"/subtasks/"+url.PathEscape(subtaskID), request, &result)
	return result, err
}

func (c *Client) CreateDecision(ctx context.Context, taskID string, request model.CreateDecisionRequest) (model.Decision, error) {
	var result model.Decision
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/tasks/"+url.PathEscape(taskID)+"/decisions", request, &result)
	return result, err
}

func (c *Client) RegisterArtifact(ctx context.Context, taskID string, request model.CreateArtifactRequest) (model.Artifact, model.Event, error) {
	var response struct {
		Artifact model.Artifact `json:"artifact"`
		Event    model.Event    `json:"event"`
	}
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/tasks/"+url.PathEscape(taskID)+"/artifacts", request, &response)
	return response.Artifact, response.Event, err
}

func (c *Client) ImportTranscript(ctx context.Context, taskID string, request model.ImportTranscriptRequest) (model.ImportTranscriptResult, error) {
	var result model.ImportTranscriptResult
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/tasks/"+url.PathEscape(taskID)+"/transcripts/import", request, &result)
	return result, err
}

func (c *Client) UploadAttachment(ctx context.Context, taskID, title, filename, contentType string, reader io.Reader) (model.Artifact, model.Event, error) {
	if reader == nil {
		return model.Artifact{}, model.Event{}, errors.New("attachment reader is required")
	}
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	partHeader := make(textproto.MIMEHeader)
	disposition := mime.FormatMediaType("form-data", map[string]string{
		"name":     "file",
		"filename": filepath.Base(filename),
	})
	if disposition == "" {
		return model.Artifact{}, model.Event{}, errors.New("invalid attachment filename")
	}
	partHeader.Set("Content-Disposition", disposition)
	if strings.TrimSpace(contentType) == "" {
		contentType = "application/octet-stream"
	}
	partHeader.Set("Content-Type", contentType)
	part, err := writer.CreatePart(partHeader)
	if err != nil {
		return model.Artifact{}, model.Event{}, err
	}
	if _, err := io.Copy(part, reader); err != nil {
		return model.Artifact{}, model.Event{}, err
	}
	if strings.TrimSpace(title) != "" {
		if err := writer.WriteField("title", title); err != nil {
			return model.Artifact{}, model.Event{}, err
		}
	}
	if err := writer.Close(); err != nil {
		return model.Artifact{}, model.Event{}, err
	}
	request, err := c.newRequest(ctx, http.MethodPost, "/api/v1/tasks/"+url.PathEscape(taskID)+"/attachments", &body)
	if err != nil {
		return model.Artifact{}, model.Event{}, err
	}
	request.Header.Set("Content-Type", writer.FormDataContentType())
	request.Header.Set("Idempotency-Key", model.NewID())
	response, err := c.send(request)
	if err != nil {
		return model.Artifact{}, model.Event{}, err
	}
	defer response.Body.Close()
	var result struct {
		Artifact model.Artifact `json:"artifact"`
		Event    model.Event    `json:"event"`
	}
	if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
		return model.Artifact{}, model.Event{}, fmt.Errorf("decode response: %w", err)
	}
	return result.Artifact, result.Event, nil
}

func (c *Client) ClaimTask(ctx context.Context, taskID string, leaseSeconds int) (model.ClaimResult, error) {
	var result model.ClaimResult
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/tasks/"+url.PathEscape(taskID)+"/claim", map[string]int{"lease_seconds": leaseSeconds}, &result)
	return result, err
}

func (c *Client) Heartbeat(ctx context.Context, taskID string, leaseSeconds int) (model.Lease, error) {
	var result model.Lease
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/tasks/"+url.PathEscape(taskID)+"/heartbeat", map[string]int{"lease_seconds": leaseSeconds}, &result)
	return result, err
}

func (c *Client) Checkpoint(ctx context.Context, taskID string, request model.CheckpointRequest) (model.Event, error) {
	var result model.Event
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/tasks/"+url.PathEscape(taskID)+"/checkpoints", request, &result)
	return result, err
}

func (c *Client) CreateHandoff(ctx context.Context, taskID string, request model.HandoffRequest) (model.Handoff, error) {
	var result model.Handoff
	err := c.doJSON(ctx, http.MethodPost, "/api/v1/tasks/"+url.PathEscape(taskID)+"/handoffs", request, &result)
	return result, err
}

func (c *Client) ReleaseTask(ctx context.Context, taskID string) error {
	return c.doJSON(ctx, http.MethodPost, "/api/v1/tasks/"+url.PathEscape(taskID)+"/release", nil, nil)
}

func (c *Client) CompleteTask(ctx context.Context, taskID string) error {
	return c.doJSON(ctx, http.MethodPost, "/api/v1/tasks/"+url.PathEscape(taskID)+"/complete", nil, nil)
}

func (c *Client) City(ctx context.Context) (model.City, error) {
	var result model.City
	err := c.doJSON(ctx, http.MethodGet, "/api/v1/city", nil, &result)
	return result, err
}

func (c *Client) EventsAfter(ctx context.Context, cursor int64, limit int) ([]model.StreamEvent, error) {
	// The public API is SSE. This helper opens one stream and returns as soon as
	// a batch has been received; callers that need continuous updates should use
	// StreamEvents.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	events := make([]model.StreamEvent, 0)
	err := c.StreamEvents(ctx, cursor, func(event model.StreamEvent) error {
		events = append(events, event)
		if limit > 0 && len(events) >= limit {
			return errBatchComplete
		}
		return nil
	})
	if err != nil && !errors.Is(err, errBatchComplete) {
		return nil, err
	}
	return events, nil
}

var errBatchComplete = errors.New("event batch complete")

func (c *Client) StreamEvents(ctx context.Context, cursor int64, handle func(model.StreamEvent) error) error {
	endpoint := "/api/v1/events/stream?after=" + strconv.FormatInt(cursor, 10)
	request, err := c.newRequest(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	response, err := c.send(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	scanner := bufio.NewScanner(response.Body)
	scanner.Buffer(make([]byte, 64<<10), 2<<20)
	var id string
	var data strings.Builder
	for scanner.Scan() {
		line := scanner.Text()
		switch {
		case strings.HasPrefix(line, "id:"):
			id = strings.TrimSpace(strings.TrimPrefix(line, "id:"))
		case strings.HasPrefix(line, "data:"):
			if data.Len() > 0 {
				data.WriteByte('\n')
			}
			data.WriteString(strings.TrimSpace(strings.TrimPrefix(line, "data:")))
		case line == "":
			if data.Len() == 0 {
				id = ""
				continue
			}
			if id == "0" || id == "" {
				data.Reset()
				continue
			}
			var event model.StreamEvent
			if err := json.Unmarshal([]byte(data.String()), &event); err != nil {
				return fmt.Errorf("decode stream event: %w", err)
			}
			if err := handle(event); err != nil {
				return err
			}
			id = ""
			data.Reset()
		}
	}
	return scanner.Err()
}

func (c *Client) DownloadArtifact(ctx context.Context, artifactID string, destination io.Writer) (string, error) {
	if destination == nil {
		return "", errors.New("destination is required")
	}
	request, err := c.newRequest(ctx, http.MethodGet, "/api/v1/artifacts/"+url.PathEscape(artifactID)+"/download", nil)
	if err != nil {
		return "", err
	}
	response, err := c.send(request)
	if err != nil {
		return "", err
	}
	defer response.Body.Close()
	filename := "artifact.bin"
	if disposition := response.Header.Get("Content-Disposition"); disposition != "" {
		if _, params, err := mime.ParseMediaType(disposition); err == nil && params["filename"] != "" {
			filename = filepath.Base(params["filename"])
		}
	}
	if _, err := io.Copy(destination, response.Body); err != nil {
		return "", err
	}
	return filename, nil
}

func (c *Client) DownloadArtifactToFile(ctx context.Context, artifactID, directory string) (string, error) {
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return "", err
	}
	temporary, err := os.CreateTemp(directory, ".shendu-download-*")
	if err != nil {
		return "", err
	}
	path := temporary.Name()
	defer os.Remove(path)
	name, err := c.DownloadArtifact(ctx, artifactID, temporary)
	if err != nil {
		temporary.Close()
		return "", err
	}
	if err := temporary.Sync(); err != nil {
		temporary.Close()
		return "", err
	}
	if err := temporary.Close(); err != nil {
		return "", err
	}
	finalPath := filepath.Join(directory, name)
	if _, err := os.Stat(finalPath); err == nil {
		finalPath = filepath.Join(directory, artifactID+"-"+name)
	}
	if err := os.Rename(path, finalPath); err != nil {
		return "", err
	}
	_ = os.Chmod(finalPath, 0o600)
	return finalPath, nil
}

func (c *Client) newRequest(ctx context.Context, method, path string, body io.Reader) (*http.Request, error) {
	if c == nil {
		return nil, errors.New("client is nil")
	}
	if strings.TrimSpace(c.BaseURL) == "" {
		return nil, errors.New("base URL is required")
	}
	request, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, body)
	if err != nil {
		return nil, err
	}
	if c.Token != "" {
		request.Header.Set("Authorization", "Bearer "+c.Token)
	}
	request.Header.Set("Accept", "application/json")
	return request, nil
}

func (c *Client) doJSON(ctx context.Context, method, path string, body any, result any) error {
	idempotencyKey := ""
	if method == http.MethodPost || method == http.MethodPatch || method == http.MethodPut {
		idempotencyKey = model.NewID()
	}
	return c.doJSONWithIdempotency(ctx, method, path, idempotencyKey, body, result)
}

func (c *Client) doJSONWithIdempotency(ctx context.Context, method, path, idempotencyKey string, body any, result any) error {
	var reader io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(encoded)
	}
	request, err := c.newRequest(ctx, method, path, reader)
	if err != nil {
		return err
	}
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}
	if idempotencyKey != "" {
		request.Header.Set("Idempotency-Key", idempotencyKey)
	}
	response, err := c.send(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if result == nil {
		_, _ = io.Copy(io.Discard, response.Body)
		return nil
	}
	if err := json.NewDecoder(response.Body).Decode(result); err != nil {
		return fmt.Errorf("decode response: %w", err)
	}
	return nil
}

func (c *Client) send(request *http.Request) (*http.Response, error) {
	httpClient := c.HTTP
	if httpClient == nil {
		httpClient = &http.Client{Timeout: defaultTimeout}
	}
	response, err := httpClient.Do(request)
	if err != nil {
		return nil, err
	}
	if response.StatusCode >= 200 && response.StatusCode < 300 {
		return response, nil
	}
	defer response.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(response.Body, 2<<20))
	return nil, &HTTPError{StatusCode: response.StatusCode, Status: response.Status, Body: strings.TrimSpace(string(data))}
}

type HTTPError struct {
	StatusCode int
	Status     string
	Body       string
}

func (e *HTTPError) Error() string {
	if e.Body == "" {
		return "神都返回 " + e.Status
	}
	return "神都返回 " + e.Status + ": " + e.Body
}
