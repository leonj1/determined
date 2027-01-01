package services_test

import (
	"context"
	"io"
	"strings"
	"testing"
	"time"

	"determined/src/models"
	"determined/src/services"
)

// twoMilestoneDoc assigns CSV export to milestone 2, so an audit run at the end
// of milestone 1 reports a gap for work that has not started yet.
const twoMilestoneDoc = "# Milestones\n\n" +
	"## Milestone 1: invoice total\n" +
	"Goal: Print the invoice total.\n" +
	"Working state: The invoice total prints as plain text.\n" +
	"Risks retired: none\n" +
	"Depends on: none\n\n" +
	"## Milestone 2: csv export\n" +
	"Goal: Export the invoice total as CSV.\n" +
	"Working state: The invoice total can be exported as CSV.\n" +
	"Risks retired: none\n" +
	"Depends on: 1\n"

const (
	milestoneOneStep = "- [ ] Print the invoice total as plain text.\n" +
		"  Purpose: Show the invoice total.\n" +
		"  Done when: the invoice total prints as plain text.\n"
	milestoneTwoStep = "- [ ] Export the invoice total as CSV.\n" +
		"  Purpose: Provide CSV export.\n" +
		"  Done when: the invoice total exports as CSV.\n"
)

// milestoneAuditFixture scripts a two-milestone run. The whole-plan audit
// returns GAP whenever CSV export is still absent, mirroring the reported
// failure where milestone 1's audit saw milestone 2's requirement.
func milestoneAuditFixture(t *testing.T, exportCSVInMilestoneTwo bool) (*fakeRunner, *fakeFileStore, *services.MilestoneOrchestrator) {
	t.Helper()
	fs := newFakeFileStore()
	fs.Write("MILESTONES.md", twoMilestoneDoc)
	fs.Write("PLAN.md", "# Plan\n\nPrint invoice totals and export them as CSV.\n")

	csvExported := false
	runner := &fakeRunner{}
	runner.script = func(call int, out io.Writer) error {
		prompt := runner.prompt(call)
		switch {
		case strings.Contains(prompt, "Elaborate milestone 1"):
			fs.Write("STEPS.md", milestoneOneStep)
		case strings.Contains(prompt, "Elaborate milestone 2"):
			fs.Write("STEPS.md", milestoneTwoStep)
		case strings.Contains(prompt, "Check that every step traces to the milestone's goal"):
			io.WriteString(out, "VERDICT: PASS\nRATIONALE: every step traces to the milestone goal.\n")
		case strings.Contains(prompt, "Work on exactly this step"):
			content, _ := fs.Read("STEPS.md")
			fs.Write("STEPS.md", strings.Replace(content, "- [ ]", "- [x]", 1))
			if exportCSVInMilestoneTwo && strings.Contains(prompt, "CSV") {
				csvExported = true
			}
		case strings.Contains(prompt, "Verify milestone"):
			io.WriteString(out, "VERDICT: PASS\nRATIONALE: milestone working state verified.\n")
		case strings.Contains(prompt, "Audit whether the implementation genuinely satisfies the plan"):
			if csvExported {
				io.WriteString(out, "VERDICT: SATISFIED\nRATIONALE: the whole plan is satisfied.\n")
			} else {
				io.WriteString(out, "VERDICT: GAP\nSTEP: 1\nRATIONALE: CSV export is missing.\n")
			}
		}
		return nil
	}

	cfg := models.Config{
		Milestones:         true,
		MilestonesFile:     "MILESTONES.md",
		MilestoneStateFile: ".determined/milestones.json",
		DivergenceFile:     "DIVERGENCE.md",
		MaxPlanRevisions:   3,
		MaxIntentRetries:   2,
		StopFile:           "STOP.md",
		PlanFile:           "PLAN.md",
		StepsFile:          "STEPS.md",
		ProtectedFiles:     []string{"PLAN.md", "TESTS.md", "CRITERIA.md"},
		Tool:               models.DroidTool{},
		PlanTool:           models.DroidTool{},
		RemediationBudget:  0,
		Verify:             false,
		SpecializedReviews: false,
	}
	clock := &fakeClock{now: time.Now()}
	logs := &fakeLogSink{}
	factory := func(inner models.Config) *services.Orchestrator {
		return services.NewOrchestrator(runner, fs, clock, logs, io.Discard, inner)
	}
	o := services.NewMilestoneOrchestrator(runner, fs, clock, logs, io.Discard, cfg, factory, nil)
	return runner, fs, o
}

// TestMilestoneVerificationPrecedesWholePlanAudit covers the two-milestone run
// where CSV export is deliberately absent after milestone 1: milestone 1 must
// reach its own working-state verifier, milestone 2 must elaborate and verify,
// and only then may the whole-plan audit run.
func TestMilestoneVerificationPrecedesWholePlanAudit(t *testing.T) {
	runner, fs, o := milestoneAuditFixture(t, true)

	outcome := o.Run(context.Background())

	if outcome != models.OutcomeStopped || outcome.ExitCode() != 0 {
		t.Fatalf("expected a completed milestone run, got %v (exit %d)", outcome, outcome.ExitCode())
	}
	verify1, verify2, elaborate2, audit := -1, -1, -1, -1
	for call := 1; call <= runner.calls; call++ {
		prompt := runner.prompt(call)
		switch {
		case strings.Contains(prompt, "Verify milestone 1 working state"):
			verify1 = call
			if !strings.Contains(prompt, "The invoice total prints as plain text.") {
				t.Fatalf("milestone 1 verifier did not check its own working state: %q", prompt)
			}
		case strings.Contains(prompt, "Verify milestone 2 working state"):
			verify2 = call
			if !strings.Contains(prompt, "The invoice total can be exported as CSV.") {
				t.Fatalf("milestone 2 verifier did not check its own working state: %q", prompt)
			}
		case strings.Contains(prompt, "Elaborate milestone 2"):
			elaborate2 = call
		case strings.Contains(prompt, "Audit whether the implementation genuinely satisfies the plan"):
			if audit != -1 {
				t.Fatalf("whole-plan audit ran more than once (calls %d and %d)", audit, call)
			}
			audit = call
		}
	}
	if verify1 < 0 || verify2 < 0 || elaborate2 < 0 || audit < 0 {
		t.Fatalf("missing expected invocations: verify1=%d verify2=%d elaborate2=%d audit=%d", verify1, verify2, elaborate2, audit)
	}
	if !(verify1 < elaborate2 && elaborate2 < verify2 && verify2 < audit) {
		t.Fatalf("expected milestone 1 verify, milestone 2 elaborate, milestone 2 verify, then whole-plan audit; got verify1=%d elaborate2=%d verify2=%d audit=%d",
			verify1, elaborate2, verify2, audit)
	}
	if !fs.Exists("STOP.md") {
		t.Fatal("expected the completed run to leave STOP.md")
	}
}

// TestWholePlanAuditStillRunsAfterMilestoneSequence keeps the final
// requirement absent through both milestones. The whole-plan audit must not
// run early, and after the sequence it must report the missing requirement
// (exhausting the zero remediation budget there).
func TestWholePlanAuditStillRunsAfterMilestoneSequence(t *testing.T) {
	runner, _, o := milestoneAuditFixture(t, false)

	outcome := o.Run(context.Background())

	if outcome != models.OutcomeRemediationBudget || outcome.ExitCode() != 3 {
		t.Fatalf("expected the whole-plan audit to exhaust the budget after the milestones, got %v (exit %d)", outcome, outcome.ExitCode())
	}
	verify1, verify2, audit := -1, -1, -1
	for call := 1; call <= runner.calls; call++ {
		prompt := runner.prompt(call)
		switch {
		case strings.Contains(prompt, "Verify milestone 1 working state"):
			verify1 = call
		case strings.Contains(prompt, "Verify milestone 2 working state"):
			verify2 = call
		case strings.Contains(prompt, "Audit whether the implementation genuinely satisfies the plan"):
			audit = call
		}
	}
	if verify1 < 0 || verify2 < 0 || audit < 0 {
		t.Fatalf("missing expected invocations: verify1=%d verify2=%d audit=%d", verify1, verify2, audit)
	}
	if !(verify1 < verify2 && verify2 < audit) {
		t.Fatalf("expected both milestone verifiers before the whole-plan audit; got verify1=%d verify2=%d audit=%d", verify1, verify2, audit)
	}
}
