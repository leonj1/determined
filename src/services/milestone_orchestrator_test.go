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

const milestoneBudgetDocument = "## Milestone 1: first\nGoal: ship first\nWorking state: works\nRisks retired: none\nDepends on: none\n"

const (
	checkedMilestoneStep   = "- [x] 1. Implement the milestone.\n  Purpose: ship it.\n  Done when: tests pass.\n"
	uncheckedMilestoneStep = "- [ ] 1. Implement the milestone.\n  Purpose: ship it.\n  Done when: tests pass.\n"
)

var milestoneStart = time.Date(2026, 7, 17, 12, 0, 0, 0, time.UTC)

func milestoneBudgetFiles() *fakeFileStore {
	fs := newFakeFileStore()
	fs.Write("PLAN.md", "# Plan\n")
	fs.Write("MILESTONES.md", milestoneBudgetDocument)
	return fs
}

func milestoneBudgetConfig(budget, maxIteration time.Duration) models.Config {
	return models.Config{
		Milestones:             true,
		MilestonesFile:         "MILESTONES.md",
		MilestoneStateFile:     ".determined/milestones.json",
		DivergenceFile:         "DIVERGENCE.md",
		StopFile:               "STOP.md",
		PlanFile:               "PLAN.md",
		StepsFile:              "STEPS.md",
		ExplanationFile:        "EXPLANATION.md",
		QuizFile:               "QUIZ.json",
		Tool:                   models.DroidTool{},
		Budget:                 budget,
		MaxIterationDuration:   maxIteration,
		MaxConsecutiveFailures: 1,
	}
}

type milestoneObservedInvocation struct {
	prompt      string
	hasDeadline bool
}

type milestoneBudgetRunner struct {
	clock            *fakeClock
	files            *fakeFileStore
	seen             []milestoneObservedInvocation
	elaborateElapsed time.Duration
	intentElapsed    time.Duration
	verifyElapsed    time.Duration
	docsElapsed      time.Duration
	workElapsed      time.Duration
	elaborateSteps   string
	workCalls        int
	auditCalled      bool
	goCalls          int
	goHadDeadline    bool
	goCancelled      bool
}

func (r *milestoneBudgetRunner) Run(ctx context.Context, inv models.Invocation, out io.Writer) error {
	if inv.Binary == "go" {
		r.goCalls++
		_, r.goHadDeadline = ctx.Deadline()
		<-ctx.Done()
		r.goCancelled = true
		return ctx.Err()
	}
	prompt := ""
	if len(inv.Args) > 1 {
		prompt = inv.Args[1]
	}
	_, hasDeadline := ctx.Deadline()
	r.seen = append(r.seen, milestoneObservedInvocation{prompt: prompt, hasDeadline: hasDeadline})
	switch {
	case strings.Contains(prompt, "Elaborate milestone"):
		r.clock.advance(r.elaborateElapsed)
		steps := r.elaborateSteps
		if steps == "" {
			steps = checkedMilestoneStep
		}
		r.files.Write("STEPS.md", steps)
	case strings.Contains(prompt, "Check that every step traces"):
		r.clock.advance(r.intentElapsed)
		io.WriteString(out, "VERDICT: PASS\nRATIONALE: aligned\n")
	case strings.Contains(prompt, "Work on exactly this step"):
		r.workCalls++
		r.clock.advance(r.workElapsed)
	case strings.Contains(prompt, "Audit whether the implementation genuinely satisfies"):
		r.auditCalled = true
		io.WriteString(out, "VERDICT: SATISFIED\nRATIONALE: done\n")
	case strings.Contains(prompt, "Update the project's existing documentation"):
		r.clock.advance(r.docsElapsed)
	case strings.Contains(prompt, "Verify milestone"):
		r.clock.advance(r.verifyElapsed)
		io.WriteString(out, "VERDICT: PASS\nRATIONALE: verified\n")
	}
	return nil
}

type blockingMilestoneRunner struct {
	calls       int
	hadDeadline bool
	cancelled   bool
}

func (r *blockingMilestoneRunner) Run(ctx context.Context, _ models.Invocation, _ io.Writer) error {
	r.calls++
	_, r.hadDeadline = ctx.Deadline()
	<-ctx.Done()
	r.cancelled = true
	return ctx.Err()
}

// Reproduces issue 105: outer planning time (2s elapsed per outer invocation)
// must consume the single 1s run-wide budget instead of letting execution start
// after four seconds and completing with STOP.md after six. Outer invocations
// must also receive the configured MaxIterationDuration deadline.
func TestMilestonePlanningElapsedTimeConsumesRunWideBudget(t *testing.T) {
	fs := milestoneBudgetFiles()
	clock := &fakeClock{now: milestoneStart}
	runner := &milestoneBudgetRunner{
		clock:            clock,
		files:            fs,
		elaborateElapsed: 2 * time.Second,
		intentElapsed:    2 * time.Second,
		verifyElapsed:    2 * time.Second,
	}
	innerCreated := false
	factory := func(inner models.Config) *services.Orchestrator {
		innerCreated = true
		return services.NewOrchestrator(runner, fs, clock, &fakeLogSink{}, io.Discard, inner)
	}
	o := services.NewMilestoneOrchestrator(
		runner, fs, clock, &fakeLogSink{}, io.Discard,
		milestoneBudgetConfig(time.Second, time.Millisecond), factory, nil,
	)

	outcome := o.Run(context.Background())

	if outcome != models.OutcomeBudgetExceeded {
		t.Fatalf("outcome = %v, want %v", outcome, models.OutcomeBudgetExceeded)
	}
	if innerCreated {
		t.Fatal("inner execution started after planning elapsed past the run-wide budget")
	}
	if runner.auditCalled {
		t.Fatal("inner audit ran after planning elapsed past the run-wide budget")
	}
	if fs.Exists("STOP.md") {
		t.Fatal("STOP.md exists after budget exhaustion")
	}
	if len(runner.seen) == 0 {
		t.Fatal("expected the outer elaboration invocation to run")
	}
	for i, seen := range runner.seen {
		if !seen.hasDeadline {
			t.Fatalf("outer invocation %d (%q) had no invocation deadline", i+1, seen.prompt)
		}
	}
}

// An inner milestone execution must inherit the outer run-wide deadline instead
// of starting a fresh full budget: after 4s of planning inside a 5s budget, the
// inner work invocation that crosses 5s must stop the inner loop immediately.
func TestMilestoneInnerExecutionSharesRunWideBudgetDeadline(t *testing.T) {
	fs := milestoneBudgetFiles()
	clock := &fakeClock{now: milestoneStart}
	runner := &milestoneBudgetRunner{
		clock:            clock,
		files:            fs,
		elaborateElapsed: 2 * time.Second,
		intentElapsed:    2 * time.Second,
		workElapsed:      2 * time.Second,
		elaborateSteps:   uncheckedMilestoneStep,
	}
	factory := func(inner models.Config) *services.Orchestrator {
		return services.NewOrchestrator(runner, fs, clock, &fakeLogSink{}, io.Discard, inner)
	}
	o := services.NewMilestoneOrchestrator(
		runner, fs, clock, &fakeLogSink{}, io.Discard,
		milestoneBudgetConfig(5*time.Second, 0), factory, nil,
	)

	outcome := o.Run(context.Background())

	if outcome != models.OutcomeBudgetExceeded {
		t.Fatalf("outcome = %v, want %v", outcome, models.OutcomeBudgetExceeded)
	}
	if runner.workCalls != 1 {
		t.Fatalf("inner work invocations = %d, want 1: the inner run must share the outer 5s deadline instead of starting a fresh 5s budget", runner.workCalls)
	}
	if runner.auditCalled {
		t.Fatal("inner audit ran past the shared run-wide budget")
	}
}

// A blocking outer planning invocation must be cancelled by the configured
// MaxIterationDuration instead of hanging forever.
func TestMilestoneOuterInvocationTimeoutCancelsBlockingRunner(t *testing.T) {
	fs := milestoneBudgetFiles()
	clock := &fakeClock{now: milestoneStart}
	runner := &blockingMilestoneRunner{}
	factory := func(inner models.Config) *services.Orchestrator {
		return services.NewOrchestrator(runner, fs, clock, &fakeLogSink{}, io.Discard, inner)
	}
	o := services.NewMilestoneOrchestrator(
		runner, fs, clock, &fakeLogSink{}, io.Discard,
		milestoneBudgetConfig(0, 5*time.Millisecond), factory, nil,
	)

	done := make(chan models.Outcome, 1)
	go func() { done <- o.Run(context.Background()) }()

	select {
	case outcome := <-done:
		if outcome != models.OutcomeDroidFailed {
			t.Fatalf("outcome = %v, want %v", outcome, models.OutcomeDroidFailed)
		}
	case <-time.After(time.Second):
		t.Fatal("blocking outer milestone invocation was not cancelled by MaxIterationDuration")
	}
	if runner.calls != 1 {
		t.Fatalf("outer invocation attempts = %d, want 1", runner.calls)
	}
	if !runner.hadDeadline {
		t.Fatal("blocking outer invocation had no context deadline")
	}
	if !runner.cancelled {
		t.Fatal("blocking outer invocation was not cancelled")
	}
}

// A hanging go build/test check command in milestone verification must also be
// cancelled by MaxIterationDuration rather than blocking the run.
func TestMilestoneVerifyGoCheckUsesInvocationTimeout(t *testing.T) {
	fs := milestoneBudgetFiles()
	fs.Write("go.mod", "module example.com/test\n")
	clock := &fakeClock{now: milestoneStart}
	runner := &milestoneBudgetRunner{clock: clock, files: fs}
	factory := func(inner models.Config) *services.Orchestrator {
		return services.NewOrchestrator(runner, fs, clock, &fakeLogSink{}, io.Discard, inner)
	}
	o := services.NewMilestoneOrchestrator(
		runner, fs, clock, &fakeLogSink{}, io.Discard,
		milestoneBudgetConfig(0, 5*time.Millisecond), factory, nil,
	)

	done := make(chan models.Outcome, 1)
	go func() { done <- o.Run(context.Background()) }()

	select {
	case outcome := <-done:
		if outcome != models.OutcomeStopped {
			t.Fatalf("outcome = %v, want %v", outcome, models.OutcomeStopped)
		}
	case <-time.After(time.Second):
		t.Fatal("blocking outer go build/test command was not cancelled by MaxIterationDuration")
	}
	if runner.goCalls != 1 {
		t.Fatalf("go check invocations = %d, want 1", runner.goCalls)
	}
	if !runner.goHadDeadline {
		t.Fatal("outer go check invocation had no context deadline")
	}
	if !runner.goCancelled {
		t.Fatal("outer go check invocation was not cancelled")
	}
}
