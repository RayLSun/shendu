package adapter

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestCanonicalRemote(t *testing.T) {
	tests := map[string]string{
		"git@github.com:RayLSun/shendu.git":             "github.com/RayLSun/shendu",
		"ssh://git@github.com/RayLSun/shendu.git":       "github.com/RayLSun/shendu",
		"https://github.com/RayLSun/shendu.git":         "github.com/RayLSun/shendu",
		"https://github.com/RayLSun/shendu/":            "github.com/RayLSun/shendu",
		"git@GitHub.com:Org/Repo.git":                   "github.com/Org/Repo",
		"file:///Users/raysun/SunProjects/shendu":       "",
		"https://github.com/RayLSun/shendu?ref=ignored": "github.com/RayLSun/shendu",
	}
	for input, want := range tests {
		if got := CanonicalRemote(input); got != want {
			t.Errorf("CanonicalRemote(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestResolveProjectPriority(t *testing.T) {
	root := filepath.Join(t.TempDir(), "project")
	if err := os.MkdirAll(filepath.Join(root, ".shendu"), 0o700); err != nil {
		t.Fatal(err)
	}
	runGit(t, root, "init", "-q")
	runGit(t, root, "remote", "add", "origin", "git@github.com:RayLSun/shendu.git")

	writeProjectConfig(t, root, projectConfig{ProjectKey: "explicit:file", Title: "项目文件大楼"})
	anchor, err := ResolveProject(root, "explicit:flag", "显式标题")
	if err != nil {
		t.Fatal(err)
	}
	if anchor.Source != "project_file" || anchor.ProjectKey != "explicit:file" || anchor.Title != "显式标题" {
		t.Fatalf("project file anchor = %+v", anchor)
	}

	if err := os.Remove(filepath.Join(root, ".shendu", "project.json")); err != nil {
		t.Fatal(err)
	}
	anchor, err = ResolveProject(root, "explicit:flag", "")
	if err != nil {
		t.Fatal(err)
	}
	if anchor.Source != "git_origin" || anchor.ProjectKey != "git:github.com/RayLSun/shendu" {
		t.Fatalf("git anchor = %+v", anchor)
	}

	runGit(t, root, "remote", "remove", "origin")
	anchor, err = ResolveProject(root, "explicit:flag", "")
	if err != nil {
		t.Fatal(err)
	}
	if anchor.Source != "explicit" || anchor.ProjectKey != "explicit:flag" {
		t.Fatalf("explicit anchor = %+v", anchor)
	}

	anchor, err = ResolveProject(root, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if anchor.Source != "cwd" || anchor.ProjectKey != pathProjectKey(anchor.Root) {
		t.Fatalf("cwd anchor = %+v", anchor)
	}
}

func TestResolveProjectRejectsMalformedConfig(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, ".shendu"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".shendu", "project.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ResolveProject(root, "", ""); err == nil {
		t.Fatal("malformed project config unexpectedly succeeded")
	}
}

func TestInternalAgentPath(t *testing.T) {
	home := t.TempDir()
	internalCases := []string{
		filepath.Join(home, ".orca", "bots", "codex"),
		filepath.Join(home, ".codex"),
		filepath.Join(home, ".codex", "sessions"),
		filepath.Join(home, ".hermes", "profiles", "default"),
		filepath.Join(home, ".workbuddy", "workspace"),
	}
	for _, cwd := range internalCases {
		if !isInternalAgentPath(cwd, home) {
			t.Errorf("isInternalAgentPath(%q) = false, want true", cwd)
		}
	}
	projectCases := []string{
		filepath.Join(home, "SunProjects", "shendu"),
		filepath.Join(home, ".codex-project"),
		filepath.Join(home, ".orca", "other", "codex"),
	}
	for _, cwd := range projectCases {
		if isInternalAgentPath(cwd, home) {
			t.Errorf("isInternalAgentPath(%q) = true, want false", cwd)
		}
	}
}

func writeProjectConfig(t *testing.T, root string, config projectConfig) {
	t.Helper()
	data, err := json.Marshal(config)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".shendu", "project.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func runGit(t *testing.T, directory string, args ...string) {
	t.Helper()
	command := exec.Command("git", append([]string{"-C", directory}, args...)...)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v: %s", args, err, output)
	}
}
