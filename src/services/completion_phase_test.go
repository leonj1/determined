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

func TestInconclusiveRemediationRecheckKeepsFindingBlocking(t *testing.T) {
	cases := []struct {
		name        string
		maxFailures int
		recheck     func(io.Writer) error
	}{
		{
			name:        "process error",
			maxFailures: 3,
			recheck: func(io.Writer) error {
				return errors.New("re-check tool crashed")
			},
		},
		{
			name:        "unparseable verdict",
			maxFailures: 3,
			recheck: func(out io.Writer) error {
				io.WriteString(out, "The fix looks plausible but I cannot tell.\n")
				return nil
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fs := plannedFileStore("- [x] Store token.\n  Purpose: Persist the token.\n  Done when: token survives reload.\n")
			fs.Write("GOAL.md", "Store the token in localStorage.")
			fs.Write("PLAN.md", "## Size\n\n**Size:** small\n\n## Review profile\n\n**Task type:** feature\n**Risk tags:** secrets\n**Reviews required:** security\n")
			reopenedForRetry := false
			runner := &fakeRunner{script: func(call int, out io.Writer) error {
				switch call {
				case 1: // whole-plan audit approves
					io.WriteString(out, "VERDICT: SATISFIED\n")
				case 2: // security finds a must-fix issue and appends remediation
					io.WriteString(out, "FINDING: must-fix\nTITLE: token is logged\nEVIDENCE: debug log contains token\nFIX: remove log\n")
				case 3, 5: // worker checks the remediation step (before and after failure)
					content, _ := fs.Read("STEPS.md")
					if call == 5 {
						reopenedForRetry = strings.Contains(content, "- [ ] Remediation (security) F1: token is logged")
					}
					fs.Write("STEPS.md", strings.Replace(content, "- [ ] Remediation", "- [x] Remediation", 1))
				case 4: // first targeted re-check is inconclusive
					return tc.recheck(out)
				case 6: // second targeted re-check finally resolves it
					io.WriteString(out, "VERDICT: RESOLVED\n")
				case 7: // documentation pass after the finding is resolved
				default:
					return errors.New("unexpected invocation")
				}
				return nil
			}}
			cfg := config(0)
			cfg.SpecializedReviews = true
			cfg.RemediationBudget = -1
			cfg.MaxConsecutiveFailures = tc.maxFailures
			o := services.NewOrchestrator(runner, fs, &fakeClock{now: time.Now()}, &fakeLogSink{}, io.Discard, cfg)

			outcome := o.Run(context.Background())

			if outcome != models.OutcomeStopped || outcome.ExitCode() != 0 {
				t.Fatalf("outcome = %v (exit %d), want clean completion after RESOLVED re-check", outcome, outcome.ExitCode())
			}
			if runner.calls != 7 {
				t.Fatalf("calls = %d, want audit, security, work, inconclusive re-check, retry work, RESOLVED re-check, docs", runner.calls)
			}
			if !reopenedForRetry {
				t.Fatal("expected the inconclusive re-check to leave the remediation step unchecked for the retry")
			}
			if !strings.Contains(runner.prompt(5), "Work on exactly this step") ||
				!strings.Contains(runner.prompt(5), "Remediation (security) F1: token is logged") {
				t.Fatalf("call 5 should retry the reopened remediation step, got:\n%s", runner.prompt(5))
			}
			if !strings.Contains(runner.prompt(6), "verify only finding F1") {
				t.Fatalf("call 6 should re-check finding F1 again, got:\n%s", runner.prompt(6))
			}
			rechecks := 0
			for call := 1; call <= runner.calls; call++ {
				if strings.Contains(runner.prompt(call), "verify only finding F1") {
					rechecks++
				}
			}
			if rechecks != 2 {
				t.Fatalf("targeted re-check invocations = %d, want the inconclusive check plus the RESOLVED one", rechecks)
			}
			if got := docsInvocationCount(runner); got != 1 {
				t.Fatalf("docs invocations = %d, want exactly the final docs pass", got)
			}
			steps, _ := fs.Read("STEPS.md")
			if !strings.Contains(steps, "- [x] Remediation (security) F1: token is logged") {
				t.Fatalf("expected the remediation step checked only after RESOLVED, got:\n%s", steps)
			}
			if !fs.Exists("STOP.md") {
				t.Fatal("expected STOP.md only after the finding was resolved")
			}
		})
	}
}
