package services_test

import (
	"bytes"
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

// securityReviewPlan is a PLAN.md whose size and risk tags require exactly the
// security specialist during the completion phase.
const securityReviewPlan = "# Plan\n\n## Size\n\n**Size:** small\n\n## Review profile\n\n**Task type:** feature\n**Risk tags:** secrets\n**Reviews required:** security\n"

// failingFileStore wraps the in-memory fakeFileStore and fails selected
// Write, Append, or Remove calls, simulating a full disk or read-only checkout
// while the rest of the store keeps working.
type failingFileStore struct {
	*fakeFileStore
	failures map[string]error
}

func newFailingFileStore(steps string) *failingFileStore {
	return &failingFileStore{fakeFileStore: plannedFileStore(steps), failures: map[string]error{}}
}

// fail makes every subsequent op ("write", "append", or "remove") on path
// fail with a disk-full error.
func (f *failingFileStore) fail(op, path string) {
	f.failures[op+" "+path] = errors.New("disk full")
}

func (f *failingFileStore) injectedError(op, path string) error {
	return f.failures[op+" "+path]
}

func (f *failingFileStore) Write(path, content string) error {
	if err := f.injectedError("write", path); err != nil {
		return err
	}
	return f.fakeFileStore.Write(path, content)
}

func (f *failingFileStore) Append(path, content string) error {
	if err := f.injectedError("append", path); err != nil {
		return err
	}
	return f.fakeFileStore.Append(path, content)
}

func (f *failingFileStore) Remove(path string) error {
	if err := f.injectedError("remove", path); err != nil {
		return err
	}
	return f.fakeFileStore.Remove(path)
}

func requireTerminalMessage(t *testing.T, terminal string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(terminal, want) {
			t.Fatalf("expected terminal to report %q, got:\n%s", want, terminal)
		}
	}
}

func TestStopFileRemovalFailureAtStartupIsReported(t *testing.T) {
	fs := newFailingFileStore(twoStepsAllChecked)
	fs.Write("STOP.md", "stale sentinel")
	fs.fail("remove", "STOP.md")
	var terminal bytes.Buffer
	o := services.NewOrchestrator(&fakeRunner{}, fs, &fakeClock{now: time.Now()}, &fakeLogSink{}, &terminal, config(0))

	o.Run(context.Background())

	requireTerminalMessage(t, terminal.String(), "could not delete existing STOP.md", "disk full")
}

func TestStopFileRemovalFailureAfterUnparseableAuditIsReported(t *testing.T) {
	fs := newFailingFileStore(twoStepsAllChecked)
	fs.fail("remove", "STOP.md")
	var terminal bytes.Buffer
	runner := &fakeRunner{script: func(call int, _ io.Writer) error {
		if call == 1 { // the audit writes STOP.md but returns no parseable verdict
			fs.Write("STOP.md", "unreviewed")
		}
		return nil
	}}
	o := services.NewOrchestrator(runner, fs, &fakeClock{now: time.Now()}, &fakeLogSink{}, &terminal, config(0))

	o.Run(context.Background())

	requireTerminalMessage(t, terminal.String(), "could not delete STOP.md", "disk full")
}

func TestAuditGapFileWriteFailuresAreReported(t *testing.T) {
	fs := newFailingFileStore(twoStepsAllChecked)
	fs.fail("append", "FIXES.md")
	fs.fail("append", "STEPS.md")
	var terminal bytes.Buffer
	cfg := config(0)
	cfg.RemediationBudget = 2
	runner := &fakeRunner{script: func(call int, out io.Writer) error {
		if call == 1 {
			io.WriteString(out, "VERDICT: GAP\nRATIONALE: missing validation\n")
			return nil
		}
		io.WriteString(out, "VERDICT: SATISFIED\n")
		return nil
	}}
	o := services.NewOrchestrator(runner, fs, &fakeClock{now: time.Now()}, &fakeLogSink{}, &terminal, cfg)

	o.Run(context.Background())

	requireTerminalMessage(t, terminal.String(),
		"could not add the step to STEPS.md",
		"could not record the audit gap in FIXES.md",
		"disk full")
}

func TestAdvisoryFindingWriteFailureIsReported(t *testing.T) {
	fs := newFailingFileStore(twoStepsAllChecked)
	fs.Write("PLAN.md", securityReviewPlan)
	fs.fail("append", "NOTES.md")
	var terminal bytes.Buffer
	cfg := config(0)
	cfg.SpecializedReviews = true
	runner := &fakeRunner{script: func(call int, out io.Writer) error {
		switch call {
		case 1:
			io.WriteString(out, "VERDICT: SATISFIED\n")
		case 2:
			io.WriteString(out, "FINDING: advisory\nTITLE: token logged\nEVIDENCE: debug output includes it\nFIX: remove the log line\n")
		}
		return nil
	}}
	o := services.NewOrchestrator(runner, fs, &fakeClock{now: time.Now()}, &fakeLogSink{}, &terminal, cfg)

	outcome := o.Run(context.Background())

	if outcome != models.OutcomeStopped {
		t.Fatalf("outcome = %v, want stopped", outcome)
	}
	requireTerminalMessage(t, terminal.String(), "could not record the advisory finding in NOTES.md", "disk full")
}

func TestQueuedFindingWriteFailureIsReported(t *testing.T) {
	fs := newFailingFileStore(twoStepsAllChecked)
	fs.Write("PLAN.md", securityReviewPlan)
	fs.fail("append", "FIXES.md")
	var terminal bytes.Buffer
	cfg := config(0)
	cfg.SpecializedReviews = true
	cfg.RemediationBudget = 2
	runner := &fakeRunner{script: func(call int, out io.Writer) error {
		switch call {
		case 1:
			io.WriteString(out, "VERDICT: SATISFIED\n")
		case 2:
			io.WriteString(out, "FINDING: must-fix\nTITLE: token logged\nEVIDENCE: debug output includes it\nFIX: remove the log line\n")
		case 3:
			content, err := fs.Read("STEPS.md")
			if err != nil {
				return err
			}
			return fs.Write("STEPS.md", strings.Replace(content, "- [ ]", "- [x]", 1))
		case 4:
			io.WriteString(out, "VERDICT: RESOLVED\n")
		}
		return nil
	}}
	o := services.NewOrchestrator(runner, fs, &fakeClock{now: time.Now()}, &fakeLogSink{}, &terminal, cfg)

	outcome := o.Run(context.Background())

	if outcome != models.OutcomeStopped {
		t.Fatalf("outcome = %v, want stopped", outcome)
	}
	requireTerminalMessage(t, terminal.String(), "could not record finding F1 in FIXES.md", "disk full")
}

func TestUnresolvedFindingWriteFailureIsReported(t *testing.T) {
	fs := newFailingFileStore(twoStepsAllChecked)
	fs.Write("PLAN.md", securityReviewPlan)
	fs.fail("append", "FIXES.md")
	var terminal bytes.Buffer
	cfg := config(0)
	cfg.SpecializedReviews = true
	cfg.RemediationBudget = 2
	runner := &fakeRunner{script: func(call int, out io.Writer) error {
		switch call {
		case 1:
			io.WriteString(out, "VERDICT: SATISFIED\n")
		case 2:
			io.WriteString(out, "FINDING: must-fix\nTITLE: token logged\nEVIDENCE: debug output includes it\nFIX: remove the log line\n")
		case 3, 5:
			content, err := fs.Read("STEPS.md")
			if err != nil {
				return err
			}
			return fs.Write("STEPS.md", strings.Replace(content, "- [ ]", "- [x]", 1))
		case 4:
			io.WriteString(out, "VERDICT: UNRESOLVED\nRATIONALE: the token is still logged\n")
		case 6:
			io.WriteString(out, "VERDICT: RESOLVED\n")
		}
		return nil
	}}
	o := services.NewOrchestrator(runner, fs, &fakeClock{now: time.Now()}, &fakeLogSink{}, &terminal, cfg)

	outcome := o.Run(context.Background())

	if outcome != models.OutcomeStopped {
		t.Fatalf("outcome = %v, want stopped", outcome)
	}
	requireTerminalMessage(t, terminal.String(), "could not record unresolved finding F1 in FIXES.md", "disk full")
}

func TestRemediationBudgetNoteWriteFailureIsReported(t *testing.T) {
	fs := newFailingFileStore(twoStepsAllChecked)
	fs.Write("PLAN.md", securityReviewPlan)
	fs.fail("append", "NOTES.md")
	var terminal bytes.Buffer
	cfg := config(0)
	cfg.SpecializedReviews = true
	cfg.RemediationBudget = 0 // zero budget: the first must-fix finding exhausts it
	runner := &fakeRunner{script: func(call int, out io.Writer) error {
		switch call {
		case 1:
			io.WriteString(out, "VERDICT: SATISFIED\n")
		case 2:
			io.WriteString(out, "FINDING: must-fix\nTITLE: token logged\nEVIDENCE: debug output includes it\nFIX: remove the log line\n")
		}
		return nil
	}}
	o := services.NewOrchestrator(runner, fs, &fakeClock{now: time.Now()}, &fakeLogSink{}, &terminal, cfg)

	outcome := o.Run(context.Background())

	if outcome != models.OutcomeRemediationBudget {
		t.Fatalf("outcome = %v, want remediation budget", outcome)
	}
	requireTerminalMessage(t, terminal.String(), "could not record the open remediations in NOTES.md", "disk full")
}

func TestAuditGapStepReopenWriteFailureIsReported(t *testing.T) {
	fs := newFailingFileStore(twoStepsAllChecked)
	fs.fail("write", "STEPS.md")
	var terminal bytes.Buffer
	cfg := config(0)
	cfg.RemediationBudget = 2
	runner := &fakeRunner{script: func(call int, out io.Writer) error {
		switch call {
		case 1:
			io.WriteString(out, "VERDICT: GAP\nSTEP: 1\nRATIONALE: widget tests fail\n")
		case 2:
			io.WriteString(out, "VERDICT: SATISFIED\n")
		}
		return nil
	}}
	o := services.NewOrchestrator(runner, fs, &fakeClock{now: time.Now()}, &fakeLogSink{}, &terminal, cfg)

	outcome := o.Run(context.Background())

	if outcome != models.OutcomeStopped {
		t.Fatalf("outcome = %v, want stopped", outcome)
	}
	requireTerminalMessage(t, terminal.String(), "could not reopen the step in STEPS.md", "disk full")
}
