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

// TestMilestoneVerificationReplanCapPublishesFailureAndAllowsRetry covers the
// reported failure: the inner step loop completes a milestone and reports
// success, then the outer verifier rejects it until the plan revision cap is
// exhausted. The final status must be failed with the cap reason, and the open
// session must accept an Implement retry.
func TestMilestoneVerificationReplanCapPublishesFailureAndAllowsRetry(t *testing.T) {
	files := newFakeFileStore()
	files.Write("PLAN.md", "# Plan\n")
	files.Write("MILESTONES.md", "## Milestone 1: first\nGoal: ship\nWorking state: works\nRisks retired: none\nDepends on: none\n")
	unchecked := "- [ ] 1. Add the widget.\n  Done when: widget tests pass.\n"
	checked := "- [x] 1. Add the widget.\n  Done when: widget tests pass.\n"

	var runner *fakeRunner
	runner = &fakeRunner{script: func(call int, out io.Writer) error {
		prompt := runner.invocations[len(runner.invocations)-1].Args[1]
		switch {
		case strings.Contains(prompt, "Elaborate milestone"):
			files.Write("STEPS.md", unchecked)
		case strings.Contains(prompt, "Check that every step traces"):
			io.WriteString(out, "VERDICT: PASS\nRATIONALE: aligned\n")
		case strings.Contains(prompt, "Work on exactly this step"):
			files.Write("STEPS.md", checked)
		case strings.Contains(prompt, "Audit whether the implementation genuinely satisfies"):
			io.WriteString(out, "VERDICT: SATISFIED\n")
		case strings.Contains(prompt, "Update the project's existing documentation"):
			// The docs pass succeeds; completion writes STOP.md.
		case strings.Contains(prompt, "Execution is complete"):
			// Leave EXPLANATION.md absent so the explain pass stops without a quiz.
		case strings.Contains(prompt, "Verify milestone"):
			io.WriteString(out, "VERDICT: REPLAN\nRATIONALE: widget tests are missing\n")
		case strings.Contains(prompt, "Revise MILESTONES.md"):
			// Keep the document unchanged so revision 2 retries the same milestone.
		default:
			t.Errorf("unexpected invocation prompt: %s", prompt)
		}
		return nil
	}}

	cfg := execConfig()
	cfg.Milestones = true
	cfg.MilestonesFile = "MILESTONES.md"
	cfg.MilestoneStateFile = ".determined/milestones.json"
	cfg.DivergenceFile = "DIVERGENCE.md"
	cfg.MaxPlanRevisions = 1

	clock := &fakeClock{now: time.Date(2026, 7, 25, 10, 0, 0, 0, time.UTC)}
	status := services.NewPlanStatusService(clock, models.GitContext{}, models.ToolIdentity{})
	status.Start()
	status.Finish(true)
	status.OfferImplement()
	logs := &fakeLogSink{}
	factory := func(inner models.Config) *services.Orchestrator {
		return services.NewOrchestrator(runner, files, clock, logs, io.Discard, inner).WithStatusReporter(status)
	}
	outer := services.NewMilestoneOrchestrator(runner, files, clock, logs, io.Discard, cfg, factory, status)

	outcome := outer.Run(context.Background())

	if outcome != models.OutcomeReplanLimit {
		t.Fatalf("outcome = %v, want %v", outcome, models.OutcomeReplanLimit)
	}
	if files.Exists("STOP.md") {
		t.Fatal("STOP.md must remain absent after rejected milestone verification")
	}
	snapshot := status.Snapshot()
	if snapshot.ExecPhase != models.ExecPhaseFailed {
		t.Errorf("execPhase = %q, want %q after milestone verification stopped the run",
			snapshot.ExecPhase, models.ExecPhaseFailed)
	}
	if !strings.Contains(snapshot.ExecStopReason, "milestone plan revision cap reached") {
		t.Errorf("execStopReason = %q, want the milestone revision cap reason", snapshot.ExecStopReason)
	}
	if !strings.Contains(snapshot.ExecAdvice, "Implement") {
		t.Errorf("execAdvice = %q, want retry instructions mentioning Implement", snapshot.ExecAdvice)
	}

	status.RequestImplement()
	if got := status.Snapshot().ExecPhase; got != models.ExecPhaseRequested {
		t.Errorf("execPhase after retry request = %q, want %q", got, models.ExecPhaseRequested)
	}
	select {
	case <-status.ImplementSignal():
	default:
		t.Fatal("retry request did not signal execution after the milestone failure")
	}
}
