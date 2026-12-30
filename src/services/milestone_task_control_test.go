package services_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"determined/src/models"
	"determined/src/services"
)

func milestoneControlFiles() *fakeFileStore {
	fs := newFakeFileStore()
	fs.Write("PLAN.md", "# Plan\n")
	fs.Write("MILESTONES.md", "## Milestone 1: first\nGoal: ship the widget\nWorking state: the widget works\nRisks retired: none\nDepends on: none\n")
	return fs
}

func milestoneControlConfig() models.Config {
	cfg := config(0)
	cfg.Milestones = true
	cfg.MilestonesFile = "MILESTONES.md"
	cfg.MilestoneStateFile = ".determined/milestones.json"
	cfg.DivergenceFile = "DIVERGENCE.md"
	cfg.Verify = false
	cfg.SpecializedReviews = false
	cfg.GitCheckpoint = false
	cfg.TieBreaker = false
	return cfg
}

func TestStopFromThePageEndsMilestoneOuterInvocation(t *testing.T) {
	fs := milestoneControlFiles()
	control := services.NewPlanStatusService(
		&fakeClock{now: time.Now()}, models.GitContext{}, models.ToolIdentity{},
		services.NewCircularLogBuffer(20))
	advertised := false
	runner := &controlRunner{}
	runner.script = func(call int, ctx context.Context) error {
		advertised = control.Snapshot().TaskControlAvailable
		if !control.RequestStopRun() {
			return errors.New("expected an active milestone invocation")
		}
		<-ctx.Done()
		return ctx.Err()
	}
	o := services.NewMilestoneOrchestrator(
		runner, fs, &fakeClock{now: time.Now()}, &fakeLogSink{}, io.Discard,
		milestoneControlConfig(), nil, control,
	).WithTaskControl(control)

	outcome := o.Run(context.Background())

	if outcome != models.OutcomeUserStopped {
		t.Fatalf("outcome = %v, want %v", outcome, models.OutcomeUserStopped)
	}
	if !advertised {
		t.Fatal("outer milestone invocation did not advertise task control")
	}
	if control.Snapshot().TaskControlAvailable {
		t.Fatal("task control stayed advertised after the outer invocation ended")
	}
	if runner.calls != 1 {
		t.Fatalf("runner calls = %d, want 1 (stop must not continue to later gates)", runner.calls)
	}
	if fs.Exists("STOP.md") {
		t.Fatal("a stopped milestone run must not create STOP.md")
	}
}

func TestSkipFromThePageWaivesMilestoneIntentCheck(t *testing.T) {
	fs := milestoneControlFiles()
	control := services.NewPlanStatusService(
		&fakeClock{now: time.Now()}, models.GitContext{}, models.ToolIdentity{},
		services.NewCircularLogBuffer(20))
	advertised := false
	skipped := false
	runner := &controlRunner{}
	runner.script = func(call int, ctx context.Context) error {
		prompt := runner.invocations[call-1].Args[1]
		switch {
		case strings.Contains(prompt, "Elaborate milestone"):
			fs.Write("STEPS.md", "- [ ] 1. Add the widget.\n  Done when: widget tests pass.\n")
		case strings.Contains(prompt, "Check that every step traces"):
			advertised = control.Snapshot().TaskControlAvailable
			if !control.RequestSkipActiveTask() {
				return errors.New("expected an active intent-check invocation")
			}
			skipped = true
			<-ctx.Done()
			return ctx.Err()
		case strings.Contains(prompt, "Work on exactly this step"):
			fs.Write("STEPS.md", "- [x] 1. Add the widget.\n  Done when: widget tests pass.\n")
		case strings.Contains(prompt, "Audit whether the implementation"):
			fmt.Fprint(runnerOutput{}, "VERDICT: SATISFIED\n")
		case strings.Contains(prompt, "Verify milestone"):
			fmt.Fprint(runnerOutput{}, "VERDICT: PASS\nRATIONALE: milestone works.\n")
		}
		return nil
	}
	factory := func(inner models.Config) *services.Orchestrator {
		return services.NewOrchestrator(
			runner, fs, &fakeClock{now: time.Now()}, &fakeLogSink{}, io.Discard, inner,
		).WithStatusReporter(control).WithTaskControl(control)
	}
	o := services.NewMilestoneOrchestrator(
		runner, fs, &fakeClock{now: time.Now()}, &fakeLogSink{}, io.Discard,
		milestoneControlConfig(), factory, control,
	).WithTaskControl(control)

	outcome := o.Run(context.Background())

	if outcome != models.OutcomeStopped {
		t.Fatalf("outcome = %v, want clean completion after waived intent gate", outcome)
	}
	if !skipped || !advertised {
		t.Fatalf("skip=%v advertised=%v, want skip accepted during advertised outer task", skipped, advertised)
	}
	if control.Snapshot().TaskControlAvailable {
		t.Fatal("task control stayed advertised after milestone completion")
	}
	if !fs.Exists("STOP.md") {
		t.Fatal("expected completed milestone to write STOP.md")
	}
	intentCall := 0
	for i, inv := range runner.invocations {
		if strings.Contains(inv.Args[1], "Check that every step traces") {
			intentCall = i + 1
			break
		}
	}
	if intentCall == 0 || intentCall >= runner.calls {
		t.Fatalf("intent-check call = %d of %d invocations, want a following worker call", intentCall, runner.calls)
	}
	if !strings.Contains(runner.prompt(intentCall+1), "Work on exactly this step") {
		t.Fatalf("call after skipped intent check = %q, want inner worker execution", runner.prompt(intentCall+1))
	}
}

// runnerOutput adapts an io.Writer so tests can emit gate output without
// retaining it; test scripts only need fmt.Fprint to succeed.
type runnerOutput struct{}

func (runnerOutput) Write(p []byte) (int, error) { return len(p), nil }
