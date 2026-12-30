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

const claudeSatisfiedStream = `{"type":"system","subtype":"init","model":"claude-sonnet-4-5","session_id":"sess-audit"}
{"type":"assistant","message":{"id":"msg_1","type":"message","role":"assistant","content":[{"type":"text","text":"Auditing the completed plan."}]}}
{"type":"result","subtype":"success","is_error":false,"duration_ms":42,"num_turns":2,"result":"VERDICT: SATISFIED\n","session_id":"sess-audit"}
`

const claudeFindingStream = `{"type":"assistant","message":{"id":"msg_2","type":"message","role":"assistant","content":[{"type":"text","text":"Reviewing authentication and secrets."}]}}
{"type":"result","subtype":"success","is_error":false,"duration_ms":35,"num_turns":1,"result":"FINDING: must-fix\nTITLE: token is logged\nEVIDENCE: debug log contains token\nFIX: remove log\n","session_id":"sess-review"}
`

const droidSatisfiedJSON = `{"type":"result","subtype":"success","is_error":false,"duration_ms":31,"duration_api_ms":29,"num_turns":1,"result":"VERDICT: SATISFIED\n","session_id":"droid-session","total_cost_usd":0.01}` + "\n"

func TestParseGateVerdictDecodesClaudeStreamJSON(t *testing.T) {
	output := "==> [2026-07-11 09:30:00] auditing the whole plan\n" +
		`{"type":"result","subtype":"success","is_error":false,"result":"VERDICT: GAP\nSTEP: 2\nRATIONALE: Widget behavior is untested.\n"}` + "\n"
	verdict, ok := services.ParseGateVerdict(output, "SATISFIED", "GAP")
	if !ok || verdict.Token != "GAP" || !strings.Contains(verdict.Rationale, "Widget behavior is untested") {
		t.Fatalf("verdict = %+v, ok = %v", verdict, ok)
	}
}

func TestParseGateVerdictDecodesClaudeAssistantEventText(t *testing.T) {
	output := `{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"VERDICT: PASS\nRATIONALE: Milestone behavior is implemented.\n"}]}}`
	verdict, ok := services.ParseGateVerdict(output, "PASS", "REPLAN")
	if !ok || verdict.Token != "PASS" || !strings.Contains(verdict.Rationale, "Milestone behavior is implemented") {
		t.Fatalf("verdict = %+v, ok = %v", verdict, ok)
	}
}

func TestParseGateVerdictDecodesSingleJSONResponseObject(t *testing.T) {
	output := `{"result":"VERDICT: PASS\nRATIONALE: The increment verifies.\n","session_id":"droid-1"}`
	verdict, ok := services.ParseGateVerdict(output, "PASS", "REPLAN")
	if !ok || verdict.Token != "PASS" || !strings.Contains(verdict.Rationale, "The increment verifies") {
		t.Fatalf("verdict = %+v, ok = %v", verdict, ok)
	}
}

func TestParseReviewFindingsDecodesClaudeResultEvent(t *testing.T) {
	findings := services.ParseReviewFindings(claudeFindingStream, "security")
	if len(findings) != 1 {
		t.Fatalf("findings = %+v, want one must-fix finding", findings)
	}
	f := findings[0]
	if f.Severity != "must-fix" || f.Title != "token is logged" ||
		f.Evidence != "debug log contains token" || f.Fix != "remove log" {
		t.Fatalf("finding = %+v", f)
	}
}

func TestJSONOutputToolsRecognizeSatisfiedAuditAndPreserveLogs(t *testing.T) {
	cases := []struct {
		name    string
		tool    models.Tool
		payload string
		format  string
	}{
		{"claude stream-json", models.ClaudeTool{}, claudeSatisfiedStream, "stream-json"},
		{"droid json", models.DroidTool{}, droidSatisfiedJSON, "json"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fs := plannedFileStore("- [x] 1. Ship the widget.\n  Done when: widget test passes.\n")
			cfg := config(0)
			cfg.Tool = tc.tool
			cfg.SpecializedReviews = false
			cfg.MaxConsecutiveFailures = 3
			cfg.MaxStalledIterations = 10
			logs := &fakeLogSink{}
			runner := &fakeRunner{script: func(call int, out io.Writer) error {
				if call == 1 {
					io.WriteString(out, tc.payload)
				}
				return nil
			}}
			o := services.NewOrchestrator(runner, fs, &fakeClock{now: time.Now()}, logs, io.Discard, cfg)

			outcome := o.Run(context.Background())

			if outcome != models.OutcomeStopped || outcome.ExitCode() != 0 {
				t.Fatalf("outcome = %v (exit %d), want clean completion", outcome, outcome.ExitCode())
			}
			if runner.calls != 2 {
				t.Fatalf("calls = %d, want audit plus docs", runner.calls)
			}
			if !fs.Exists("STOP.md") {
				t.Fatal("expected STOP.md after the satisfied audit and docs pass")
			}
			if len(runner.invocations) == 0 || !invocationHasFlagValue(runner.invocations[0].Args, "--output-format", tc.format) {
				t.Fatalf("first invocation should request --output-format %s: %+v", tc.format, runner.invocations)
			}
			if len(logs.opened) == 0 {
				t.Fatal("expected an iteration log")
			}
			raw := logs.opened[0].buf.String()
			if !strings.Contains(raw, `{"type":"result","subtype":"success"`) ||
				!strings.Contains(raw, `VERDICT: SATISFIED\n`) {
				t.Fatalf("expected the original JSON stream in the log, got:\n%s", raw)
			}
		})
	}
}

func TestClaudeStreamJSONSpecialistFindingQueuesRemediation(t *testing.T) {
	fs := plannedFileStore("- [x] Store token.\n  Purpose: Persist the token.\n  Done when: token survives reload.\n")
	fs.Write("GOAL.md", "Store the token in localStorage.")
	fs.Write("PLAN.md", "## Size\n\n**Size:** small\n\n## Review profile\n\n**Task type:** feature\n**Risk tags:** secrets\n**Reviews required:** security\n")
	cfg := config(0)
	cfg.Tool = models.ClaudeTool{}
	cfg.SpecializedReviews = true
	cfg.RemediationBudget = -1
	cfg.MaxConsecutiveFailures = 3
	cfg.MaxStalledIterations = 10
	runner := &fakeRunner{script: func(call int, out io.Writer) error {
		switch call {
		case 1:
			io.WriteString(out, claudeSatisfiedStream)
		case 2:
			io.WriteString(out, claudeFindingStream)
		case 3:
			content, _ := fs.Read("STEPS.md")
			fs.Write("STEPS.md", strings.Replace(content, "- [ ] Remediation", "- [x] Remediation", 1))
		case 4:
			io.WriteString(out, `{"type":"result","subtype":"success","is_error":false,"result":"VERDICT: RESOLVED\n"}`)
		}
		return nil
	}}
	o := services.NewOrchestrator(runner, fs, &fakeClock{now: time.Now()}, &fakeLogSink{}, io.Discard, cfg)

	outcome := o.Run(context.Background())

	if outcome != models.OutcomeStopped || outcome.ExitCode() != 0 {
		t.Fatalf("outcome = %v (exit %d), want clean completion", outcome, outcome.ExitCode())
	}
	if runner.calls != 5 {
		t.Fatalf("calls = %d, want audit, security, remediation, re-check, docs", runner.calls)
	}
	steps, _ := fs.Read("STEPS.md")
	if !strings.Contains(steps, "- [x] Remediation (security)") {
		t.Fatalf("expected the must-fix finding to queue and complete remediation, got:\n%s", steps)
	}
	fixes, _ := fs.Read("FIXES.md")
	if !strings.Contains(fixes, "token is logged") || !strings.Contains(fixes, "security") {
		t.Fatalf("expected the finding recorded in FIXES.md, got:\n%s", fixes)
	}
}

func invocationHasFlagValue(args []string, flag, value string) bool {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == flag && args[i+1] == value {
			return true
		}
	}
	return false
}
