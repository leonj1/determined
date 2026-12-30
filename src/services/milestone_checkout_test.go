package services

import (
	"context"
	"io"
	"strings"
	"testing"

	"determined/src/models"
)

const checkoutMilestones = "## Milestone 1: widget\nGoal: add the widget\nWorking state: widget.txt exists\nRisks retired: none\nDepends on: none\n"

// checkoutRunner answers milestone verification with PASS and serves a
// controllable git ls-files listing so tests can model branch checkouts.
type checkoutRunner struct {
	listing string
	aiCalls int
}

func (r *checkoutRunner) Run(_ context.Context, inv models.Invocation, out io.Writer) error {
	if inv.Binary == "git" {
		if len(inv.Args) > 0 && inv.Args[0] == "ls-files" {
			_, err := io.WriteString(out, r.listing)
			return err
		}
		if len(inv.Args) > 1 && inv.Args[0] == "rev-parse" {
			_, err := io.WriteString(out, "abc123\n")
			return err
		}
		return nil
	}
	r.aiCalls++
	_, err := io.WriteString(out, "VERDICT: PASS\nRATIONALE: implementation verified\n")
	return err
}

func checkoutTestConfig() models.Config {
	return models.Config{
		MilestonesFile:     "MILESTONES.md",
		MilestoneStateFile: ".determined/milestones.json",
		PlanFile:           "PLAN.md",
		StepsFile:          "STEPS.md",
		StopFile:           "STOP.md",
		DivergenceFile:     "DIVERGENCE.md",
		Tool:               models.PiTool{},
	}
}

func checkoutListing(paths ...string) string {
	if len(paths) == 0 {
		return ""
	}
	return strings.Join(paths, "\x00") + "\x00"
}

// seedVerifiedMilestone performs one successful milestone verification so the
// saved state is produced by the production path rather than by hand.
func seedVerifiedMilestone(t *testing.T, files *reviewFileStore, runner *checkoutRunner, cfg models.Config) {
	t.Helper()
	doc, err := ParseMilestones(checkoutMilestones)
	if err != nil {
		t.Fatal(err)
	}
	state := ApproveIntent(NewMilestoneState(doc), 1)
	o := NewMilestoneOrchestrator(runner, files, reviewClock{}, reviewLogs{}, io.Discard, cfg, nil, nil)
	if got := o.verify(context.Background(), &doc, &state, doc.Milestones[0]); got != models.OutcomeStopped {
		t.Fatalf("seed verification outcome = %v, want %v", got, models.OutcomeStopped)
	}
	if !state.Milestones["1"].Verified {
		t.Fatal("seed verification did not mark milestone 1 verified")
	}
}

func TestMilestoneResumeRejectsSavedVerificationFromCheckoutMissingImplementation(t *testing.T) {
	files := &reviewFileStore{data: map[string]string{
		"MILESTONES.md": checkoutMilestones,
		"PLAN.md":       "# Plan\n",
		"STEPS.md":      "- [x] 1. Add widget.txt.\n  Done when: widget.txt exists.\n",
		"widget.txt":    "widget\n",
		".git":          "",
	}, readError: map[string]error{}}
	runner := &checkoutRunner{listing: checkoutListing("MILESTONES.md", "PLAN.md", "STEPS.md", "widget.txt")}
	cfg := checkoutTestConfig()
	seedVerifiedMilestone(t, files, runner, cfg)
	callsAfterSeed := runner.aiCalls

	// Model switching to another branch at the same plan commit: the plans are
	// identical, but the verified implementation and its steps are absent.
	files.Remove("widget.txt")
	files.Remove("STEPS.md")
	files.Remove("STOP.md")
	runner.listing = checkoutListing("MILESTONES.md", "PLAN.md")

	var terminal strings.Builder
	factory := func(inner models.Config) *Orchestrator {
		return NewOrchestrator(runner, files, reviewClock{}, reviewLogs{}, io.Discard, inner)
	}
	o := NewMilestoneOrchestrator(runner, files, reviewClock{}, reviewLogs{}, &terminal, cfg, factory, nil)
	outcome := o.Run(context.Background())

	if outcome == models.OutcomeStopped {
		t.Fatalf("resume on checkout without widget.txt reported success: %v", outcome)
	}
	if files.Exists("STOP.md") {
		t.Fatal("resume wrote STOP.md despite the verified implementation being absent")
	}
	if !strings.Contains(terminal.String(), "does not apply to this checkout") {
		t.Fatalf("expected checkout mismatch to be reported, got:\n%s", terminal.String())
	}
	if runner.aiCalls != callsAfterSeed {
		t.Fatalf("expected missing STEPS.md to stop execution without an AI call, got %d new calls", runner.aiCalls-callsAfterSeed)
	}
}

func TestMilestoneResumeReconfirmsVerificationWhenCheckoutCannotBeIdentified(t *testing.T) {
	withoutGit := &reviewFileStore{data: map[string]string{
		"MILESTONES.md": checkoutMilestones,
		"PLAN.md":       "# Plan\n",
		"STEPS.md":      "- [x] 1. Add widget.txt.\n  Done when: widget.txt exists.\n",
		"widget.txt":    "widget\n",
	}, readError: map[string]error{}}
	runner := &checkoutRunner{}
	cfg := checkoutTestConfig()
	seedVerifiedMilestone(t, withoutGit, runner, cfg)

	withoutGit.Remove("STEPS.md")
	withoutGit.Remove("STOP.md")
	var terminal strings.Builder
	factory := func(inner models.Config) *Orchestrator {
		return NewOrchestrator(runner, withoutGit, reviewClock{}, reviewLogs{}, io.Discard, inner)
	}
	o := NewMilestoneOrchestrator(runner, withoutGit, reviewClock{}, reviewLogs{}, &terminal, cfg, factory, nil)
	outcome := o.Run(context.Background())

	if outcome == models.OutcomeStopped {
		t.Fatalf("resume trusted verification without being able to identify the checkout: %v", outcome)
	}
	if withoutGit.Exists("STOP.md") {
		t.Fatal("resume wrote STOP.md when the verified checkout could not be confirmed")
	}
}

func TestMilestoneResumeReusesVerificationOnMatchingCheckout(t *testing.T) {
	files := &reviewFileStore{data: map[string]string{
		"MILESTONES.md": checkoutMilestones,
		"PLAN.md":       "# Plan\n",
		"STEPS.md":      "- [x] 1. Add widget.txt.\n  Done when: widget.txt exists.\n",
		"widget.txt":    "widget\n",
		".git":          "",
	}, readError: map[string]error{}}
	runner := &checkoutRunner{listing: checkoutListing("MILESTONES.md", "PLAN.md", "STEPS.md", "widget.txt")}
	cfg := checkoutTestConfig()
	seedVerifiedMilestone(t, files, runner, cfg)
	callsAfterSeed := runner.aiCalls
	files.Remove("STOP.md")

	o := NewMilestoneOrchestrator(runner, files, reviewClock{}, reviewLogs{}, io.Discard, cfg, nil, nil)
	outcome := o.Run(context.Background())

	if outcome != models.OutcomeStopped || outcome.ExitCode() != 0 {
		t.Fatalf("matching checkout resume outcome = %v (exit %d), want %v", outcome, outcome.ExitCode(), models.OutcomeStopped)
	}
	if !files.Exists("STOP.md") {
		t.Fatal("matching checkout resume did not write STOP.md")
	}
	if runner.aiCalls != callsAfterSeed {
		t.Fatalf("matching checkout resume invoked the tool %d extra times", runner.aiCalls-callsAfterSeed)
	}
}
