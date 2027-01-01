package services_test

import (
	"context"
	"errors"
	"io"
	"reflect"
	"strings"
	"testing"
	"time"

	"determined/src/models"
	"determined/src/services"
)

// TestUserRequestedQuizRetryReusesSucceededExplanation covers the status page
// flow where the explanation succeeded and the quiz tool invocation failed:
// requesting again must run only the quiz against EXPLANATION.md.
func TestUserRequestedQuizRetryReusesSucceededExplanation(t *testing.T) {
	fs := newFakeFileStore()
	cfg := models.Config{ExplanationFile: "EXPLANATION.md", QuizFile: "QUIZ.json"}
	clock := &fakeClock{now: time.Date(2026, 7, 16, 10, 0, 0, 0, time.UTC)}
	status := services.NewPlanStatusService(clock, models.GitContext{}, models.ToolIdentity{}, services.NewCircularLogBuffer(10))
	status.StartExecution()
	status.FinishExecution(false)

	runner := &fakeRunner{script: func(call int, _ io.Writer) error {
		switch call {
		case 1: // explanation succeeds
			fs.Write("EXPLANATION.md", "The widget now works.\n\n## Widget behavior\n\nThe widget is enabled.")
		case 2: // quiz tool fails
			return errors.New("quiz tool exited 8")
		case 3: // retried quiz succeeds
			fs.Write("QUIZ.json", validQuizJSON)
		}
		return nil
	}}
	explainer := services.NewExplanationService(
		runner, fs, clock, &fakeLogSink{}, io.Discard, status, models.DroidTool{}, cfg,
	)

	// First request: explanation succeeds, quiz invocation fails.
	status.RequestExplain()
	if phase := status.Snapshot().ExplainPhase; phase != models.ExplainPhaseRunning {
		t.Fatalf("explainPhase after first request = %q, want running", phase)
	}
	<-status.ExplainSignal()
	if !explainer.Run(context.Background()) {
		t.Fatal("first explanation run reported no explanation")
	}
	if snapshot := status.Snapshot(); snapshot.ExplainPhase != models.ExplainPhaseSucceeded ||
		snapshot.QuizPhase != models.QuizPhaseFailed {
		t.Fatalf("status after failed quiz = %q/%q, want succeeded/failed",
			snapshot.ExplainPhase, snapshot.QuizPhase)
	}
	if runner.calls != 2 {
		t.Fatalf("tool calls after failed quiz = %d, want explanation and one quiz", runner.calls)
	}

	// Second request: only the quiz is retried from the existing explanation.
	status.RequestExplain()
	if snapshot := status.Snapshot(); snapshot.ExplainPhase != models.ExplainPhaseSucceeded ||
		snapshot.QuizPhase != models.QuizPhaseRunning {
		t.Fatalf("status after retry request = %q/%q, want succeeded/running",
			snapshot.ExplainPhase, snapshot.QuizPhase)
	}
	select {
	case <-status.ExplainSignal():
	default:
		t.Fatal("explain signal empty after retry request")
	}
	if !explainer.Run(context.Background()) {
		t.Fatal("quiz retry reported no existing explanation")
	}

	snapshot := status.Snapshot()
	if snapshot.ExplainPhase != models.ExplainPhaseSucceeded || snapshot.QuizPhase != models.QuizPhaseSucceeded {
		t.Fatalf("status after retry = %q/%q, want succeeded/succeeded",
			snapshot.ExplainPhase, snapshot.QuizPhase)
	}
	if !reflect.DeepEqual(snapshot.Quiz, validQuizQuestions) {
		t.Errorf("quiz = %+v, want %+v", snapshot.Quiz, validQuizQuestions)
	}
	if runner.calls != 3 {
		t.Fatalf("tool calls after retry = %d, want 3 (one explanation, two quiz attempts)", runner.calls)
	}
	if prompt := runner.prompt(1); !strings.Contains(prompt, "Write only EXPLANATION.md") {
		t.Errorf("first prompt = %q, want explanation", prompt)
	}
	for _, call := range []int{2, 3} {
		if prompt := runner.prompt(call); !strings.Contains(prompt, "Write only QUIZ.json") {
			t.Errorf("prompt %d = %q, want quiz", call, prompt)
		}
	}
}
