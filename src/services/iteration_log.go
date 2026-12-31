package services

import (
	"fmt"
	"io"
)

// closeIterationLog closes an iteration log and warns on the terminal when the
// close fails, so a failed flush is never silently discarded.
func closeIterationLog(log io.WriteCloser, terminal io.Writer) {
	if err := log.Close(); err != nil {
		fmt.Fprintf(terminal, "determined: warning: could not flush iteration log: %v\n", err)
	}
}
