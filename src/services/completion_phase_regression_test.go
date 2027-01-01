package services_test

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"determined/src/models"
	"determined/src/services"
)

const issue99SecurityPlan = "## Size\n\n**Size:** small\n\n## Review profile\n\n" +
	"**Task type:** feature\n**Risk tags:** secrets\n**Reviews required:** security\n"

const issue99CheckedStep = "- [x] Store token.\n  Purpose: Persist the token.\n  Done when: token survives reload.\n"

func issue99Orchestrator(t *testing.T, maxFailures int, script func(call int, out io.Writer) error) (*fakeRunner, *fakeFileStore, *services.Orchestrator) {
	t.Helper()
	fs := plannedFileStore(issue99CheckedStep)
	fs.Write("GOAL.md", "Store the token in localStorage.")
	fs.Write("PLAN.md", issue99SecurityPlan)
	runner := &fakeRunner{script: script}
	cfg := config(0)
	cfg.SpecializedReviews = true
	cfg.MaxConsecutiveFailures = maxFailures
	o := services.NewOrchestrator(runner, fs, &fakeClock{now: time.Now()}, &fakeLogSink{}, io.Discard, cfg)
	return runner, fs, o
}

func TestRetryableSpecialistFailureBlocksDocsAndRetriesBeforeCompletion(t *testing.T) {
	runner, fs, o := issue99Orchestrator(t, 3, func(call int, out io.Writer) error {
		switch call {
		case 1: // whole-plan audit approves
			io.WriteString(out, "VERDICT: SATISFIED\n")
		case 2: // required security review fails process
			return errors.New("review tool unavailable")
		case 3: // retried security review succeeds explicitly
			io.WriteString(out, "NO FINDINGS\n")
		case 4: // documentation succeeds
		}
		return nil
	})

	outcome := o.Run(context.Background())

	if outcome != models.OutcomeStopped || outcome.ExitCode() != 0 {
		t.Fatalf("outcome = %v (exit %d)", outcome, outcome.ExitCode())
	}
	if runner.calls != 4 {
		t.Fatalf("calls = %d, want audit, failed security, retried security, docs", runner.calls)
	}
	if !strings.Contains(runner.prompt(2), "security specialist") ||
		!strings.Contains(runner.prompt(3), "security specialist") {
		t.Fatal("expected the failed security review to retry before later completion stages")
	}
	if !strings.Contains(runner.prompt(4), "Update the project's existing documentation") {
		t.Fatalf("call 4 should be documentation, got:\n%s", runner.prompt(4))
	}
	if !fs.Exists("STOP.md") {
		t.Fatal("expected STOP.md after the retried specialist succeeded")
	}
}

func TestMalformedSpecialistResponseIsNotTreatedAsNoFindings(t *testing.T) {
	runner, fs, o := issue99Orchestrator(t, 3, func(call int, out io.Writer) error {
		switch call {
		case 1:
			io.WriteString(out, "VERDICT: SATISFIED\n")
		case 2: // process succeeds but returns unrelated text
			io.WriteString(out, "Unable to review this code.\n")
		case 3: // retried security review returns explicit NO FINDINGS
			io.WriteString(out, "NO FINDINGS\n")
		case 4:
		}
		return nil
	})

	outcome := o.Run(context.Background())

	if outcome != models.OutcomeStopped || outcome.ExitCode() != 0 {
		t.Fatalf("outcome = %v (exit %d)", outcome, outcome.ExitCode())
	}
	if runner.calls != 4 {
		t.Fatalf("calls = %d, want audit, invalid security, retried security, docs", runner.calls)
	}
	if !strings.Contains(runner.prompt(2), "security specialist") ||
		!strings.Contains(runner.prompt(3), "security specialist") {
		t.Fatal("expected malformed output to block docs and retry the security review")
	}
	if strings.Contains(runner.prompt(3), "Update the project's existing documentation") {
		t.Fatal("documentation ran while the security review still had no valid result")
	}
	if !strings.Contains(runner.prompt(4), "Update the project's existing documentation") {
		t.Fatalf("call 4 should be documentation, got:\n%s", runner.prompt(4))
	}
	if !fs.Exists("STOP.md") {
		t.Fatal("expected STOP.md only after the retried review returned NO FINDINGS")
	}
}

func TestRepeatedInvalidSpecialistResponsesNeverCreateStopFile(t *testing.T) {
	runner, fs, o := issue99Orchestrator(t, 2, func(call int, out io.Writer) error {
		if call == 1 {
			io.WriteString(out, "VERDICT: SATISFIED\n")
			return nil
		}
		io.WriteString(out, "Unable to review this code.\n")
		return nil
	})

	outcome := o.Run(context.Background())

	if outcome != models.OutcomeDroidFailed || outcome.ExitCode() == 0 {
		t.Fatalf("expected invalid specialist responses to exhaust the failure cap, got %v (exit %d)",
			outcome, outcome.ExitCode())
	}
	if runner.calls != 3 {
		t.Fatalf("calls = %d, want audit plus two invalid security attempts", runner.calls)
	}
	if fs.Exists("STOP.md") {
		t.Fatal("expected no STOP.md when required specialist reviews never produced a valid result")
	}
	for call := 1; call <= runner.calls; call++ {
		if strings.Contains(runner.prompt(call), "Update the project's existing documentation") {
			t.Fatalf("documentation ran before a valid specialist result on call %d", call)
		}
	}
}
