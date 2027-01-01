package tests

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRepositoryRootCarriesBothAgentConventionDocuments(t *testing.T) {
	root := agentDocsRepositoryRoot(t)
	for _, name := range []string{"CLAUDE.md", "AGENTS.md"} {
		content := agentDocument(t, filepath.Join(root, name))
		if !strings.Contains(content, "# Jose's Personal Conventions") {
			t.Fatalf("%s should carry the personal conventions, got %q", name, content)
		}
	}
}

func TestRootClaudeDocumentCarriesFullConventionDetails(t *testing.T) {
	claude := agentDocument(t, filepath.Join(agentDocsRepositoryRoot(t), "CLAUDE.md"))

	for _, topic := range []string{
		"https://github.com/leonj1/open-doc-format",
		"Route Discipline",
		"No Static Classes",
		"Result Types",
		"Quality Tests",
		"Configuration",
		"Elegant Objects",
	} {
		if !strings.Contains(claude, topic) {
			t.Fatalf("CLAUDE.md should document %q, got %q", topic, claude)
		}
	}
}

func agentDocsRepositoryRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatalf("resolve repository root: %v", err)
	}
	return root
}

func agentDocument(t *testing.T, path string) string {
	t.Helper()
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(content)
}
