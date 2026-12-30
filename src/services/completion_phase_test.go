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

func TestAuditGapWithNonexistentStepQueuesRemediation(t *testing.T) {
	fs := plannedFileStore("- [x] 1. Persist the invoice.\n  Done when: the invoice saves.\n")
	cfg := config(0)
	cfg.RemediationBudget = 3
	workerRan := false
	auditCalls := 0
	runner := &fakeRunner{script: func(call int, out io.Writer) error {
		prompt := runner.prompt(call)
		switch {
		case strings.Contains(prompt, "Audit whether the implementation genuinely satisfies the plan"):
			auditCalls++
			if auditCalls == 1 {
				io.WriteString(out, "VERDICT: GAP\nSTEP: 2\nRATIONALE: The invoice still has no total.\n")
				return nil
			}
			io.WriteString(out, "VERDICT: SATISFIED\n")
		case strings.Contains(prompt, "Work on exactly this step"):
			workerRan = true
			content, err := fs.Read("STEPS.md")
			if err != nil {
				return err
			}
			fs.Write("STEPS.md", strings.ReplaceAll(content, "- [ ]", "- [x]"))
		}
		return nil
	}}
	o := services.NewOrchestrator(runner, fs, &fakeClock{now: time.Now()}, &fakeLogSink{}, io.Discard, cfg)

	outcome := o.Run(context.Background())

	if outcome != models.OutcomeStopped || outcome.ExitCode() != 0 {
		t.Fatalf("expected the remediated run to complete, got %v (exit %d)", outcome, outcome.ExitCode())
	}
	if !workerRan {
		t.Fatalf("expected the invalid STEP: 2 gap to queue worker remediation before another audit could complete the run; invocations=%v", runner.invocations)
	}
	steps, err := fs.Read("STEPS.md")
	if err != nil {
		t.Fatalf("read STEPS.md: %v", err)
	}
	if !strings.Contains(steps, "- [x] Audit remediation:") {
		t.Fatalf("expected an explicit remediation step to be queued and completed, got:\n%s", steps)
	}
	if !strings.Contains(steps, "The invoice still has no total.") {
		t.Fatalf("expected the audit rationale on the remediation step, got:\n%s", steps)
	}
	fixes, err := fs.Read("FIXES.md")
	if err != nil || !strings.Contains(fixes, "- Audit gap: The invoice still has no total.") {
		t.Fatalf("expected FIXES.md to record the audit gap, got %q (%v)", fixes, err)
	}
	if auditCalls != 2 {
		t.Fatalf("expected the audit to rerun once after remediation (2 calls), got %d", auditCalls)
	}
}
