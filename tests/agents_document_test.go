package tests

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAgentsDocumentContainsRequiredConventionSections(t *testing.T) {
	content := readAgentsDocument(t)
	sections := []string{
		"## I/O Interface Pattern",
		"## Dependency Injection",
		"## Literal Requirements",
		"## Size/Complexity Limits",
		"## Route Discipline",
		"## Type Discipline",
		"## No Static Classes",
		"## Result Types over Exceptions",
		"## Quality Tests",
		"## Project Layout",
		"## Configuration Rules",
		"## Docker/Makefile Dev Loop",
		"## Elegant Objects",
		"## PROJECT.md Directive",
		"## Docs Directive",
	}
	for _, section := range sections {
		t.Run(section, func(t *testing.T) {
			if !strings.Contains(content, section) {
				t.Fatalf("AGENTS.md is missing required section %q", section)
			}
		})
	}
}

func TestAgentsDocumentStatesRequiredConventionRules(t *testing.T) {
	content := readAgentsDocument(t)
	rules := []string{
		"typed value objects over primitives",
		"All Fakes live under tests/",
		"Result types over exceptions",
		"PROJECT.md",
	}
	for _, rule := range rules {
		t.Run(rule, func(t *testing.T) {
			if !strings.Contains(content, rule) {
				t.Fatalf("AGENTS.md is missing required rule %q", rule)
			}
		})
	}
}

func readAgentsDocument(t *testing.T) string {
	t.Helper()
	path := filepath.Join("..", "AGENTS.md")
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(content)
}
