// Package adapter contains Agent-specific attachment helpers. Adapters only
// translate host lifecycle events into the standard Shendu event contract;
// they never write the database directly.
package adapter

import (
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const projectConfigRelativePath = ".shendu/project.json"

type projectConfig struct {
	ProjectKey string `json:"project_key"`
	Title      string `json:"title"`
}

var internalAgentDirectories = []string{
	filepath.Join(".orca", "bots"),
	".codex",
	".hermes",
	".deepseek",
	".workbuddy",
}

// ProjectAnchor is the stable identity used to reuse one building across
// Agent sessions, processes and machines.
type ProjectAnchor struct {
	CWD             string `json:"cwd"`
	Root            string `json:"root"`
	ProjectKey      string `json:"project_key"`
	Title           string `json:"title"`
	CanonicalRemote string `json:"canonical_remote,omitempty"`
	Source          string `json:"source"`
}

// ResolveProject applies the confirmed priority:
// .shendu/project.json, canonical Git origin, explicit project key, cwd.
func ResolveProject(cwd, explicitKey, explicitTitle string) (ProjectAnchor, error) {
	if strings.TrimSpace(cwd) == "" {
		var err error
		cwd, err = os.Getwd()
		if err != nil {
			return ProjectAnchor{}, err
		}
	}
	absolute, err := filepath.Abs(cwd)
	if err != nil {
		return ProjectAnchor{}, err
	}
	info, err := os.Stat(absolute)
	if err != nil {
		return ProjectAnchor{}, err
	}
	if !info.IsDir() {
		return ProjectAnchor{}, errors.New("project cwd must be a directory")
	}

	if root, config, ok, err := findProjectConfig(absolute); err != nil {
		return ProjectAnchor{}, err
	} else if ok {
		remote := gitRemote(root)
		key := strings.TrimSpace(config.ProjectKey)
		if key == "" {
			key = projectKeyFromRemote(remote)
		}
		if key == "" {
			key = pathProjectKey(root)
		}
		title := firstNonEmpty(explicitTitle, config.Title, filepath.Base(root))
		return ProjectAnchor{
			CWD: absolute, Root: root, ProjectKey: key, Title: title,
			CanonicalRemote: remote, Source: "project_file",
		}, nil
	}

	root := gitRoot(absolute)
	if root == "" {
		root = absolute
	}
	remote := gitRemote(root)
	key := projectKeyFromRemote(remote)
	source := "git_origin"
	if key == "" {
		if explicit := strings.TrimSpace(explicitKey); explicit != "" {
			key = explicit
			source = "explicit"
		} else {
			key = pathProjectKey(root)
			source = "cwd"
		}
	}
	title := firstNonEmpty(explicitTitle, filepath.Base(root))
	return ProjectAnchor{
		CWD: absolute, Root: root, ProjectKey: key, Title: title,
		CanonicalRemote: remote, Source: source,
	}, nil
}

// IsInternalAgentPath reports whether cwd belongs to an Agent's private
// runtime/config tree. These sessions are infrastructure, not user projects,
// and must not pollute the task city with generated buildings.
func IsInternalAgentPath(cwd string) bool {
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return false
	}
	return isInternalAgentPath(cwd, home)
}

func isInternalAgentPath(cwd, home string) bool {
	cwd = strings.TrimSpace(cwd)
	if cwd == "" {
		return false
	}
	absolute, err := filepath.Abs(cwd)
	if err != nil {
		return false
	}
	for _, relative := range internalAgentDirectories {
		root := filepath.Join(home, relative)
		rel, err := filepath.Rel(root, absolute)
		if err != nil {
			continue
		}
		if rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))) {
			return true
		}
	}
	return false
}

func findProjectConfig(cwd string) (string, projectConfig, bool, error) {
	current := cwd
	for {
		path := filepath.Join(current, filepath.FromSlash(projectConfigRelativePath))
		data, err := os.ReadFile(path)
		if err == nil {
			var config projectConfig
			if err := json.Unmarshal(data, &config); err != nil {
				return "", projectConfig{}, false, err
			}
			config.ProjectKey = strings.TrimSpace(config.ProjectKey)
			config.Title = strings.TrimSpace(config.Title)
			return current, config, true, nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return "", projectConfig{}, false, err
		}
		parent := filepath.Dir(current)
		if parent == current {
			return "", projectConfig{}, false, nil
		}
		current = parent
	}
}

func gitRoot(cwd string) string {
	output, err := exec.Command("git", "-C", cwd, "rev-parse", "--show-toplevel").Output()
	if err != nil {
		return ""
	}
	root := strings.TrimSpace(string(output))
	if root == "" {
		return ""
	}
	if absolute, err := filepath.Abs(root); err == nil {
		return absolute
	}
	return root
}

func gitRemote(root string) string {
	for _, args := range [][]string{
		{"-C", root, "config", "--get", "remote.origin.url"},
		{"-C", root, "remote", "get-url", "origin"},
	} {
		output, err := exec.Command("git", args...).Output()
		if err == nil && strings.TrimSpace(string(output)) != "" {
			return CanonicalRemote(strings.TrimSpace(string(output)))
		}
	}
	return ""
}

// CanonicalRemote converts common SSH and HTTPS Git remotes into a stable
// host/path form without network access.
func CanonicalRemote(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if strings.HasPrefix(raw, "git@") || (!strings.Contains(raw, "://") && strings.Contains(raw, ":")) {
		hostPart, pathPart, ok := strings.Cut(raw, ":")
		if ok {
			host := strings.TrimPrefix(hostPart, "git@")
			return joinRemote(host, pathPart)
		}
	}
	parsed, err := url.Parse(raw)
	if err == nil && parsed.Host != "" && (parsed.Scheme == "ssh" || parsed.Scheme == "http" || parsed.Scheme == "https") {
		return joinRemote(parsed.Hostname(), parsed.Path)
	}
	return ""
}

func joinRemote(host, path string) string {
	host = strings.ToLower(strings.TrimSpace(host))
	path = strings.TrimSpace(path)
	path = strings.TrimSuffix(path, ".git")
	path = strings.Trim(path, "/")
	if host == "" || path == "" {
		return ""
	}
	return host + "/" + path
}

func projectKeyFromRemote(remote string) string {
	if remote == "" {
		return ""
	}
	return "git:" + remote
}

func pathProjectKey(root string) string {
	cleaned := filepath.Clean(root)
	if absolute, err := filepath.Abs(cleaned); err == nil {
		cleaned = absolute
	}
	return "path:" + filepath.ToSlash(cleaned)
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value = strings.TrimSpace(value); value != "" {
			return value
		}
	}
	return ""
}
