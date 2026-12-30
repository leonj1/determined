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

func TestUnresolvedRemediationReopensUppercaseCheckedStep(t *testing.T) {
	fs := plannedFileStore("- [x] Store token.\n  Purpose: Persist the token.\n  Done when: token survives reload.\n")
	fs.Write("GOAL.md", "Store the token in localStorage.")
	fs.Write("PLAN.md", "## Size\n\n**Size:** small\n\n## Review profile\n\n**Task type:** feature\n**Risk tags:** secrets\n**Reviews required:** security\n")
	secondWorkerSawUnchecked := false
	runner := &fakeRunner{script: func(call int, out io.Writer) error {
		switch call {
		case 1:
			io.WriteString(out, "VERDICT: SATISFIED\n")
		case 2:
			io.WriteString(out, "FINDING: must-fix\nTITLE: token is logged\nEVIDENCE: debug log contains token\nFIX: remove log\n")
		case 3:
			content, _ := fs.Read("STEPS.md")
			fs.Write("STEPS.md", strings.Replace(content, "- [ ] Remediation", "- [X] Remediation", 1))
		case 4:
			io.WriteString(out, "VERDICT: UNRESOLVED\nRATIONALE: the token is still logged.\n")
		case 5:
			content, _ := fs.Read("STEPS.md")
			secondWorkerSawUnchecked = strings.Contains(content, "- [ ] Remediation")
			fs.Write("STEPS.md", strings.Replace(content, "- [ ] Remediation", "- [X] Remediation", 1))
		case 6:
			io.WriteString(out, "VERDICT: RESOLVED\n")
		}
		return nil
	}}
	cfg := config(0)
	cfg.SpecializedReviews = true
	cfg.Verify = true
	cfg.RemediationBudget = 5
	o := services.NewOrchestrator(runner, fs, &fakeClock{now: time.Now()}, &fakeLogSink{}, io.Discard, cfg)

	outcome := o.Run(context.Background())

	if outcome != models.OutcomeStopped || outcome.ExitCode() != 0 {
		t.Fatalf("expected the resolved remediation to complete, got %v (exit %d)", outcome, outcome.ExitCode())
	}
	if runner.calls != 7 {
		t.Fatalf("calls = %d, want audit, security, worker, unresolved re-check, worker, resolved re-check, docs", runner.calls)
	}
	if !secondWorkerSawUnchecked {
		t.Fatal("expected the unresolved re-check to reopen the uppercase-checked remediation step")
	}
	if !strings.Contains(runner.prompt(5), "Work on exactly this step") ||
		!strings.Contains(runner.prompt(5), "Remediation (security) F1") {
		t.Fatalf("expected call 5 to execute the reopened remediation, got:\n%s", runner.prompt(5))
	}
	if !strings.Contains(runner.prompt(6), "verify only finding F1") {
		t.Fatalf("expected call 6 to re-check finding F1 after the rewritten remediation, got:\n%s", runner.prompt(6))
	}
	if docsInvocationCount(runner) != 1 || !strings.Contains(runner.prompt(7), "Update the project's existing documentation") {
		t.Fatalf("expected documentation to run only after the resolved second re-check, calls = %d", runner.calls)
	}
}

func TestUnresolvedRemediationUnchecksRealStepAfterFencedExample(t *testing.T) {
	fs := plannedFileStore("- [x] Document the example.\n" +
		"  ```markdown\n" +
		"  - [x] example\n" +
		"  ```\n" +
		"  Done when: the fenced example remains intact.\n")
	fs.Write("GOAL.md", "Document the example safely.")
	fs.Write("PLAN.md", "## Size\n\n**Size:** small\n\n## Review profile\n\n**Task type:** feature\n**Risk tags:** secrets\n**Reviews required:** security\n")
	secondWorkerSawUnchecked := false
	fencedExampleIntact := false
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
			io.WriteString(out, "VERDICT: UNRESOLVED\nRATIONALE: the token is still logged.\n")
		case 5:
			content, _ := fs.Read("STEPS.md")
			secondWorkerSawUnchecked = strings.Contains(content, "- [ ] Remediation")
			fencedExampleIntact = strings.Contains(content, "  - [x] example")
			fs.Write("STEPS.md", strings.Replace(content, "- [ ] Remediation", "- [x] Remediation", 1))
		case 6:
			io.WriteString(out, "VERDICT: RESOLVED\n")
		}
		return nil
	}}
	cfg := config(0)
	cfg.SpecializedReviews = true
	cfg.Verify = true
	cfg.RemediationBudget = 5
	o := services.NewOrchestrator(runner, fs, &fakeClock{now: time.Now()}, &fakeLogSink{}, io.Discard, cfg)

	outcome := o.Run(context.Background())

	if outcome != models.OutcomeStopped || outcome.ExitCode() != 0 {
		t.Fatalf("expected the resolved remediation to complete, got %v (exit %d)", outcome, outcome.ExitCode())
	}
	if runner.calls != 7 {
		t.Fatalf("calls = %d, want audit, security, worker, unresolved re-check, worker, resolved re-check, docs", runner.calls)
	}
	if !secondWorkerSawUnchecked {
		t.Fatal("expected the unresolved re-check to reopen the real remediation step, not the fenced example")
	}
	if !fencedExampleIntact {
		t.Fatal("expected the fenced example checkbox to remain unchanged")
	}
	content, _ := fs.Read("STEPS.md")
	if !strings.Contains(content, "  - [x] example") || strings.Contains(content, "  - [ ] example") {
		t.Fatalf("expected the fenced example to stay checked after the rewrite, got:\n%s", content)
	}
	if docsInvocationCount(runner) != 1 || !strings.Contains(runner.prompt(7), "Update the project's existing documentation") {
		t.Fatalf("expected documentation to run only after the resolved second re-check, calls = %d", runner.calls)
	}
}
