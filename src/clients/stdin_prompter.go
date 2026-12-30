package clients

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"strings"
	"sync"

	"determined/src/models"
)

// StdinPrompter asks the user questions on a terminal, reading single-line
// answers from an input stream.
type StdinPrompter struct {
	out     io.Writer
	scanner *bufio.Scanner
	mu      sync.Mutex
	pending chan lineResult
}

// lineResult is one completed line read from the input stream.
type lineResult struct {
	text string
	err  error
}

// NewStdinPrompter constructs a StdinPrompter that prints prompts to out and
// reads answers from in (typically os.Stdout and os.Stdin).
func NewStdinPrompter(out io.Writer, in io.Reader) *StdinPrompter {
	return &StdinPrompter{out: out, scanner: bufio.NewScanner(in)}
}

// Ask prints the question and returns the user's typed answer. It returns
// ctx.Err() if the context is cancelled while waiting for input, and io.EOF if
// the input stream closes before an answer is given (e.g. Ctrl+D).
func (p *StdinPrompter) Ask(ctx context.Context, prompt models.UserPrompt) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	fmt.Fprintf(p.out, "\n%s\n> ", prompt.Body)
	result := p.readLine()
	select {
	case <-ctx.Done():
		p.discardReady(result)
		return "", ctx.Err()
	case line := <-result:
		p.clear(result)
		return line.text, line.err
	}
}

// readLine starts at most one scan at a time; a cancelled prompt leaves any
// still-blocked scan pending so a later prompt reuses it instead of racing the
// scanner. Retaining the pending scan costs one goroutine until input arrives.
func (p *StdinPrompter) readLine() chan lineResult {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.pending != nil {
		return p.pending
	}
	p.pending = make(chan lineResult, 1)
	go p.scanLine(p.pending)
	return p.pending
}

func (p *StdinPrompter) scanLine(result chan<- lineResult) {
	if p.scanner.Scan() {
		result <- lineResult{text: strings.TrimSpace(p.scanner.Text())}
		return
	}
	if err := p.scanner.Err(); err != nil {
		result <- lineResult{err: err}
		return
	}
	result <- lineResult{err: io.EOF}
}

// discardReady drops a line that arrived as the prompt was cancelled, so the
// abandoned answer is not handed to the next prompt.
func (p *StdinPrompter) discardReady(result chan lineResult) {
	select {
	case <-result:
		p.clear(result)
	default:
	}
}

func (p *StdinPrompter) clear(result chan lineResult) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.pending == result {
		p.pending = nil
	}
}
