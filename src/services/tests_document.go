package services

import (
	"regexp"
	"strings"
)

var testHeadingPattern = regexp.MustCompile(`(?m)^#{2,4}\s+Test\s+\d+`)
var typeLinePattern = regexp.MustCompile(`(?i)\*\*Type:\*\*\s*([^\n]+)`)
var bddTypePattern = regexp.MustCompile(`(?i)bdd|gherkin`)
var journeyTypePattern = regexp.MustCompile(`(?i)journey|end-to-end|end to end|e2e`)
var sequenceDiagramPattern = regexp.MustCompile("(?s)```mermaid\\s*\\n\\s*sequenceDiagram")
var gherkinFencePattern = regexp.MustCompile("```gherkin")
var alignmentLinePattern = regexp.MustCompile(`(?i)\*\*Alignment:\*\*\s*(aligned|partial|misaligned)`)
var alignmentNotePattern = regexp.MustCompile(`(?i)\*\*Alignment note:\*\*\s*([^\n]*)`)

// TestsDocument reads the recommended-tests markdown and answers questions
// about its journey tests.
type TestsDocument struct {
	content string
}

// NewTestsDocument wraps one TESTS.md content string.
func NewTestsDocument(content string) TestsDocument {
	return TestsDocument{content: content}
}

// TestCount returns the number of numbered test sections in the document.
func (d TestsDocument) TestCount() int {
	return len(d.sections())
}

// HasJourneyTest reports whether any test section is a journey test.
func (d TestsDocument) HasJourneyTest() bool {
	for _, section := range d.sections() {
		if d.isJourney(section) {
			return true
		}
	}
	return false
}

// JourneyTestsMissingDiagrams returns the heading line of every journey test
// that lacks a mermaid sequence diagram. A section counts as a journey test
// when its Type line names journey/end-to-end/e2e, or when it names no
// BDD/Gherkin format and carries no Gherkin scenario.
func (d TestsDocument) JourneyTestsMissingDiagrams() []string {
	missing := []string{}
	for _, section := range d.sections() {
		if !d.isJourney(section) {
			continue
		}
		if sequenceDiagramPattern.MatchString(section) {
			continue
		}
		missing = append(missing, strings.SplitN(strings.TrimSpace(section), "\n", 2)[0])
	}
	return missing
}

// UnknownTestType pairs one test section's heading with the `**Type:**` value
// that names no recognized test format.
type UnknownTestType struct {
	Heading string
	Type    string
}

// UnknownTestTypes returns every test section whose explicit `**Type:**` line
// names neither a journey/end-to-end/e2e format nor a BDD/Gherkin format.
// Untyped sections are skipped because there is no Type value to validate.
// These values are never silently discarded: isJourney keeps classifying them
// conservatively so the planner can ask for a correction.
func (d TestsDocument) UnknownTestTypes() []UnknownTestType {
	unknown := []UnknownTestType{}
	for _, section := range d.sections() {
		match := typeLinePattern.FindStringSubmatch(section)
		if match == nil {
			continue
		}
		value := strings.TrimSpace(match[1])
		if bddTypePattern.MatchString(value) || journeyTypePattern.MatchString(value) {
			continue
		}
		unknown = append(unknown, UnknownTestType{
			Heading: strings.SplitN(strings.TrimSpace(section), "\n", 2)[0],
			Type:    value,
		})
	}
	return unknown
}

// TestsMissingAlignment returns the heading line of every test that carries no
// `**Alignment:**` verdict judging it against the plan's functional goal.
func (d TestsDocument) TestsMissingAlignment() []string {
	missing := []string{}
	for _, section := range d.sections() {
		if alignmentLinePattern.MatchString(section) {
			continue
		}
		missing = append(missing, strings.SplitN(strings.TrimSpace(section), "\n", 2)[0])
	}
	return missing
}

// MisalignedTest pairs one misaligned test's heading with the assessor's
// explanation of why it fails to prove the goal.
type MisalignedTest struct {
	Heading string
	Note    string
}

// MisalignedTests returns every test whose `**Alignment:**` verdict is
// misaligned, with its `**Alignment note:**` text. A missing note yields an
// empty Note; verdict-free, aligned, and partial sections are skipped.
func (d TestsDocument) MisalignedTests() []MisalignedTest {
	misaligned := []MisalignedTest{}
	for _, section := range d.sections() {
		match := alignmentLinePattern.FindStringSubmatch(section)
		if match == nil || !strings.EqualFold(match[1], "misaligned") {
			continue
		}
		misaligned = append(misaligned, MisalignedTest{
			Heading: strings.SplitN(strings.TrimSpace(section), "\n", 2)[0],
			Note:    d.alignmentNote(section),
		})
	}
	return misaligned
}

// alignmentNote extracts the trimmed note text, or "" when the line is absent.
func (d TestsDocument) alignmentNote(section string) string {
	match := alignmentNotePattern.FindStringSubmatch(section)
	if match == nil {
		return ""
	}
	return strings.TrimSpace(match[1])
}

// sections splits the document at each `### Test N` heading, dropping any
// preamble before the first test.
func (d TestsDocument) sections() []string {
	indexes := testHeadingPattern.FindAllStringIndex(d.content, -1)
	sections := []string{}
	for i, loc := range indexes {
		end := len(d.content)
		if i+1 < len(indexes) {
			end = indexes[i+1][0]
		}
		sections = append(sections, d.content[loc[0]:end])
	}
	return sections
}

// isJourney classifies one test section. An explicit BDD/Gherkin Type line
// marks a BDD test and an explicit journey/end-to-end/e2e Type line marks a
// journey test. An unrecognized Type value falls back to the section's shape:
// a gherkin fence marks it BDD so a typo cannot force a regeneration pass, and
// anything else stays a journey test conservatively so an unclear type still
// requires its diagram.
func (d TestsDocument) isJourney(section string) bool {
	match := typeLinePattern.FindStringSubmatch(section)
	if match != nil {
		if bddTypePattern.MatchString(match[1]) {
			return false
		}
		if journeyTypePattern.MatchString(match[1]) {
			return true
		}
	}
	return !gherkinFencePattern.MatchString(section)
}
