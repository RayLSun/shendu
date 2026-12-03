package skill

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRenderIncludesExecutableAndManagedMarker(t *testing.T) {
	rendered, err := Render("/Applications/Shendu Tools/shendu")
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	if !strings.Contains(rendered, ManagedMarker) {
		t.Fatalf("rendered skill is missing managed marker")
	}
	if !strings.Contains(rendered, "/Applications/Shendu Tools/shendu") {
		t.Fatalf("rendered skill is missing executable: %s", rendered)
	}
	if strings.Contains(rendered, "{{SHENDU_EXECUTABLE}}") {
		t.Fatalf("rendered skill still contains placeholder")
	}
}

func TestTargetDirCodexUsesCodexHome(t *testing.T) {
	root := t.TempDir()
	t.Setenv("CODEX_HOME", root)
	got, err := TargetDir("codex")
	if err != nil {
		t.Fatalf("TargetDir: %v", err)
	}
	want := filepath.Join(root, "skills", "shendu-init")
	if got != want {
		t.Fatalf("TargetDir = %q, want %q", got, want)
	}
}

func TestTargetDirUnknownAgentRequiresExplicitDirectory(t *testing.T) {
	if _, err := TargetDir("unknown-agent"); err == nil || !strings.Contains(err.Error(), "--target-dir") {
		t.Fatalf("TargetDir error = %v, want --target-dir guidance", err)
	}
}

func TestInstallWritesManagedSkillAndIsIdempotent(t *testing.T) {
	targetDir := filepath.Join(t.TempDir(), "skills", "shendu-init")
	result, err := Install("codex", targetDir, "/tmp/shendu", false, false)
	if err != nil {
		t.Fatalf("Install: %v", err)
	}
	if !result.Changed || result.Path != filepath.Join(targetDir, "SKILL.md") {
		t.Fatalf("unexpected install result: %+v", result)
	}
	data, err := os.ReadFile(result.Path)
	if err != nil {
		t.Fatalf("read installed skill: %v", err)
	}
	if !strings.Contains(string(data), ManagedMarker) || !strings.Contains(string(data), "/tmp/shendu") {
		t.Fatalf("installed skill content is wrong: %s", data)
	}

	replay, err := Install("codex", targetDir, "/tmp/shendu", false, false)
	if err != nil {
		t.Fatalf("replay Install: %v", err)
	}
	if replay.Changed {
		t.Fatalf("idempotent install changed file: %+v", replay)
	}
}

func TestInstallRefusesUnmanagedFile(t *testing.T) {
	targetDir := t.TempDir()
	path := filepath.Join(targetDir, "SKILL.md")
	if err := os.WriteFile(path, []byte("user-owned skill"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Install("codex", targetDir, "/tmp/shendu", false, false); err == nil || !strings.Contains(err.Error(), "managed") {
		t.Fatalf("Install error = %v, want managed-file refusal", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "user-owned skill" {
		t.Fatalf("unmanaged file was modified: %s", data)
	}
}

func TestInstallDryRunWritesNothing(t *testing.T) {
	targetDir := filepath.Join(t.TempDir(), "skills", "shendu-init")
	result, err := Install("codex", targetDir, "/tmp/shendu", true, false)
	if err != nil {
		t.Fatalf("Install dry-run: %v", err)
	}
	if !result.DryRun || !result.Changed {
		t.Fatalf("unexpected dry-run result: %+v", result)
	}
	if _, err := os.Stat(result.Path); !os.IsNotExist(err) {
		t.Fatalf("dry-run wrote skill file: %v", err)
	}
}

func TestTargetDirHermesUsesHermesHome(t *testing.T) {
	t.Setenv("HERMES_HOME", filepath.Join(t.TempDir(), "hermes-home"))
	got, err := TargetDir("hermes")
	if err != nil {
		t.Fatalf("TargetDir: %v", err)
	}
	want := filepath.Join(os.Getenv("HERMES_HOME"), "skills", "shendu-init")
	if got != want {
		t.Fatalf("TargetDir(hermes) = %q, want %q", got, want)
	}
}
