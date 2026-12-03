// Package skill installs the managed Shendu initialization skill into
// supported Agent skill directories.
package skill

import (
	_ "embed"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/RayLSun/shendu/internal/adapter"
)

const (
	// ManagedMarker identifies skill files owned by Shendu. Installer refuses
	// to overwrite files that do not carry this marker unless explicitly forced.
	ManagedMarker = "<!-- managed-by: shendu -->"
	skillName     = "shendu-init"
)

//go:embed assets/shendu-init/SKILL.md
var skillTemplate string

// InstallResult describes one skill installation operation.
type InstallResult struct {
	Agent     string `json:"agent,omitempty"`
	TargetDir string `json:"target_dir"`
	Path      string `json:"path"`
	Changed   bool   `json:"changed"`
	DryRun    bool   `json:"dry_run"`
}

// Render returns the managed skill content with the current Shendu executable
// substituted into command examples.
func Render(executable string) (string, error) {
	executable = strings.TrimSpace(executable)
	if executable == "" {
		return "", errors.New("shendu executable path is required")
	}
	quoted, err := adapter.ShellQuote(executable)
	if err != nil {
		return "", err
	}
	rendered := strings.ReplaceAll(skillTemplate, "{{SHENDU_EXECUTABLE}}", quoted)
	if !strings.Contains(rendered, ManagedMarker) {
		return "", errors.New("managed skill template is missing marker")
	}
	return rendered, nil
}

// TargetDir resolves a known Agent skill directory. Unknown Agents must pass
// an explicit target directory instead of relying on a guessed config path.
func TargetDir(agentName string) (string, error) {
	name := strings.ToLower(strings.TrimSpace(agentName))
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	switch name {
	case "codex":
		root := strings.TrimSpace(os.Getenv("CODEX_HOME"))
		if root == "" {
			root = filepath.Join(home, ".codex")
		}
		return filepath.Join(root, "skills", skillName), nil
	case "claude", "claude-code":
		return filepath.Join(home, ".claude", "skills", skillName), nil
	case "hermes":
		root := strings.TrimSpace(os.Getenv("HERMES_HOME"))
		if root == "" {
			root = filepath.Join(home, ".hermes")
		}
		return filepath.Join(root, "skills", skillName), nil
	default:
		return "", fmt.Errorf("unknown agent %q; pass --target-dir explicitly", agentName)
	}
}

// Install writes the managed skill file. Existing unmanaged files are never
// overwritten unless force is true.
func Install(agentName, targetDir, executable string, dryRun, force bool) (InstallResult, error) {
	agentName = strings.TrimSpace(agentName)
	targetDir = strings.TrimSpace(targetDir)
	if targetDir == "" {
		var err error
		targetDir, err = TargetDir(agentName)
		if err != nil {
			return InstallResult{}, err
		}
	}
	targetDir, err := filepath.Abs(targetDir)
	if err != nil {
		return InstallResult{}, err
	}
	path := filepath.Join(targetDir, "SKILL.md")
	rendered, err := Render(executable)
	if err != nil {
		return InstallResult{}, err
	}
	result := InstallResult{
		Agent:     agentName,
		TargetDir: targetDir,
		Path:      path,
		DryRun:    dryRun,
	}

	existing, err := os.ReadFile(path)
	switch {
	case err == nil:
		if !force && !strings.Contains(string(existing), ManagedMarker) {
			return InstallResult{}, fmt.Errorf("refusing to overwrite unmanaged skill file %s; move it or pass --force", path)
		}
		if string(existing) == rendered {
			return result, nil
		}
		result.Changed = true
	case errors.Is(err, os.ErrNotExist):
		result.Changed = true
	default:
		return InstallResult{}, fmt.Errorf("inspect skill file: %w", err)
	}
	if dryRun {
		return result, nil
	}
	if err := os.MkdirAll(targetDir, 0o700); err != nil {
		return InstallResult{}, fmt.Errorf("create skill directory: %w", err)
	}
	temp, err := os.CreateTemp(targetDir, ".SKILL.md-*")
	if err != nil {
		return InstallResult{}, fmt.Errorf("create skill temp file: %w", err)
	}
	tempPath := temp.Name()
	defer os.Remove(tempPath)
	if err := temp.Chmod(0o600); err != nil {
		_ = temp.Close()
		return InstallResult{}, err
	}
	if _, err := temp.WriteString(rendered); err != nil {
		_ = temp.Close()
		return InstallResult{}, fmt.Errorf("write skill temp file: %w", err)
	}
	if err := temp.Close(); err != nil {
		return InstallResult{}, err
	}
	if err := os.Rename(tempPath, path); err != nil {
		// Windows does not replace an existing destination atomically. The file
		// has already passed the managed-file check above, so remove and retry.
		if _, statErr := os.Stat(path); statErr == nil {
			if removeErr := os.Remove(path); removeErr == nil {
				err = os.Rename(tempPath, path)
			}
		}
		if err != nil {
			return InstallResult{}, fmt.Errorf("install skill file: %w", err)
		}
	}
	return result, nil
}
