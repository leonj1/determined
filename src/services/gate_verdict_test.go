package services_test

import (
	"strings"
	"testing"

	"determined/src/services"
)

// grokStreamingJSONAudit is a realistic grok --output-format streaming-json
// transcript: thought and tool events around assistant text split into tiny
// {"type":"text","data":...} chunks. Reassembled, the answer ends in
// VERDICT: SATISFIED, but no single NDJSON line is that marker.
const grokStreamingJSONAudit = `{"type":"available_commands","commands":["/help","/model"]}
{"type":"thought","data":"Comparing the implementation with PLAN.md and STEPS.md."}
{"type":"tool_call_update","name":"Read","status":"completed"}
{"type":"text","data":"The implementation matches "}
{"type":"text","data":"PLAN.md and every checked "}
{"type":"text","data":"step is done.\n"}
{"type":"text","data":"VERDICT: "}
{"type":"text","data":"SATISFIED"}
{"type":"end","stopReason":"end_turn"}
`

// grokPlainAudit is the same answer as grok --output-format plain: contiguous
// text whose last line is the audit marker the orchestrator parses.
const grokPlainAudit = `The implementation matches PLAN.md and every checked step is done.
VERDICT: SATISFIED
`

func TestGrokPlainAuditOutputParsesSatisfiedVerdict(t *testing.T) {
	verdict, ok := services.ParseGateVerdict(grokPlainAudit, "SATISFIED", "GAP")
	if !ok {
		t.Fatal("plain grok audit output should yield a parseable verdict")
	}
	if verdict.Token != "SATISFIED" {
		t.Fatalf("token = %q, want SATISFIED", verdict.Token)
	}
}

func TestGrokStreamingJSONAuditOutputIsNotAParseableVerdict(t *testing.T) {
	if _, ok := services.ParseGateVerdict(grokStreamingJSONAudit, "SATISFIED", "GAP"); ok {
		t.Fatal("streaming-json chunks must not be treated as a parseable audit verdict")
	}
	if !strings.Contains(grokStreamingJSONAudit, `"data":"VERDICT: "`) {
		t.Fatal("fixture should split the VERDICT marker across text chunks")
	}
}

func TestGrokPlainTieBreakerAndSpecialistOutputParse(t *testing.T) {
	tie := "The worker met the criterion.\nVERDICT: ACCEPT\nRATIONALE: tests pass.\n"
	verdict, ok := services.ParseGateVerdict(tie, "ACCEPT", "REJECT")
	if !ok || verdict.Token != "ACCEPT" || verdict.Rationale != "tests pass." {
		t.Fatalf("tie-breaker verdict = %+v ok=%v", verdict, ok)
	}
	findings := services.ParseReviewFindings("NO FINDINGS\n", "security")
	if len(findings) != 0 {
		t.Fatalf("plain NO FINDINGS parsed as %#v", findings)
	}
}
