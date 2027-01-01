package clients

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"strings"

	"determined/src/models"
)

// StdinPrompter asks the user questions on a terminal, reading single-line
// answers from an input stream.
type StdinPrompter struct {
	out     io.Writer
	scanner *bufio.Scanner
}

// NewStdinPrompter constructs a StdinPrompter that prints prompts to out and
// reads answers from in (typically os.Stdout and os.Stdin).
func NewStdinPrompter(out io.Writer, in io.Reader) *StdinPrompter {
	return &StdinPrompter{out: out, scanner: bufio.NewScanner(in)}
}

// Ask prints the question and returns the user's typed answer. Choice prompts
// list their choices with descriptions and keep asking until the answer is one
// of the offered choices. It returns io.EOF if the input stream closes before
// an answer is given (e.g. Ctrl+D).
func (p *StdinPrompter) Ask(_ context.Context, prompt models.UserPrompt) (string, error) {
	p.printPrompt(prompt)
	for {
		if !p.scanner.Scan() {
			if err := p.scanner.Err(); err != nil {
				return "", err
			}
			return "", io.EOF
		}
		answer := strings.TrimSpace(p.scanner.Text())
		if prompt.Kind != models.PromptKindChoice {
			return answer, nil
		}
		if choice, ok := acceptedChoice(prompt, answer); ok {
			return choice, nil
		}
		fmt.Fprintln(p.out, "Please answer with one of the listed choices.")
		fmt.Fprint(p.out, "> ")
	}
}

// printPrompt renders the prompt body followed by any offered choices and
// their descriptions, ending at the input cursor.
func (p *StdinPrompter) printPrompt(prompt models.UserPrompt) {
	fmt.Fprintf(p.out, "\n%s\n", prompt.Body)
	if prompt.Kind == models.PromptKindChoice {
		for _, choice := range prompt.Choices {
			label := choice.Label
			if label == "" {
				label = choice.Value
			}
			if choice.Description == "" {
				fmt.Fprintf(p.out, "  - %s\n", label)
				continue
			}
			fmt.Fprintf(p.out, "  - %s — %s\n", label, choice.Description)
		}
	}
	fmt.Fprint(p.out, "> ")
}

// acceptedChoice matches an answer against the offered choices by value or
// label, ignoring case, and returns the canonical choice value to record.
func acceptedChoice(prompt models.UserPrompt, answer string) (string, bool) {
	if answer == "" {
		return "", prompt.AllowEmpty
	}
	for _, choice := range prompt.Choices {
		if strings.EqualFold(answer, choice.Value) || (choice.Label != "" && strings.EqualFold(answer, choice.Label)) {
			return choice.Value, true
		}
	}
	return "", false
}
