package adapter

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// DSH exposes lifecycle hooks through a bridge that reads a Codex-dialect
// hooks file. The bridge is mounted from the profile's patch layer, which is
// a plain YAML file even for the Electron-managed desktop profile.

const (
	dshHooksBridgePlugin = "@deepseek-ai/dsh-hooks-codex"
	dshManagedPatchID    = "shendu-hooks-codex"
	dshHookTimeout       = 30
)

// DSHHome is the DSH data directory.
func DSHHome() string {
	if value := strings.TrimSpace(os.Getenv("DSH_HOME")); value != "" {
		return value
	}
	home, err := os.UserHomeDir()
	if err != nil {
		home = "."
	}
	return filepath.Join(home, ".dsh")
}

// DSHProfileName selects the profile whose patch layer receives the bridge.
// DSH Desktop owns the "desktop" profile.
func DSHProfileName() string {
	if value := strings.TrimSpace(os.Getenv("SHENDU_DSH_PROFILE")); value != "" {
		return value
	}
	return "desktop"
}

// DSHPatchPath is the user-editable patch layer of the selected profile.
func DSHPatchPath() string {
	return filepath.Join(DSHHome(), "profiles", DSHProfileName(), "cordis.patch.yml")
}

// DSHHooksBridgeInstalled reports whether the hooks bridge package is present
// in the shared or profile-local node_modules.
func DSHHooksBridgeInstalled() bool {
	relative := filepath.Join("node_modules", "@deepseek-ai", "dsh-hooks-codex", "package.json")
	for _, root := range []string{
		filepath.Join(DSHHome(), "profiles"),
		filepath.Join(DSHHome(), "profiles", DSHProfileName()),
	} {
		if info, err := os.Stat(filepath.Join(root, relative)); err == nil && !info.IsDir() {
			return true
		}
	}
	return false
}

// dshHookEvents omits SessionEnd: the DSH bridge has no such event.
var dshHookEvents = []struct {
	hook  string
	event string
}{
	{hook: "SessionStart", event: "session.started"},
	{hook: "UserPromptSubmit", event: "turn.started"},
	{hook: "Stop", event: "turn.completed"},
}

// InstallDSHHooks writes a DSH-specific Codex-dialect hooks file and mounts the
// bridge in the profile patch layer, preserving every user entry. Both steps
// are idempotent and the patch file is backed up before its first mutation.
func InstallDSHHooks(hooksPath, patchPath, agentName, executable string, dryRun bool) (InstallResult, error) {
	hooksResult, err := installCodexHooks(hooksPath, agentName, executable, dryRun, dshHookEvents, dshHookTimeout,
		"DSH lifecycle hooks (Codex dialect) -> shendu hook codex")
	if err != nil {
		return hooksResult, err
	}
	patchChanged, backupPath, err := upsertDSHPatch(patchPath, hooksPath, dryRun)
	if err != nil {
		return hooksResult, err
	}
	return InstallResult{
		Changed:     hooksResult.Changed || patchChanged,
		ConfigPath:  patchPath,
		BackupPath:  backupPath,
		Commands:    hooksResult.Commands,
		Description: hooksResult.Description + "; mount " + dshHooksBridgePlugin + " in " + patchPath,
	}, nil
}

// upsertDSHPatch adds or refreshes the managed bridge entry in the patch
// layer. It returns whether the file would change and the backup it wrote.
func upsertDSHPatch(patchPath, hooksPath string, dryRun bool) (bool, string, error) {
	original, err := os.ReadFile(patchPath)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return false, "", err
	}
	root := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
	if len(strings.TrimSpace(string(original))) > 0 {
		var document yaml.Node
		if err := yaml.Unmarshal(original, &document); err != nil {
			return false, "", fmt.Errorf("parse DSH patch layer: %w", err)
		}
		if len(document.Content) == 0 || document.Content[0].Kind != yaml.SequenceNode {
			return false, "", fmt.Errorf("DSH patch layer %s must be a top-level YAML array", patchPath)
		}
		root = document.Content[0]
	}

	hooksQuoted, err := yamlScalar(hooksPath)
	if err != nil {
		return false, "", err
	}
	changed := false
	var managed *yaml.Node
	for _, item := range root.Content {
		if item.Kind != yaml.MappingNode {
			continue
		}
		id, _ := mappingValue(item, "id")
		if id == nil || id.Value != dshManagedPatchID {
			continue
		}
		if managed != nil {
			// Collapse duplicates from earlier runs; user entries are untouched.
			changed = true
			continue
		}
		managed = item
	}
	if managed == nil {
		managed = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		appendMapping(managed, "id", &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: dshManagedPatchID})
		appendMapping(managed, "name", &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: dshHooksBridgePlugin})
		root.Content = append(root.Content, managed)
		changed = true
	}
	nameNode, _ := mappingValue(managed, "name")
	if nameNode == nil || nameNode.Value != dshHooksBridgePlugin {
		if nameNode == nil {
			appendMapping(managed, "name", &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: dshHooksBridgePlugin})
		} else {
			nameNode.Value = dshHooksBridgePlugin
		}
		changed = true
	}
	configNode, _ := mappingValue(managed, "config")
	if configNode == nil || configNode.Kind != yaml.MappingNode {
		configNode = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		appendMapping(managed, "config", configNode)
		changed = true
	}
	pathNode, _ := mappingValue(configNode, "configPath")
	if pathNode == nil {
		appendMapping(configNode, "configPath", hooksQuoted)
		changed = true
	} else if pathNode.Value != hooksPath {
		pathNode.Value = hooksPath
		changed = true
	}
	if !changed || dryRun {
		return changed, "", nil
	}

	backupPath := ""
	if len(original) > 0 {
		backupPath = patchPath + ".shendu-backup-" + time.Now().UTC().Format("20060102T150405.000000000Z")
		if err := os.WriteFile(backupPath, original, 0o600); err != nil {
			return false, "", fmt.Errorf("backup DSH patch layer: %w", err)
		}
	}
	var buffer strings.Builder
	encoder := yaml.NewEncoder(&buffer)
	encoder.SetIndent(2)
	if err := encoder.Encode(root); err != nil {
		return false, "", fmt.Errorf("encode DSH patch layer: %w", err)
	}
	_ = encoder.Close()
	if err := os.MkdirAll(filepath.Dir(patchPath), 0o700); err != nil {
		return false, "", err
	}
	if err := atomicReplace(patchPath, []byte(buffer.String()), 0o600); err != nil {
		return false, "", err
	}
	return true, backupPath, nil
}

func yamlScalar(value string) (*yaml.Node, error) {
	var node yaml.Node
	if err := yaml.Unmarshal([]byte(value), &node); err != nil {
		return nil, err
	}
	if len(node.Content) == 0 {
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: value}, nil
	}
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: value}, nil
}
