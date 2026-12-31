package tests

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"determined/src/clients"
)

// stateChangingPaths lists every POST endpoint that mutates the session.
var stateChangingPaths = []string{
	"annotate", "implement", "task/skip", "task/stop",
	"stall/choice", "prompt/respond", "explain/start", "chat/ask",
}

func postStateChanging(t *testing.T, server *clients.PlanStatusServer, path, body, contentType, origin, referer string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, server.URL()+path, strings.NewReader(body))
	if err != nil {
		t.Fatalf("build POST /%s: %v", path, err)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	req.Header.Set(clients.StatusSessionTokenHeader, server.SessionToken())
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	if referer != "" {
		req.Header.Set("Referer", referer)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("POST /%s: %v", path, err)
	}
	resp.Body.Close()
	return resp
}

// TestStateChangingPostsRejectForeignOrigin proves every POST endpoint refuses
// a cross-site browser request even when the attacker somehow knows the
// session token: the browser stamps the attacker's Origin (or Referer).
func TestStateChangingPostsRejectForeignOrigin(t *testing.T) {
	server, annotations, implement, stop := startAnnotateServer(t)
	defer stop()

	for _, path := range stateChangingPaths {
		foreign := postStateChanging(t, server, path, `{}`, "application/json", "http://attacker.example", "")
		if foreign.StatusCode != http.StatusForbidden {
			t.Errorf("POST /%s with foreign Origin status = %d, want 403", path, foreign.StatusCode)
		}
		foreignReferer := postStateChanging(t, server, path, `{}`, "application/json", "", "http://attacker.example/evil.html")
		if foreignReferer.StatusCode != http.StatusForbidden {
			t.Errorf("POST /%s with foreign Referer status = %d, want 403", path, foreignReferer.StatusCode)
		}
		wrongPort := postStateChanging(t, server, path, `{}`, "application/json",
			fmt.Sprintf("http://localhost:%d", server.Port()+1), "")
		if wrongPort.StatusCode != http.StatusForbidden {
			t.Errorf("POST /%s with wrong localhost port status = %d, want 403", path, wrongPort.StatusCode)
		}
	}
	if implement.requests != 0 || len(annotations.annotations) != 0 {
		t.Fatalf("foreign-origin posts reached sinks: implement=%d annotations=%d",
			implement.requests, len(annotations.annotations))
	}
}

// TestStateChangingPostsAcceptLocalOriginAndReferer keeps the legitimate
// browser flow working for both local hostnames and Referer-only requests.
func TestStateChangingPostsAcceptLocalOriginAndReferer(t *testing.T) {
	server, sink, _, stop := startAnnotateServer(t)
	defer stop()

	port := server.Port()
	body := `{"section":"plan","comment":"clarify this section"}`
	for name, headers := range map[string]struct{ origin, referer string }{
		"127.0.0.1 origin":  {origin: fmt.Sprintf("http://127.0.0.1:%d", port)},
		"localhost origin":  {origin: fmt.Sprintf("http://localhost:%d", port)},
		"localhost referer": {referer: fmt.Sprintf("http://localhost:%d/plan", port)},
	} {
		resp := postStateChanging(t, server, "annotate", body, "application/json", headers.origin, headers.referer)
		if resp.StatusCode != http.StatusAccepted {
			t.Errorf("%s: status = %d, want 202", name, resp.StatusCode)
		}
	}
	if len(sink.annotations) != 3 {
		t.Fatalf("annotations accepted = %d, want 3", len(sink.annotations))
	}
}

// TestStateChangingPostsRequireJSONContentType proves the simple-request CSRF
// shape (form/text content types or no content type) is refused on every
// state-changing endpoint, while application/json with a charset is accepted.
func TestStateChangingPostsRequireJSONContentType(t *testing.T) {
	server, annotations, implement, stop := startAnnotateServer(t)
	defer stop()

	for _, contentType := range []string{"", "text/plain", "application/x-www-form-urlencoded", "multipart/form-data; boundary=x"} {
		for _, path := range stateChangingPaths {
			resp := postStateChanging(t, server, path, `{}`, contentType, "", "")
			if resp.StatusCode != http.StatusUnsupportedMediaType {
				t.Errorf("POST /%s Content-Type %q status = %d, want 415", path, contentType, resp.StatusCode)
			}
		}
	}
	if implement.requests != 0 || len(annotations.annotations) != 0 {
		t.Fatalf("non-JSON posts reached sinks: implement=%d annotations=%d",
			implement.requests, len(annotations.annotations))
	}

	accepted := postStateChanging(t, server, "implement", "", "application/json; charset=utf-8", "", "")
	if accepted.StatusCode != http.StatusAccepted {
		t.Fatalf("JSON POST /implement status = %d, want 202", accepted.StatusCode)
	}
	if implement.requests != 1 {
		t.Fatalf("implement requests = %d, want 1 after JSON POST", implement.requests)
	}
}
