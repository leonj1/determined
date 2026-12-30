package tests

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"determined/src/models"
	"determined/src/services"
)

// steppingClock is a controllable clock that advances on demand.
type steppingClock struct{ now time.Time }

func (c *steppingClock) Now() time.Time               { return c.now }
func (c *steppingClock) advance(d time.Duration)      { c.now = c.now.Add(d) }
func newSteppingClock(start time.Time) *steppingClock { return &steppingClock{now: start} }

func planStart() time.Time { return time.Date(2026, 7, 16, 10, 0, 0, 0, time.UTC) }

func TestPlanStatusServiceInitialSnapshotCarriesGitContext(t *testing.T) {
	git := models.GitContext{Remote: "git@github.com:leonj1/determined.git", Branch: "master"}
	service := newTestPlanStatusService(newSteppingClock(planStart()), git, models.ToolIdentity{})

	snapshot := service.Snapshot()
	if snapshot.Git != git {
		t.Errorf("git = %+v, want %+v", snapshot.Git, git)
	}
	if snapshot.Phase != models.PlanPhaseRunning {
		t.Errorf("phase = %q, want running", snapshot.Phase)
	}
	if len(snapshot.Steps) != 0 {
		t.Errorf("steps = %+v, want empty", snapshot.Steps)
	}
}

func TestPlanStatusServiceInitialSnapshotCarriesToolIdentity(t *testing.T) {
	tool := models.ToolIdentity{Name: models.ToolNameClaude, Model: "opus"}
	service := newTestPlanStatusService(newSteppingClock(planStart()), models.GitContext{}, tool)

	snapshot := service.Snapshot()
	if snapshot.Tool != tool {
		t.Errorf("tool = %+v, want %+v", snapshot.Tool, tool)
	}
}

func TestPlanStatusServiceStepsAreOrderedAndTimestamped(t *testing.T) {
	clock := newSteppingClock(planStart())
	service := newTestPlanStatusService(clock, models.GitContext{Remote: "no remote", Branch: "master"}, models.ToolIdentity{})

	service.AddStep("writing planning goal")
	clock.advance(time.Minute)
	service.AddStep("planning project")

	steps := service.Snapshot().Steps
	if len(steps) != 2 {
		t.Fatalf("steps = %+v, want 2 entries", steps)
	}
	if steps[0].Message != "writing planning goal" || steps[1].Message != "planning project" {
		t.Errorf("step order wrong: %+v", steps)
	}
	if !steps[0].At.Equal(planStart()) || !steps[1].At.Equal(planStart().Add(time.Minute)) {
		t.Errorf("timestamps wrong: %+v", steps)
	}
}

func TestPlanStatusServiceLateSubscriberReceivesCurrentState(t *testing.T) {
	service := newTestPlanStatusService(newSteppingClock(planStart()), models.GitContext{}, models.ToolIdentity{})
	service.SetGoal("build a todo CLI")
	service.AddStep("planning project")

	snapshots, cancel := service.Subscribe()
	defer cancel()

	first := <-snapshots
	if first.Goal != "build a todo CLI" {
		t.Errorf("late subscriber goal = %q, want the current goal", first.Goal)
	}
	if len(first.Steps) != 1 {
		t.Errorf("late subscriber steps = %+v, want the step so far", first.Steps)
	}
}

func TestPlanStatusServiceBroadcastsUpdatesToSubscribers(t *testing.T) {
	service := newTestPlanStatusService(newSteppingClock(planStart()), models.GitContext{}, models.ToolIdentity{})
	snapshots, cancel := service.Subscribe()
	defer cancel()
	<-snapshots // drain the primed snapshot

	service.SetPlan("# Plan")

	updated := <-snapshots
	if updated.Plan != "# Plan" {
		t.Errorf("broadcast plan = %q, want %q", updated.Plan, "# Plan")
	}
}

func TestPlanStatusServiceBroadcastsTests(t *testing.T) {
	service := newTestPlanStatusService(newSteppingClock(planStart()), models.GitContext{}, models.ToolIdentity{})
	snapshots, cancel := service.Subscribe()
	defer cancel()
	<-snapshots // drain the primed snapshot

	service.SetTests("### Test 1: journey")

	updated := <-snapshots
	if updated.Tests != "### Test 1: journey" {
		t.Errorf("broadcast tests = %q, want %q", updated.Tests, "### Test 1: journey")
	}
}

func TestPlanStatusServiceBroadcastsAssumptions(t *testing.T) {
	service := newTestPlanStatusService(newSteppingClock(planStart()), models.GitContext{}, models.ToolIdentity{})
	snapshots, cancel := service.Subscribe()
	defer cancel()
	<-snapshots // drain the primed snapshot

	service.SetAssumptions("- SQLite is the storage engine")

	updated := <-snapshots
	if updated.Assumptions != "- SQLite is the storage engine" {
		t.Errorf("broadcast assumptions = %q, want %q", updated.Assumptions, "- SQLite is the storage engine")
	}
}

func TestPlanStatusServiceBroadcastsDemo(t *testing.T) {
	service := newTestPlanStatusService(newSteppingClock(planStart()), models.GitContext{}, models.ToolIdentity{})
	snapshots, cancel := service.Subscribe()
	defer cancel()
	<-snapshots

	service.SetDemo("<button>Try it</button>")

	updated := <-snapshots
	if updated.Demo != "<button>Try it</button>" {
		t.Errorf("broadcast demo = %q, want the generated HTML", updated.Demo)
	}
}

func TestPlanStatusServiceBroadcastsTaskSteps(t *testing.T) {
	service := newTestPlanStatusService(newSteppingClock(planStart()), models.GitContext{}, models.ToolIdentity{})
	snapshots, cancel := service.Subscribe()
	defer cancel()
	<-snapshots // drain the primed snapshot

	steps := []models.TaskStep{
		{Text: "scaffold the CLI", DoneWhen: "`go build` passes.", Completed: true},
		{Text: "add the todo store"},
	}
	service.SetTaskSteps(steps)

	updated := <-snapshots
	if len(updated.TaskSteps) != 2 {
		t.Fatalf("task steps = %+v, want 2 entries", updated.TaskSteps)
	}
	for i, want := range steps {
		if updated.TaskSteps[i] != want {
			t.Errorf("task steps[%d] = %+v, want %+v", i, updated.TaskSteps[i], want)
		}
	}
}

func TestPlanStatusServiceFinishRecordsTimingAndPhase(t *testing.T) {
	clock := newSteppingClock(planStart())
	service := newTestPlanStatusService(clock, models.GitContext{}, models.ToolIdentity{})
	service.Start()
	clock.advance(5 * time.Minute)
	service.Finish(true)

	snapshot := service.Snapshot()
	if snapshot.Phase != models.PlanPhaseSucceeded {
		t.Errorf("phase = %q, want succeeded", snapshot.Phase)
	}
	if !snapshot.StartedAt.Equal(planStart()) {
		t.Errorf("startedAt = %v, want %v", snapshot.StartedAt, planStart())
	}
	if !snapshot.EndedAt.Equal(planStart().Add(5 * time.Minute)) {
		t.Errorf("endedAt = %v, want start+5m", snapshot.EndedAt)
	}
	if got := snapshot.Duration(clock.Now()); got != 5*time.Minute {
		t.Errorf("duration = %v, want 5m", got)
	}
}

func TestPlanStatusServiceFinishFailureMarksFailedPhase(t *testing.T) {
	service := newTestPlanStatusService(newSteppingClock(planStart()), models.GitContext{}, models.ToolIdentity{})
	service.Start()
	service.Finish(false)

	if phase := service.Snapshot().Phase; phase != models.PlanPhaseFailed {
		t.Errorf("phase = %q, want failed", phase)
	}
}

func TestPlanStatusServiceLogEntriesKeepHeadersWhileOutputIsFetched(t *testing.T) {
	clock := newSteppingClock(planStart())
	service := newTestPlanStatusService(clock, models.GitContext{}, models.ToolIdentity{})

	service.BeginLogEntry("planning project")
	service.AppendLogOutput("first line\n")
	service.AppendLogOutput("second line\n")
	clock.advance(time.Minute)
	service.BeginLogEntry("assessing plan")
	service.AppendLogOutput("findings written\n")

	log := service.Snapshot().Log
	if len(log) != 2 {
		t.Fatalf("log = %+v, want 2 entries", log)
	}
	first := models.LogEntry{At: planStart(), Message: "planning project"}
	second := models.LogEntry{At: planStart().Add(time.Minute), Message: "assessing plan"}
	if log[0] != first {
		t.Errorf("log[0] = %+v, want %+v", log[0], first)
	}
	if log[1] != second {
		t.Errorf("log[1] = %+v, want %+v", log[1], second)
	}
	batch := service.LogsSince(0, 10)
	if len(batch.Lines) != 3 {
		t.Fatalf("fetched lines = %+v, want three output lines", batch.Lines)
	}
	if batch.Lines[0].Entry != 0 || batch.Lines[1].Entry != 0 || batch.Lines[2].Entry != 1 {
		t.Errorf("fetched entry grouping = %+v, want lines grouped under both headers", batch.Lines)
	}
}

func TestPlanStatusServiceLogOutputWithoutEntryIsDropped(t *testing.T) {
	service := newTestPlanStatusService(newSteppingClock(planStart()), models.GitContext{}, models.ToolIdentity{})

	service.AppendLogOutput("stray output\n")

	if log := service.Snapshot().Log; len(log) != 0 {
		t.Errorf("log = %+v, want empty when no entry is open", log)
	}
}

func TestPlanStatusServicePublishesAndAnswersBrowserPrompt(t *testing.T) {
	service := newTestPlanStatusService(newSteppingClock(planStart()), models.GitContext{}, models.ToolIdentity{})
	answers := make(chan string, 1)
	go func() {
		answer, _ := service.Ask(context.Background(), models.ConfirmPrompt("Confirm assumptions", "Review these assumptions", true))
		answers <- answer
	}()
	updates, cancel := service.Subscribe()
	defer cancel()
	var snapshot models.PlanSessionStatus
	for snapshot.PendingPrompt == nil {
		snapshot = <-updates
	}

	prompt := snapshot.PendingPrompt
	if prompt.Title != "Confirm assumptions" || prompt.Body != "Review these assumptions" || !prompt.AllowEmpty {
		t.Fatalf("pending prompt = %+v, want complete confirmation prompt", prompt)
	}
	if got := service.SubmitPromptResponse(models.PromptResponse{ID: prompt.ID, Answer: " corrected "}); got != models.PromptSubmissionAccepted {
		t.Fatalf("submission = %q, want accepted", got)
	}
	if answer := <-answers; answer != "corrected" {
		t.Fatalf("answer = %q, want trimmed browser answer", answer)
	}
}

func pageAnnotation(comment string) models.Annotation {
	return models.Annotation{
		At:      planStart(),
		Section: models.AnnotationSectionPlan,
		Target:  "Step 1",
		Comment: comment,
	}
}

func TestPlanStatusServiceQueuesAnnotationsInOrder(t *testing.T) {
	service := newTestPlanStatusService(newSteppingClock(planStart()), models.GitContext{}, models.ToolIdentity{})

	service.SubmitAnnotation(pageAnnotation("first"))
	service.SubmitAnnotation(pageAnnotation("second"))

	pending := service.Snapshot().PendingAnnotations
	if len(pending) != 2 || pending[0].Comment != "first" || pending[1].Comment != "second" {
		t.Fatalf("pending = %+v, want first then second", pending)
	}

	taken, ok := service.TakeAnnotation()
	if !ok || taken.Comment != "first" {
		t.Fatalf("take = %+v ok=%v, want first", taken, ok)
	}
	if remaining := service.Snapshot().PendingAnnotations; len(remaining) != 1 || remaining[0].Comment != "second" {
		t.Errorf("remaining = %+v, want only second", remaining)
	}
}

func TestPlanStatusServiceTakeAnnotationOnEmptyQueueReportsNone(t *testing.T) {
	service := newTestPlanStatusService(newSteppingClock(planStart()), models.GitContext{}, models.ToolIdentity{})
	if _, ok := service.TakeAnnotation(); ok {
		t.Error("take on empty queue reported an annotation")
	}
}

func TestPlanStatusServiceSubmitSignalsOncePerBurst(t *testing.T) {
	service := newTestPlanStatusService(newSteppingClock(planStart()), models.GitContext{}, models.ToolIdentity{})

	service.SubmitAnnotation(pageAnnotation("first"))
	service.SubmitAnnotation(pageAnnotation("second"))

	select {
	case <-service.AnnotationSignal():
	default:
		t.Fatal("signal channel empty after submissions")
	}
	select {
	case <-service.AnnotationSignal():
		t.Fatal("signal fired twice for one burst; drain loops would spin")
	default:
	}
}

// implementReadyService returns a service whose session succeeded with the
// Implement button offered, the state a plan-only interactive run holds in.
func implementReadyService(clock *steppingClock) *services.PlanStatusService {
	service := newTestPlanStatusService(clock, models.GitContext{}, models.ToolIdentity{})
	service.Start()
	service.Finish(true)
	service.OfferImplement()
	return service
}

func TestPlanStatusServiceOfferImplementIsVisibleInSnapshot(t *testing.T) {
	service := newTestPlanStatusService(newSteppingClock(planStart()), models.GitContext{}, models.ToolIdentity{})
	if service.Snapshot().ImplementOffered {
		t.Fatal("implementOffered = true before the offer")
	}
	service.OfferImplement()
	if !service.Snapshot().ImplementOffered {
		t.Error("implementOffered = false after the offer")
	}
}

func TestPlanStatusServiceImplementRequestSignalsOnce(t *testing.T) {
	service := implementReadyService(newSteppingClock(planStart()))

	service.RequestImplement()
	service.RequestImplement() // double click

	if phase := service.Snapshot().ExecPhase; phase != models.ExecPhaseRequested {
		t.Fatalf("execPhase = %q, want requested", phase)
	}
	select {
	case <-service.ImplementSignal():
	default:
		t.Fatal("implement signal empty after a request")
	}
	select {
	case <-service.ImplementSignal():
		t.Fatal("implement signal fired twice; two execute runs would start")
	default:
	}
}

func TestPlanStatusServiceImplementRequestIgnoredUntilOfferedAndSucceeded(t *testing.T) {
	unoffered := newTestPlanStatusService(newSteppingClock(planStart()), models.GitContext{}, models.ToolIdentity{})
	unoffered.Start()
	unoffered.Finish(true)
	unoffered.RequestImplement()
	if phase := unoffered.Snapshot().ExecPhase; phase != "" {
		t.Errorf("execPhase without an offer = %q, want empty", phase)
	}

	failed := newTestPlanStatusService(newSteppingClock(planStart()), models.GitContext{}, models.ToolIdentity{})
	failed.OfferImplement()
	failed.Start()
	failed.Finish(false)
	failed.RequestImplement()
	if phase := failed.Snapshot().ExecPhase; phase != "" {
		t.Errorf("execPhase after failed planning = %q, want empty", phase)
	}
	select {
	case <-failed.ImplementSignal():
		t.Error("implement signal fired for an ignored request")
	default:
	}
}

func TestPlanStatusServiceExecutionLifecycleRecordsPhaseAndTiming(t *testing.T) {
	clock := newSteppingClock(planStart())
	service := implementReadyService(clock)
	service.RequestImplement()

	clock.advance(time.Minute)
	service.StartExecution()
	clock.advance(10 * time.Minute)
	service.FinishExecution(true)

	snapshot := service.Snapshot()
	if snapshot.ExecPhase != models.ExecPhaseSucceeded {
		t.Errorf("execPhase = %q, want succeeded", snapshot.ExecPhase)
	}
	if !snapshot.ExecStartedAt.Equal(planStart().Add(time.Minute)) {
		t.Errorf("execStartedAt = %v, want start+1m", snapshot.ExecStartedAt)
	}
	if !snapshot.ExecEndedAt.Equal(planStart().Add(11 * time.Minute)) {
		t.Errorf("execEndedAt = %v, want start+11m", snapshot.ExecEndedAt)
	}
}

func TestPlanStatusServiceExecutionFailureMarksFailedPhase(t *testing.T) {
	service := implementReadyService(newSteppingClock(planStart()))
	service.StartExecution()
	service.FinishExecution(false)

	if phase := service.Snapshot().ExecPhase; phase != models.ExecPhaseFailed {
		t.Errorf("execPhase = %q, want failed", phase)
	}
}

func TestPlanStatusServicePublishesExecStopReasonAndAdvice(t *testing.T) {
	service := implementReadyService(newSteppingClock(planStart()))
	service.StartExecution()
	service.SetExecStopReason("no step checked in 3 iterations", "read FIXES.md, then click Implement")
	service.FinishExecution(false)

	snapshot := service.Snapshot()
	if snapshot.ExecStopReason != "no step checked in 3 iterations" {
		t.Errorf("execStopReason = %q, want the stall reason", snapshot.ExecStopReason)
	}
	if snapshot.ExecAdvice != "read FIXES.md, then click Implement" {
		t.Errorf("execAdvice = %q, want the remediation advice", snapshot.ExecAdvice)
	}
}

func TestStartExecutionClearsPriorStopReasonAndAdvice(t *testing.T) {
	service := implementReadyService(newSteppingClock(planStart()))
	service.StartExecution()
	service.SetExecStopReason("stalled", "fix STEPS.md")
	service.FinishExecution(false)

	service.StartExecution()

	snapshot := service.Snapshot()
	if snapshot.ExecStopReason != "" || snapshot.ExecAdvice != "" {
		t.Errorf("retry kept stale stop reason %q / advice %q, want both cleared",
			snapshot.ExecStopReason, snapshot.ExecAdvice)
	}
}

func TestUserCanRequestImplementationAgainAfterFailedExecution(t *testing.T) {
	service := implementReadyService(newSteppingClock(planStart()))
	service.StartExecution()
	service.FinishExecution(false)

	service.RequestImplement()

	if phase := service.Snapshot().ExecPhase; phase != models.ExecPhaseRequested {
		t.Fatalf("execPhase = %q, want requested", phase)
	}
	select {
	case <-service.ImplementSignal():
	default:
		t.Fatal("implement signal empty after retry request")
	}
}

func TestUserCannotRequestImplementationAgainAfterSuccessfulExecution(t *testing.T) {
	service := implementReadyService(newSteppingClock(planStart()))
	service.StartExecution()
	service.FinishExecution(true)

	service.RequestImplement()

	if phase := service.Snapshot().ExecPhase; phase != models.ExecPhaseSucceeded {
		t.Fatalf("execPhase = %q, want succeeded", phase)
	}
	select {
	case <-service.ImplementSignal():
		t.Fatal("implement signal fired after successful execution")
	default:
	}
}

func TestRetryStartsAFreshTimingWindowAndRetainsExecutionHistory(t *testing.T) {
	clock := newSteppingClock(planStart())
	service := implementReadyService(clock)
	service.StartExecution()
	service.BeginExecLogEntry("first attempt")
	clock.advance(time.Minute)
	service.FinishExecution(false)
	clock.advance(time.Minute)

	service.StartExecution()

	snapshot := service.Snapshot()
	if !snapshot.ExecStartedAt.Equal(planStart().Add(2 * time.Minute)) {
		t.Errorf("execStartedAt = %v, want latest clock", snapshot.ExecStartedAt)
	}
	if !snapshot.ExecEndedAt.IsZero() {
		t.Errorf("execEndedAt = %v, want zero during retry", snapshot.ExecEndedAt)
	}
	if len(snapshot.ExecLog) != 1 || snapshot.ExecLog[0].State != models.EntryStateError {
		t.Errorf("execLog = %+v, want retained failed entry", snapshot.ExecLog)
	}
}

func TestRetryClearsPublishedExplanationAndQuizAndAllowsFreshExplainRequest(t *testing.T) {
	clock := newSteppingClock(planStart())
	service := implementReadyService(clock)

	service.StartExecution()
	clock.advance(time.Minute)
	service.FinishExecution(false)

	service.RequestExplain()
	if phase := service.Snapshot().ExplainPhase; phase != models.ExplainPhaseRunning {
		t.Fatalf("explainPhase after first request = %q, want running", phase)
	}
	select {
	case <-service.ExplainSignal():
	default:
		t.Fatal("explain signal empty after first request")
	}
	service.StartExplanation()
	service.SetExplanation("Only CSV headers existed after the first attempt.")
	service.FinishExplanation(true)
	questions := []models.QuizQuestion{{
		Question:      "What existed after the first attempt?",
		Choices:       []string{"CSV headers", "A parser", "A CLI", "Tests"},
		CorrectIndex:  0,
		Rationale:     "The explanation says only CSV headers existed.",
		SourceSection: "CSV headers",
	}}
	service.StartQuiz()
	service.SetQuiz(questions)
	service.FinishQuiz(true)

	if snapshot := service.Snapshot(); snapshot.ExplainPhase != models.ExplainPhaseSucceeded ||
		snapshot.QuizPhase != models.QuizPhaseSucceeded || len(snapshot.Quiz) != 1 {
		t.Fatalf("first attempt's published state = explain %q quiz %q content %+v, want explanation and quiz published",
			snapshot.ExplainPhase, snapshot.QuizPhase, snapshot.Quiz)
	}

	service.RequestImplement()
	service.StartExecution()
	clock.advance(time.Minute)
	service.FinishExecution(false)

	snapshot := service.Snapshot()
	if snapshot.ExecPhase != models.ExecPhaseFailed {
		t.Fatalf("execPhase = %q, want failed after the second attempt", snapshot.ExecPhase)
	}
	if snapshot.Explanation != "" || snapshot.ExplainPhase != "" {
		t.Errorf("retry kept stale explanation %q / phase %q, want both cleared",
			snapshot.Explanation, snapshot.ExplainPhase)
	}
	if len(snapshot.Quiz) != 0 || snapshot.QuizPhase != "" {
		t.Errorf("retry kept stale quiz %+v / phase %q, want both cleared",
			snapshot.Quiz, snapshot.QuizPhase)
	}

	service.RequestExplain()
	if phase := service.Snapshot().ExplainPhase; phase != models.ExplainPhaseRunning {
		t.Fatalf("explainPhase after fresh request = %q, want running", phase)
	}
	select {
	case <-service.ExplainSignal():
	default:
		t.Fatal("explain signal empty after a fresh request following the failed retry")
	}
}

func TestPlanStatusServiceStreamsAutomaticExecutionWithoutImplementOffer(t *testing.T) {
	service := newTestPlanStatusService(newSteppingClock(planStart()), models.GitContext{}, models.ToolIdentity{})
	service.Start()
	service.Finish(true)

	service.StartExecution()
	service.FinishExecution(true)

	snapshot := service.Snapshot()
	if snapshot.ExecPhase != models.ExecPhaseSucceeded {
		t.Errorf("execPhase = %q, want succeeded", snapshot.ExecPhase)
	}
	if snapshot.ImplementOffered {
		t.Error("implementOffered = true during automatic execution")
	}
}

func TestPlanStatusServiceIgnoresImplementRequestAfterExecutionStarts(t *testing.T) {
	service := implementReadyService(newSteppingClock(planStart()))
	service.StartExecution()

	service.RequestImplement()

	if phase := service.Snapshot().ExecPhase; phase != models.ExecPhaseRunning {
		t.Errorf("execPhase = %q, want running", phase)
	}
	select {
	case <-service.ImplementSignal():
		t.Error("implement signal fired after execution started")
	default:
	}
}

func TestPlanStatusServicePublishesExplanationLifecycle(t *testing.T) {
	service := newTestPlanStatusService(newSteppingClock(planStart()), models.GitContext{}, models.ToolIdentity{})
	snapshots, cancel := service.Subscribe()
	defer cancel()
	<-snapshots

	service.StartExplanation()
	service.SetExplanation("The change keeps execution visible.\n\n```diff\n+new behavior\n```")
	service.FinishExplanation(true)

	running := <-snapshots
	published := <-snapshots
	finished := <-snapshots
	if running.ExplainPhase != models.ExplainPhaseRunning {
		t.Errorf("running phase = %q, want running", running.ExplainPhase)
	}
	if published.Explanation != "The change keeps execution visible.\n\n```diff\n+new behavior\n```" {
		t.Errorf("published explanation = %q", published.Explanation)
	}
	if finished.ExplainPhase != models.ExplainPhaseSucceeded {
		t.Errorf("finished phase = %q, want succeeded", finished.ExplainPhase)
	}
}

func TestPlanStatusServiceReportsExplanationFailure(t *testing.T) {
	service := newTestPlanStatusService(newSteppingClock(planStart()), models.GitContext{}, models.ToolIdentity{})
	service.StartExplanation()
	service.FinishExplanation(false)

	snapshot := service.Snapshot()
	if snapshot.ExplainPhase != models.ExplainPhaseFailed {
		t.Errorf("explainPhase = %q, want failed", snapshot.ExplainPhase)
	}
	if snapshot.Explanation != "" {
		t.Errorf("explanation = %q, want empty", snapshot.Explanation)
	}
}

func TestPlanStatusServicePublishesQuizLifecycle(t *testing.T) {
	service := newTestPlanStatusService(newSteppingClock(planStart()), models.GitContext{}, models.ToolIdentity{})
	snapshots, cancel := service.Subscribe()
	defer cancel()
	<-snapshots
	questions := []models.QuizQuestion{{
		Question: "What changed?", Choices: []string{"A", "B", "C", "D"},
		CorrectIndex: 2, Rationale: "C describes the diff.", SourceSection: "Status reporting",
	}}

	service.StartQuiz()
	service.SetQuiz(questions)
	service.FinishQuiz(true)

	if running := <-snapshots; running.QuizPhase != models.QuizPhaseRunning {
		t.Errorf("running phase = %q, want running", running.QuizPhase)
	}
	if published := <-snapshots; len(published.Quiz) != 1 || published.Quiz[0].Question != "What changed?" {
		t.Errorf("published quiz = %+v", published.Quiz)
	}
	if finished := <-snapshots; finished.QuizPhase != models.QuizPhaseSucceeded {
		t.Errorf("finished phase = %q, want succeeded", finished.QuizPhase)
	}
}

func TestPlanStatusServiceReportsQuizFailure(t *testing.T) {
	service := newTestPlanStatusService(newSteppingClock(planStart()), models.GitContext{}, models.ToolIdentity{})
	service.StartQuiz()
	service.FinishQuiz(false)

	snapshot := service.Snapshot()
	if snapshot.QuizPhase != models.QuizPhaseFailed {
		t.Errorf("quizPhase = %q, want failed", snapshot.QuizPhase)
	}
	if snapshot.Quiz != nil {
		t.Errorf("quiz = %+v, want empty", snapshot.Quiz)
	}
}

func TestPlanStatusServiceQuizJSONUsesPublicFieldNames(t *testing.T) {
	service := newTestPlanStatusService(newSteppingClock(planStart()), models.GitContext{}, models.ToolIdentity{})
	service.SetQuiz([]models.QuizQuestion{{
		Question: "What changed?", Choices: []string{"A", "B", "C", "D"},
		CorrectIndex: 2, Rationale: "C describes the diff.", SourceSection: "Status reporting",
	}})
	service.FinishQuiz(true)

	encoded, err := json.Marshal(service.Snapshot())
	if err != nil {
		t.Fatalf("marshal status: %v", err)
	}
	statusJSON := string(encoded)
	for _, field := range []string{`"quiz":[`, `"quizPhase":"succeeded"`, `"correctIndex":2`, `"sourceSection":"Status reporting"`} {
		if !strings.Contains(statusJSON, field) {
			t.Errorf("status JSON %s missing %s", statusJSON, field)
		}
	}
}

func TestPlanStatusServiceFetchesExecOutputSeparatelyFromPlanOutput(t *testing.T) {
	clock := newSteppingClock(planStart())
	service := newTestPlanStatusService(clock, models.GitContext{}, models.ToolIdentity{})
	service.BeginLogEntry("planning project")
	service.AppendLogOutput("plan output\n")

	service.BeginExecLogEntry("executing step 1: add the widget")
	service.AppendExecLogOutput("widget built\n")
	service.AppendExecLogOutput("tests pass\n")

	snapshot := service.Snapshot()
	want := models.LogEntry{
		At:      planStart(),
		Message: "executing step 1: add the widget",
		State:   models.EntryStateRunning,
	}
	if len(snapshot.ExecLog) != 1 || snapshot.ExecLog[0] != want {
		t.Errorf("execLog = %+v, want exactly %+v", snapshot.ExecLog, want)
	}
	if len(snapshot.Log) != 1 || snapshot.Log[0].Body != "" {
		t.Errorf("plan log = %+v, want a body-free planning header", snapshot.Log)
	}
	batch := service.LogsSince(0, 10)
	if len(batch.Lines) != 3 {
		t.Fatalf("fetched lines = %+v, want plan output and two exec lines", batch.Lines)
	}
	if batch.Lines[0].Stream != models.LogStreamPlan ||
		batch.Lines[1].Stream != models.LogStreamExec ||
		batch.Lines[2].Stream != models.LogStreamExec {
		t.Errorf("fetched streams = %+v, want planning then execution output", batch.Lines)
	}
}

func TestPlanStatusServiceExecOutputWithoutEntryIsDropped(t *testing.T) {
	service := newTestPlanStatusService(newSteppingClock(planStart()), models.GitContext{}, models.ToolIdentity{})
	service.AppendExecLogOutput("stray output\n")
	if log := service.Snapshot().ExecLog; len(log) != 0 {
		t.Errorf("execLog = %+v, want empty when no entry is open", log)
	}
}

func TestPlanStatusServiceBroadcastsAnnotationQueueChanges(t *testing.T) {
	service := newTestPlanStatusService(newSteppingClock(planStart()), models.GitContext{}, models.ToolIdentity{})
	updates, cancel := service.Subscribe()
	defer cancel()
	<-updates // initial snapshot

	service.SubmitAnnotation(pageAnnotation("first"))
	snapshot := <-updates
	if len(snapshot.PendingAnnotations) != 1 {
		t.Fatalf("broadcast pending = %+v, want 1 entry", snapshot.PendingAnnotations)
	}

	service.TakeAnnotation()
	snapshot = <-updates
	if len(snapshot.PendingAnnotations) != 0 {
		t.Errorf("broadcast pending after take = %+v, want empty", snapshot.PendingAnnotations)
	}
}
