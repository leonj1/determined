package services_test

import (
	"testing"

	"determined/src/services"
)

func TestJourneyTestMissingDiagramIsReported(t *testing.T) {
	doc := services.NewTestsDocument(
		"### Test 1: signup journey\n**Type:** Journey\nUser signs up.\n\n" +
			"### Test 2: login scenario\n**Type:** BDD\n```gherkin\nScenario: login\n```\n")

	missing := doc.JourneyTestsMissingDiagrams()

	if len(missing) != 1 || missing[0] != "### Test 1: signup journey" {
		t.Fatalf("missing = %v, want the journey test heading only", missing)
	}
}

func TestJourneyTestWithDiagramPasses(t *testing.T) {
	doc := services.NewTestsDocument(
		"### Test 1: signup journey\n**Type:** Journey\nUser signs up.\n" +
			"```mermaid\nsequenceDiagram\nUser->>App: signup\n```\n")

	if missing := doc.JourneyTestsMissingDiagrams(); len(missing) != 0 {
		t.Fatalf("missing = %v, want none", missing)
	}
}

func TestUntypedSectionWithGherkinFenceIsNotJourney(t *testing.T) {
	doc := services.NewTestsDocument(
		"### Test 1: login\n```gherkin\nScenario: login\nGiven a user\n```\n")

	if missing := doc.JourneyTestsMissingDiagrams(); len(missing) != 0 {
		t.Fatalf("missing = %v, want none for a Gherkin-only test", missing)
	}
}

func TestUntypedSectionWithoutGherkinCountsAsJourney(t *testing.T) {
	doc := services.NewTestsDocument("### Test 1: browse catalog\nUser browses.\n")

	missing := doc.JourneyTestsMissingDiagrams()

	if len(missing) != 1 || missing[0] != "### Test 1: browse catalog" {
		t.Fatalf("missing = %v, want the untyped journey heading", missing)
	}
}

func TestDiagramFenceWithoutSequenceDiagramDoesNotCount(t *testing.T) {
	doc := services.NewTestsDocument(
		"### Test 1: journey\n**Type:** Journey\n```mermaid\nflowchart TD\nA-->B\n```\n")

	missing := doc.JourneyTestsMissingDiagrams()

	if len(missing) != 1 {
		t.Fatalf("missing = %v, want one — a flowchart is not a sequence diagram", missing)
	}
}

func TestTestWithoutAlignmentVerdictIsReported(t *testing.T) {
	doc := services.NewTestsDocument(
		"### Test 1: signup journey\n**Alignment:** aligned\nUser signs up.\n\n" +
			"### Test 2: login scenario\n```gherkin\nScenario: login\n```\n")

	missing := doc.TestsMissingAlignment()

	if len(missing) != 1 || missing[0] != "### Test 2: login scenario" {
		t.Fatalf("missing = %v, want the unjudged test heading only", missing)
	}
}

func TestEveryAlignmentVerdictSatisfiesTheCheck(t *testing.T) {
	doc := services.NewTestsDocument(
		"### Test 1: a\n**Alignment:** aligned\n\n" +
			"### Test 2: b\n**Alignment:** partial\n**Alignment note:** only covers signup.\n\n" +
			"### Test 3: c\n**Alignment:** misaligned\n**Alignment note:** asserts internals.\n")

	if missing := doc.TestsMissingAlignment(); len(missing) != 0 {
		t.Fatalf("missing = %v, want none — all three carry a verdict", missing)
	}
}

func TestUnknownAlignmentWordDoesNotCountAsAVerdict(t *testing.T) {
	doc := services.NewTestsDocument("### Test 1: a\n**Alignment:** maybe\n")

	if missing := doc.TestsMissingAlignment(); len(missing) != 1 {
		t.Fatalf("missing = %v, want one — `maybe` is not a valid verdict", missing)
	}
}

func TestAlignmentVerdictInsideFencedExampleDoesNotCount(t *testing.T) {
	doc := services.NewTestsDocument(
		"### Test 1: signup journey\n**Type:** Journey\n" +
			"```mermaid\nsequenceDiagram\nUser->>App: signup\n```\n" +
			"Example of the metadata format:\n" +
			"```markdown\n**Alignment:** aligned\n```\n")

	missing := doc.TestsMissingAlignment()

	if len(missing) != 1 || missing[0] != "### Test 1: signup journey" {
		t.Fatalf("missing = %v, want the test — its only verdict is inside the example fence", missing)
	}
}

func TestRealMisalignedVerdictAfterFencedExampleIsReported(t *testing.T) {
	doc := services.NewTestsDocument(
		"### Test 1: signup journey\n**Type:** Journey\n" +
			"```markdown\n**Alignment:** aligned\n**Alignment note:** copied from the example\n```\n" +
			"**Alignment:** misaligned\n" +
			"**Alignment note:** exercises billing, not the signup goal\n")

	if missing := doc.TestsMissingAlignment(); len(missing) != 0 {
		t.Fatalf("missing = %v, want none — the real verdict is outside the example", missing)
	}
	misaligned := doc.MisalignedTests()
	if len(misaligned) != 1 || misaligned[0].Heading != "### Test 1: signup journey" {
		t.Fatalf("misaligned = %v, want the real misaligned verdict", misaligned)
	}
	if misaligned[0].Note != "exercises billing, not the signup goal" {
		t.Fatalf("note = %q, want the real alignment note", misaligned[0].Note)
	}
}

func TestEmptyDocumentHasNoJourneyTests(t *testing.T) {
	if missing := services.NewTestsDocument("").JourneyTestsMissingDiagrams(); len(missing) != 0 {
		t.Fatalf("missing = %v, want none", missing)
	}
}

func TestDocumentReportsTestCountAndJourneyPresence(t *testing.T) {
	doc := services.NewTestsDocument(
		"### Test 1: journey\nUser browses.\n\n" +
			"### Test 2: scenario\n```gherkin\nScenario: search\n```\n")

	if doc.TestCount() != 2 || !doc.HasJourneyTest() {
		t.Fatalf("count=%d journey=%v, want 2 and true", doc.TestCount(), doc.HasJourneyTest())
	}
}

func TestMisalignedTestWithNoteReturnsHeadingAndNote(t *testing.T) {
	doc := services.NewTestsDocument(
		"### Test 1: signup journey\n**Alignment:** misaligned\n" +
			"**Alignment note:** exercises billing, not the signup goal\n")

	misaligned := doc.MisalignedTests()

	if len(misaligned) != 1 {
		t.Fatalf("misaligned = %v, want one entry", misaligned)
	}
	if misaligned[0].Heading != "### Test 1: signup journey" {
		t.Fatalf("heading = %q", misaligned[0].Heading)
	}
	if misaligned[0].Note != "exercises billing, not the signup goal" {
		t.Fatalf("note = %q", misaligned[0].Note)
	}
}

func TestMisalignedTestWithoutNoteReturnsEmptyNote(t *testing.T) {
	doc := services.NewTestsDocument(
		"### Test 1: checkout journey\n**Alignment:** misaligned\nNo note here.\n")

	misaligned := doc.MisalignedTests()

	if len(misaligned) != 1 {
		t.Fatalf("misaligned = %v, want one entry", misaligned)
	}
	if misaligned[0].Note != "" {
		t.Fatalf("note = %q, want empty for a note-free section", misaligned[0].Note)
	}
}

func TestAlignedAndPartialTestsAreNotMisaligned(t *testing.T) {
	doc := services.NewTestsDocument(
		"### Test 1: login\n**Alignment:** aligned\n**Alignment note:** fine\n\n" +
			"### Test 2: search\n**Alignment:** partial\n**Alignment note:** covers half\n")

	if misaligned := doc.MisalignedTests(); len(misaligned) != 0 {
		t.Fatalf("misaligned = %v, want none", misaligned)
	}
}

func TestVerdictFreeSectionIsNotMisaligned(t *testing.T) {
	doc := services.NewTestsDocument(
		"### Test 1: browse catalog\nUser browses.\n\n" +
			"### Test 2: refund journey\n**Alignment:** MISALIGNED\n" +
			"**Alignment note:** proves refunds, goal is checkout\n")

	misaligned := doc.MisalignedTests()

	if len(misaligned) != 1 || misaligned[0].Heading != "### Test 2: refund journey" {
		t.Fatalf("misaligned = %v, want only the case-insensitive misaligned test", misaligned)
	}
}
