package services

import "strings"

// Step is one checkbox item parsed from a STEPS.md file.
type Step struct {
	// Text is the step's description without the checkbox marker, with any
	// indented continuation lines folded in.
	Text string
	// Purpose is the functional intent from the step's "Purpose:" line —
	// why the step exists in user or system terms — empty when the step
	// has none.
	Purpose string
	// DoneWhen is the acceptance criterion from the step's "Done when:"
	// line, empty when the step has none.
	DoneWhen string
	// Completed reports whether the checkbox was checked ("[x]").
	Completed bool
}

// doneWhenPrefix marks a step's acceptance-criterion line, per the format the
// planning prompts enforce.
const doneWhenPrefix = "Done when:"

// purposePrefix marks a step's functional-intent line, per the format the
// planning prompts enforce.
const purposePrefix = "Purpose:"

// ParseSteps parses checkbox-format STEPS.md content into its steps. The
// protocol asks the planning tool for one `- [ ]` item per step, each ending
// with an indented `Done when:` line stating the acceptance criterion. Lines
// that are not checkbox items or part of one (headings, blank lines, prose)
// are ignored, so surrounding chatter still parses cleanly.
func ParseSteps(content string) []Step {
	var steps []Step
	var cur *Step
	inFence := false
	fenceIndent := ""
	for _, line := range strings.Split(content, "\n") {
		if !inFence {
			if step, ok := checkboxItem(line); ok {
				steps = append(steps, step)
				cur = &steps[len(steps)-1]
				continue
			}
		}
		if cur == nil {
			continue
		}
		trimmed := strings.TrimSpace(line)
		switch {
		case inFence:
			// Inside a fenced code block every line — blank, unindented, or
			// otherwise — belongs to the step, with line breaks preserved.
			// Strip only the fence opener's indentation so the code's own
			// relative indentation survives.
			cur.Text += "\n" + strings.TrimPrefix(line, fenceIndent)
			if strings.HasPrefix(trimmed, "```") {
				inFence = false
			}
		case trimmed == "":
			cur = nil // a blank line ends the current item
		case hasFoldPrefix(trimmed, purposePrefix):
			cur.Purpose = strings.TrimSpace(trimmed[len(purposePrefix):])
		case hasFoldPrefix(trimmed, doneWhenPrefix):
			cur.DoneWhen = strings.TrimSpace(trimmed[len(doneWhenPrefix):])
		case strings.HasPrefix(trimmed, "```"):
			inFence = true
			fenceIndent = line[:len(line)-len(strings.TrimLeft(line, " \t"))]
			cur.Text += "\n" + trimmed
		case isIndented(line):
			cur.Text += " " + trimmed
		default:
			cur = nil // unindented prose or a heading is not part of the item
		}
	}
	return steps
}

// NextIncompleteStep returns the first unchecked step and whether one exists.
func NextIncompleteStep(steps []Step) (Step, bool) {
	if i, ok := NextIncompleteStepIndex(steps); ok {
		return steps[i], true
	}
	return Step{}, false
}

// NextIncompleteStepIndex returns the index of the first unchecked step and
// whether one exists.
func NextIncompleteStepIndex(steps []Step) (int, bool) {
	for i, s := range steps {
		if !s.Completed {
			return i, true
		}
	}
	return -1, false
}

// AllStepsComplete reports whether the list is non-empty and every step is
// checked. An empty or unparseable STEPS.md is deliberately not "complete":
// treating it as done would let a missing or malformed file end a run as
// success.
func AllStepsComplete(steps []Step) bool {
	if len(steps) == 0 {
		return false
	}
	for _, s := range steps {
		if !s.Completed {
			return false
		}
	}
	return true
}

// SkipStep returns content with the index-th checkbox step (in ParseSteps
// order) marked checked, reporting whether that step existed unchecked. The
// traversal mirrors ParseSteps' state machine so fenced code inside a step
// never miscounts the checkboxes.
func SkipStep(content string, index int) (string, bool) {
	return setStepCheckbox(content, index, true)
}

// uncheckStepContent returns content with the index-th checkbox step (in
// ParseSteps order) marked unchecked, reporting whether that step existed
// checked. It shares SkipStep's ParseSteps-aligned traversal, so both [x] and
// [X] count as completed and checkbox lines inside fenced examples are ignored.
func uncheckStepContent(content string, index int) (string, bool) {
	return setStepCheckbox(content, index, false)
}

// setStepCheckbox rewrites the index-th parsed step's checkbox to completed or
// unchecked, reporting whether a change was made. Its traversal mirrors
// ParseSteps: fenced code inside a step is part of that step and never counts
// as a checkbox item, while blank or unindented prose lines end the item.
func setStepCheckbox(content string, index int, completed bool) (string, bool) {
	lines := strings.Split(content, "\n")
	count := -1
	inFence := false
	inItem := false
	for i, line := range lines {
		if !inFence {
			if step, ok := checkboxItem(line); ok {
				count++
				inItem = true
				if count == index {
					if step.Completed == completed {
						return content, false
					}
					if completed {
						lines[i] = strings.Replace(line, "[ ]", "[x]", 1)
					} else {
						lines[i] = uncheckCheckboxLine(line)
					}
					return strings.Join(lines, "\n"), true
				}
				continue
			}
		}
		if !inItem {
			continue
		}
		trimmed := strings.TrimSpace(line)
		switch {
		case inFence:
			if strings.HasPrefix(trimmed, "```") {
				inFence = false
			}
		case trimmed == "":
			inItem = false
		case hasFoldPrefix(trimmed, purposePrefix), hasFoldPrefix(trimmed, doneWhenPrefix):
		case strings.HasPrefix(trimmed, "```"):
			inFence = true
		case isIndented(line):
		default:
			inItem = false
		}
	}
	return content, false
}

// uncheckCheckboxLine clears a completed checkbox marker, accepting both
// lowercase [x] and uppercase [X] as ParseSteps does.
func uncheckCheckboxLine(line string) string {
	i := strings.IndexByte(line, '[')
	if i < 0 || i+2 >= len(line) || line[i+2] != ']' || (line[i+1] != 'x' && line[i+1] != 'X') {
		return line
	}
	return line[:i+1] + " " + line[i+2:]
}

// indexedStep pairs a step with its current index in the parsed list, for
// callers that identify steps by text but still display 1-based numbers.
type indexedStep struct {
	index int
	step  Step
}

// completedTextCounts returns how many completed steps carry each trimmed
// text: the multiset used to match steps across snapshots of a file whose
// list order and length reviewers may change between reads.
func completedTextCounts(steps []Step) map[string]int {
	counts := map[string]int{}
	for _, s := range steps {
		if s.Completed {
			counts[strings.TrimSpace(s.Text)]++
		}
	}
	return counts
}

// completedTextCount returns how many completed steps carry the trimmed text.
func completedTextCount(steps []Step, text string) int {
	return completedTextCounts(steps)[text]
}

// newlyCompletedSteps returns, with their current indexes, the steps in
// current that are completed but have no completed counterpart in before.
// Steps are matched by trimmed TEXT, never by index: insertions and reorders
// renumber the list, so an index snapshot would misalign. Duplicate texts use
// multiset semantics — each completed occurrence in before excuses exactly one
// completed occurrence in current — so checking a second copy of a repeated
// step still counts as new, and a shifted-but-unchanged step never does.
func newlyCompletedSteps(current, before []Step) []indexedStep {
	seen := completedTextCounts(before)
	var fresh []indexedStep
	for i, s := range current {
		if !s.Completed {
			continue
		}
		text := strings.TrimSpace(s.Text)
		if seen[text] > 0 {
			seen[text]--
			continue
		}
		fresh = append(fresh, indexedStep{index: i, step: s})
	}
	return fresh
}

// incompleteStepIndexByText returns the index of the first unchecked step
// whose trimmed text matches, and whether one exists.
func incompleteStepIndexByText(steps []Step, text string) (int, bool) {
	for i, s := range steps {
		if !s.Completed && strings.TrimSpace(s.Text) == text {
			return i, true
		}
	}
	return -1, false
}

// CompletedStepCount returns how many steps are checked complete.
func CompletedStepCount(steps []Step) int {
	n := 0
	for _, s := range steps {
		if s.Completed {
			n++
		}
	}
	return n
}

// checkboxItem parses a markdown checkbox list item ("- [ ] text" or
// "- [x] text"; "*" bullets are accepted too) and reports whether the line was
// one. Bullets without a checkbox, or with an unrecognized mark, are not items.
func checkboxItem(line string) (Step, bool) {
	s := strings.TrimSpace(line)
	rest, ok := strings.CutPrefix(s, "- ")
	if !ok {
		rest, ok = strings.CutPrefix(s, "* ")
	}
	if !ok || len(rest) < 3 || rest[0] != '[' || rest[2] != ']' {
		return Step{}, false
	}
	var completed bool
	switch rest[1] {
	case ' ':
	case 'x', 'X':
		completed = true
	default:
		return Step{}, false
	}
	return Step{Text: strings.TrimSpace(rest[3:]), Completed: completed}, true
}

// hasFoldPrefix reports whether s starts with prefix, ignoring case.
func hasFoldPrefix(s, prefix string) bool {
	return len(s) >= len(prefix) && strings.EqualFold(s[:len(prefix)], prefix)
}

// isIndented reports whether the line starts with whitespace, marking it a
// continuation of the current list item.
func isIndented(line string) bool {
	return line != "" && (line[0] == ' ' || line[0] == '\t')
}
