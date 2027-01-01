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

const staleExplanation = "An earlier run's explanation.\n\n## Widget behavior\n\nThis text came from a previous run.\n\n```diff\n--- a/widget.go\n+++ b/widget.go\n+old\n```"

const freshExplanation = "This run's explanation.\n\n## Widget behavior\n\nThis text was produced by the current run.\n\n```diff\n--- a/widget.go\n+++ b/widget.go\n+fresh\n```"

func completedRunFileStore() *fakeFileStore {
	fs := plannedFileStore("- [x] 1. Add the widget.\n  Done when: widget tests pass.\n")
	fs.Write("STOP.md", "audit: plan satisfied")
	return fs
}

func TestOnDemandExplanationDoesNotPublishStaleArtifactsAfterEmptySuccess(t *testing.T) {
	fs := newFakeFileStore()
	fs.Write("EXPLANATION.md", staleExplanation)
	fs.Write("QUIZ.json", validQuizJSON)
	reporter := &fakeExecReporter{}
	runner := &fakeRunner{} // exits successfully but writes nothing
	explainer := services.NewExplanationService(
		runner, fs, &fakeClock{now: time.Now()}, &fakeLogSink{},
		io.Discard, reporter, models.DroidTool{}, execConfig(),
	)

	if explainer.Run(context.Background()) {
		t.Fatal("Run reported success although the invocation wrote no fresh explanation")
	}
	if runner.calls != 1 {
		t.Fatalf("tool calls = %d, want only the failed explanation invocation", runner.calls)
	}
	if reporter.explanation != "" {
		t.Errorf("published explanation = %q, want none from the earlier run", reporter.explanation)
	}
	if reporter.quiz != nil {
		t.Errorf("published quiz = %+v, want none from the earlier run", reporter.quiz)
	}
	if got := reporter.events[len(reporter.events)-1]; got != "finish-explanation: failed" {
		t.Errorf("last event = %q, want finish-explanation: failed", got)
	}
	if events := strings.Join(reporter.events, "\n"); strings.Contains(events, "quiz") {
		t.Errorf("events = %q, want no quiz after the explanation produced no artifact", reporter.events)
	}
}

func TestOnDemandQuizDoesNotPublishStaleQuizAfterEmptySuccess(t *testing.T) {
	fs := newFakeFileStore()
	fs.Write("QUIZ.json", validQuizJSON)
	reporter := &fakeExecReporter{}
	runner := &fakeRunner{script: func(call int, _ io.Writer) error {
		if call == 1 {
			fs.Write("EXPLANATION.md", freshExplanation)
		}
		return nil // the quiz invocation exits successfully but writes nothing
	}}
	explainer := services.NewExplanationService(
		runner, fs, &fakeClock{now: time.Now()}, &fakeLogSink{},
		io.Discard, reporter, models.DroidTool{}, execConfig(),
	)

	if !explainer.Run(context.Background()) {
		t.Fatal("Run reported failure although it wrote a fresh explanation")
	}
	if runner.calls != 2 {
		t.Fatalf("tool calls = %d, want explanation plus one quiz invocation", runner.calls)
	}
	if reporter.explanation != freshExplanation {
		t.Errorf("published explanation = %q, want the fresh explanation", reporter.explanation)
	}
	if reporter.quiz != nil {
		t.Errorf("published quiz = %+v, want none from the earlier run", reporter.quiz)
	}
	if got := reporter.events[len(reporter.events)-1]; got != "finish-quiz: failed" {
		t.Errorf("last event = %q, want finish-quiz: failed", got)
	}
}

func TestAutomaticExplanationDoesNotPublishStaleArtifactsAfterEmptySuccess(t *testing.T) {
	fs := completedRunFileStore()
	fs.Write("EXPLANATION.md", staleExplanation)
	fs.Write("QUIZ.json", validQuizJSON)
	reporter := &fakeExecReporter{}
	runner := &fakeRunner{} // exits successfully but writes nothing
	orchestrator := services.NewOrchestrator(
		runner, fs, &fakeClock{now: time.Now()}, &fakeLogSink{}, io.Discard, execConfig(),
	).WithStatusReporter(reporter)

	if outcome := orchestrator.Run(context.Background()); outcome != models.OutcomeStopped {
		t.Fatalf("outcome = %v, want successful execution", outcome)
	}
	if runner.calls != 1 {
		t.Fatalf("tool calls = %d, want only the failed explanation invocation", runner.calls)
	}
	if reporter.explanation != "" {
		t.Errorf("published explanation = %q, want none from the earlier run", reporter.explanation)
	}
	if reporter.quiz != nil {
		t.Errorf("published quiz = %+v, want none from the earlier run", reporter.quiz)
	}
	if got := reporter.events[len(reporter.events)-1]; got != "finish-explanation: failed" {
		t.Errorf("last event = %q, want finish-explanation: failed", got)
	}
	if events := strings.Join(reporter.events, "\n"); strings.Contains(events, "quiz") {
		t.Errorf("events = %q, want no quiz after the explanation produced no artifact", reporter.events)
	}
}

func TestAutomaticQuizDoesNotPublishStaleQuizAfterEmptySuccess(t *testing.T) {
	fs := completedRunFileStore()
	fs.Write("QUIZ.json", validQuizJSON)
	reporter := &fakeExecReporter{}
	runner := &fakeRunner{script: func(call int, _ io.Writer) error {
		if call == 1 {
			fs.Write("EXPLANATION.md", freshExplanation)
		}
		return nil // the quiz invocation exits successfully but writes nothing
	}}
	orchestrator := services.NewOrchestrator(
		runner, fs, &fakeClock{now: time.Now()}, &fakeLogSink{}, io.Discard, execConfig(),
	).WithStatusReporter(reporter)

	if outcome := orchestrator.Run(context.Background()); outcome != models.OutcomeStopped {
		t.Fatalf("outcome = %v, want successful execution", outcome)
	}
	if runner.calls != 2 {
		t.Fatalf("tool calls = %d, want explanation plus one quiz invocation", runner.calls)
	}
	if reporter.explanation != freshExplanation {
		t.Errorf("published explanation = %q, want the fresh explanation", reporter.explanation)
	}
	if reporter.quiz != nil {
		t.Errorf("published quiz = %+v, want none from the earlier run", reporter.quiz)
	}
	if got := reporter.events[len(reporter.events)-1]; got != "finish-quiz: failed" {
		t.Errorf("last event = %q, want finish-quiz: failed", got)
	}
}
