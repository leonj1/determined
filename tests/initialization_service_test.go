package tests

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"determined/src/clients"
	"determined/src/models"
	"determined/src/services"
)

func TestInitializationReplacesBothKnowledgeDocuments(t *testing.T) {
	source := &fakeDocumentSource{contents: map[models.DocumentURL]models.DocumentContent{
		"https://example.com/CLAUDE.md": []byte("new Claude conventions\n"),
		"https://example.com/AGENTS.md": []byte("new agent conventions\n"),
	}}
	store := &fakeDocumentStore{contents: map[models.DestinationPath]models.DocumentContent{
		"/home/jose/.claude/CLAUDE.md": []byte("old Claude content"),
		"/home/jose/AGENTS.md":         []byte("old agent content"),
	}}

	err := services.NewInitializationService(source, store, initializationConfig()).Run(context.Background())

	if err != nil {
		t.Fatalf("initialization should succeed: %v", err)
	}
	assertDocument(t, store, "/home/jose/.claude/CLAUDE.md", "new Claude conventions\n")
	assertDocument(t, store, "/home/jose/AGENTS.md", "new agent conventions\n")
}

func TestInitializationDoesNotReplaceFilesWhenADownloadFails(t *testing.T) {
	source := &fakeDocumentSource{
		contents: map[models.DocumentURL]models.DocumentContent{
			"https://example.com/CLAUDE.md": []byte("new Claude conventions\n"),
		},
		failureURL: "https://example.com/AGENTS.md",
	}
	store := &fakeDocumentStore{contents: map[models.DestinationPath]models.DocumentContent{
		"/home/jose/.claude/CLAUDE.md": []byte("old Claude content"),
	}}

	err := services.NewInitializationService(source, store, initializationConfig()).Run(context.Background())

	if err == nil {
		t.Fatal("a failed document download should fail initialization")
	}
	assertDocument(t, store, "/home/jose/.claude/CLAUDE.md", "old Claude content")
}

func TestInitializationRestoresFirstDocumentWhenSecondDestinationFails(t *testing.T) {
	home := t.TempDir()
	claudePath := filepath.Join(home, ".claude", "CLAUDE.md")
	agentsPath := filepath.Join(home, "AGENTS.md")
	if err := os.MkdirAll(filepath.Dir(claudePath), 0o755); err != nil {
		t.Fatalf("create Claude directory: %v", err)
	}
	if err := os.WriteFile(claudePath, []byte("old Claude content"), 0o644); err != nil {
		t.Fatalf("seed Claude document: %v", err)
	}
	if err := os.Mkdir(agentsPath, 0o755); err != nil {
		t.Fatalf("make AGENTS destination unwritable: %v", err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/CLAUDE.md":
			io.WriteString(w, "new Claude conventions\n")
		case "/AGENTS.md":
			io.WriteString(w, "new agent conventions\n")
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	cfg := models.InitializationConfig{Documents: []models.InitializationDocument{
		{Source: models.DocumentURL(server.URL + "/CLAUDE.md"), Destination: models.DestinationPath(claudePath)},
		{Source: models.DocumentURL(server.URL + "/AGENTS.md"), Destination: models.DestinationPath(agentsPath)},
	}}

	err := services.NewInitializationService(
		clients.NewHttpDocumentSource(server.Client()),
		clients.NewOsDocumentStore(),
		cfg,
	).Run(context.Background())

	if err == nil {
		t.Fatal("a failed second destination should fail initialization")
	}
	content, readErr := os.ReadFile(claudePath)
	if readErr != nil {
		t.Fatalf("read Claude document after failed initialization: %v", readErr)
	}
	if string(content) != "old Claude content" {
		t.Fatalf("Claude document = %q, want original contents", content)
	}
}

func TestInitializationStagesEveryDocumentBeforeReplacingAny(t *testing.T) {
	home := t.TempDir()
	claudePath := filepath.Join(home, ".claude", "CLAUDE.md")
	if err := os.MkdirAll(filepath.Dir(claudePath), 0o755); err != nil {
		t.Fatalf("create Claude directory: %v", err)
	}
	if err := os.WriteFile(claudePath, []byte("old Claude content"), 0o644); err != nil {
		t.Fatalf("seed Claude document: %v", err)
	}
	blocker := filepath.Join(home, "blocker")
	if err := os.WriteFile(blocker, []byte("not a directory"), 0o644); err != nil {
		t.Fatalf("seed blocking file: %v", err)
	}
	agentsPath := filepath.Join(blocker, "AGENTS.md")
	source := &fakeDocumentSource{contents: map[models.DocumentURL]models.DocumentContent{
		"https://example.com/CLAUDE.md": []byte("new Claude conventions\n"),
		"https://example.com/AGENTS.md": []byte("new agent conventions\n"),
	}}
	cfg := models.InitializationConfig{Documents: []models.InitializationDocument{
		{Source: "https://example.com/CLAUDE.md", Destination: models.DestinationPath(claudePath)},
		{Source: "https://example.com/AGENTS.md", Destination: models.DestinationPath(agentsPath)},
	}}

	err := services.NewInitializationService(source, clients.NewOsDocumentStore(), cfg).Run(context.Background())

	if err == nil {
		t.Fatal("an unwritable second destination should fail initialization")
	}
	content, readErr := os.ReadFile(claudePath)
	if readErr != nil {
		t.Fatalf("read Claude document after failed initialization: %v", readErr)
	}
	if string(content) != "old Claude content" {
		t.Fatalf("Claude document = %q, want original contents", content)
	}
}

func initializationConfig() models.InitializationConfig {
	return models.InitializationConfig{Documents: []models.InitializationDocument{
		{Source: "https://example.com/CLAUDE.md", Destination: "/home/jose/.claude/CLAUDE.md"},
		{Source: "https://example.com/AGENTS.md", Destination: "/home/jose/AGENTS.md"},
	}}
}

func assertDocument(t *testing.T, store *fakeDocumentStore, path models.DestinationPath, want string) {
	t.Helper()
	if got := string(store.contents[path]); got != want {
		t.Fatalf("document %s = %q, want %q", path, got, want)
	}
}

type fakeDocumentSource struct {
	contents   map[models.DocumentURL]models.DocumentContent
	failureURL models.DocumentURL
}

func (s *fakeDocumentSource) Fetch(
	_ context.Context,
	url models.DocumentURL,
) (models.DocumentContent, error) {
	if url == s.failureURL {
		return nil, errors.New("download failed")
	}
	return s.contents[url], nil
}

type fakeDocumentStore struct {
	contents map[models.DestinationPath]models.DocumentContent
}

func (s *fakeDocumentStore) Replace(path models.DestinationPath, content models.DocumentContent) error {
	s.contents[path] = content
	return nil
}
