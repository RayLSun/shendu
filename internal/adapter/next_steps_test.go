package adapter

import (
	"strings"
	"testing"
)

func stepsText(steps []NextStep) string {
	parts := make([]string, 0, len(steps))
	for _, step := range steps {
		parts = append(parts, step.Action+" "+step.Verify)
	}
	return strings.Join(parts, "\n")
}

func requireUserStep(t *testing.T, steps []NextStep, needle string) {
	t.Helper()
	for _, step := range steps {
		if step.UserAction && strings.Contains(step.Action, needle) && strings.Contains(step.Verify, "doctor") {
			return
		}
	}
	t.Fatalf("no user step mentioning %q with a doctor check in %+v", needle, steps)
}

// Every path a user can land on must say what to do next and how to verify
// it; host-specific runbooks live here, not in the skill text.
func TestEveryDetectionPathCarriesNextSteps(t *testing.T) {
	paths := map[string]Detection{
		"hermes A":    detectWithSignals("hermes", "hermes", capabilitySignals{BinaryPath: "/bin/hermes", Version: "1", HermesHooksContract: true}),
		"codex A":     detectWithSignals("codex", "codex", capabilitySignals{CodexHooks: true, RuntimeConfirmed: true, BinaryPath: "/bin/codex"}),
		"dsh A":       detectWithSignals("deepseek-harness", "deepseek", capabilitySignals{DSHHooksBridge: true}),
		"dsh wrapper": detectWithSignals("deepseek-harness", "deepseek", capabilitySignals{}),
		"generic B":   detectWithSignals("mystery", "generic", capabilitySignals{}),
	}
	for name, detection := range paths {
		if len(detection.NextSteps) == 0 {
			t.Fatalf("%s: no next steps", name)
		}
		for _, step := range detection.NextSteps {
			if step.Action == "" || step.Verify == "" {
				t.Fatalf("%s: step needs action and verify: %+v", name, step)
			}
		}
	}
	requireUserStep(t, paths["hermes A"].NextSteps, "hooks")
	requireUserStep(t, paths["codex A"].NextSteps, "新建")
	requireUserStep(t, paths["dsh A"].NextSteps, "重启")
	if !strings.Contains(paths["dsh A"].InstructionTarget, "AGENTS.md") {
		t.Fatalf("DSH instruction target must name AGENTS.md: %q", paths["dsh A"].InstructionTarget)
	}
	requireUserStep(t, paths["dsh wrapper"].NextSteps, "桥接")
	if !strings.Contains(stepsText(paths["generic B"].NextSteps), "shendu run") {
		t.Fatalf("wrapper path must point at shendu run: %+v", paths["generic B"].NextSteps)
	}
}
