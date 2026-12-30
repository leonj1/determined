package services_test

import (
	"reflect"
	"testing"

	"determined/src/models"
	"determined/src/services"
)

func TestParseClarifyingQuestionsExtractsButtonChoices(t *testing.T) {
	content := "# Questions\n\n1. How should a failed write be shown?\n" +
		"   - Stay silent — matches the current plan\n" +
		"   - Show browser note — gives visible feedback\n" +
		"2. What wording should the note use?\n"
	want := []models.ClarifyingQuestion{
		{
			Body: "How should a failed write be shown?",
			Choices: []models.PromptChoice{
				{Value: "Stay silent", Label: "Stay silent", Description: "matches the current plan"},
				{Value: "Show browser note", Label: "Show browser note", Description: "gives visible feedback"},
			},
		},
		{Body: "What wording should the note use?"},
	}

	got := services.ParseClarifyingQuestions(content)

	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ParseClarifyingQuestions() = %#v, want %#v", got, want)
	}
}

func TestParseClarifyingQuestionsSupportsChoicesWithoutDescriptions(t *testing.T) {
	content := "- Which database?\n  - SQLite\n  - PostgreSQL\n"
	want := []models.ClarifyingQuestion{{
		Body: "Which database?",
		Choices: []models.PromptChoice{
			{Value: "SQLite", Label: "SQLite"},
			{Value: "PostgreSQL", Label: "PostgreSQL"},
		},
	}}

	got := services.ParseClarifyingQuestions(content)

	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ParseClarifyingQuestions() = %#v, want %#v", got, want)
	}
}

func TestParseClarifyingQuestionsRecognizesIndentedLaterQuestion(t *testing.T) {
	content := "1. Which database?\n" +
		"   - SQLite\n" +
		"      - PostgreSQL\n" +
		"  2. Should migrations run automatically?\n" +
		"     - Yes\n" +
		"     - No\n"
	want := []models.ClarifyingQuestion{
		{
			Body: "Which database?",
			Choices: []models.PromptChoice{
				{Value: "SQLite", Label: "SQLite"},
				{Value: "PostgreSQL", Label: "PostgreSQL"},
			},
		},
		{
			Body: "Should migrations run automatically?",
			Choices: []models.PromptChoice{
				{Value: "Yes", Label: "Yes"},
				{Value: "No", Label: "No"},
			},
		},
	}

	got := services.ParseClarifyingQuestions(content)

	if !reflect.DeepEqual(got, want) {
		t.Fatalf("ParseClarifyingQuestions() = %#v, want %#v", got, want)
	}
}

func TestParseQuestionsHandlesListStyles(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want []string
	}{
		{
			name: "numbered with dot",
			in:   "1. What database?\n2. Auth required?\n",
			want: []string{"What database?", "Auth required?"},
		},
		{
			name: "numbered with paren",
			in:   "1) First?\n2) Second?",
			want: []string{"First?", "Second?"},
		},
		{
			name: "bulleted",
			in:   "- Dash one?\n* Star two?",
			want: []string{"Dash one?", "Star two?"},
		},
		{
			name: "ignores prose and headings around the list",
			in:   "# Questions\n\nHere are my questions:\n\n1. Real question?\n\nThanks!",
			want: []string{"Real question?"},
		},
		{
			name: "indented list items",
			in:   "  1. Indented?\n    - Also indented?",
			want: []string{"Indented?", "Also indented?"},
		},
		{
			name: "no list items",
			in:   "I have no questions, the plan is clear.",
			want: nil,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := services.ParseQuestions(c.in)
			if !reflect.DeepEqual(got, c.want) {
				t.Fatalf("ParseQuestions(%q) = %#v, want %#v", c.in, got, c.want)
			}
		})
	}
}

func TestRefinementIssuesTreatsNoneAsDone(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want []string
	}{
		{"bare none", "NONE", nil},
		{"lowercase none in list", "- none", nil},
		{"numbered none", "1. None", nil},
		{"prose with no list", "All steps look good to me.", nil},
		{"empty", "", nil},
		{"blocking findings", "1. BLOCKING: Build the whole backend\n2. BLOCKING: Build the whole frontend", []string{"Build the whole backend", "Build the whole frontend"}},
		{"review bullet finding", "- Specify the expected totals for two currencies.", []string{"Specify the expected totals for two currencies."}},
		{"none item does not hide later finding", "- NONE\n- Build everything", []string{"Build everything"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := services.RefinementIssues(c.in)
			if !reflect.DeepEqual(got, c.want) {
				t.Fatalf("RefinementIssues(%q) = %#v, want %#v", c.in, got, c.want)
			}
		})
	}
}
