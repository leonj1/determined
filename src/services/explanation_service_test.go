package services_test

import (
	"context"
	"io"
	"testing"
	"time"

	"determined/src/models"
	"determined/src/services"
)

// deadlineBlockingRunner stands in for a tool that blocks past the configured
// invocation deadline. When the context is never bounded it eventually
// finishes after fallback so the regression fails fast instead of hanging.
type deadlineBlockingRunner struct {
	calls     int
	blockCall int
	fallback  time.Duration
	onFinish  func(call int)
}

func (r *deadlineBlockingRunner) Run(ctx context.Context, _ models.Invocation, _ io.Writer) error {
	r.calls++
	if r.calls == r.blockCall {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(r.fallback):
		}
	}
	if r.onFinish != nil {
		r.onFinish(r.calls)
	}
	return nil
}

func TestOnDemandExplanationInvocationHonorsTimeout(t *testing.T) {
	fs := newFakeFileStore()
	cfg := config(0)
	cfg.ExplanationFile = "EXPLANATION.md"
	cfg.QuizFile = "QUIZ.json"
	cfg.MaxIterationDuration = 20 * time.Millisecond
	reporter := &fakeExecReporter{}
	runner := &deadlineBlockingRunner{
		blockCall: 1,
		fallback:  time.Second,
		onFinish: func(int) {
			fs.Write("EXPLANATION.md", "late explanation")
		},
	}
	explainer := services.NewExplanationService(
		runner, fs, &fakeClock{now: time.Now()}, &fakeLogSink{}, io.Discard, reporter, models.DroidTool{}, cfg,
	)

	produced := explainer.Run(context.Background())

	if produced {
		t.Fatal("timed-out explanation should not report success")
	}
	if runner.calls != 1 {
		t.Fatalf("runner calls = %d, want 1 with no quiz after a timed-out explanation", runner.calls)
	}
	if got := reporter.stateOf(0); got != models.EntryStateError {
		t.Fatalf("entry 0 state = %q, want %q for a timed-out explanation", got, models.EntryStateError)
	}
	if got := reporter.events[len(reporter.events)-1]; got != "finish-explanation: failed" {
		t.Fatalf("last event = %q, want finish-explanation: failed", got)
	}
	if fs.Exists("EXPLANATION.md") {
		t.Fatal("late artifact exists; the invocation was not killed at the configured deadline")
	}
}

func TestOnDemandQuizInvocationHonorsTimeout(t *testing.T) {
	fs := newFakeFileStore()
	cfg := config(0)
	cfg.ExplanationFile = "EXPLANATION.md"
	cfg.QuizFile = "QUIZ.json"
	cfg.MaxIterationDuration = 20 * time.Millisecond
	reporter := &fakeExecReporter{}
	runner := &deadlineBlockingRunner{
		blockCall: 2,
		fallback:  time.Second,
		onFinish: func(call int) {
			switch call {
			case 1:
				fs.Write("EXPLANATION.md", "The widget works.\n\n## Widget behavior\n\nThe widget is enabled.")
			case 2:
				fs.Write("QUIZ.json", validQuizJSON)
			}
		},
	}
	explainer := services.NewExplanationService(
		runner, fs, &fakeClock{now: time.Now()}, &fakeLogSink{}, io.Discard, reporter, models.DroidTool{}, cfg,
	)

	produced := explainer.Run(context.Background())

	if !produced {
		t.Fatal("the successful explanation should still be reported")
	}
	if runner.calls != 2 {
		t.Fatalf("runner calls = %d, want explanation plus one timed-out quiz invocation", runner.calls)
	}
	if got := reporter.stateOf(0); got != models.EntryStateOK {
		t.Fatalf("entry 0 state = %q, want %q for the successful explanation", got, models.EntryStateOK)
	}
	if got := reporter.stateOf(1); got != models.EntryStateError {
		t.Fatalf("entry 1 state = %q, want %q for a timed-out quiz", got, models.EntryStateError)
	}
	if got := reporter.events[len(reporter.events)-1]; got != "finish-quiz: failed" {
		t.Fatalf("last event = %q, want finish-quiz: failed", got)
	}
	if len(reporter.quiz) != 0 {
		t.Fatalf("quiz = %+v, want no questions after the quiz invocation timed out", reporter.quiz)
	}
	if fs.Exists("QUIZ.json") {
		t.Fatal("late quiz artifact exists; the invocation was not killed at the configured deadline")
	}
}
