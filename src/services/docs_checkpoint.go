package services

import (
	"bytes"
	"context"
	"fmt"
	"sort"
	"strings"

	"determined/src/models"
)

// workingFileState is the snapshot of one working-tree path used to isolate
// the documentation pass's edits from unrelated local changes.
type workingFileState struct {
	exists   bool
	readable bool
	content  string
}

// documentationCheckpointCandidates covers the common documentation files the
// completion pass is asked to update. Git status supplies any other paths;
// these names also keep isolation working when status is unavailable.
var documentationCheckpointCandidates = []string{
	"README.md", "README", "AGENTS.md", "CLAUDE.md", "BUILD.md",
	"USAGE.md", "EXECUTION.md", "PLANNING.md", "CONTRIBUTING.md",
	"CHANGELOG.md", "CHANGELOG",
}

const documentationCommitMessage = "determined: update project documentation"

// beginDocumentationCheckpoint snapshots the dirty files (and common docs)
// immediately before the documentation pass. Retrying a failed pass keeps the
// original baseline so partial edits are still attributed to documentation.
func (o *Orchestrator) beginDocumentationCheckpoint(ctx context.Context) {
	if !o.cfg.GitCheckpoint || !o.files.Exists(".git") || o.docsCheckpointBase != nil {
		return
	}
	paths, err := o.gitChangedPaths(ctx)
	if err != nil {
		fmt.Fprintf(o.terminal,
			"determined: could not inspect working tree for documentation checkpoint: %v\n", err)
		return
	}
	paths = append(paths, documentationCheckpointCandidates...)
	o.docsCheckpointBase = o.snapshotWorkingFiles(paths)
}

// discardDocumentationCheckpoint drops a baseline that will not be committed.
func (o *Orchestrator) discardDocumentationCheckpoint() {
	o.docsCheckpointBase = nil
}

// checkpointDocumentation commits only files whose working-tree state changed
// since the baseline, leaving unrelated local edits unstaged.
func (o *Orchestrator) checkpointDocumentation(ctx context.Context) {
	base := o.docsCheckpointBase
	o.docsCheckpointBase = nil
	if base == nil {
		return
	}
	paths, err := o.gitChangedPaths(ctx)
	if err != nil {
		fmt.Fprintf(o.terminal,
			"determined: could not inspect working tree for documentation checkpoint: %v\n", err)
		return
	}
	paths = append(paths, documentationCheckpointCandidates...)
	changed := o.documentationPathsChangedSince(paths, base)
	if len(changed) == 0 {
		return
	}
	sort.Strings(changed)
	writeProgress(o.terminal, o.clock, progressMessage("checkpointing documentation"))
	if err := o.runCheckpointGit(ctx, append([]string{"add", "-A", "--"}, changed...)...); err != nil {
		fmt.Fprintf(o.terminal, "determined: git checkpoint for documentation failed: %v\n", err)
		return
	}
	if err := o.runCheckpointGit(ctx, "commit", "-m", documentationCommitMessage); err != nil {
		fmt.Fprintf(o.terminal, "determined: git checkpoint for documentation failed: %v\n", err)
		return
	}
	fmt.Fprintln(o.terminal, "determined: git checkpoint committed the documentation update")
}

// documentationPathsChangedSince returns the deduplicated paths whose current
// working-tree state differs from base.
func (o *Orchestrator) documentationPathsChangedSince(
	paths []string,
	base map[string]workingFileState,
) []string {
	seen := map[string]bool{}
	var changed []string
	for _, path := range paths {
		if path == "" || seen[path] {
			continue
		}
		seen[path] = true
		before, known := base[path]
		if !known || before != o.snapshotWorkingFile(path) {
			changed = append(changed, path)
		}
	}
	return changed
}

func (o *Orchestrator) snapshotWorkingFiles(paths []string) map[string]workingFileState {
	states := map[string]workingFileState{}
	for _, path := range paths {
		if path == "" {
			continue
		}
		states[path] = o.snapshotWorkingFile(path)
	}
	return states
}

func (o *Orchestrator) snapshotWorkingFile(path string) workingFileState {
	if !o.files.Exists(path) {
		return workingFileState{}
	}
	content, err := o.files.Read(path)
	if err != nil {
		return workingFileState{exists: true}
	}
	return workingFileState{exists: true, readable: true, content: content}
}

func (o *Orchestrator) runCheckpointGit(ctx context.Context, args ...string) error {
	runCtx, cancel := context.WithTimeout(ctx, gitCheckpointTimeout)
	defer cancel()
	return o.runner.Run(runCtx, models.Invocation{Binary: "git", Args: args}, o.terminal)
}

func (o *Orchestrator) gitChangedPaths(ctx context.Context) ([]string, error) {
	runCtx, cancel := context.WithTimeout(ctx, gitCheckpointTimeout)
	defer cancel()
	var out bytes.Buffer
	err := o.runner.Run(runCtx, models.Invocation{
		Binary: "git",
		Args:   []string{"status", "--porcelain=v1", "-z", "--untracked-files=all"},
	}, &out)
	if err != nil {
		return nil, err
	}
	return parseGitChangedPaths(out.String()), nil
}

func parseGitChangedPaths(out string) []string {
	if strings.Contains(out, "\x00") {
		return parseNulChangedPaths(out)
	}
	var paths []string
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimRight(line, "\r")
		if len(line) >= 4 && line[2] == ' ' {
			paths = append(paths, line[3:])
		}
	}
	return paths
}

func parseNulChangedPaths(out string) []string {
	tokens := strings.Split(strings.TrimRight(out, "\x00"), "\x00")
	var paths []string
	for i := 0; i < len(tokens); i++ {
		token := tokens[i]
		if len(token) < 4 || token[2] != ' ' {
			continue
		}
		paths = append(paths, token[3:])
		if token[0] == 'R' || token[0] == 'C' || token[1] == 'R' || token[1] == 'C' {
			i++
			if i < len(tokens) && tokens[i] != "" {
				paths = append(paths, tokens[i])
			}
		}
	}
	return paths
}
