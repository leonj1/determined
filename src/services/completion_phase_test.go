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

// rejectingStepsWriteFileStore lets a test simulate a STEPS.md change that
// survives the docs-pass guard (for example, a concurrent user edit or a failed
// restore) and a STEPS.md that becomes unreadable during the docs pass.
type rejectingStepsWriteFileStore struct {
	*fakeFileStore
	rejectNextStepsWrites int
	stepsUnreadable       bool
}

func (f *rejectingStepsWriteFileStore) Write(path, content string) error {
	if path == "STEPS.md" && f.rejectNextStepsWrites > 0 {
		f.rejectNextStepsWrites--
		return errors.New("simulated concurrent STEPS.md write")
	}
	return f.fakeFileStore.Write(path, content)
}

func (f *rejectingStepsWriteFileStore) Read(path string) (string, error) {
	if path == "STEPS.md" && f.stepsUnreadable {
		return "", errors.New("simulated unreadable STEPS.md")
	}
	return f.fakeFileStore.Read(path)
}

func docsCompletionConfig() models.Config {
	cfg := config(0)
	cfg.SpecializedReviews = false
	cfg.GitCheckpoint = false
	cfg.MaxConsecutiveFailures = 3
	cfg.ProtectedFiles = []string{"PLAN.md"}
	return cfg
}

const oneCheckedStep = "- [x] Implement the task.\n  Done when: the task works.\n"

// The docs pass is allowed to write documentation, not STEPS.md: reopening a
// step or appending unchecked work is reverted, and the run may only create
// STOP.md once every step is still checked.
func TestDocumentationPassCannotLeaveUncheckedSteps(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*fakeFileStore)
	}{
		{
			name: "reopened step",
			mutate: func(fs *fakeFileStore) {
				fs.Write("STEPS.md", strings.Replace(oneCheckedStep, "[x]", "[ ]", 1))
			},
		},
		{
			name: "appended unchecked step",
			mutate: func(fs *fakeFileStore) {
				fs.Write("STEPS.md", oneCheckedStep+"\n- [ ] Follow-up task.\n  Done when: follow-up works.\n")
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fs := plannedFileStore(oneCheckedStep)
			runner := &fakeRunner{script: func(call int, out io.Writer) error {
				switch call {
				case 1:
					io.WriteString(out, "VERDICT: SATISFIED\n")
				case 2:
					tc.mutate(fs)
				}
				return nil
			}}
			o := services.NewOrchestrator(runner, fs, &fakeClock{now: time.Now()}, &fakeLogSink{}, io.Discard, docsCompletionConfig())

			outcome := o.Run(context.Background())

			if outcome != models.OutcomeStopped || outcome.ExitCode() != 0 {
				t.Fatalf("expected a clean completion after reverting the docs pass's STEPS.md write, got %v (exit %d)", outcome, outcome.ExitCode())
			}
			if runner.calls != 2 {
				t.Fatalf("expected only the audit and docs pass, got %d invocations", runner.calls)
			}
			if got, _ := fs.Read("STEPS.md"); got != oneCheckedStep {
				t.Fatalf("docs pass left forbidden STEPS.md content:\n%s", got)
			}
			if !fs.Exists("STOP.md") {
				t.Fatal("expected STOP.md once every step remained checked")
			}
		})
	}
}

// If a reopened or appended unchecked step survives the docs-pass guard (as a
// concurrent user edit can), the completion prerequisites are revalidated and
// STOP.md is not created until the work is checked again.
func TestDocumentationPassRevalidatesStepsBeforeCreatingStop(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*rejectingStepsWriteFileStore)
	}{
		{
			name: "reopened step",
			mutate: func(fs *rejectingStepsWriteFileStore) {
				fs.Write("STEPS.md", strings.Replace(oneCheckedStep, "[x]", "[ ]", 1))
				fs.rejectNextStepsWrites = 1
			},
		},
		{
			name: "appended unchecked step",
			mutate: func(fs *rejectingStepsWriteFileStore) {
				fs.Write("STEPS.md", oneCheckedStep+"\n- [ ] Follow-up task.\n  Done when: follow-up works.\n")
				fs.rejectNextStepsWrites = 1
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fs := &rejectingStepsWriteFileStore{fakeFileStore: plannedFileStore(oneCheckedStep)}
			runner := &fakeRunner{script: func(call int, out io.Writer) error {
				switch call {
				case 1:
					io.WriteString(out, "VERDICT: SATISFIED\n")
				case 2:
					tc.mutate(fs)
				case 3:
					content, _ := fs.Read("STEPS.md")
					fs.Write("STEPS.md", strings.Replace(content, "[ ]", "[x]", 1))
				}
				return nil
			}}
			o := services.NewOrchestrator(runner, fs, &fakeClock{now: time.Now()}, &fakeLogSink{}, io.Discard, docsCompletionConfig())

			outcome := o.Run(context.Background())

			if outcome != models.OutcomeStopped || outcome.ExitCode() != 0 {
				t.Fatalf("expected the reopened work to be redone and the run to complete, got %v (exit %d)", outcome, outcome.ExitCode())
			}
			if runner.calls != 3 {
				t.Fatalf("expected audit, docs, then work on the surviving unchecked step (3 invocations), got %d", runner.calls)
			}
			steps, _ := fs.Read("STEPS.md")
			if strings.Contains(steps, "- [ ]") {
				t.Fatalf("STOP.md was allowed while unchecked work remains:\n%s", steps)
			}
			if !fs.Exists("STOP.md") {
				t.Fatal("expected STOP.md after the work was checked again")
			}
		})
	}
}

// An unreadable STEPS.md during the docs pass cannot be validated as complete,
// so the orchestrator must abort without creating STOP.md.
func TestDocumentationPassUnreadableStepsAbortsWithoutStop(t *testing.T) {
	fs := &rejectingStepsWriteFileStore{fakeFileStore: plannedFileStore(oneCheckedStep)}
	var terminal strings.Builder
	runner := &fakeRunner{script: func(call int, out io.Writer) error {
		switch call {
		case 1:
			io.WriteString(out, "VERDICT: SATISFIED\n")
		case 2:
			fs.stepsUnreadable = true
		}
		return nil
	}}
	o := services.NewOrchestrator(runner, fs, &fakeClock{now: time.Now()}, &fakeLogSink{}, &terminal, docsCompletionConfig())

	outcome := o.Run(context.Background())

	if outcome != models.OutcomeDroidFailed || outcome.ExitCode() != 1 {
		t.Fatalf("expected an abort (exit 1) when STEPS.md is unreadable after docs, got %v (exit %d)", outcome, outcome.ExitCode())
	}
	if runner.calls != 2 {
		t.Fatalf("expected the run to abort after the docs pass without further invocations, got %d", runner.calls)
	}
	if fs.Exists("STOP.md") {
		t.Fatal("STOP.md must not be created when STEPS.md cannot be revalidated")
	}
	if !strings.Contains(terminal.String(), "could not read STEPS.md") {
		t.Fatalf("expected the terminal to explain the STEPS.md read failure, got:\n%s", terminal.String())
	}
}
