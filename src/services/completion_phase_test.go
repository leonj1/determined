package services_test

import (
	"bytes"
	"context"
	"io"
	"strings"
	"testing"
	"time"

	"determined/src/models"
	"determined/src/services"
)

func TestCompletionAuditsThenRunsSelectedSpecialistOnce(t *testing.T) {
	fs := plannedFileStore("- [x] Store token.\n  Purpose: Persist the token.\n  Done when: token survives reload.\n")
	fs.Write("GOAL.md", "Store the token in localStorage.")
	fs.Write("PLAN.md", "## Size\n\n**Size:** small\n\n## Review profile\n\n**Task type:** feature\n**Risk tags:** secrets\n**Reviews required:** security\n")
	runner := &fakeRunner{script: func(call int, out io.Writer) error {
		switch call {
		case 1:
			io.WriteString(out, "VERDICT: SATISFIED\n")
		case 2:
			io.WriteString(out, "FINDING: must-fix\nTITLE: token is logged\nEVIDENCE: debug log contains token\nFIX: remove log\n")
		case 3:
			content, _ := fs.Read("STEPS.md")
			fs.Write("STEPS.md", strings.Replace(content, "- [ ] Remediation", "- [x] Remediation", 1))
		case 4:
			io.WriteString(out, "VERDICT: RESOLVED\n")
		}
		return nil
	}}
	cfg := config(0)
	cfg.SpecializedReviews = true
	cfg.RemediationBudget = -1
	o := services.NewOrchestrator(runner, fs, &fakeClock{now: time.Now()}, &fakeLogSink{}, io.Discard, cfg)

	if outcome := o.Run(context.Background()); outcome != models.OutcomeStopped {
		t.Fatalf("outcome = %v", outcome)
	}
	if runner.calls != 5 {
		t.Fatalf("calls = %d, want audit, security, work, re-check, docs", runner.calls)
	}
	prompts := make([]string, runner.calls)
	for i := range prompts {
		prompts[i] = runner.prompt(i + 1)
	}
	joined := strings.Join(prompts, "\n")
	if strings.Count(joined, "VERDICT: SATISFIED") != 1 || strings.Count(joined, "independent security specialist") != 1 {
		t.Fatalf("audit or security reran: %s", joined)
	}
	if strings.Contains(joined, "performance specialist") || strings.Contains(joined, "reliability and maintainability specialist") {
		t.Fatalf("unselected specialist ran: %s", joined)
	}
}

// A worker that checks the final step and plants STOP.md in the same
// invocation must not end the run: only the completion phase's own audit,
// selected specialist review, and docs pass may authorize exit 0.
func TestWorkerWrittenStopCannotBypassAuditAndSelectedReviews(t *testing.T) {
	cfg := config(0)
	cfg.Verify = true
	cfg.SimplicityReviews = false
	cfg.SpecializedReviews = true
	fs := plannedFileStore("- [ ] Store the token.\n  Purpose: Persist the token.\n  Done when: the token survives reload.\n")
	fs.Write("GOAL.md", "Store the token in localStorage.")
	fs.Write("PLAN.md", "## Size\n\n**Size:** small\n\n## Review profile\n\n"+
		"**Task type:** feature\n**Risk tags:** secrets\n**Reviews required:** security\n")
	checked := "- [x] Store the token.\n  Purpose: Persist the token.\n  Done when: the token survives reload.\n"
	var terminal bytes.Buffer
	runner := &fakeRunner{script: func(call int, out io.Writer) error {
		switch call {
		case 1: // worker checks the final step and writes STOP.md itself
			fs.Write("STEPS.md", checked)
			fs.Write("STOP.md", "worker: done early\n")
		case 2: // per-step verifier approves without changing the checkbox
		case 3: // whole-plan audit approves
			io.WriteString(out, "VERDICT: SATISFIED\n")
		case 4: // selected security specialist approves
			io.WriteString(out, "NO FINDINGS\n")
		case 5: // completion-phase docs pass
		}
		return nil
	}}
	o := services.NewOrchestrator(runner, fs, &fakeClock{now: time.Now()}, &fakeLogSink{}, &terminal, cfg)

	outcome := o.Run(context.Background())

	if outcome != models.OutcomeStopped || outcome.ExitCode() != 0 {
		t.Fatalf("expected the audited and reviewed run to complete, got %v (exit %d)", outcome, outcome.ExitCode())
	}
	if runner.calls != 5 {
		t.Fatalf("expected work, verify, audit, security specialist, and docs (5 runs), got %d; prompts: %v",
			runner.calls, runner.invocations)
	}
	if !strings.Contains(runner.prompt(3), "Audit whether the implementation genuinely satisfies the plan") {
		t.Fatalf("expected the whole-plan audit to run after the verifier, got:\n%s", runner.prompt(3))
	}
	if !strings.Contains(runner.prompt(4), "independent security specialist") {
		t.Fatalf("expected the selected security review to run, got:\n%s", runner.prompt(4))
	}
	if !strings.Contains(runner.prompt(5), "Update the project's existing documentation") {
		t.Fatalf("expected the completion docs pass to run, got:\n%s", runner.prompt(5))
	}
	stop, err := fs.Read("STOP.md")
	if err != nil {
		t.Fatalf("expected STOP.md after completion, got %v", err)
	}
	if strings.Contains(stop, "worker: done early") ||
		!strings.Contains(stop, "goal, audit, and required reviews satisfied") {
		t.Fatalf("expected STOP.md to be written by the completion phase, not the worker, got %q", stop)
	}
}
