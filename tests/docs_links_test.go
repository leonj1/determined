package tests

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// markdownLinkPattern captures the destination of a markdown link:
// [label](destination). Issue #82 reported README.md linking PLANNING.md while
// that file was missing from the repository.
var markdownLinkPattern = regexp.MustCompile(`\[[^\]]+\]\(([^)\s]+)\)`)

// TestReadmeLocalMarkdownLinksExist guards the documentation links readers
// follow from README.md: every relative markdown target must exist at the
// repository root, so the "Going deeper" list cannot point at a missing file
// again.
func TestReadmeLocalMarkdownLinksExist(t *testing.T) {
	readme, err := os.ReadFile(filepath.Join("..", "README.md"))
	if err != nil {
		t.Fatalf("could not read README.md: %v", err)
	}
	checked := 0
	for _, match := range markdownLinkPattern.FindAllStringSubmatch(string(readme), -1) {
		target := localMarkdownTarget(match[1])
		if target == "" {
			continue
		}
		checked++
		if _, err := os.Stat(filepath.Join("..", filepath.FromSlash(target))); err != nil {
			t.Errorf("README.md links to %q, but %s does not exist in the repository: %v", match[1], target, err)
		}
	}
	if checked == 0 {
		t.Fatal("README.md has no local markdown links to verify")
	}
}

// TestPlanningDocumentCoversLinkedTopics asserts the document README.md sends
// readers to for planning details is real documentation, not a placeholder.
func TestPlanningDocumentCoversLinkedTopics(t *testing.T) {
	planning, err := os.ReadFile(filepath.Join("..", "PLANNING.md"))
	if err != nil {
		t.Fatalf("PLANNING.md is linked from README.md and must exist: %v", err)
	}
	document := strings.ToLower(string(planning))
	for _, topic := range []string{"--plan", "interview", "refine", "criteria.md"} {
		if !strings.Contains(document, topic) {
			t.Errorf("PLANNING.md should document %q, which README.md advertises it covers", topic)
		}
	}
}

// localMarkdownTarget returns the repository-relative path of a relative
// markdown link, or "" for external URLs, in-page anchors, and non-doc targets.
func localMarkdownTarget(link string) string {
	if strings.HasPrefix(link, "#") ||
		strings.Contains(link, "://") ||
		strings.HasPrefix(link, "mailto:") {
		return ""
	}
	target, _, _ := strings.Cut(link, "#")
	if !strings.HasSuffix(target, ".md") {
		return ""
	}
	return target
}
