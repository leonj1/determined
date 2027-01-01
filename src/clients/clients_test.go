package clients_test

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"determined/src/clients"
	"determined/src/models"
)

// fixedClock is a hand-written Fake clock for deterministic log filenames.
type fixedClock struct{ t time.Time }

func (c fixedClock) Now() time.Time { return c.t }

func TestUserCanReviewIterationLogAfterTheRun(t *testing.T) {
	dir := t.TempDir()
	sink := clients.NewFileLogSink(dir, fixedClock{t: time.Date(2026, 6, 20, 9, 30, 0, 0, time.UTC)})

	log, err := sink.OpenIteration(7)
	if err != nil {
		t.Fatalf("opening an iteration log should succeed: %v", err)
	}
	io.WriteString(log, "step 7 output")
	log.Close()

	path := filepath.Join(dir, "iter-0007-20260620-093000.log")
	data, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(data), "step 7 output") {
		t.Fatalf("expected the iteration's output persisted to %s, got %q (err %v)", path, data, err)
	}

	verifyLog, err := sink.OpenVerification(7)
	if err != nil {
		t.Fatalf("opening a verification log should succeed: %v", err)
	}
	io.WriteString(verifyLog, "verifier output")
	verifyLog.Close()

	verifyPath := filepath.Join(dir, "iter-0007-verify-20260620-093000.log")
	verifyData, err := os.ReadFile(verifyPath)
	if err != nil || !strings.Contains(string(verifyData), "verifier output") {
		t.Fatalf("expected verifier output persisted to %s, got %q (err %v)", verifyPath, verifyData, err)
	}
}

func TestInvocationsSharingASecondKeepDistinctIterationLogs(t *testing.T) {
	dir := t.TempDir()
	stamp := fixedClock{t: time.Date(2026, 6, 20, 9, 30, 0, 0, time.UTC)}
	first := clients.NewFileLogSink(dir, stamp)
	second := clients.NewFileLogSink(dir, stamp)

	writeIterationLog(t, first, 1, "first invocation output")
	writeIterationLog(t, second, 1, "second invocation output")

	assertDistinctLogs(t, dir, "first invocation output", "second invocation output")
}

func TestInvocationsSharingASecondKeepDistinctVerificationLogs(t *testing.T) {
	dir := t.TempDir()
	stamp := fixedClock{t: time.Date(2026, 6, 20, 9, 30, 0, 0, time.UTC)}
	first := clients.NewFileLogSink(dir, stamp)
	second := clients.NewFileLogSink(dir, stamp)

	writeVerificationLog(t, first, 1, "first verifier output")
	writeVerificationLog(t, second, 1, "second verifier output")

	assertDistinctLogs(t, dir, "first verifier output", "second verifier output")
}

func writeIterationLog(t *testing.T, sink clients.FileLogSink, iteration int, output string) {
	t.Helper()
	log, err := sink.OpenIteration(iteration)
	if err != nil {
		t.Fatalf("opening iteration %d log should succeed: %v", iteration, err)
	}
	if _, err := io.WriteString(log, output); err != nil {
		t.Fatalf("writing iteration log should succeed: %v", err)
	}
	if err := log.Close(); err != nil {
		t.Fatalf("closing iteration log should succeed: %v", err)
	}
}

func writeVerificationLog(t *testing.T, sink clients.FileLogSink, iteration int, output string) {
	t.Helper()
	log, err := sink.OpenVerification(iteration)
	if err != nil {
		t.Fatalf("opening verification %d log should succeed: %v", iteration, err)
	}
	if _, err := io.WriteString(log, output); err != nil {
		t.Fatalf("writing verification log should succeed: %v", err)
	}
	if err := log.Close(); err != nil {
		t.Fatalf("closing verification log should succeed: %v", err)
	}
}

func assertDistinctLogs(t *testing.T, dir string, want ...string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("reading log dir should succeed: %v", err)
	}
	if len(entries) != len(want) {
		t.Fatalf("expected %d distinct log files, got %d", len(want), len(entries))
	}
	got := make(map[string]bool, len(entries))
	for _, entry := range entries {
		data, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			t.Fatalf("reading log file %s should succeed: %v", entry.Name(), err)
		}
		got[string(data)] = true
	}
	for _, output := range want {
		if !got[output] {
			t.Fatalf("expected a log containing %q, got files %v", output, got)
		}
	}
}

func TestRunnerReportsFailureWhenToolIsMissing(t *testing.T) {
	runner := clients.NewExecCommandRunner()
	inv := models.Invocation{Binary: "definitely-not-a-real-binary-xyz", Args: []string{"exec"}}

	err := runner.Run(context.Background(), inv, io.Discard)

	if err == nil {
		t.Fatal("expected an error when the AI tool binary cannot be found")
	}
}

func TestUserCanFetchLatestDeterminedRelease(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/leonj1/determined/releases/latest" {
			t.Fatalf("unexpected release path %s", r.URL.Path)
		}
		io.WriteString(w, `{
			"tag_name": "v1.0.12",
			"assets": [
				{
					"name": "determined-linux-amd64",
					"browser_download_url": "https://example.com/determined-linux-amd64"
				}
			]
		}`)
	}))
	defer server.Close()
	source := clients.NewGitHubReleaseSource(
		models.Repository{Owner: "leonj1", Name: "determined"},
		models.APIBaseURL(server.URL),
		server.Client(),
	)

	release, err := source.Latest(context.Background())

	if err != nil {
		t.Fatalf("fetching the latest release should succeed: %v", err)
	}
	asset, ok := release.AssetNamed("determined-linux-amd64")
	if release.Version != "v1.0.12" || !ok || asset.URL == "" {
		t.Fatalf("expected latest release asset, got %#v", release)
	}
}

func TestReleaseSourceReportsUnavailableLatestRelease(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "no release", http.StatusNotFound)
	}))
	defer server.Close()
	source := clients.NewGitHubReleaseSource(
		models.Repository{Owner: "leonj1", Name: "determined"},
		models.APIBaseURL(server.URL),
		server.Client(),
	)

	_, err := source.Latest(context.Background())

	if err == nil {
		t.Fatal("release lookup should report HTTP failures")
	}
}

func TestUserCanManageProtocolFiles(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "ANSWERS.md")
	store := clients.NewOsFileStore()

	if store.Exists(path) {
		t.Fatal("protocol file should start absent")
	}
	if err := store.Write(path, "first\n"); err != nil {
		t.Fatalf("writing protocol file should succeed: %v", err)
	}
	if err := store.Append(path, "second\n"); err != nil {
		t.Fatalf("appending protocol file should succeed: %v", err)
	}
	content, err := store.Read(path)
	if err != nil || content != "first\nsecond\n" {
		t.Fatalf("expected appended protocol content, got %q (err %v)", content, err)
	}
	if !store.Exists(path) {
		t.Fatal("protocol file should exist after writing")
	}
	if err := store.Remove(path); err != nil {
		t.Fatalf("removing protocol file should succeed: %v", err)
	}
	if err := store.Remove(path); err != nil {
		t.Fatalf("removing an already-missing protocol file should succeed: %v", err)
	}
}

func TestFileStoreReportsProtocolFileErrors(t *testing.T) {
	dir := t.TempDir()
	store := clients.NewOsFileStore()

	if _, err := store.Read(filepath.Join(dir, "missing.md")); err == nil {
		t.Fatal("reading a missing protocol file should fail")
	}
	if err := store.Write(filepath.Join(dir, "missing", "PLAN.md"), "plan"); err == nil {
		t.Fatal("writing under a missing directory should fail")
	}
	if err := store.Append(dir, "answer"); err == nil {
		t.Fatal("appending to a directory should fail")
	}
}

func TestUserCanAnswerPlanningQuestionFromInput(t *testing.T) {
	var out bytes.Buffer
	prompter := clients.NewStdinPrompter(&out, strings.NewReader("  PostgreSQL  \n"))

	answer, err := prompter.Ask(context.Background(), models.TextPrompt("Database", "Which database?", false))

	if err != nil || answer != "PostgreSQL" {
		t.Fatalf("expected trimmed planning answer, got %q (err %v)", answer, err)
	}
	if !strings.Contains(out.String(), "Which database?") {
		t.Fatalf("expected the question to be shown, got %q", out.String())
	}
}

func TestPrompterReportsClosedInput(t *testing.T) {
	prompter := clients.NewStdinPrompter(io.Discard, strings.NewReader(""))

	_, err := prompter.Ask(context.Background(), models.ConfirmPrompt("Continue", "Continue?", true))

	if err != io.EOF {
		t.Fatalf("expected EOF when no answer is available, got %v", err)
	}
}

func TestPrompterReportsInputReadError(t *testing.T) {
	prompter := clients.NewStdinPrompter(io.Discard, failingReader{})

	_, err := prompter.Ask(context.Background(), models.ConfirmPrompt("Continue", "Continue?", true))

	if err == nil {
		t.Fatal("expected the prompter to report input read errors")
	}
}

func TestSystemClockAdvances(t *testing.T) {
	clock := clients.NewSystemClock()
	before := clock.Now()
	time.Sleep(time.Millisecond)
	if !clock.Now().After(before) {
		t.Fatal("the system clock should move forward")
	}
}

type failingReader struct{}

func (failingReader) Read([]byte) (int, error) {
	return 0, os.ErrPermission
}
