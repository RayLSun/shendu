package adapter

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The standing-instruction block is what makes semantic events (checkpoint,
// decision, handoff) reach Shendu in every later session; init must install
// it into the host's global instruction file without touching user content.
func TestInstallStandingInstructionsCreatesPreservesAndIsIdempotent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "AGENTS.md")
	if err := os.WriteFile(path, []byte("# 我的规则\n\n- 先写测试\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	result, err := InstallStandingInstructions(path, false)
	if err != nil {
		t.Fatal(err)
	}
	if !result.Changed || result.BackupPath == "" {
		t.Fatalf("first install must change and back up: %+v", result)
	}
	raw, _ := os.ReadFile(path)
	text := string(raw)
	for _, want := range []string{"# 我的规则", "- 先写测试", instructionsStartMarker, instructionsEndMarker, "task_handoff", "task_context"} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q in:\n%s", want, text)
		}
	}

	second, err := InstallStandingInstructions(path, false)
	if err != nil {
		t.Fatal(err)
	}
	if second.Changed {
		t.Fatal("second install must be idempotent")
	}
	again, _ := os.ReadFile(path)
	if string(again) != text {
		t.Fatal("idempotent install changed the file")
	}
}

func TestInstallStandingInstructionsRefreshesStaleBlockOnly(t *testing.T) {
	path := filepath.Join(t.TempDir(), "AGENTS.md")
	stale := "user\n\n" + instructionsStartMarker + "\nold block\n" + instructionsEndMarker + "\n\nmore user\n"
	if err := os.WriteFile(path, []byte(stale), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := InstallStandingInstructions(path, false); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(path)
	text := string(raw)
	if !strings.Contains(text, "user\n\n") || !strings.Contains(text, "more user") || strings.Contains(text, "old block") {
		t.Fatalf("stale block not refreshed in place:\n%s", text)
	}
}

func TestInstallStandingInstructionsDryRunWritesNothing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "SOUL.md")
	result, err := InstallStandingInstructions(path, true)
	if err != nil {
		t.Fatal(err)
	}
	if !result.Changed {
		t.Fatal("dry-run must report the pending change")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("dry-run wrote the file")
	}
}

func TestStandingInstructionsPathPerHost(t *testing.T) {
	t.Setenv("CODEX_HOME", "")
	t.Setenv("HERMES_HOME", "")
	t.Setenv("DSH_HOME", "")
	home := t.TempDir()
	t.Setenv("USERPROFILE", home)
	if got := StandingInstructionsPath("codex"); !strings.HasSuffix(got, filepath.Join(".codex", "AGENTS.md")) {
		t.Fatalf("codex path = %q", got)
	}
	if got := StandingInstructionsPath("deepseek"); !strings.HasSuffix(got, filepath.Join(".dsh", "AGENTS.md")) {
		t.Fatalf("dsh path = %q", got)
	}
	if got := StandingInstructionsPath("hermes"); !strings.HasSuffix(got, filepath.Join(".hermes", "SOUL.md")) {
		t.Fatalf("hermes path = %q", got)
	}
	t.Setenv("DSH_HOME", filepath.Join(t.TempDir(), "dsh-home"))
	if got := StandingInstructionsPath("deepseek"); !strings.HasSuffix(got, filepath.Join("dsh-home", "AGENTS.md")) {
		t.Fatalf("dsh path with DSH_HOME = %q", got)
	}
}
