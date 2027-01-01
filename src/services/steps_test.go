package services_test

import (
	"reflect"
	"strings"
	"testing"

	"determined/src/services"
)

func TestParseSteps(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want []services.Step
	}{
		{
			name: "completed and incomplete steps with done-when lines",
			in: "# STEPS\n\n" +
				"- [x] 1. Ship the parser.\n" +
				"  Done when: `go test ./...` passes.\n\n" +
				"- [ ] 2. Wire it into the loop.\n" +
				"  Done when: each iteration embeds the next step.\n",
			want: []services.Step{
				{Text: "1. Ship the parser.", DoneWhen: "`go test ./...` passes.", Completed: true},
				{Text: "2. Wire it into the loop.", DoneWhen: "each iteration embeds the next step.", Completed: false},
			},
		},
		{
			name: "uppercase X counts as completed",
			in:   "- [X] Done already.",
			want: []services.Step{{Text: "Done already.", Completed: true}},
		},
		{
			name: "step without a done-when line",
			in:   "- [ ] Just do it.",
			want: []services.Step{{Text: "Just do it.", Completed: false}},
		},
		{
			name: "purpose line is captured, not folded into text",
			in: "- [ ] Add message payloads to a queue.\n" +
				"  Purpose: Email messages are throttled to prevent DDOS.\n" +
				"  Done when: burst of 100 sends drains at the configured rate.\n",
			want: []services.Step{{
				Text:     "Add message payloads to a queue.",
				Purpose:  "Email messages are throttled to prevent DDOS.",
				DoneWhen: "burst of 100 sends drains at the configured rate.",
			}},
		},
		{
			name: "purpose prefix matches case-insensitively",
			in: "- [ ] Do the thing.\n" +
				"  purpose: users see progress without refreshing.\n",
			want: []services.Step{{
				Text:    "Do the thing.",
				Purpose: "users see progress without refreshing.",
			}},
		},
		{
			name: "indented continuation lines fold into the text",
			in: "- [ ] A step whose description\n" +
				"  spills onto a second line.\n" +
				"  Done when: it parses.\n",
			want: []services.Step{{
				Text:     "A step whose description spills onto a second line.",
				DoneWhen: "it parses.",
			}},
		},
		{
			name: "fenced code block keeps line breaks and survives blank lines",
			in: "- [ ] Add the CSS block:\n" +
				"  ```css\n" +
				"  :root { --bg: #101418; }\n" +
				"\n" +
				"  .card { color: var(--fg); }\n" +
				"  ```\n" +
				"  Done when: `go build` passes.\n",
			want: []services.Step{{
				Text: "Add the CSS block:\n```css\n:root { --bg: #101418; }\n\n" +
					".card { color: var(--fg); }\n```",
				DoneWhen: "`go build` passes.",
			}},
		},
		{
			name: "fenced code keeps its own indentation beyond the fence's",
			in: "- [ ] Add the function:\n" +
				"  ```js\n" +
				"  function f() {\n" +
				"    if (x) {\n" +
				"      return 1;\n" +
				"    }\n" +
				"  }\n" +
				"  ```\n" +
				"  Done when: it renders indented.\n",
			want: []services.Step{{
				Text: "Add the function:\n```js\nfunction f() {\n  if (x) {\n" +
					"    return 1;\n  }\n}\n```",
				DoneWhen: "it renders indented.",
			}},
		},
		{
			name: "nested shorter backtick fence stays inside the block",
			in: "- [ ] Step with a code block:\n" +
				"  ````markdown\n" +
				"  ```go\n" +
				"  func foo() {}\n" +
				"  ```\n" +
				"  ````\n" +
				"  Done when: nested fences survive.\n",
			want: []services.Step{{
				Text:     "Step with a code block:\n````markdown\n```go\nfunc foo() {}\n```\n````",
				DoneWhen: "nested fences survive.",
			}},
		},
		{
			name: "shorter or mismatched closing fence does not end the block",
			in: "- [ ] Step:\n" +
				"  ```go\n" +
				"  ```js\n" +
				"  still code\n" +
				"  ```\n" +
				"  Done when: real close found.\n",
			want: []services.Step{{
				Text:     "Step:\n```go\n```js\nstill code\n```",
				DoneWhen: "real close found.",
			}},
		},
		{
			name: "fenced checkbox inside a nested fence is not parsed as a step",
			in: "- [ ] Step with an example:\n" +
				"  ````markdown\n" +
				"  ```\n" +
				"  - [ ] not a real step\n" +
				"  ```\n" +
				"  ````\n" +
				"  Done when: only one step.\n",
			want: []services.Step{{
				Text:     "Step with an example:\n````markdown\n```\n- [ ] not a real step\n```\n````",
				DoneWhen: "only one step.",
			}},
		},
		{
			name: "closing fence with the opening info string ends the block",
			in: "- [ ] Step:\n" +
				"  ```go\n" +
				"  code\n" +
				"  ```go\n" +
				"  Done when: matched close works.\n",
			want: []services.Step{{
				Text:     "Step:\n```go\ncode\n```go",
				DoneWhen: "matched close works.",
			}},
		},
		{
			name: "done-when prefix matches case-insensitively",
			in:   "- [ ] Step.\n  done when: tests pass.",
			want: []services.Step{{Text: "Step.", DoneWhen: "tests pass."}},
		},
		{
			name: "star bullets are accepted",
			in:   "* [ ] Star step.\n  Done when: parsed.",
			want: []services.Step{{Text: "Star step.", DoneWhen: "parsed."}},
		},
		{
			name: "malformed lines are ignored",
			in: "# Heading\n\nSome prose.\n\n" +
				"- plain bullet without a checkbox\n" +
				"- [y] unknown mark\n" +
				"- []no space in the box\n" +
				"- [ ] The one real step.\n",
			want: []services.Step{{Text: "The one real step.", Completed: false}},
		},
		{
			name: "done-when after a blank line belongs to no step",
			in:   "- [ ] Step.\n\nDone when: orphaned criterion.\n",
			want: []services.Step{{Text: "Step.", Completed: false}},
		},
		{
			name: "unindented prose ends the item",
			in:   "- [ ] Step.\nThis paragraph is not part of the step.\n  Done when: never attached.\n",
			want: []services.Step{{Text: "Step.", Completed: false}},
		},
		{
			name: "empty input",
			in:   "",
			want: nil,
		},
		{
			name: "no checkbox items at all",
			in:   "Just a plain file\nwith prose and\n1. an ordered list.",
			want: nil,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := services.ParseSteps(c.in)
			if !reflect.DeepEqual(got, c.want) {
				t.Fatalf("ParseSteps(%q) = %#v, want %#v", c.in, got, c.want)
			}
		})
	}
}

func TestNextIncompleteStep(t *testing.T) {
	cases := []struct {
		name     string
		steps    []services.Step
		want     services.Step
		wantFind bool
	}{
		{
			name: "first unchecked step wins",
			steps: []services.Step{
				{Text: "one", Completed: true},
				{Text: "two", DoneWhen: "tests pass"},
				{Text: "three"},
			},
			want:     services.Step{Text: "two", DoneWhen: "tests pass"},
			wantFind: true,
		},
		{
			name:     "all complete finds nothing",
			steps:    []services.Step{{Text: "one", Completed: true}},
			wantFind: false,
		},
		{
			name:     "empty list finds nothing",
			steps:    nil,
			wantFind: false,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, ok := services.NextIncompleteStep(c.steps)
			if ok != c.wantFind || !reflect.DeepEqual(got, c.want) {
				t.Fatalf("NextIncompleteStep(%#v) = %#v, %v; want %#v, %v",
					c.steps, got, ok, c.want, c.wantFind)
			}
		})
	}
}

func TestCompletedStepCount(t *testing.T) {
	cases := []struct {
		name  string
		steps []services.Step
		want  int
	}{
		{
			name:  "counts only checked steps",
			steps: []services.Step{{Text: "one", Completed: true}, {Text: "two"}, {Text: "three", Completed: true}},
			want:  2,
		},
		{
			name:  "none checked",
			steps: []services.Step{{Text: "one"}, {Text: "two"}},
			want:  0,
		},
		{
			name:  "empty list",
			steps: nil,
			want:  0,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := services.CompletedStepCount(c.steps); got != c.want {
				t.Fatalf("CompletedStepCount(%#v) = %d, want %d", c.steps, got, c.want)
			}
		})
	}
}

func TestAllStepsComplete(t *testing.T) {
	cases := []struct {
		name  string
		steps []services.Step
		want  bool
	}{
		{
			name:  "all checked",
			steps: []services.Step{{Text: "one", Completed: true}, {Text: "two", Completed: true}},
			want:  true,
		},
		{
			name:  "one unchecked",
			steps: []services.Step{{Text: "one", Completed: true}, {Text: "two"}},
			want:  false,
		},
		{
			name:  "empty list is not complete",
			steps: nil,
			want:  false,
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := services.AllStepsComplete(c.steps); got != c.want {
				t.Fatalf("AllStepsComplete(%#v) = %v, want %v", c.steps, got, c.want)
			}
		})
	}
}

func TestSkipStepIgnoresCheckboxesInsideNestedFence(t *testing.T) {
	in := "- [x] First.\n" +
		"- [ ] Second:\n" +
		"  ````markdown\n" +
		"  ```\n" +
		"  - [ ] fenced checkbox\n" +
		"  ```\n" +
		"  ````\n" +
		"- [ ] Third.\n"
	want := strings.Replace(in, "- [ ] Third.", "- [x] Third.", 1)
	got, ok := services.SkipStep(in, 2)
	if !ok {
		t.Fatalf("SkipStep(...) = %q, false; want true", got)
	}
	if got != want {
		t.Fatalf("SkipStep(...) = %q, want %q", got, want)
	}
}
