package cli

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alecthomas/kong"
	"github.com/dl-alexandre/Grokipedia-CLI/internal/api"
	"github.com/dl-alexandre/Grokipedia-CLI/internal/article"
)

func TestArticleCommandsRegisterWithKong(t *testing.T) {
	var commandLine CLI
	if _, err := kong.New(&commandLine, kong.Name("grokipedia")); err != nil {
		t.Fatalf("Kong command registration failed: %v", err)
	}
}

func TestTrackArticleUsesLocalHTTPFixtureAndRecordsChanges(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/page-preview" {
			t.Errorf("request path = %q, want /api/page-preview", r.URL.Path)
		}
		if r.URL.Query().Get("slug") != "fixture_page" {
			t.Errorf("slug query = %q, want fixture_page", r.URL.Query().Get("slug"))
		}
		content := "first\nold\n"
		if requests.Add(1) > 1 {
			content = "first\nnew\n"
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"found":true,"page":{"title":"Fixture","slug":"fixture_page","content":%q,"description":"local test fixture","citations":[],"images":[],"metadata":{"version":"fixture"},"stats":{"totalViews":"0","qualityScore":0}}}`, content)
	}))
	defer server.Close()

	globals := newTestGlobals(api.NewClient(api.ClientOptions{BaseURL: server.URL}))
	globals.articleHistoryDir = t.TempDir()
	cmd := &TrackArticleCmd{Slug: "fixture_page"}
	if err := cmd.Run(globals); err != nil {
		t.Fatalf("first TrackArticleCmd.Run() error = %v", err)
	}
	if err := cmd.Run(globals); err != nil {
		t.Fatalf("second TrackArticleCmd.Run() error = %v", err)
	}

	store, err := article.NewStoreAt(globals.articleHistoryDir)
	if err != nil {
		t.Fatal(err)
	}
	change, err := store.Compare("fixture_page")
	if err != nil {
		t.Fatal(err)
	}
	if change.AddedLines != 1 || change.RemovedLines != 1 {
		t.Fatalf("fixture change = +%d/-%d lines, want +1/-1", change.AddedLines, change.RemovedLines)
	}
}

func TestArticleExportReadsLocalSnapshotWithoutAPIClient(t *testing.T) {
	historyDir := t.TempDir()
	store, err := article.NewStoreAt(historyDir)
	if err != nil {
		t.Fatal(err)
	}
	page := api.PageData{Title: "Offline Fixture", Slug: "offline_fixture", Content: "saved local content"}
	if _, _, err := store.RecordAt(page, time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}

	output := filepath.Join(t.TempDir(), "article.html")
	cmd := &ArticleExportCmd{Slug: page.Slug, Format: "html", Output: output}
	if err := cmd.Run(&Globals{articleHistoryDir: historyDir}); err != nil {
		t.Fatalf("offline ArticleExportCmd.Run() error = %v", err)
	}
	data, err := os.ReadFile(output)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "saved local content") {
		t.Fatalf("HTML export missing saved local article text: %s", data)
	}
}
