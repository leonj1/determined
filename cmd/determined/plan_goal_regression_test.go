package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const (
	cliInvoiceGoal = "Show invoice totals\n"
	cliInvoicePlan = "invoice plan\n"
)

func seedInvoiceDraftDir(t *testing.T, dir string) {
	t.Helper()
	files := map[string]string{
		"GOAL.md":  cliInvoiceGoal,
		"PLAN.md":  cliInvoicePlan,
		"STEPS.md": "- [ ] Show invoice totals\n  Purpose: Invoice totals are visible.\n  Done when: totals show.\n",
		"TESTS.md": "### Test 1: invoice totals\n**Type:** BDD\n**Alignment:** aligned\n",
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatalf("seed %s: %v", name, err)
		}
	}
}

// writeFakePi installs a stand-in pi CLI that writes a complete small plan for
// planning invocations and a clean assessment for assessment invocations.
func writeFakePi(t *testing.T, dir string) {
	t.Helper()
	script := `#!/bin/sh
if [ "$1" != "-p" ]; then
  exit 2
fi
if [ -n "$FAKE_PI_MARKER" ]; then
  printf x >> "$FAKE_PI_MARKER"
fi
prompt="$2"
case "$prompt" in
  *"You are planning software"*)
    cat > PLAN.md <<'PLAN'
# Export customer records

## Size

**Size:** small
**Why:** files 1, behaviours 1, layers 1, surface none, contract none, unknowns 0

## Review profile

**Task type:** cli
**Risk tags:** none
**Reviews required:** none
PLAN
    cat > STEPS.md <<'STEPS'
- [ ] Export customer records
  Purpose: Customer records are exported.
  Done when: records export.
STEPS
    cat > TESTS.md <<'TESTS'
### Test 1: export records
**Type:** BDD
**Alignment:** aligned
TESTS
    ;;
  *"Evaluate each step as a capable implementer"*)
    printf 'NONE\n' > REFINEMENTS.md
    ;;
esac
exit 0
`
	path := filepath.Join(dir, "pi")
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatalf("write fake pi: %v", err)
	}
}

func runPlanCLIIn(t *testing.T, dir, stdin string, env []string, args ...string) (int, string) {
	t.Helper()
	binary, err := filepath.Abs(os.Args[0])
	if err != nil {
		t.Fatalf("resolve test binary: %v", err)
	}
	command := exec.Command(binary, "-test.run=^TestCLIProcess$")
	command.Dir = dir
	command.Env = append(os.Environ(), env...)
	command.Env = append(command.Env, cliArgsEnvironment+"="+strings.Join(args, "\t"))
	command.Stdin = strings.NewReader(stdin)
	output, err := command.CombinedOutput()
	if err == nil {
		return 0, string(output)
	}
	exitError, ok := err.(*exec.ExitError)
	if !ok {
		t.Fatalf("run determined: %v", err)
	}
	return exitError.ExitCode(), string(output)
}

func TestCLIWithExistingDraftAndDifferentGoalStartsNewPlanAfterPrompt(t *testing.T) {
	work := t.TempDir()
	bin := t.TempDir()
	writeFakePi(t, bin)
	seedInvoiceDraftDir(t, work)
	marker := filepath.Join(work, "pi-calls")
	pathEnv := "PATH=" + bin + string(os.PathListSeparator) + os.Getenv("PATH")

	code, output := runPlanCLIIn(t, work, "n\n", []string{pathEnv, "FAKE_PI_MARKER=" + marker},
		"-plan", "Export customer records", "-tool", "pi", "-max-consecutive-failures", "1")

	if code != 0 {
		t.Fatalf("exit code = %d, want 0; output:\n%s", code, output)
	}
	for _, want := range []string{
		"GOAL.md already exists for a different goal",
		"Reuse the existing draft or start a new plan?",
		"plan ready",
	} {
		if !strings.Contains(output, want) {
			t.Fatalf("CLI output missing %q:\n%s", want, output)
		}
	}
	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("expected the planner to run after starting a new plan: %v", err)
	}
	goal, err := os.ReadFile(filepath.Join(work, "GOAL.md"))
	if err != nil || string(goal) != "Export customer records\n" {
		t.Fatalf("GOAL.md = %q (%v), want the newly requested goal", goal, err)
	}
	plan, err := os.ReadFile(filepath.Join(work, "PLAN.md"))
	if err != nil || !strings.Contains(string(plan), "Export customer records") {
		t.Fatalf("PLAN.md = %q (%v), want a plan for the requested goal", plan, err)
	}
	if strings.Contains(string(plan), "invoice") {
		t.Fatalf("PLAN.md still describes the old draft: %q", plan)
	}
}

func TestCLIWithExistingDraftAndDifferentGoalAsksBeforeInvokingPlanner(t *testing.T) {
	work := t.TempDir()
	bin := t.TempDir()
	writeFakePi(t, bin)
	seedInvoiceDraftDir(t, work)
	marker := filepath.Join(work, "pi-calls")
	pathEnv := "PATH=" + bin + string(os.PathListSeparator) + os.Getenv("PATH")

	code, output := runPlanCLIIn(t, work, "", []string{pathEnv, "FAKE_PI_MARKER=" + marker},
		"-plan", "Export customer records", "-tool", "pi", "-max-consecutive-failures", "1")

	if code == 0 {
		t.Fatalf("unanswered draft-choice prompt must not report success; output:\n%s", output)
	}
	if !strings.Contains(output, "GOAL.md already exists for a different goal") {
		t.Fatalf("CLI did not ask about the differing draft goal:\n%s", output)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("planner ran before the draft choice was made: %v", err)
	}
	plan, err := os.ReadFile(filepath.Join(work, "PLAN.md"))
	if err != nil || string(plan) != cliInvoicePlan {
		t.Fatalf("PLAN.md = %q (%v), want the old draft untouched", plan, err)
	}
}
