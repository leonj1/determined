package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	"determined/src/clients"
	"determined/src/models"
)

const milestonePiScript = `#!/bin/sh
prompt="$2"
case "$prompt" in
  *"Elaborate milestone"*)
    printf '%s\n' '- [ ] 1. Add the widget' '  Done when: widget exists.' > STEPS.md
    ;;
  *"Check that every step traces"*)
    printf '%s\n' 'VERDICT: PASS' 'RATIONALE: step traces to the goal.'
    ;;
  *"Work on exactly this step"*)
    : > "$DETERMINED_TEST_WORKER_READY"
    sleep 3
    printf '%s\n' '- [x] 1. Add the widget' '  Done when: widget exists.' > STEPS.md
    ;;
  *"Audit whether the implementation"*)
    printf '%s\n' 'VERDICT: SATISFIED'
    ;;
  *"Update the project's existing documentation"*)
    ;;
  *"Verify milestone"*)
    printf '%s\n' 'VERDICT: PASS' 'RATIONALE: milestone works.'
    ;;
esac
`

var milestoneSessionTokenPattern = regexp.MustCompile(`<meta name="session-token" content="([^"]+)"`)

func TestMilestoneWorkerAcceptsAuthenticatedStop(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("CLI integration uses a POSIX shell script for the fake pi executable")
	}
	workDir, home, binDir := t.TempDir(), t.TempDir(), t.TempDir()
	readyFile := filepath.Join(workDir, "worker.ready")
	for name, content := range map[string]string{
		"PLAN.md":       "# Plan\n",
		"MILESTONES.md": "## Milestone 1: first\nGoal: ship the widget\nWorking state: the widget works\nRisks retired: none\nDepends on: none\n",
	} {
		if err := os.WriteFile(filepath.Join(workDir, name), []byte(content), 0o644); err != nil {
			t.Fatalf("seed %s: %v", name, err)
		}
	}
	if err := os.WriteFile(filepath.Join(binDir, "pi"), []byte(milestonePiScript), 0o755); err != nil {
		t.Fatalf("write fake pi: %v", err)
	}

	args := []string{
		"-exec", "-milestones", "-tool", "pi",
		"-verify=false", "-specialized-reviews=false", "-git-checkpoint=false", "-tie-breaker=false",
		"-max-duration=30s",
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestCLIProcess$")
	cmd.Dir = workDir
	cmd.Env = append(os.Environ(),
		cliArgsEnvironment+"="+strings.Join(args, "\t"),
		"HOME="+home,
		"PATH="+binDir+string(os.PathListSeparator)+os.Getenv("PATH"),
		"DETERMINED_TEST_WORKER_READY="+readyFile,
	)
	var output bytes.Buffer
	cmd.Stdout = &output
	cmd.Stderr = &output
	if err := cmd.Start(); err != nil {
		t.Fatalf("start determined: %v", err)
	}
	exitCh := make(chan error, 1)
	go func() { exitCh <- cmd.Wait() }()
	defer func() {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
	}()

	waitForMilestoneWorker(t, readyFile, exitCh, &output, 5*time.Second)
	record := readMilestoneSessionRecord(t, filepath.Join(home, ".determined", "session.json"))
	client := &http.Client{Timeout: 3 * time.Second}
	pageResp, err := client.Get(record.URLFor())
	if err != nil {
		t.Fatalf("fetch status page: %v", err)
	}
	pageBody, err := io.ReadAll(pageResp.Body)
	pageResp.Body.Close()
	if err != nil {
		t.Fatalf("read status page: %v", err)
	}
	token := milestoneSessionToken(t, pageBody)
	req, err := http.NewRequest(http.MethodPost, record.URLFor()+"task/stop", nil)
	if err != nil {
		t.Fatalf("build stop request: %v", err)
	}
	req.Header.Set(clients.StatusSessionTokenHeader, token)
	stopResp, err := client.Do(req)
	if err != nil {
		t.Fatalf("post /task/stop: %v", err)
	}
	stopBody, _ := io.ReadAll(stopResp.Body)
	stopResp.Body.Close()
	if stopResp.StatusCode != http.StatusAccepted {
		t.Fatalf("POST /task/stop status = %d body=%q, want 202 accepted", stopResp.StatusCode, strings.TrimSpace(string(stopBody)))
	}

	select {
	case err := <-exitCh:
		if err == nil {
			t.Fatalf("determined completed instead of interrupting after Stop:\n%s", output.String())
		}
		exitErr, ok := err.(*exec.ExitError)
		if !ok || exitErr.ExitCode() != 1 {
			t.Fatalf("determined exit = %v, want exit status 1 after Stop:\n%s", err, output.String())
		}
	case <-time.After(8 * time.Second):
		t.Fatal("determined did not exit after Stop")
	}
	if !strings.Contains(output.String(), "stopped (run stopped from the status page)") {
		t.Fatalf("determined output did not report status-page interruption:\n%s", output.String())
	}
	if _, err := os.Stat(filepath.Join(workDir, "STOP.md")); !os.IsNotExist(err) {
		t.Fatalf("a stopped milestone run must not create STOP.md, stat err=%v", err)
	}
}

func waitForMilestoneWorker(t *testing.T, readyFile string, exitCh <-chan error, output *bytes.Buffer, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(readyFile); err == nil {
			return
		}
		select {
		case err := <-exitCh:
			t.Fatalf("determined exited before the milestone worker started (%v):\n%s", err, output.String())
		case <-time.After(10 * time.Millisecond):
		}
	}
	t.Fatal("timed out waiting for the milestone worker to start")
}

func readMilestoneSessionRecord(t *testing.T, path string) models.SessionRecord {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read session record: %v", err)
	}
	var record models.SessionRecord
	if err := json.Unmarshal(raw, &record); err != nil {
		t.Fatalf("decode session record: %v", err)
	}
	if !record.Valid() {
		t.Fatalf("invalid session record: %+v", record)
	}
	return record
}

func milestoneSessionToken(t *testing.T, page []byte) string {
	t.Helper()
	match := milestoneSessionTokenPattern.FindSubmatch(page)
	if len(match) != 2 || len(match[1]) == 0 {
		t.Fatal("status page did not embed a session token")
	}
	return string(match[1])
}
