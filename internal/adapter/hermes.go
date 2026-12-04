package adapter

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/RayLSun/shendu/pkg/model"
	"gopkg.in/yaml.v3"
)

type InstallResult struct {
	Changed     bool     `json:"changed"`
	ConfigPath  string   `json:"config_path,omitempty"`
	BackupPath  string   `json:"backup_path,omitempty"`
	Commands    []string `json:"commands,omitempty"`
	Description string   `json:"description"`
	// InstructionsPath is the host instruction file that received the
	// standing-instruction block, when the adapter installs one.
	InstructionsPath string `json:"instructions_path,omitempty"`
}

const hermesManagedMarker = "--managed-by shendu"

// InstallHermesHooks appends lifecycle hooks without replacing unknown fields
// or existing hook commands. A timestamped backup is written before mutation.
func InstallHermesHooks(configPath, agentName, executable string, dryRun bool) (InstallResult, error) {
	configPath = firstNonEmpty(configPath, HermesConfigPath())
	agentName = firstNonEmpty(agentName, "hermes")
	if err := ValidateAgentName(agentName); err != nil {
		return InstallResult{}, err
	}
	result := InstallResult{ConfigPath: configPath}

	original, err := os.ReadFile(configPath)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return result, err
	}
	var document yaml.Node
	if len(strings.TrimSpace(string(original))) > 0 {
		if err := yaml.Unmarshal(original, &document); err != nil {
			return result, fmt.Errorf("parse Hermes config: %w", err)
		}
	}
	root, err := documentRoot(&document)
	if err != nil {
		return result, err
	}
	hooksNode, err := ensureMapping(root, "hooks")
	if err != nil {
		return result, err
	}

	quotedExecutable, err := ShellQuote(executable)
	if err != nil {
		return result, err
	}
	quotedAgent, err := ShellQuote(agentName)
	if err != nil {
		return result, err
	}
	baseCommand := quotedExecutable + " hook hermes --agent " + quotedAgent + " " + hermesManagedMarker
	for _, route := range hermesHookRoutes {
		if route.Canonical == model.AgentEventSessionEnded {
			continue
		}
		command := baseCommand + " --event " + route.Native
		changed, err := upsertHermesHook(hooksNode, route.Native, command)
		if err != nil {
			return result, err
		}
		result.Changed = result.Changed || changed
		result.Commands = append(result.Commands, command)
	}
	// Hermes fires on_session_end around per-turn finalization in supported
	// versions, so it is not a safe room close signal. Remove only commands
	// previously installed by Shendu; user-defined hooks are preserved.
	removed, err := removeManagedHermesHook(hooksNode, "on_session_end")
	if err != nil {
		return result, err
	}
	result.Changed = result.Changed || removed

	// Hermes has no MCP CLI; its servers live in the same file, so register
	// the Shendu tools here or the standing instructions name tools the
	// agent cannot see.
	mcpChanged, err := upsertHermesMCP(root, executable, agentName)
	if err != nil {
		return result, err
	}
	result.Changed = result.Changed || mcpChanged

	encoded, err := yaml.Marshal(&document)
	if err != nil {
		return result, err
	}
	result.Description = "Hermes lifecycle hooks -> shendu hook hermes"
	if !result.Changed || dryRun {
		return result, nil
	}
	if err := os.MkdirAll(filepath.Dir(configPath), 0o700); err != nil {
		return result, err
	}
	backupPath := configPath + ".shendu-backup-" + time.Now().UTC().Format("20060102T150405.000000000Z")
	if len(original) > 0 {
		if err := os.WriteFile(backupPath, original, 0o600); err != nil {
			return result, fmt.Errorf("backup Hermes config: %w", err)
		}
		result.BackupPath = backupPath
	}
	if err := atomicReplace(configPath, encoded, 0o600); err != nil {
		return result, err
	}
	return result, nil
}

func documentRoot(document *yaml.Node) (*yaml.Node, error) {
	if document.Kind == 0 {
		document.Kind = yaml.DocumentNode
		document.Content = []*yaml.Node{{Kind: yaml.MappingNode, Tag: "!!map"}}
	}
	if len(document.Content) == 0 {
		document.Content = []*yaml.Node{{Kind: yaml.MappingNode, Tag: "!!map"}}
	}
	root := document.Content[0]
	if root.Kind == yaml.MappingNode {
		return root, nil
	}
	if root.Kind == yaml.ScalarNode && root.Tag == "!!null" {
		root.Kind = yaml.MappingNode
		root.Tag = "!!map"
		root.Value = ""
		return root, nil
	}
	return nil, errors.New("Hermes config root must be a YAML mapping")
}

func mappingValue(mapping *yaml.Node, key string) (*yaml.Node, error) {
	if mapping == nil || mapping.Kind != yaml.MappingNode {
		return nil, errors.New("YAML node must be a mapping")
	}
	for index := 0; index+1 < len(mapping.Content); index += 2 {
		if mapping.Content[index].Value == key {
			return mapping.Content[index+1], nil
		}
	}
	return nil, nil
}

func ensureMapping(parent *yaml.Node, key string) (*yaml.Node, error) {
	value, err := mappingValue(parent, key)
	if err != nil {
		return nil, err
	}
	if value == nil {
		value = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		appendMapping(parent, key, value)
		return value, nil
	}
	if value.Kind != yaml.MappingNode {
		return nil, fmt.Errorf("Hermes config %s must be a mapping", key)
	}
	return value, nil
}

func appendMapping(mapping *yaml.Node, key string, value *yaml.Node) {
	mapping.Content = append(mapping.Content,
		&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key},
		value,
	)
}

func removeManagedHermesHook(hooks *yaml.Node, hookName string) (bool, error) {
	value, err := mappingValue(hooks, hookName)
	if err != nil || value == nil {
		return false, err
	}
	if value.Kind != yaml.SequenceNode {
		return false, fmt.Errorf("Hermes config hooks.%s must be a sequence", hookName)
	}
	kept := make([]*yaml.Node, 0, len(value.Content))
	removed := false
	for _, item := range value.Content {
		managed, commandErr := isManagedHermesHook(item)
		if commandErr != nil {
			return false, commandErr
		}
		if managed {
			removed = true
			continue
		}
		kept = append(kept, item)
	}
	value.Content = kept
	return removed, nil
}

func upsertHermesHook(hooks *yaml.Node, hookName, command string) (bool, error) {
	value, err := mappingValue(hooks, hookName)
	if err != nil {
		return false, err
	}
	if value == nil {
		value = &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
		appendMapping(hooks, hookName, value)
	}
	if value.Kind != yaml.SequenceNode {
		return false, fmt.Errorf("Hermes config hooks.%s must be a sequence", hookName)
	}
	changed := false
	var managedHook *yaml.Node
	kept := make([]*yaml.Node, 0, len(value.Content))
	for _, item := range value.Content {
		managed, err := isManagedHermesHook(item)
		if err != nil {
			return false, err
		}
		if !managed {
			kept = append(kept, item)
			continue
		}
		if managedHook == nil {
			managedHook = item
			kept = append(kept, item)
			continue
		}
		// There should be exactly one hook for each lifecycle event. Collapse
		// duplicate Shendu hooks from earlier versions without touching
		// user-authored entries.
		changed = true
	}
	value.Content = kept
	if managedHook != nil {
		commandNode, err := mappingValue(managedHook, "command")
		if err != nil {
			return false, err
		}
		if commandNode.Value != command {
			commandNode.Value = command
			changed = true
		}
		if timeout, _ := mappingValue(managedHook, "timeout"); timeout == nil {
			appendMapping(managedHook, "timeout", &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!int", Value: "60"})
			changed = true
		}
		return changed, nil
	}
	entry := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	appendMapping(entry, "command", &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: command})
	appendMapping(entry, "timeout", &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!int", Value: "60"})
	value.Content = append(value.Content, entry)
	return true, nil
}

func isManagedHermesHook(item *yaml.Node) (bool, error) {
	if item == nil || item.Kind != yaml.MappingNode {
		return false, nil
	}
	commandNode, err := mappingValue(item, "command")
	if err != nil || commandNode == nil {
		return false, err
	}
	return isManagedHermesCommand(commandNode.Value), nil
}

// isManagedHermesCommand intentionally requires either the explicit marker or
// an executable named shendu followed by the `hook hermes` subcommand. A bare
// `hook hermes` substring is not enough to claim ownership of user hooks.
func isManagedHermesCommand(command string) bool {
	if strings.Contains(command, hermesManagedMarker) ||
		strings.Contains(command, "--managed-by 'shendu'") ||
		strings.Contains(command, "--managed-by \"shendu\"") {
		return true
	}
	fields := strings.Fields(command)
	for index := 0; index+1 < len(fields); index++ {
		if strings.Trim(fields[index], "'\"") != "hook" || strings.Trim(fields[index+1], "'\"") != "hermes" {
			continue
		}
		for _, token := range fields[:index] {
			normalized := strings.Trim(token, "'\"")
			base := strings.ToLower(filepath.Base(normalized))
			if base == "shendu" || base == "shendu.exe" {
				return true
			}
		}
	}
	return false
}

func atomicReplace(path string, data []byte, mode os.FileMode) error {
	directory := filepath.Dir(path)
	temporary, err := os.CreateTemp(directory, ".shendu-config-*")
	if err != nil {
		return err
	}
	temporaryPath := temporary.Name()
	defer os.Remove(temporaryPath)
	if err := temporary.Chmod(mode); err != nil {
		temporary.Close()
		return err
	}
	if _, err := temporary.Write(data); err != nil {
		temporary.Close()
		return err
	}
	if err := temporary.Sync(); err != nil {
		temporary.Close()
		return err
	}
	if err := temporary.Close(); err != nil {
		return err
	}
	if runtime.GOOS == "windows" {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	if err := os.Rename(temporaryPath, path); err != nil {
		return err
	}
	return nil
}

// upsertHermesMCP registers the Shendu stdio server under mcp_servers,
// preserving every user server. Idempotent.
func upsertHermesMCP(root *yaml.Node, executable, agentName string) (bool, error) {
	servers, err := ensureMapping(root, "mcp_servers")
	if err != nil {
		return false, err
	}
	desired := map[string][]*yaml.Node{
		"command":   {{Kind: yaml.ScalarNode, Tag: "!!str", Value: executable}},
		"transport": {{Kind: yaml.ScalarNode, Tag: "!!str", Value: "stdio"}},
	}
	entry, err := mappingValue(servers, "shendu")
	if err != nil {
		return false, err
	}
	changed := false
	if entry == nil {
		entry = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		appendMapping(servers, "shendu", entry)
		changed = true
	}
	if entry.Kind != yaml.MappingNode {
		return false, errors.New("Hermes config mcp_servers.shendu must be a mapping")
	}
	for key, nodes := range desired {
		current, err := mappingValue(entry, key)
		if err != nil {
			return false, err
		}
		if current == nil {
			appendMapping(entry, key, nodes[0])
			changed = true
		} else if current.Value != nodes[0].Value {
			current.Value = nodes[0].Value
			changed = true
		}
	}
	args := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
	for _, arg := range []string{"mcp", "--agent", agentName} {
		args.Content = append(args.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: arg})
	}
	currentArgs, err := mappingValue(entry, "args")
	if err != nil {
		return false, err
	}
	if currentArgs == nil {
		appendMapping(entry, "args", args)
		changed = true
	} else {
		want, _ := yaml.Marshal(args)
		have, _ := yaml.Marshal(currentArgs)
		if string(want) != string(have) {
			*currentArgs = *args
			changed = true
		}
	}
	return changed, nil
}
