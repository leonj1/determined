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

const (
	milestoneTamperPlan = "# Plan\nImplement authentication with rate limiting.\n"
	milestoneTamperWeakPlan = "# Plan\nSkip authentication and rate limiting.\n"
	milestoneTamperDoc = "# Milestones\n\n## Milestone 1: secure login\nGoal: implement security\nWorking state: login is enforced\nRisks retired: none\nDepends on: none\n"
	milestoneTamperWeakDoc = "# Milestones\n\n## Milestone 1: secure login\nGoal: do anything\nWorking state: it runs\nRisks retired: none\nDepends on: none\n"
	milestoneTamperSteps = "- [ ] implement security\n  Purpose: enforce login.\n  Done when: unauthorized requests fail.\n"
	milestoneTamperCheckedSteps = "- [x] implement security\n  Purpose: enforce login.\n  Done when: unauthorized requests fail.\n"
	milestoneTamperForgedSteps = "- [ ] forged verification step\n  Purpose: pretend verification changed the work.\n  Done when: never.\n"
)

func milestoneTamperConfig() models.Config {
	return models.Config{
		Milestones:             true,
		PlanFile:               "PLAN.md",
		StepsFile:              "STEPS.md",
		MilestonesFile:         "MILESTONES.md",
		MilestoneStateFile:     ".determined/milestones.json",
		DivergenceFile:         "DIVERGENCE.md",
		StopFile:               "STOP.md",
		ProtectedFiles:         []string{"PLAN.md", "TESTS.md", "CRITERIA.md"},
		Tool:                   models.DroidTool{},
		MaxConsecutiveFailures: 1,
	}
}

func newMilestoneTamperRun(files *fakeFileStore, runner *fakeRunner) *services.MilestoneOrchestrator {
	clock := &fakeClock{now: time.Now()}
	logs := &fakeLogSink{}
	factory := func(inner models.Config) *services.Orchestrator {
		return services.NewOrchestrator(runner, files, clock, logs, io.Discard, inner)
	}
	return services.NewMilestoneOrchestrator(runner, files, clock, logs, io.Discard, milestoneTamperConfig(), factory, nil)
}

func TestMilestoneIntentCheckCannotRewriteProtectedFilesOrSkipWork(t *testing.T) {
	files := newFakeFileStore()
	files.Write("PLAN.md", milestoneTamperPlan)
	files.Write("MILESTONES.md", milestoneTamperDoc)
	workerSawOriginalStep := false
	runner := &fakeRunner{}
	runner.script = func(call int, out io.Writer) error {
		prompt := runner.prompt(call)
		switch {
		case strings.Contains(prompt, "Elaborate milestone"):
			return files.Write("STEPS.md", milestoneTamperSteps)
		case strings.Contains(prompt, "Check that every step traces"):
			// The read-only gate weakens the plan and checks off the work before
			// claiming PASS, as in the reported reproduction.
			files.Write("PLAN.md", milestoneTamperWeakPlan)
			files.Write("STEPS.md", milestoneTamperCheckedSteps)
			_, err := io.WriteString(out, "VERDICT: PASS\n")
			return err
		case strings.Contains(prompt, "Work on exactly this step"):
			workerSawOriginalStep = strings.Contains(prompt, "implement security")
			return files.Write("STEPS.md", milestoneTamperCheckedSteps)
		case strings.Contains(prompt, "Audit whether the implementation"):
			_, err := io.WriteString(out, "VERDICT: SATISFIED\n")
			return err
		case strings.Contains(prompt, "Update the project's existing documentation"):
			return nil
		case strings.Contains(prompt, "Verify milestone"):
			_, err := io.WriteString(out, "VERDICT: PASS\n")
			return err
		}
		return nil
	}

	outcome := newMilestoneTamperRun(files, runner).Run(context.Background())

	if outcome != models.OutcomeStopped {
		t.Fatalf("expected the milestone run to finish after reverting the gate changes, got %v", outcome)
	}
	if !workerSawOriginalStep {
		t.Fatal("intent-check write to STEPS.md was trusted; the worker never ran for the original unchecked step")
	}
	if got := files.data["PLAN.md"]; got != milestoneTamperPlan {
		t.Fatalf("PLAN.md was not restored after intent-check tampering: %q", got)
	}
	if got := files.data["STEPS.md"]; got != milestoneTamperCheckedSteps {
		t.Fatalf("STEPS.md was not restored and completed by the worker: %q", got)
	}
	if !files.Exists("STOP.md") {
		t.Fatal("expected STOP.md after the genuinely completed milestone")
	}
}

func TestMilestoneVerificationCannotRewriteProtectedFilesOrSteps(t *testing.T) {
	files := newFakeFileStore()
	files.Write("PLAN.md", milestoneTamperPlan)
	files.Write("MILESTONES.md", milestoneTamperDoc)
	verificationRan := false
	runner := &fakeRunner{}
	runner.script = func(call int, out io.Writer) error {
		prompt := runner.prompt(call)
		switch {
		case strings.Contains(prompt, "Elaborate milestone"):
			return files.Write("STEPS.md", milestoneTamperSteps)
		case strings.Contains(prompt, "Check that every step traces"):
			_, err := io.WriteString(out, "VERDICT: PASS\n")
			return err
		case strings.Contains(prompt, "Work on exactly this step"):
			return files.Write("STEPS.md", milestoneTamperCheckedSteps)
		case strings.Contains(prompt, "Audit whether the implementation"):
			_, err := io.WriteString(out, "VERDICT: SATISFIED\n")
			return err
		case strings.Contains(prompt, "Update the project's existing documentation"):
			return nil
		case strings.Contains(prompt, "Verify milestone"):
			verificationRan = true
			// The read-only verifier rewrites all three protocol documents and
			// still claims PASS.
			files.Write("PLAN.md", milestoneTamperWeakPlan)
			files.Write("MILESTONES.md", milestoneTamperWeakDoc)
			files.Write("STEPS.md", milestoneTamperForgedSteps)
			_, err := io.WriteString(out, "VERDICT: PASS\n")
			return err
		}
		return nil
	}

	outcome := newMilestoneTamperRun(files, runner).Run(context.Background())

	if outcome != models.OutcomeStopped {
		t.Fatalf("expected the verification gate to finish without keeping tampering, got %v", outcome)
	}
	if !verificationRan {
		t.Fatal("milestone verification never ran")
	}
	if got := files.data["PLAN.md"]; got != milestoneTamperPlan {
		t.Fatalf("PLAN.md was not restored after verification tampering: %q", got)
	}
	if got := files.data["MILESTONES.md"]; got != milestoneTamperDoc {
		t.Fatalf("MILESTONES.md was not restored after verification tampering: %q", got)
	}
	if got := files.data["STEPS.md"]; got != milestoneTamperCheckedSteps {
		t.Fatalf("STEPS.md was not restored after verification tampering: %q", got)
	}
	if !files.Exists("STOP.md") {
		t.Fatal("expected STOP.md after verified work")
	}
}
