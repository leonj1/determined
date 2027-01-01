package services

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"path/filepath"
	"sort"
	"strings"

	"determined/src/models"
)

// verifiedCheckoutMatches reports whether the saved verification fingerprint
// can be recomputed from the current checkout.
func (o *MilestoneOrchestrator) verifiedCheckoutMatches(ctx context.Context, s models.MilestoneState) bool {
	if s.VerifiedCheckout == "" {
		return false
	}
	current, ok := o.checkoutFingerprint(ctx)
	return ok && current == s.VerifiedCheckout
}

// checkoutFingerprint identifies the implementation files in the current
// checkout. It hashes every tracked and untracked non-ignored file, excluding
// orchestration metadata, so switching branches or changing implementation
// files is detected. Repositories whose file list cannot be inspected fall
// back to the current HEAD commit.
func (o *MilestoneOrchestrator) checkoutFingerprint(ctx context.Context) (string, bool) {
	if !o.files.Exists(".git") {
		return "", false
	}
	if tree, ok := o.workingTreeFingerprint(ctx); ok {
		return "tree:" + tree, true
	}
	if head, ok := o.headCommitFingerprint(ctx); ok {
		return "head:" + head, true
	}
	return "", false
}

// workingTreeFingerprint hashes the paths and contents git reports for the
// working tree. Protocol files that may change between milestones and resume
// are excluded because they define or record work rather than implement it.
func (o *MilestoneOrchestrator) workingTreeFingerprint(ctx context.Context) (string, bool) {
	var listing bytes.Buffer
	inv := models.Invocation{
		Binary: "git",
		Args:   []string{"ls-files", "-z", "--cached", "--others", "--exclude-standard"},
	}
	if err := o.runner.Run(ctx, inv, &listing); err != nil {
		return "", false
	}
	output := listing.String()
	if output == "" || !strings.HasSuffix(output, "\x00") {
		return "", false
	}
	paths := make([]string, 0, strings.Count(output, "\x00"))
	for _, path := range strings.Split(strings.TrimSuffix(output, "\x00"), "\x00") {
		if path == "" || o.excludedFromCheckout(path) {
			continue
		}
		paths = append(paths, path)
	}
	sort.Strings(paths)
	h := sha256.New()
	for i, path := range paths {
		if i > 0 && path == paths[i-1] {
			continue
		}
		h.Write([]byte(path))
		h.Write([]byte{0})
		content, err := o.files.Read(path)
		switch {
		case err == nil:
			h.Write([]byte{0})
			h.Write([]byte(content))
		case o.files.Exists(path):
			h.Write([]byte{2}) // present but unreadable
		default:
			h.Write([]byte{1}) // deleted relative to the git index
		}
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil)), true
}

// headCommitFingerprint is the fallback identity when the working tree cannot
// be listed through git.
func (o *MilestoneOrchestrator) headCommitFingerprint(ctx context.Context) (string, bool) {
	var output bytes.Buffer
	inv := models.Invocation{Binary: "git", Args: []string{"rev-parse", "HEAD"}}
	if err := o.runner.Run(ctx, inv, &output); err != nil {
		return "", false
	}
	fields := strings.Fields(output.String())
	if len(fields) != 1 {
		return "", false
	}
	return fields[0], true
}

// excludedFromCheckout keeps orchestration documents and state out of the
// implementation fingerprint so normal protocol churn and STOP.md don't force
// unnecessary re-verification.
func (o *MilestoneOrchestrator) excludedFromCheckout(path string) bool {
	clean := filepath.ToSlash(filepath.Clean(path))
	if clean == ".git" || strings.HasPrefix(clean, ".git/") {
		return true
	}
	if clean == ".determined" || strings.HasPrefix(clean, ".determined/") {
		return true
	}
	metadata := []string{
		o.cfg.StopFile,
		o.cfg.MilestonesFile,
		o.cfg.PlanFile,
		o.cfg.StepsFile,
		o.cfg.DivergenceFile,
		o.cfg.ExplanationFile,
		o.cfg.QuizFile,
		"NOTES.md",
		"FIXES.md",
	}
	for _, name := range metadata {
		if name != "" && clean == filepath.ToSlash(filepath.Clean(name)) {
			return true
		}
	}
	return false
}