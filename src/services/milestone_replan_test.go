package services

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"determined/src/models"
)

// replanScriptRunner routes each invocation by its prompt so tests can drive
// the milestone gate and the inner execution loop from one script.
type replanScriptRunner struct {
	calls   int
	prompts []string
	script  func(call int, prompt string, out io.Writer) error
}

func (r *replanScriptRunner) Run(_ context.Context, inv models.Invocation, out io.Writer) error {
	r.calls++
	prompt := ""
	if len(inv.Args) > 1 {
		prompt = inv.Args[1]
	}
	r.prompts = append(r.prompts, prompt)
	if r.script != nil {
		return r.script(r.calls, prompt, out)
	}
	return nil
}

// replanTestConfig enables milestone mode with deterministic loop limits.
func replanTestConfig() models.Config {
	return models.Config{
		Milestones:             true,
		MilestonesFile:         "MILESTONES.md",
		MilestoneStateFile:     ".determined/milestones.json",
		DivergenceFile:         "DIVERGENCE.md",
		StopFile:               "STOP.md",
		PlanFile:               "PLAN.md",
		StepsFile:              "STEPS.md",
		Tool:                   models.DroidTool{},
		PlanTool:               models.DroidTool{},
		MaxPlanRevisions:       3,
		MaxIntentRetries:       1,
		MaxConsecutiveFailures: 1,
	}
}

// seedApprovedMilestoneState persists revision 1 with milestone 1 approved.
func seedApprovedMilestoneState(t *testing.T, files *reviewFileStore, milestones string) {
	t.Helper()
	doc, err := ParseMilestones(milestones)
	if err != nil {
		t.Fatal(err)
	}
	state := ApproveIntent(NewMilestoneState(doc), 1)
	if err := SaveMilestoneState(files, ".determined/milestones.json", state); err != nil {
		t.Fatal(err)
	}
}

// newReplanTestOrchestrator wires the milestone runner to an inner orchestrator
// over the same files and scripted runner.
func newReplanTestOrchestrator(runner CommandRunner, files *reviewFileStore, terminal io.Writer, cfg models.Config) *MilestoneOrchestrator {
	factory := func(inner models.Config) *Orchestrator {
		return NewOrchestrator(runner, files, reviewClock{}, reviewLogs{}, io.Discard, inner)
	}
	return NewMilestoneOrchestrator(runner, files, reviewClock{}, reviewLogs{}, terminal, cfg, factory, nil)
}

const replanOriginalMilestones = "# Milestones\n\n## Milestone 1: first\nGoal: ship first\nWorking state: works\nRisks retired: none\nDepends on: none\n"

// TestFailedReplanPreservesRevisionAndDivergence reproduces issue #133: the
// replanner exits non-zero and leaves MILESTONES.md unchanged. The run must
// report the failure, keep revision 1 and the divergence reason, and must not
// ask the tool to elaborate revision 2.
func TestFailedReplanPreservesRevisionAndDivergence(t *testing.T) {
	files := &reviewFileStore{data: map[string]string{
		"PLAN.md":       "# Plan\n",
		"STEPS.md":      "- [ ] 1. Do the thing\n  Done when: it works.\n",
		"MILESTONES.md": replanOriginalMilestones,
	}, readError: map[string]error{}}
	seedApprovedMilestoneState(t, files, replanOriginalMilestones)
	const reason = "the milestone plan cannot work\n"
	runner := &replanScriptRunner{script: func(_ int, prompt string, _ io.Writer) error {
		switch {
		case strings.Contains(prompt, "Work on exactly this step"):
			return files.Write("DIVERGENCE.md", reason)
		case strings.Contains(prompt, "Revise MILESTONES.md"):
			return errors.New("exit status 42")
		default:
			return nil
		}
	}}
	var terminal strings.Builder
	cfg := replanTestConfig()
	o := newReplanTestOrchestrator(runner, files, &terminal, cfg)

	outcome := o.Run(context.Background())

	if outcome != models.OutcomeDroidFailed {
		t.Fatalf("outcome = %v, want %v after failed replan", outcome, models.OutcomeDroidFailed)
	}
	if !files.Exists("DIVERGENCE.md") || files.data["DIVERGENCE.md"] != reason {
		t.Fatalf("DIVERGENCE.md = %q (exists %v), want preserved reason %q", files.data["DIVERGENCE.md"], files.Exists("DIVERGENCE.md"), reason)
	}
	if !strings.Contains(terminal.String(), "replan") || !strings.Contains(terminal.String(), "exit status 42") {
		t.Fatalf("terminal did not report the replanner failure: %q", terminal.String())
	}
	saved, found, err := LoadMilestoneState(files, cfg.MilestoneStateFile)
	if err != nil || !found {
		t.Fatalf("load state: found=%v err=%v", found, err)
	}
	if saved.PlanRevision != 1 {
		t.Fatalf("planRevision = %d, want 1 after failed replan", saved.PlanRevision)
	}
	status := saved.Milestones["1"]
	if !status.IntentChecked || status.ApprovedRevision != 1 {
		t.Fatalf("milestone 1 status = %+v, want intent checked at revision 1", status)
	}
	if files.data["MILESTONES.md"] != replanOriginalMilestones {
		t.Fatal("failed replan changed MILESTONES.md")
	}
	if runner.calls != 2 {
		t.Fatalf("runner calls = %d, want 2 (execution and replan only): %q", runner.calls, runner.prompts)
	}
	for _, prompt := range runner.prompts {
		if strings.Contains(prompt, "Elaborate milestone") {
			t.Fatalf("failed replan must not ask for steps again: %q", prompt)
		}
	}
}

// TestSuccessfulReplanAdvancesRevisionAndClearsDivergence guards the success
// path: a valid revised document advances the revision and consumes the
// divergence signal only after the new state is saved.
func TestSuccessfulReplanAdvancesRevisionAndClearsDivergence(t *testing.T) {
	const revised = "# Milestones\n\n## Milestone 1: first\nGoal: ship revised\nWorking state: works\nRisks retired: none\nDepends on: none\n"
	files := &reviewFileStore{data: map[string]string{
		"PLAN.md":       "# Plan\n",
		"STEPS.md":      "- [ ] 1. Do the thing\n  Done when: it works.\n",
		"MILESTONES.md": replanOriginalMilestones,
	}, readError: map[string]error{}}
	seedApprovedMilestoneState(t, files, replanOriginalMilestones)
	workCalls := 0
	runner := &replanScriptRunner{script: func(_ int, prompt string, out io.Writer) error {
		switch {
		case strings.Contains(prompt, "Work on exactly this step"):
			workCalls++
			if workCalls == 1 {
				return files.Write("DIVERGENCE.md", "the milestone plan cannot work\n")
			}
			if err := files.Write("STEPS.md", "- [x] 1. Do the thing\n  Done when: it works.\n"); err != nil {
				return err
			}
			return files.Write("STOP.md", "done\n")
		case strings.Contains(prompt, "Revise MILESTONES.md"):
			return files.Write("MILESTONES.md", revised)
		case strings.Contains(prompt, "Elaborate milestone"):
			return files.Write("STEPS.md", "- [ ] 1. Do the thing\n  Done when: it works.\n")
		case strings.Contains(prompt, "Return VERDICT: PASS or VERDICT: FAIL"):
			_, err := io.WriteString(out, "VERDICT: PASS\nRATIONALE: traced to the goal.\n")
			return err
		case strings.Contains(prompt, "Verify milestone 1 working state"):
			_, err := io.WriteString(out, "VERDICT: PASS\nRATIONALE: verified.\n")
			return err
		default:
			return nil
		}
	}}
	var terminal strings.Builder
	cfg := replanTestConfig()
	o := newReplanTestOrchestrator(runner, files, &terminal, cfg)

	outcome := o.Run(context.Background())

	if outcome != models.OutcomeStopped {
		t.Fatalf("outcome = %v, want %v after successful replan: %s", outcome, models.OutcomeStopped, terminal.String())
	}
	if files.Exists("DIVERGENCE.md") {
		t.Fatalf("DIVERGENCE.md survived a successful replan: %q", files.data["DIVERGENCE.md"])
	}
	if got := files.data["MILESTONES.md"]; got != revised {
		t.Fatalf("MILESTONES.md = %q, want revised document %q", got, revised)
	}
	saved, found, err := LoadMilestoneState(files, cfg.MilestoneStateFile)
	if err != nil || !found {
		t.Fatalf("load state: found=%v err=%v", found, err)
	}
	if saved.PlanRevision != 2 {
		t.Fatalf("planRevision = %d, want 2 after successful replan", saved.PlanRevision)
	}
	if status := saved.Milestones["1"]; status.ApprovedRevision != 2 || !status.Verified {
		t.Fatalf("milestone 1 status = %+v, want approved at revision 2 and verified", status)
	}
	elaborated := false
	for _, prompt := range runner.prompts {
		if strings.Contains(prompt, "Elaborate milestone 1") && strings.Contains(prompt, "revision 2") {
			elaborated = true
		}
	}
	if !elaborated {
		t.Fatalf("successful replan did not prompt for revision 2 steps: %q", runner.prompts)
	}
}
