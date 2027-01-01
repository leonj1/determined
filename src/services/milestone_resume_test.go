package services_test

import (
	"context"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"determined/src/models"
	"determined/src/services"
)

// TestResumeInvalidatesDependentMilestoneVerificationAfterPrerequisiteChange
// covers the reported resume bug: milestone 1 changes its input format from CSV
// to JSON, so dependent milestone 2 must run and pass its gates again instead
// of being skipped as already verified.
func TestResumeInvalidatesDependentMilestoneVerificationAfterPrerequisiteChange(t *testing.T) {
	const oldMilestones = "# Milestones\n\n" +
		"## Milestone 1: produce invoice\nGoal: produce a CSV invoice\nWorking state: invoice.csv contains CSV\nRisks retired: none\nDepends on: none\n\n" +
		"## Milestone 2: export invoice\nGoal: export the invoice\nWorking state: export contains the invoice\nRisks retired: none\nDepends on: 1\n"
	const newMilestones = "# Milestones\n\n" +
		"## Milestone 1: produce invoice\nGoal: produce a JSON invoice\nWorking state: invoice.json contains JSON\nRisks retired: none\nDepends on: none\n\n" +
		"## Milestone 2: export invoice\nGoal: export the invoice\nWorking state: export contains the invoice\nRisks retired: none\nDepends on: 1\n"

	oldDoc, err := services.ParseMilestones(oldMilestones)
	if err != nil {
		t.Fatal(err)
	}
	fs := newFakeFileStore()
	fs.Write("PLAN.md", "# Plan\n")
	fs.Write("MILESTONES.md", newMilestones)
	state := services.NewMilestoneState(oldDoc)
	state = services.MarkVerified(state, 1)
	state = services.MarkVerified(state, 2)
	state.CurrentMilestone = 2
	if err := services.SaveMilestoneState(fs, ".determined/milestones.json", state); err != nil {
		t.Fatal(err)
	}

	clock := &fakeClock{now: time.Now()}
	logs := &fakeLogSink{}
	verifyCounts := map[string]int{}
	runner := &fakeRunner{}
	runner.script = func(call int, out io.Writer) error {
		prompt := runner.prompt(call)
		switch {
		case strings.Contains(prompt, "Elaborate milestone"):
			label := "1"
			if strings.Contains(prompt, "Elaborate milestone 2") {
				label = "2"
			}
			return fs.Write("STEPS.md", fmt.Sprintf("- [ ] Implement milestone %s.\n  Done when: milestone %s is complete.\n", label, label))
		case strings.Contains(prompt, "Return VERDICT: PASS or VERDICT: FAIL"):
			_, err := io.WriteString(out, "VERDICT: PASS\nRATIONALE: intent traces to the goal\n")
			return err
		case strings.Contains(prompt, "Work on exactly this step"):
			content, err := fs.Read("STEPS.md")
			if err != nil {
				return err
			}
			if err := fs.Write("STEPS.md", strings.Replace(content, "- [ ]", "- [x]", 1)); err != nil {
				return err
			}
			return fs.Write("STOP.md", "audit: plan satisfied\n")
		case strings.Contains(prompt, "Verify milestone"):
			for _, label := range []string{"Verify milestone 1 ", "Verify milestone 2 "} {
				if strings.Contains(prompt, label) {
					verifyCounts[label]++
				}
			}
			_, err := io.WriteString(out, "VERDICT: PASS\nRATIONALE: working state verified\n")
			return err
		}
		return nil
	}

	cfg := models.Config{
		Milestones:         true,
		MilestonesFile:     "MILESTONES.md",
		MilestoneStateFile: ".determined/milestones.json",
		DivergenceFile:     "DIVERGENCE.md",
		PlanFile:           "PLAN.md",
		StepsFile:          "STEPS.md",
		StopFile:           "STOP.md",
		Tool:               models.PiTool{},
	}
	orchestrator := services.NewMilestoneOrchestrator(
		runner, fs, clock, logs, io.Discard, cfg,
		func(inner models.Config) *services.Orchestrator {
			return services.NewOrchestrator(runner, fs, clock, logs, io.Discard, inner)
		},
		nil,
	)

	outcome := orchestrator.Run(context.Background())

	if outcome != models.OutcomeStopped {
		t.Fatalf("expected resumed milestones to finish cleanly, got %v", outcome)
	}
	if verifyCounts["Verify milestone 1 "] != 1 || verifyCounts["Verify milestone 2 "] != 1 {
		t.Fatalf("expected both milestones to pass verification after milestone 1 changed; counts=%v prompts=%v",
			verifyCounts, runner.invocations)
	}
	saved, found, err := services.LoadMilestoneState(fs, cfg.MilestoneStateFile)
	if err != nil || !found {
		t.Fatalf("load resumed state: found=%v err=%v", found, err)
	}
	if !saved.Milestones["2"].Verified {
		t.Fatal("expected milestone 2 to be verified after rerunning")
	}
	if saved.Milestones["2"].ApprovedRevision != saved.PlanRevision {
		t.Fatalf("milestone 2 approved revision = %d, want current plan revision %d",
			saved.Milestones["2"].ApprovedRevision, saved.PlanRevision)
	}
}
