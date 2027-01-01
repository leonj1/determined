package services

import (
	"strings"
	"testing"

	"determined/src/models"
)

func TestQuizPromptRequiresDistinctChoices(t *testing.T) {
	prompt := quizPrompt(models.Config{ExplanationFile: "EXPLANATION.md", QuizFile: "QUIZ.json"})
	for _, expected := range []string{
		"exactly 4 choices each",
		"distinct answer text",
		"never repeat a choice within a question",
		"extra whitespace",
	} {
		if !strings.Contains(prompt, expected) {
			t.Fatalf("expected quiz prompt to contain %q, got:\n%s", expected, prompt)
		}
	}
}

func TestSpecialistsDoNotReopenAcceptedTradeOffs(t *testing.T) {
	for _, review := range specializedReviewSequence() {
		prompt := specializedReviewPrompt(review)
		for _, expected := range []string{
			"`## Accepted trade-offs`", "Do not report a finding that restates one of them",
			"do not reopen or append a step for it", "Advisory (" + review.name + "):",
		} {
			if !strings.Contains(prompt, expected) {
				t.Fatalf("expected %s prompt to contain %q", review.name, expected)
			}
		}
	}
}
