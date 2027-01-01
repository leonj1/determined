package tests

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProjectDocumentationDeclaresDeployment(t *testing.T) {
	content, err := os.ReadFile(filepath.Join("..", "PROJECT.md"))
	if err != nil {
		t.Fatalf("PROJECT.md must exist at the repository root: %v", err)
	}
	document := string(content)

	for _, section := range []string{"## Deployment", "## Environment and secrets"} {
		if !strings.Contains(document, section) {
			t.Errorf("PROJECT.md must contain a %q section", section)
		}
	}

	for _, requirement := range []struct {
		what   string
		needle string
	}{
		{"deployment platform", "GitHub Releases"},
		{"production URL disposition", "Production URL"},
		{"secrets location", "Repository secrets"},
	} {
		if !strings.Contains(document, requirement.needle) {
			t.Errorf("PROJECT.md must document %s (%q)", requirement.what, requirement.needle)
		}
	}

	if !strings.Contains(document, "there is no hosted production environment") {
		t.Error("PROJECT.md must state that there is no hosted production environment")
	}
}
