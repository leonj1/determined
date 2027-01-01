package tests

import (
	"net/http"
	"strings"
	"testing"
)

// TestServedPageSetsRestrictiveContentSecurityPolicy asserts the status page
// carries a CSP that limits scripts, styles, connections, images, and framing
// instead of leaving AI-rendered content without script execution guardrails.
func TestServedPageSetsRestrictiveContentSecurityPolicy(t *testing.T) {
	server, _, _, stop := startAnnotateServer(t)
	defer stop()

	resp, err := http.Get(server.URL() + "/")
	if err != nil {
		t.Fatalf("get page: %v", err)
	}
	defer resp.Body.Close() //nolint:errcheck
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("page status = %d, want %d", resp.StatusCode, http.StatusOK)
	}
	policy := resp.Header.Get("Content-Security-Policy")
	for _, directive := range []string{
		"default-src 'self'",
		"style-src 'self' 'unsafe-inline'",
		"script-src 'self' 'unsafe-inline'",
		"connect-src 'self'",
		"img-src 'self' data:",
		"frame-ancestors 'none'",
	} {
		if !statusPageHasCSPDirective(policy, directive) {
			t.Errorf("Content-Security-Policy = %q, missing directive %q", policy, directive)
		}
	}
}

// statusPageHasCSPDirective reports whether a semicolon-separated policy
// contains the exact directive, independent of order or surrounding whitespace.
func statusPageHasCSPDirective(policy, want string) bool {
	for _, directive := range strings.Split(policy, ";") {
		if strings.TrimSpace(directive) == want {
			return true
		}
	}
	return false
}
