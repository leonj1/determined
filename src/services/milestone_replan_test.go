package services

import (
	"context"
	"fmt"
	"io"
	"strings"
	"testing"

	"determined/src/models"
)

const milestoneReplanOriginal = "# Milestones\n\n" +
	"## Milestone 1: first\n" +
	"Goal: ship first\n" +
	"Working state: works first\n" +
	"Risks retired: none\n" +
	"Depends on: none\n\n" +
	"## Milestone 2: second\n" +
	"Goal: ship second\n" +
	"Working state: works too\n" +
	"Risks retired: none\n" +
	"Depends on: 1\n"

const milestoneReplanChangedEarlier = "# Milestones\n\n" +
	"## Milestone 1: first\n" +
	"Goal: implement a new unimplemented requirement\n" +
	"Working state: the new requirement works end to end\n" +
	"Risks retired: none\n" +
	"Depends on: none\n\n" +
	"## Milestone 2: second\n" +
	"Goal: ship second\n" +
	"Working state: works too\n" +
	"Risks retired: none\n" +
	"Depends on: 1\n"

const milestoneReplanRemovedEarlier = "# Milestones\n\n" +
	"## Milestone 2: second\n" +
	"Goal: ship second\n" +
	"Working state: works too\n" +
	"Risks retired: none\n" +
	"Depends on: 1\n"

const milestoneReplanForward = "# Milestones\n\n" +
	"## Milestone 1: first\n" +
	"Goal: ship first\n" +
	"Working state: works first\n" +
	"Risks retired: none\n" +
	"Depends on: none\n\n" +
	"## Milestone 2: second\n" +
	"Goal: ship revised second\n" +
	"Working state: revised second works too\n" +
	"Risks retired: none\n" +
	"Depends on: 1\n"

type milestoneReplanRunner struct {
	files       FileStore
	replacement string
	replans     int
	workCalls   int
}

func (r *milestoneReplanRunner) Run(_ context.Context, inv models.Invocation, out io.Writer) error {
	prompt := strings.Join(inv.Args, "\n")
	switch {
	case strings.Contains(prompt, "Revise MILESTONES.md from milestone"):
		r.replans++
		return r.files.Write("MILESTONES.md", r.replacement)
	case strings.Contains(prompt, "Elaborate milestone"):
		return r.files.Write("STEPS.md", "- [ ] 1. finish milestone 2\n  Done when: works.\n")
	case strings.Contains(prompt, "Check that every step traces"):
		return writeMilestoneReplanVerdict(out, "PASS")
	case strings.Contains(prompt, "Work on exactly this step"):
		return r.work()
	case strings.Contains(prompt, "Verify milestone"):
		return writeMilestoneReplanVerdict(out, "PASS")
	}
	return nil
}

func (r *milestoneReplanRunner) work() error {
	r.workCalls++
	if r.workCalls == 1 {
		return r.files.Write("DIVERGENCE.md", "milestone 2 cannot achieve its goal")
	}
	if err := r.files.Write("STEPS.md", "- [x] 1. finish milestone 2\n"); err != nil {
		return err
	}
	return r.files.Write("STOP.md", "verified")
}

func writeMilestoneReplanVerdict(out io.Writer, verdict string) error {
	_, err := fmt.Fprintf(out, "VERDICT: %s\n", verdict)
	return err
}

func TestMilestoneForwardReplanRejectsEarlierMilestoneEdits(t *testing.T) {
	cases := []struct {
		name        string
		replacement string
	}{
		{"changes earlier goal and working state", milestoneReplanChangedEarlier},
		{"removes earlier milestone", milestoneReplanRemovedEarlier},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			files := &reviewFileStore{data: map[string]string{
				"MILESTONES.md": milestoneReplanOriginal,
				"PLAN.md":       "# Plan\n",
				"STEPS.md":      "- [ ] 1. finish milestone 2\n  Done when: works.\n",
			}}
			doc, err := ParseMilestones(milestoneReplanOriginal)
			if err != nil {
				t.Fatal(err)
			}
			first, _ := doc.Find(1)
			originalHash := milestoneDefinitionHash(first)
			state := MarkVerified(ApproveIntent(NewMilestoneState(doc), 1), 1)
			state.CurrentMilestone = 2
			const statePath = ".determined/milestones.json"
			if err := SaveMilestoneState(files, statePath, state); err != nil {
				t.Fatal(err)
			}
			runner := &milestoneReplanRunner{files: files, replacement: tc.replacement}
			cfg := models.Config{
				Milestones:             true,
				MilestonesFile:         "MILESTONES.md",
				MilestoneStateFile:     statePath,
				DivergenceFile:         "DIVERGENCE.md",
				PlanFile:               "PLAN.md",
				StepsFile:              "STEPS.md",
				StopFile:               "STOP.md",
				Tool:                   models.DroidTool{},
				MaxConsecutiveFailures: 1,
			}
			o := NewMilestoneOrchestrator(runner, files, reviewClock{}, reviewLogs{}, io.Discard, cfg, func(c models.Config) *Orchestrator {
				return NewOrchestrator(runner, files, reviewClock{}, reviewLogs{}, io.Discard, c)
			}, nil)

			got := o.Run(context.Background())

			if got != models.OutcomeReplanLimit {
				t.Fatalf("outcome = %v (exit %d), want rejected replan (%v)", got, got.ExitCode(), models.OutcomeReplanLimit)
			}
			if runner.replans != 1 {
				t.Fatalf("replan invocations = %d, want 1", runner.replans)
			}
			if files.Exists("STOP.md") {
				t.Fatal("rejected backward replan must not create STOP.md")
			}
			if got := files.data["MILESTONES.md"]; got != milestoneReplanOriginal {
				t.Fatalf("MILESTONES.md was not restored:\n%s", got)
			}
			saved, found, err := LoadMilestoneState(files, statePath)
			if err != nil || !found {
				t.Fatalf("load state: found=%v err=%v", found, err)
			}
			if saved.PlanRevision != 1 {
				t.Fatalf("PlanRevision = %d, want 1 (rejected replan must not advance)", saved.PlanRevision)
			}
			if !saved.Milestones["1"].Verified || saved.Milestones["1"].DefinitionHash != originalHash {
				t.Fatalf("milestone 1 status = %+v, want verified under original hash %s", saved.Milestones["1"], originalHash)
			}
			if saved.Milestones["2"].Verified {
				t.Fatal("milestone 2 must remain unverified after rejected replan")
			}
		})
	}
}

func TestBackwardMilestoneChangeAllowsForwardOnlyReplan(t *testing.T) {
	old, err := ParseMilestones(milestoneReplanOriginal)
	if err != nil {
		t.Fatal(err)
	}
	next, err := ParseMilestones(milestoneReplanForward)
	if err != nil {
		t.Fatal(err)
	}
	if changed, rejected := backwardMilestoneChange(old, next, 2); rejected {
		t.Fatalf("forward-only edit rejected at milestone %d", changed)
	}
}
