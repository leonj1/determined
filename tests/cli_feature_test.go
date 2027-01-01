package tests

// Executable Gherkin regression coverage for core CLI journeys. Every
// .feature file under tests/features is parsed by the small runner below and
// each step is bound to a behavior assertion against the compiled determined
// binary. `go test ./...` (and therefore Dockerfile.test / `make test`) runs
// these scenarios; undefined, ambiguous, or malformed steps fail the test.

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
	"unicode"
)

type featureDocument struct {
	Name      string
	Path      string
	Scenarios []featureScenario
}

type featureScenario struct {
	Name  string
	Line  int
	Steps []featureStep
}

type featureStep struct {
	Keyword string
	Kind    string
	Text    string
	Line    int
}

type stepDefinition struct {
	pattern *regexp.Regexp
	run     func(*cliJourney, []string) error
}

type cliJourney struct {
	binary   string
	home     string
	workDir  string
	ran      bool
	exitCode int
	stdout   string
	stderr   string
}

// TestCoreCLIGherkinScenarios discovers and executes every tracked .feature
// file, failing when none exist so the coverage cannot silently disappear.
func TestCoreCLIGherkinScenarios(t *testing.T) {
	binary := buildFeatureCLI(t)
	documents, err := loadFeatureDocuments("features")
	if err != nil {
		t.Fatal(err)
	}
	definitions := cliStepDefinitions()
	for _, document := range documents {
		t.Run(document.Name, func(t *testing.T) {
			for _, scenario := range document.Scenarios {
				runFeatureScenario(t, binary, document.Path, scenario, definitions)
			}
		})
	}
}

func buildFeatureCLI(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatalf("resolve repository root: %v", err)
	}
	binary := filepath.Join(t.TempDir(), "determined")
	command := exec.Command("go", "build", "-o", binary, "./cmd/determined")
	command.Dir = root
	output, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("build determined CLI for feature scenarios: %v\n%s", err, output)
	}
	return binary
}

func runFeatureScenario(t *testing.T, binary, path string, scenario featureScenario, definitions []stepDefinition) {
	t.Helper()
	t.Run(scenario.Name, func(t *testing.T) {
		journey := newCLIJourney(t, binary)
		for _, step := range scenario.Steps {
			definition, matches, err := matchStep(definitions, step.Text)
			if err != nil {
				t.Fatalf("%s:%d: %v", path, step.Line, err)
			}
			if err := definition.run(journey, matches); err != nil {
				t.Fatalf("%s:%d: %s %s: %v", path, step.Line, step.Keyword, step.Text, err)
			}
		}
	})
}

func matchStep(definitions []stepDefinition, text string) (stepDefinition, []string, error) {
	var found stepDefinition
	var matches []string
	count := 0
	for _, definition := range definitions {
		current := definition.pattern.FindStringSubmatch(text)
		if current == nil {
			continue
		}
		found = definition
		matches = current
		count++
	}
	if count == 0 {
		return stepDefinition{}, nil, fmt.Errorf("undefined step %q", text)
	}
	if count > 1 {
		return stepDefinition{}, nil, fmt.Errorf("ambiguous step %q matches %d definitions", text, count)
	}
	return found, matches, nil
}

func loadFeatureDocuments(directory string) ([]featureDocument, error) {
	paths, err := featureFilePaths(directory)
	if err != nil {
		return nil, err
	}
	documents := make([]featureDocument, 0, len(paths))
	for _, path := range paths {
		document, err := parseFeatureDocument(path)
		if err != nil {
			return nil, err
		}
		documents = append(documents, document)
	}
	return documents, nil
}

func featureFilePaths(directory string) ([]string, error) {
	var paths []string
	err := filepath.WalkDir(directory, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".feature") {
			paths = append(paths, path)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("find .feature files in %s: %w", directory, err)
	}
	if len(paths) == 0 {
		return nil, fmt.Errorf("no .feature scenarios found under %s", directory)
	}
	sort.Strings(paths)
	return paths, nil
}

func parseFeatureDocument(path string) (featureDocument, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return featureDocument{}, fmt.Errorf("read feature %s: %w", path, err)
	}
	document := featureDocument{Path: path}
	for index, rawLine := range strings.Split(string(raw), "\n") {
		line := strings.TrimSpace(strings.TrimPrefix(rawLine, "\uFEFF"))
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if err := parseFeatureLine(&document, line, path, index+1); err != nil {
			return featureDocument{}, err
		}
	}
	if err := validateFeatureDocument(document); err != nil {
		return featureDocument{}, err
	}
	return document, nil
}

func parseFeatureLine(document *featureDocument, line, path string, lineNumber int) error {
	switch {
	case strings.HasPrefix(line, "Feature:"):
		return parseFeatureName(document, line, path, lineNumber)
	case strings.HasPrefix(line, "Scenario:"):
		return parseScenarioHeader(document, line, path, lineNumber)
	default:
		return parseStepLine(document, line, path, lineNumber)
	}
}

func parseFeatureName(document *featureDocument, line, path string, lineNumber int) error {
	if document.Name != "" {
		return featureError(path, lineNumber, "multiple Feature declarations")
	}
	name := strings.TrimSpace(strings.TrimPrefix(line, "Feature:"))
	if name == "" {
		return featureError(path, lineNumber, "Feature needs a name")
	}
	document.Name = name
	return nil
}

func parseScenarioHeader(document *featureDocument, line, path string, lineNumber int) error {
	if document.Name == "" {
		return featureError(path, lineNumber, "Scenario appears before Feature")
	}
	name := strings.TrimSpace(strings.TrimPrefix(line, "Scenario:"))
	if name == "" {
		return featureError(path, lineNumber, "Scenario needs a name")
	}
	document.Scenarios = append(document.Scenarios, featureScenario{Name: name, Line: lineNumber})
	return nil
}

func parseStepLine(document *featureDocument, line, path string, lineNumber int) error {
	keyword, text, ok := splitStepKeyword(line)
	if !ok {
		return featureError(path, lineNumber, fmt.Sprintf("unrecognized line %q", line))
	}
	if text == "" {
		return featureError(path, lineNumber, keyword+" step needs text")
	}
	if len(document.Scenarios) == 0 {
		return featureError(path, lineNumber, keyword+" appears before Scenario")
	}
	scenario := &document.Scenarios[len(document.Scenarios)-1]
	kind, err := resolveStepKind(keyword, scenario.Steps, path, lineNumber)
	if err != nil {
		return err
	}
	scenario.Steps = append(scenario.Steps, featureStep{Keyword: keyword, Kind: kind, Text: text, Line: lineNumber})
	return nil
}

func splitStepKeyword(line string) (string, string, bool) {
	for _, keyword := range []string{"Given", "When", "Then", "And", "But"} {
		prefix := keyword + " "
		if strings.HasPrefix(line, prefix) {
			return keyword, strings.TrimSpace(strings.TrimPrefix(line, prefix)), true
		}
	}
	return "", "", false
}

func resolveStepKind(keyword string, steps []featureStep, path string, lineNumber int) (string, error) {
	switch keyword {
	case "Given":
		return "given", nil
	case "When":
		return "when", nil
	case "Then":
		return "then", nil
	}
	if len(steps) == 0 {
		return "", featureError(path, lineNumber, keyword+" step cannot start a Scenario")
	}
	return steps[len(steps)-1].Kind, nil
}

func validateFeatureDocument(document featureDocument) error {
	if document.Name == "" {
		return fmt.Errorf("%s: missing Feature declaration", document.Path)
	}
	if len(document.Scenarios) == 0 {
		return fmt.Errorf("%s: Feature has no Scenarios", document.Path)
	}
	for _, scenario := range document.Scenarios {
		if err := validateFeatureScenario(document.Path, scenario); err != nil {
			return err
		}
	}
	return nil
}

func validateFeatureScenario(path string, scenario featureScenario) error {
	missing := missingStepKinds(scenario)
	if len(missing) == 0 {
		return nil
	}
	return featureError(path, scenario.Line,
		fmt.Sprintf("Scenario %q is missing %s steps", scenario.Name, strings.Join(missing, ", ")))
}

func missingStepKinds(scenario featureScenario) []string {
	present := map[string]bool{}
	for _, step := range scenario.Steps {
		present[step.Kind] = true
	}
	var missing []string
	for _, kind := range []string{"given", "when", "then"} {
		if !present[kind] {
			missing = append(missing, kind)
		}
	}
	return missing
}

func featureError(path string, line int, message string) error {
	return fmt.Errorf("%s:%d: %s", path, line, message)
}

func newCLIJourney(t *testing.T, binary string) *cliJourney {
	t.Helper()
	return &cliJourney{binary: binary, home: t.TempDir(), workDir: t.TempDir()}
}

func (j *cliJourney) run(args []string) error {
	command := exec.Command(j.binary, args...)
	command.Dir = j.workDir
	command.Env = environmentWithHome(j.home)
	var stdout, stderr bytes.Buffer
	command.Stdout = &stdout
	command.Stderr = &stderr
	j.ran = true
	err := command.Run()
	j.stdout = stdout.String()
	j.stderr = stderr.String()
	code, err := exitCodeFor(err)
	if err != nil {
		return err
	}
	j.exitCode = code
	return nil
}

func environmentWithHome(home string) []string {
	environment := make([]string, 0, len(os.Environ())+1)
	for _, entry := range os.Environ() {
		if strings.HasPrefix(entry, "HOME=") {
			continue
		}
		environment = append(environment, entry)
	}
	return append(environment, "HOME="+home)
}

func exitCodeFor(err error) (int, error) {
	if err == nil {
		return 0, nil
	}
	var exitError *exec.ExitError
	if errors.As(err, &exitError) {
		return exitError.ExitCode(), nil
	}
	return 0, fmt.Errorf("run determined CLI: %w", err)
}

func splitCommandLine(command string) ([]string, error) {
	var args []string
	var token strings.Builder
	inToken := false
	quote := rune(0)
	for _, current := range command {
		if quote != 0 {
			if current == quote {
				quote = 0
				continue
			}
			token.WriteRune(current)
			inToken = true
			continue
		}
		switch {
		case current == '"' || current == '\'':
			quote = current
			inToken = true
		case unicode.IsSpace(current):
			if inToken {
				args = append(args, token.String())
				token.Reset()
				inToken = false
			}
		default:
			token.WriteRune(current)
			inToken = true
		}
	}
	if quote != 0 {
		return nil, fmt.Errorf("unterminated quote in %q", command)
	}
	if inToken {
		args = append(args, token.String())
	}
	return args, nil
}

func cliStepDefinitions() []stepDefinition {
	return []stepDefinition{
		newStepDefinition(`^the determined CLI binary is available$`, assertBinaryAvailable),
		newStepDefinition(`^no determined session is running$`, assertNoLiveSession),
		newStepDefinition(`^the user runs "(.+)"$`, runCLIFromStep),
		newStepDefinition(`^the CLI exits with code ([0-9]+)$`, assertExitCode),
		newStepDefinition(`^stdout contains "(.+)"$`, assertStdoutContains),
		newStepDefinition(`^stderr contains "(.+)"$`, assertStderrContains),
		newStepDefinition(`^stdout matches "(.+)"$`, assertStdoutMatches),
		newStepDefinition(`^stderr matches "(.+)"$`, assertStderrMatches),
		newStepDefinition(`^stdout is empty$`, assertStdoutEmpty),
		newStepDefinition(`^stderr is empty$`, assertStderrEmpty),
	}
}

func newStepDefinition(pattern string, run func(*cliJourney, []string) error) stepDefinition {
	return stepDefinition{pattern: regexp.MustCompile(pattern), run: run}
}

func assertBinaryAvailable(journey *cliJourney, _ []string) error {
	info, err := os.Stat(journey.binary)
	if err != nil {
		return fmt.Errorf("determined binary is not available: %w", err)
	}
	if info.IsDir() || info.Mode()&0o111 == 0 {
		return fmt.Errorf("%s is not executable", journey.binary)
	}
	return nil
}

func assertNoLiveSession(journey *cliJourney, _ []string) error {
	path := filepath.Join(journey.home, ".determined", "session.json")
	if _, err := os.Stat(path); err == nil {
		return fmt.Errorf("unexpected session record at %s", path)
	} else if !os.IsNotExist(err) {
		return err
	}
	return nil
}

func runCLIFromStep(journey *cliJourney, matches []string) error {
	args, err := splitCommandLine(matches[1])
	if err != nil {
		return err
	}
	if len(args) == 0 || args[0] != "determined" {
		return fmt.Errorf("command must start with %q: %q", "determined", matches[1])
	}
	return journey.run(args[1:])
}

func assertExitCode(journey *cliJourney, matches []string) error {
	if !journey.ran {
		return fmt.Errorf("no CLI command has run")
	}
	want, err := strconv.Atoi(matches[1])
	if err != nil {
		return fmt.Errorf("invalid exit code %q: %w", matches[1], err)
	}
	if journey.exitCode != want {
		return fmt.Errorf("exit code = %d, want %d (stdout=%q, stderr=%q)",
			journey.exitCode, want, journey.stdout, journey.stderr)
	}
	return nil
}

func assertStdoutContains(journey *cliJourney, matches []string) error {
	return assertStreamContains(journey, "stdout", journey.stdout, matches[1])
}

func assertStderrContains(journey *cliJourney, matches []string) error {
	return assertStreamContains(journey, "stderr", journey.stderr, matches[1])
}

func assertStdoutMatches(journey *cliJourney, matches []string) error {
	return assertStreamMatches(journey, "stdout", journey.stdout, matches[1])
}

func assertStderrMatches(journey *cliJourney, matches []string) error {
	return assertStreamMatches(journey, "stderr", journey.stderr, matches[1])
}

func assertStdoutEmpty(journey *cliJourney, _ []string) error {
	return assertStreamEmpty(journey, "stdout", journey.stdout)
}

func assertStderrEmpty(journey *cliJourney, _ []string) error {
	return assertStreamEmpty(journey, "stderr", journey.stderr)
}

func assertStreamContains(journey *cliJourney, stream, contents, expected string) error {
	if !journey.ran {
		return fmt.Errorf("no CLI command has run")
	}
	if !strings.Contains(contents, expected) {
		return fmt.Errorf("%s = %q, want it to contain %q", stream, contents, expected)
	}
	return nil
}

func assertStreamMatches(journey *cliJourney, stream, contents, pattern string) error {
	if !journey.ran {
		return fmt.Errorf("no CLI command has run")
	}
	matched, err := regexp.MatchString(pattern, contents)
	if err != nil {
		return fmt.Errorf("invalid %s pattern %q: %w", stream, pattern, err)
	}
	if !matched {
		return fmt.Errorf("%s = %q, want match for %q", stream, contents, pattern)
	}
	return nil
}

func assertStreamEmpty(journey *cliJourney, stream, contents string) error {
	if !journey.ran {
		return fmt.Errorf("no CLI command has run")
	}
	if contents != "" {
		return fmt.Errorf("%s = %q, want empty", stream, contents)
	}
	return nil
}
