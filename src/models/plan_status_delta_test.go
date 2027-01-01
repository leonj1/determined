package models

import (
	"testing"
	"time"
)

func TestPlanSessionStatusChangesIncludesOnlyChangedFields(t *testing.T) {
	start := time.Date(2026, 7, 16, 10, 0, 0, 0, time.UTC)
	before := PlanSessionStatus{
		Git:       GitContext{Remote: "git@github.com:leonj1/determined.git", Branch: "master"},
		Tool:      ToolIdentity{Name: ToolNameClaude, Model: "opus"},
		Goal:      "build a todo CLI",
		StartedAt: start,
		Steps:     []PlanStep{{At: start, Message: "planning project"}},
	}
	after := before
	after.Plan = "# Plan"

	changes := PlanSessionStatusChanges(before, after)

	if len(changes) != 1 {
		t.Fatalf("changes = %v, want only the plan field", changes)
	}
	if got := string(changes["plan"]); got != `"# Plan"` {
		t.Errorf("plan change = %s, want %q", got, `"# Plan"`)
	}
	for _, unchanged := range []string{"git", "tool", "goal", "startedAt", "steps"} {
		if _, ok := changes[unchanged]; ok {
			t.Errorf("changes includes unchanged field %q: %v", unchanged, changes)
		}
	}
}

func TestPlanSessionStatusChangesEncodesClearedPointerAsNull(t *testing.T) {
	before := PlanSessionStatus{
		Goal:          "build a todo CLI",
		PendingPrompt: &UserPrompt{ID: 1, Title: "Confirm", Body: "Continue?", Kind: PromptKindConfirm},
	}
	after := before
	after.PendingPrompt = nil

	changes := PlanSessionStatusChanges(before, after)

	raw, ok := changes["pendingPrompt"]
	if !ok {
		t.Fatalf("changes = %v, want pendingPrompt clear", changes)
	}
	if string(raw) != "null" {
		t.Errorf("pendingPrompt change = %s, want null", raw)
	}
}

func TestPlanSessionStatusChangesIsNilWhenSnapshotsMatch(t *testing.T) {
	status := PlanSessionStatus{
		Git:   GitContext{Remote: "no remote", Branch: "master"},
		Goal:  "build a todo CLI",
		Phase: PlanPhaseRunning,
		Steps: []PlanStep{{Message: "planning project"}},
	}
	if changes := PlanSessionStatusChanges(status, status); changes != nil {
		t.Errorf("changes = %v, want nil for identical snapshots", changes)
	}
}
