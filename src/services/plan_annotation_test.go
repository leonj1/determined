package services_test

import (
	"context"
	"errors"
	"io"
	"testing"
	"time"

	"determined/src/models"
	"determined/src/services"
)

func annotation(section models.AnnotationSection, target, comment string) models.Annotation {
	return models.Annotation{
		At:      time.Date(2026, 7, 16, 10, 0, 0, 0, time.UTC),
		Section: section,
		Target:  target,
		Comment: comment,
	}
}

// closedChannel returns an already-dismissed channel so ServeAnnotations
// drains the queue once and exits.
func closedChannel() <-chan struct{} {
	ch := make(chan struct{})
	close(ch)
	return ch
}

func TestServeAnnotationsAppliesQueuedFeedbackInOrder(t *testing.T) {
	fs := newFakeFileStore()
	fs.Write("PLAN.md", "the plan")
	fs.Write("STEPS.md", "- [ ] first step\n")
	fs.Write("TESTS.md", validTestsDoc)
	fs.Write("GOAL.md", "the goal")
	var staged []string
	runner := &fakeRunner{script: func(call int, _ io.Writer) error {
		content, _ := fs.Read("ANNOTATION.md")
		staged = append(staged, content)
		return nil
	}}
	reporter := &fakeStatusReporter{annotations: []models.Annotation{
		annotation(models.AnnotationSectionPlan, "", "tighten the scope"),
		annotation(models.AnnotationSectionSteps, "Step 1: first step", "split into two steps"),
	}}
	o := services.NewPlanOrchestrator(runner, fs, &fakePrompter{}, &fakeClock{now: time.Now()}, &fakeLogSink{}, io.Discard, planConfig(0)).
		WithStatusReporter(reporter)

	o.ServeAnnotations(context.Background(), closedChannel())

	if runner.calls != 2 {
		t.Fatalf("annotate invocations = %d, want 2", runner.calls)
	}
	wantFirst := "# Annotation\n\n**Section:** plan (PLAN.md)\n\n**Requested adjustment:**\n\ntighten the scope\n"
	if staged[0] != wantFirst {
		t.Errorf("first ANNOTATION.md = %q, want %q", staged[0], wantFirst)
	}
	wantSecond := "# Annotation\n\n**Section:** steps (STEPS.md)\n\n**Target:** Step 1: first step\n\n" +
		"**Requested adjustment:**\n\nsplit into two steps\n"
	if staged[1] != wantSecond {
		t.Errorf("second ANNOTATION.md = %q, want %q", staged[1], wantSecond)
	}
	if fs.Exists("ANNOTATION.md") {
		t.Error("ANNOTATION.md should be removed after applying")
	}
	if reporter.plan != "the plan" || reporter.goal != "the goal" {
		t.Errorf("plan/goal not republished: plan=%q goal=%q", reporter.plan, reporter.goal)
	}
}

func TestServeAnnotationsRepublishesAfterEachApplication(t *testing.T) {
	fs := newFakeFileStore()
	fs.Write("PLAN.md", "original plan")
	fs.Write("STEPS.md", "- [ ] a step\n")
	runner := &fakeRunner{script: func(call int, _ io.Writer) error {
		fs.Write("PLAN.md", "revised plan")
		return nil
	}}
	reporter := &fakeStatusReporter{annotations: []models.Annotation{
		annotation(models.AnnotationSectionPlan, "", "reword the summary"),
	}}
	o := services.NewPlanOrchestrator(runner, fs, &fakePrompter{}, &fakeClock{now: time.Now()}, &fakeLogSink{}, io.Discard, planConfig(0)).
		WithStatusReporter(reporter)

	o.ServeAnnotations(context.Background(), closedChannel())

	if reporter.plan != "revised plan" {
		t.Errorf("republished plan = %q, want the tool's revision", reporter.plan)
	}
}

// A plan annotation submitted after the plan completed still regenerates the
// UI demo — only the pre-refinement assumptions correction skips it.
func TestPostCompletionPlanAnnotationStillRefreshesDemo(t *testing.T) {
	fs := newFakeFileStore()
	fs.Write("PLAN.md", "the plan")
	fs.Write("STEPS.md", "- [ ] a step\n")
	fs.Write("TESTS.md", validTestsDoc)
	fs.Write("GOAL.md", "the goal")
	cfg := planConfig(0)
	cfg.DemoFile = "DEMO.html"
	cfg.DemoInvocation = models.Invocation{Binary: "claude", Args: []string{"-p", "demo"}}
	runner := &fakeRunner{script: func(call int, _ io.Writer) error {
		if call == 2 {
			fs.Write("DEMO.html", "<p>fresh demo</p>")
		}
		return nil
	}}
	reporter := &fakeStatusReporter{annotations: []models.Annotation{
		annotation(models.AnnotationSectionPlan, "", "tighten the scope"),
	}}
	o := services.NewPlanOrchestrator(runner, fs, &fakePrompter{}, &fakeClock{now: time.Now()}, &fakeLogSink{}, io.Discard, cfg).
		WithStatusReporter(reporter)

	o.ServeAnnotations(context.Background(), closedChannel())

	if got := invocationPrompts(runner); len(got) != 2 || got[0] != "annotate" || got[1] != "demo" {
		t.Fatalf("invocations = %v, want the annotate pass then the demo refresh", got)
	}
	if reporter.demo != "<p>fresh demo</p>" {
		t.Fatalf("expected the refreshed demo to be published, got %q", reporter.demo)
	}
}

// invocationPrompts lists the second argument of each recorded invocation, the
// slot planConfig uses to name what the tool was asked to do.
func invocationPrompts(runner *fakeRunner) []string {
	prompts := make([]string, 0, len(runner.invocations))
	for _, inv := range runner.invocations {
		prompts = append(prompts, inv.Args[1])
	}
	return prompts
}

func TestGoalAnnotationRebuildsPlanStepsAndTests(t *testing.T) {
	fs := newFakeFileStore()
	fs.Write("GOAL.md", "the goal")
	fs.Write("PLAN.md", "stale plan")
	fs.Write("STEPS.md", "- [ ] stale step\n")
	fs.Write("TESTS.md", validTestsDoc)
	runner := &fakeRunner{script: func(call int, _ io.Writer) error {
		switch call {
		case 1: // annotate: the tool revises the goal
			fs.Write("GOAL.md", "the revised goal")
		case 2: // replan: the tool rebuilds plan and steps from the new goal
			fs.Write("PLAN.md", "rebuilt plan")
			fs.Write("STEPS.md", "- [ ] rebuilt step\n")
		case 3: // tests: rebuilt for the new plan
			fs.Write("TESTS.md", validTestsDoc)
		}
		return nil
	}}
	reporter := &fakeStatusReporter{annotations: []models.Annotation{
		annotation(models.AnnotationSectionGoal, "", "target teams, not individuals"),
	}}
	o := services.NewPlanOrchestrator(runner, fs, &fakePrompter{}, &fakeClock{now: time.Now()}, &fakeLogSink{}, io.Discard, planConfig(0)).
		WithStatusReporter(reporter)

	o.ServeAnnotations(context.Background(), closedChannel())

	wantPrompts := []string{"annotate", "plan", "tests"}
	got := invocationPrompts(runner)
	if len(got) != len(wantPrompts) {
		t.Fatalf("invocations = %v, want %v", got, wantPrompts)
	}
	for i, want := range wantPrompts {
		if got[i] != want {
			t.Errorf("invocation %d = %q, want %q (full order %v)", i+1, got[i], want, got)
		}
	}
	if reporter.goal != "the revised goal" {
		t.Errorf("republished goal = %q, want the revision", reporter.goal)
	}
	if reporter.plan != "rebuilt plan" {
		t.Errorf("republished plan = %q, want the rebuilt plan", reporter.plan)
	}
	if len(reporter.taskSteps) != 1 || reporter.taskSteps[0].Text != "rebuilt step" {
		t.Errorf("republished steps = %+v, want the rebuilt step", reporter.taskSteps)
	}
}

func TestGoalAnnotationDiscardsStaleDocumentsBeforeReplanning(t *testing.T) {
	fs := newFakeFileStore()
	fs.Write("GOAL.md", "the goal")
	fs.Write("PLAN.md", "stale plan")
	fs.Write("STEPS.md", "- [ ] stale step\n")
	fs.Write("TESTS.md", validTestsDoc)
	var atReplan struct{ plan, steps, tests bool }
	runner := &fakeRunner{script: func(call int, _ io.Writer) error {
		if call == 2 { // the replan invocation must not see the previous goal's output
			atReplan.plan = fs.Exists("PLAN.md")
			atReplan.steps = fs.Exists("STEPS.md")
			atReplan.tests = fs.Exists("TESTS.md")
			fs.Write("PLAN.md", "rebuilt plan")
			fs.Write("STEPS.md", "- [ ] rebuilt step\n")
		}
		if call == 3 {
			fs.Write("TESTS.md", validTestsDoc)
		}
		return nil
	}}
	reporter := &fakeStatusReporter{annotations: []models.Annotation{
		annotation(models.AnnotationSectionGoal, "", "widen the scope"),
	}}
	o := services.NewPlanOrchestrator(runner, fs, &fakePrompter{}, &fakeClock{now: time.Now()}, &fakeLogSink{}, io.Discard, planConfig(0)).
		WithStatusReporter(reporter)

	o.ServeAnnotations(context.Background(), closedChannel())

	if atReplan.plan || atReplan.steps || atReplan.tests {
		t.Errorf("stale documents survived into the replan: plan=%v steps=%v tests=%v",
			atReplan.plan, atReplan.steps, atReplan.tests)
	}
}

func approvedPlanStatus(fs *fakeFileStore, cfg models.PlanConfig) *services.PlanStatusService {
	status := services.NewPlanStatusService(
		&fakeClock{now: time.Now()}, models.GitContext{}, models.ToolIdentity{}, services.NewCircularLogBuffer(200))
	status.Start()
	services.NewPlanDocumentPublisher(fs, cfg).Publish(status)
	status.Finish(true)
	status.OfferImplement()
	return status
}

func TestFailedGoalRebuildRestoresApprovedPlanAndBlocksImplement(t *testing.T) {
	fs := newFakeFileStore()
	fs.Write("GOAL.md", "the old goal")
	fs.Write("PLAN.md", "the approved plan")
	fs.Write("STEPS.md", "- [ ] the approved step\n")
	fs.Write("TESTS.md", validTestsDoc)
	cfg := planConfig(0)
	status := approvedPlanStatus(fs, cfg)
	runner := &fakeRunner{script: func(call int, _ io.Writer) error {
		if call == 1 {
			return fs.Write("GOAL.md", "the revised goal")
		}
		return errors.New("planner failed")
	}}
	o := services.NewPlanOrchestrator(runner, fs, &fakePrompter{}, &fakeClock{now: time.Now()}, &fakeLogSink{}, io.Discard, cfg).
		WithStatusReporter(status)
	status.SubmitAnnotation(annotation(models.AnnotationSectionGoal, "", "change the goal"))

	o.ServeAnnotations(context.Background(), closedChannel())

	if runner.calls != 2 {
		t.Fatalf("invocations = %d, want annotate then failed replan", runner.calls)
	}
	for path, want := range map[string]string{
		"PLAN.md":  "the approved plan",
		"STEPS.md": "- [ ] the approved step\n",
		"TESTS.md": validTestsDoc,
	} {
		if got := fs.data[path]; got != want {
			t.Errorf("%s = %q after failed rebuild, want recovered %q", path, got, want)
		}
	}
	snapshot := status.Snapshot()
	if snapshot.Goal != "the revised goal" || snapshot.Plan != "the approved plan" {
		t.Fatalf("snapshot goal/plan = %q / %q, want revised goal with retained approved plan", snapshot.Goal, snapshot.Plan)
	}
	if !snapshot.PlanStale {
		t.Error("planStale = false after failed rebuild, want stale against the revised goal")
	}

	status.RequestImplement()
	if phase := status.Snapshot().ExecPhase; phase != "" {
		t.Fatalf("execPhase = %q after Implement on stale plan, want empty", phase)
	}
	select {
	case <-status.ImplementSignal():
		t.Error("implement signal fired for a stale plan")
	default:
	}
}

func TestSuccessfulGoalRebuildReopensImplementForCurrentGoal(t *testing.T) {
	fs := newFakeFileStore()
	fs.Write("GOAL.md", "the old goal")
	fs.Write("PLAN.md", "the approved plan")
	fs.Write("STEPS.md", "- [ ] the approved step\n")
	fs.Write("TESTS.md", validTestsDoc)
	cfg := planConfig(0)
	status := approvedPlanStatus(fs, cfg)
	runner := &fakeRunner{script: func(call int, _ io.Writer) error {
		switch call {
		case 1:
			fs.Write("GOAL.md", "the revised goal")
		case 2:
			fs.Write("PLAN.md", "rebuilt plan")
			fs.Write("STEPS.md", "- [ ] rebuilt step\n")
		case 3:
			fs.Write("TESTS.md", validTestsDoc)
		}
		return nil
	}}
	o := services.NewPlanOrchestrator(runner, fs, &fakePrompter{}, &fakeClock{now: time.Now()}, &fakeLogSink{}, io.Discard, cfg).
		WithStatusReporter(status)
	status.SubmitAnnotation(annotation(models.AnnotationSectionGoal, "", "change the goal"))

	o.ServeAnnotations(context.Background(), closedChannel())

	snapshot := status.Snapshot()
	if snapshot.Plan != "rebuilt plan" || snapshot.PlanStale {
		t.Fatalf("snapshot plan = %q stale=%v, want rebuilt current plan", snapshot.Plan, snapshot.PlanStale)
	}
	if len(snapshot.TaskSteps) != 1 || snapshot.TaskSteps[0].Text != "rebuilt step" {
		t.Fatalf("snapshot task steps = %+v, want rebuilt step", snapshot.TaskSteps)
	}

	status.RequestImplement()
	if phase := status.Snapshot().ExecPhase; phase != models.ExecPhaseRequested {
		t.Fatalf("execPhase = %q after Implement on rebuilt current plan, want requested", phase)
	}
	select {
	case <-status.ImplementSignal():
	default:
		t.Fatal("implement signal empty after requesting execution on the rebuilt plan")
	}
}

func TestPlanAnnotationDoesNotRebuildFromGoal(t *testing.T) {
	fs := newFakeFileStore()
	fs.Write("GOAL.md", "the goal")
	fs.Write("PLAN.md", "the plan")
	fs.Write("STEPS.md", "- [ ] a step\n")
	fs.Write("TESTS.md", validTestsDoc)
	runner := &fakeRunner{}
	reporter := &fakeStatusReporter{annotations: []models.Annotation{
		annotation(models.AnnotationSectionPlan, "", "tighten the scope"),
	}}
	o := services.NewPlanOrchestrator(runner, fs, &fakePrompter{}, &fakeClock{now: time.Now()}, &fakeLogSink{}, io.Discard, planConfig(0)).
		WithStatusReporter(reporter)

	o.ServeAnnotations(context.Background(), closedChannel())

	if got := invocationPrompts(runner); len(got) != 1 || got[0] != "annotate" {
		t.Errorf("invocations = %v, want just the annotate pass", got)
	}
	if !fs.Exists("PLAN.md") || !fs.Exists("STEPS.md") || !fs.Exists("TESTS.md") {
		t.Error("a non-goal annotation must not discard the plan documents")
	}
}

func TestServeAnnotationsAppliesLateArrivalsUntilDismissed(t *testing.T) {
	fs := newFakeFileStore()
	fs.Write("PLAN.md", "the plan")
	fs.Write("STEPS.md", "- [ ] a step\n")
	invoked := make(chan struct{}, 1)
	runner := &fakeRunner{script: func(int, io.Writer) error {
		invoked <- struct{}{}
		return nil
	}}
	dismissed := make(chan struct{})
	reporter := &fakeStatusReporter{signal: make(chan struct{}, 1)}
	o := services.NewPlanOrchestrator(runner, fs, &fakePrompter{}, &fakeClock{now: time.Now()}, &fakeLogSink{}, io.Discard, planConfig(0)).
		WithStatusReporter(reporter)

	done := make(chan struct{})
	go func() {
		o.ServeAnnotations(context.Background(), dismissed)
		close(done)
	}()

	// Submit an annotation after the loop is already waiting, the way the
	// status page does during the hold window. A plan annotation keeps this
	// test on delivery alone; the goal section's extra rebuild passes are
	// covered by TestGoalAnnotationRebuildsPlanStepsAndTests.
	reporter.mu.Lock()
	reporter.annotations = append(reporter.annotations,
		annotation(models.AnnotationSectionPlan, "", "clarify the audience"))
	reporter.mu.Unlock()
	reporter.signal <- struct{}{}

	select {
	case <-invoked:
	case <-time.After(2 * time.Second):
		t.Fatal("annotation did not trigger an annotate invocation")
	}
	close(dismissed)
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("ServeAnnotations did not exit on dismissal")
	}
	if runner.calls != 1 {
		t.Errorf("annotate invocations = %d, want 1", runner.calls)
	}
	if fs.Exists("ANNOTATION.md") {
		t.Error("ANNOTATION.md should be removed after applying")
	}
}

func TestServeAnnotationsExitsOnContextCancel(t *testing.T) {
	fs := newFakeFileStore()
	reporter := &fakeStatusReporter{signal: make(chan struct{}, 1)}
	o := services.NewPlanOrchestrator(&fakeRunner{}, fs, &fakePrompter{}, &fakeClock{now: time.Now()}, &fakeLogSink{}, io.Discard, planConfig(0)).
		WithStatusReporter(reporter)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		o.ServeAnnotations(ctx, make(chan struct{}))
		close(done)
	}()
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("ServeAnnotations did not exit on context cancel")
	}
}

func TestServeAnnotationsWithoutReporterReturnsImmediately(t *testing.T) {
	o := services.NewPlanOrchestrator(&fakeRunner{}, newFakeFileStore(), &fakePrompter{}, &fakeClock{now: time.Now()}, &fakeLogSink{}, io.Discard, planConfig(0))
	o.ServeAnnotations(context.Background(), make(chan struct{}))
}

func TestServeFeedbackReturnsTrueOnImplementRequest(t *testing.T) {
	fs := newFakeFileStore()
	reporter := &fakeStatusReporter{
		signal:    make(chan struct{}, 1),
		implement: make(chan struct{}, 1),
	}
	o := services.NewPlanOrchestrator(&fakeRunner{}, fs, &fakePrompter{}, &fakeClock{now: time.Now()}, &fakeLogSink{}, io.Discard, planConfig(0)).
		WithStatusReporter(reporter)

	result := make(chan models.FeedbackAction, 1)
	go func() { result <- o.ServeFeedback(context.Background(), make(chan struct{})) }()
	reporter.implement <- struct{}{}

	select {
	case action := <-result:
		if action != models.FeedbackActionImplement {
			t.Fatalf("ServeFeedback = %s on implement request, want %s", action, models.FeedbackActionImplement)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("ServeFeedback did not return on implement request")
	}
}

func TestServeFeedbackAppliesAnnotationsAndReturnsFalseOnDismissal(t *testing.T) {
	fs := newFakeFileStore()
	fs.Write("PLAN.md", "the plan")
	fs.Write("STEPS.md", "- [ ] a step\n")
	runner := &fakeRunner{}
	reporter := &fakeStatusReporter{
		signal:    make(chan struct{}, 1),
		implement: make(chan struct{}, 1),
		annotations: []models.Annotation{
			annotation(models.AnnotationSectionPlan, "", "tighten the scope"),
		},
	}
	o := services.NewPlanOrchestrator(runner, fs, &fakePrompter{}, &fakeClock{now: time.Now()}, &fakeLogSink{}, io.Discard, planConfig(0)).
		WithStatusReporter(reporter)

	action := o.ServeFeedback(context.Background(), closedChannel())
	if action != models.FeedbackActionNone {
		t.Fatalf("ServeFeedback = %s on dismissal, want %s", action, models.FeedbackActionNone)
	}
	if runner.calls != 1 {
		t.Errorf("annotate invocations = %d, want the queued annotation applied", runner.calls)
	}
}

func TestServeFeedbackWithoutReporterReturnsFalse(t *testing.T) {
	o := services.NewPlanOrchestrator(&fakeRunner{}, newFakeFileStore(), &fakePrompter{}, &fakeClock{now: time.Now()}, &fakeLogSink{}, io.Discard, planConfig(0))
	action := o.ServeFeedback(context.Background(), make(chan struct{}))
	if action != models.FeedbackActionNone {
		t.Fatalf("ServeFeedback without a reporter = %s, want %s", action, models.FeedbackActionNone)
	}
}
