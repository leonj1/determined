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

// appendFailingFileStore delegates to an in-memory store but fails Append on
// one path, simulating a disk-full write to the steps file.
type appendFailingFileStore struct {
	*fakeFileStore
	failPath string
	err      error
}

func (f *appendFailingFileStore) Append(path, content string) error {
	if path == f.failPath {
		return f.err
	}
	return f.fakeFileStore.Append(path, content)
}

// A must-fix specialist finding cannot be queued when its remediation step
// cannot be persisted. The run must stop with a nonzero outcome and must not
// create STOP.md, which would otherwise authorize an unremediated success.
func TestMustFixFindingStopsRunWhenRemediationStepCannotBeWritten(t *testing.T) {
	base := plannedFileStore("- [x] Store token.\n  Purpose: Persist the token.\n  Done when: token survives reload.\n")
	base.Write("GOAL.md", "Store the token in localStorage.")
	base.Write("PLAN.md", "## Size\n\n**Size:** small\n\n## Review profile\n\n**Task type:** feature\n**Risk tags:** secrets\n**Reviews required:** security\n")
	fs := &appendFailingFileStore{
		fakeFileStore: base,
		failPath:      "STEPS.md",
		err:           errors.New("disk full"),
	}
	runner := &fakeRunner{script: func(call int, out io.Writer) error {
		switch call {
		case 1:
			io.WriteString(out, "VERDICT: SATISFIED\n")
		case 2:
			io.WriteString(out, "FINDING: must-fix\nTITLE: token is logged\nEVIDENCE: debug log contains token\nFIX: remove log\n")
		}
		return nil
	}}
	cfg := config(0)
	cfg.SpecializedReviews = true
	cfg.RemediationBudget = -1
	var terminal strings.Builder
	o := services.NewOrchestrator(runner, fs, &fakeClock{now: time.Now()}, &fakeLogSink{}, &terminal, cfg)

	outcome := o.Run(context.Background())

	if outcome == models.OutcomeStopped || outcome.ExitCode() == 0 {
		t.Fatalf("expected a nonzero failure outcome when remediation cannot be persisted, got %v (exit %d)", outcome, outcome.ExitCode())
	}
	if fs.Exists("STOP.md") {
		t.Fatal("STOP.md must not be created when mandatory remediation could not be persisted")
	}
	if runner.calls != 2 {
		t.Fatalf("expected the run to stop after the security finding could not be queued (2 invocations), got %d", runner.calls)
	}
	if !strings.Contains(terminal.String(), "could not persist remediation") {
		t.Fatalf("expected a terminal error explaining the failed remediation write, got:\n%s", terminal.String())
	}
}
