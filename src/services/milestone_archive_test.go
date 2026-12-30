package services

import (
	"context"
	"fmt"
	"io"
	"strings"
	"testing"

	"determined/src/models"
)

const (
	archiveMilestone1Steps = "- [ ] 1. Implement milestone one.\n  Purpose: verify one.\n  Done when: milestone one tests pass.\n"
	archiveMilestone2Steps = "- [ ] 1. Implement milestone two.\n  Purpose: verify two.\n  Done when: milestone two tests pass.\n"
	archiveMilestoneDoc    = "# Milestones\n\n" +
		"## Milestone 1: first\nGoal: ship first\nWorking state: first works\nRisks retired: none\nDepends on: none\n\n" +
		"## Milestone 2: second\nGoal: ship second\nWorking state: second works\nRisks retired: none\nDepends on: 1\n"
)

// archiveRunner scripts the planning gates and inner step loop so a
// two-milestone run writes a distinct checklist for each milestone.
type archiveRunner struct{ files *reviewFileStore }

func (r archiveRunner) Run(_ context.Context, inv models.Invocation, out io.Writer) error {
	prompt := inv.Args[1]
	switch {
	case strings.Contains(prompt, "Elaborate milestone 1"):
		return r.files.Write("STEPS.md", archiveMilestone1Steps)
	case strings.Contains(prompt, "Elaborate milestone 2"):
		return r.files.Write("STEPS.md", archiveMilestone2Steps)
	case strings.Contains(prompt, "Check that every step traces"),
		strings.Contains(prompt, "Verify milestone"):
		_, err := io.WriteString(out, "VERDICT: PASS\nRATIONALE: looks good\n")
		return err
	case strings.Contains(prompt, "Work on exactly this step"):
		content, err := r.files.Read("STEPS.md")
		if err != nil {
			return err
		}
		return r.files.Write("STEPS.md", strings.Replace(content, "- [ ]", "- [x]", 1))
	case strings.Contains(prompt, "Update the project's existing documentation"):
		return nil
	case strings.Contains(prompt, "Audit whether the implementation genuinely satisfies"):
		_, err := io.WriteString(out, "VERDICT: SATISFIED\nRATIONALE: milestone complete\n")
		return err
	default:
		return fmt.Errorf("unexpected invocation prompt: %s", prompt)
	}
}

func TestMilestoneRunArchivesEachVerifiedChecklistUnderItsOwnNumber(t *testing.T) {
	files := &reviewFileStore{data: map[string]string{
		"MILESTONES.md": archiveMilestoneDoc,
		"PLAN.md":       "# Plan\n",
	}}
	runner := archiveRunner{files: files}
	cfg := models.Config{
		Milestones:         true,
		MilestonesFile:     "MILESTONES.md",
		MilestoneStateFile: ".determined/milestones.json",
		StopFile:           "STOP.md",
		PlanFile:           "PLAN.md",
		StepsFile:          "STEPS.md",
		DivergenceFile:     "DIVERGENCE.md",
		Tool:               models.DroidTool{},
		PlanTool:           models.DroidTool{},
	}
	factory := func(inner models.Config) *Orchestrator {
		return NewOrchestrator(runner, files, reviewClock{}, reviewLogs{}, io.Discard, inner)
	}
	o := NewMilestoneOrchestrator(runner, files, reviewClock{}, reviewLogs{}, io.Discard, cfg, factory, nil)

	if outcome := o.Run(context.Background()); outcome != models.OutcomeStopped {
		t.Fatalf("two-milestone run outcome = %v, want %v", outcome, models.OutcomeStopped)
	}

	checks := []struct{ path, want string }{
		{".determined/steps/milestone-1.md", strings.Replace(archiveMilestone1Steps, "- [ ]", "- [x]", 1)},
		{".determined/steps/milestone-2.md", strings.Replace(archiveMilestone2Steps, "- [ ]", "- [x]", 1)},
	}
	for _, check := range checks {
		got, err := files.Read(check.path)
		if err != nil {
			t.Fatalf("expected verified archive %s: %v", check.path, err)
		}
		if got != check.want {
			t.Fatalf("%s = %q, want the checklist produced by its own milestone %q", check.path, got, check.want)
		}
	}
	if got, _ := files.Read("STEPS.md"); got != checks[1].want {
		t.Fatalf("live STEPS.md = %q, want milestone 2's checklist %q", got, checks[1].want)
	}
}
