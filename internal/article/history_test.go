package article

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/dl-alexandre/Grokipedia-CLI/internal/api"
)

func TestRecordDeduplicatesUnchangedArticleAndComparesContent(t *testing.T) {
	store, err := NewStoreAt(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	base := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	page := api.PageData{Title: "Fixture page", Slug: "fixture_page", Content: "first\nkeep\nremove\n"}
	first, changed, err := store.RecordAt(page, base)
	if err != nil {
		t.Fatal(err)
	}
	if !changed {
		t.Fatal("first RecordAt() changed = false, want true")
	}

	page.Stats.TotalViews = 500
	page.Citations = []api.Citation{}
	page.Images = []api.Image{}
	page.Metadata.Categories = []string{}
	duplicate, changed, err := store.RecordAt(page, base.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if changed {
		t.Fatal("view-count-only change created an article snapshot")
	}
	if duplicate.ContentHash != first.ContentHash {
		t.Fatal("unchanged content hash differs")
	}

	page.Content = "first\nkeep\nadded\n"
	page.Metadata.Version = "2"
	if _, changed, err := store.RecordAt(page, base.Add(2*time.Hour)); err != nil || !changed {
		t.Fatalf("changed RecordAt() = changed %v, err %v; want true, nil", changed, err)
	}
	change, err := store.Compare(page.Slug)
	if err != nil {
		t.Fatal(err)
	}
	if change.AddedLines != 1 || change.RemovedLines != 1 {
		t.Fatalf("line delta = +%d/-%d, want +1/-1", change.AddedLines, change.RemovedLines)
	}
	if change.CurrentHash == change.PreviousHash {
		t.Fatal("changed article hashes match")
	}
	history, err := store.History(page.Slug)
	if err != nil {
		t.Fatal(err)
	}
	if len(history) != 2 {
		t.Fatalf("history length = %d, want 2", len(history))
	}
}

func TestRecordRequiresSlug(t *testing.T) {
	store, err := NewStoreAt(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.Record(api.PageData{Title: "missing slug"}); !errors.Is(err, ErrInvalidSlug) {
		t.Fatalf("Record() error = %v, want ErrInvalidSlug", err)
	}
}

func TestOfflineExportFormatsAndEscapesHTML(t *testing.T) {
	store, err := NewStoreAt(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	page := api.PageData{
		Title:       "Fixture <Article>",
		Slug:        "fixture_article",
		Description: "Local fixture",
		Content:     "# Body\n<script>alert('fixture')</script>",
		Citations:   []api.Citation{{Title: "Fixture source", URL: "https://example.test/source"}},
		Metadata:    api.PageMetadata{Version: "fixture-v1"},
	}
	if _, _, err := store.RecordAt(page, time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}

	markdown, err := store.Export(page.Slug, "markdown")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(markdown), "# Fixture <Article>") || !strings.Contains(string(markdown), "Fixture source") {
		t.Fatalf("markdown export is missing fixture article data: %s", markdown)
	}

	htmlData, err := store.Export(page.Slug, "html")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(htmlData), "<script>alert") || !strings.Contains(string(htmlData), "&lt;script&gt;") {
		t.Fatalf("HTML export did not escape article content: %s", htmlData)
	}

	jsonData, err := store.Export(page.Slug, "json")
	if err != nil {
		t.Fatal(err)
	}
	var exported Snapshot
	if err := json.Unmarshal(jsonData, &exported); err != nil {
		t.Fatalf("decode JSON export: %v", err)
	}
	if exported.ContentHash == "" || exported.Page.Title != page.Title {
		t.Fatalf("JSON export is missing snapshot data: %#v", exported)
	}
	if _, err := store.Export(page.Slug, "pdf"); !errors.Is(err, ErrUnsupportedFormat) {
		t.Fatalf("unsupported format error = %v, want ErrUnsupportedFormat", err)
	}
}

func TestExportToFileUsesLocalSnapshot(t *testing.T) {
	storeDir := t.TempDir()
	store, err := NewStoreAt(storeDir)
	if err != nil {
		t.Fatal(err)
	}
	page := api.PageData{Title: "Offline", Slug: "offline", Content: "fixture only"}
	if _, _, err := store.Record(page); err != nil {
		t.Fatal(err)
	}
	output := filepath.Join(t.TempDir(), "exports", "article.md")
	if err := store.ExportToFile(page.Slug, "markdown", output); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(output)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "fixture only") {
		t.Fatalf("export file missing saved content: %s", data)
	}
	info, err := os.Stat(output)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0600 {
		t.Fatalf("export permissions = %o, want 600", info.Mode().Perm())
	}
}

func TestSlugDoesNotControlHistoryFilePath(t *testing.T) {
	dir := t.TempDir()
	store, err := NewStoreAt(dir)
	if err != nil {
		t.Fatal(err)
	}
	slug := "../../outside"
	if _, _, err := store.Record(api.PageData{Title: "Safe", Slug: slug, Content: "fixture"}); err != nil {
		t.Fatal(err)
	}
	history, err := store.History(slug)
	if err != nil {
		t.Fatal(err)
	}
	if len(history) != 1 {
		t.Fatalf("history length = %d, want 1", len(history))
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || filepath.Ext(entries[0].Name()) != ".json" {
		t.Fatalf("unexpected history files: %v", entries)
	}
}
