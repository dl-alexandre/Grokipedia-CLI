package article

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/dl-alexandre/Grokipedia-CLI/internal/api"
)

var (
	ErrInvalidSlug       = errors.New("article slug cannot be empty")
	ErrNoHistory         = errors.New("no local snapshots found for article")
	ErrInsufficientDiff  = errors.New("at least two local snapshots are required to compare changes")
	ErrStoreBusy         = errors.New("article history is busy; retry the command")
	ErrUnsupportedFormat = errors.New("unsupported export format; use json, markdown, or html")
)

type Snapshot struct {
	CapturedAt  time.Time    `json:"captured_at"`
	ContentHash string       `json:"content_hash"`
	Page        api.PageData `json:"page"`
}

type ChangeSummary struct {
	Slug         string    `json:"slug"`
	Title        string    `json:"title"`
	PreviousAt   time.Time `json:"previous_at"`
	CurrentAt    time.Time `json:"current_at"`
	PreviousHash string    `json:"previous_hash"`
	CurrentHash  string    `json:"current_hash"`
	AddedLines   int       `json:"added_lines"`
	RemovedLines int       `json:"removed_lines"`
}

type Store struct {
	dir string
}

func NewStore() (*Store, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, fmt.Errorf("get home directory: %w", err)
	}
	return NewStoreAt(filepath.Join(home, ".grokipedia", "article-history"))
}

func NewStoreAt(dir string) (*Store, error) {
	if strings.TrimSpace(dir) == "" {
		return nil, errors.New("article history directory cannot be empty")
	}
	return &Store{dir: dir}, nil
}

func (s *Store) Record(page api.PageData) (Snapshot, bool, error) {
	return s.RecordAt(page, time.Now())
}

func (s *Store) RecordAt(page api.PageData, capturedAt time.Time) (Snapshot, bool, error) {
	page.Slug = strings.TrimSpace(page.Slug)
	if page.Slug == "" {
		return Snapshot{}, false, ErrInvalidSlug
	}
	if capturedAt.IsZero() {
		capturedAt = time.Now()
	}
	contentHash, err := hashPage(page)
	if err != nil {
		return Snapshot{}, false, fmt.Errorf("hash article: %w", err)
	}

	var saved Snapshot
	changed := false
	err = s.withSlugLock(page.Slug, func(path string) error {
		history, err := readHistory(path)
		if err != nil {
			return err
		}
		if len(history) > 0 && history[len(history)-1].ContentHash == contentHash {
			saved = history[len(history)-1]
			return nil
		}

		saved = Snapshot{
			CapturedAt:  capturedAt.UTC(),
			ContentHash: contentHash,
			Page:        page,
		}
		history = append(history, saved)
		if err := writeHistory(path, history); err != nil {
			return err
		}
		changed = true
		return nil
	})
	if err != nil {
		return Snapshot{}, false, err
	}
	return saved, changed, nil
}

func (s *Store) History(slug string) ([]Snapshot, error) {
	if strings.TrimSpace(slug) == "" {
		return nil, ErrInvalidSlug
	}
	history, err := readHistory(s.historyPath(slug))
	if err != nil {
		return nil, err
	}
	if len(history) == 0 {
		return nil, ErrNoHistory
	}
	sort.SliceStable(history, func(i, j int) bool {
		return history[i].CapturedAt.Before(history[j].CapturedAt)
	})
	return history, nil
}

func (s *Store) Compare(slug string) (ChangeSummary, error) {
	history, err := s.History(slug)
	if err != nil {
		return ChangeSummary{}, err
	}
	if len(history) < 2 {
		return ChangeSummary{}, ErrInsufficientDiff
	}
	previous := history[len(history)-2]
	current := history[len(history)-1]
	added, removed := lineDelta(previous.Page.Content, current.Page.Content)
	return ChangeSummary{
		Slug:         current.Page.Slug,
		Title:        current.Page.Title,
		PreviousAt:   previous.CapturedAt,
		CurrentAt:    current.CapturedAt,
		PreviousHash: previous.ContentHash,
		CurrentHash:  current.ContentHash,
		AddedLines:   added,
		RemovedLines: removed,
	}, nil
}

func (s *Store) Export(slug, format string) ([]byte, error) {
	history, err := s.History(slug)
	if err != nil {
		return nil, err
	}
	latest := history[len(history)-1]
	switch strings.ToLower(format) {
	case "json":
		data, err := json.MarshalIndent(latest, "", "  ")
		if err != nil {
			return nil, fmt.Errorf("marshal article snapshot: %w", err)
		}
		return append(data, '\n'), nil
	case "markdown", "md":
		return []byte(renderMarkdown(latest)), nil
	case "html", "htm":
		return renderHTML(latest)
	default:
		return nil, ErrUnsupportedFormat
	}
}

func (s *Store) ExportToFile(slug, format, outputPath string) error {
	if strings.TrimSpace(outputPath) == "" {
		return errors.New("output path cannot be empty")
	}
	data, err := s.Export(slug, format)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(outputPath), 0700); err != nil {
		return fmt.Errorf("create export directory: %w", err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(outputPath), ".article-export-*.tmp")
	if err != nil {
		return fmt.Errorf("create export temp file: %w", err)
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()
	if err := tmp.Chmod(0600); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("set export permissions: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write export: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sync export: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close export: %w", err)
	}
	if err := os.Rename(tmpName, outputPath); err != nil {
		return fmt.Errorf("save export: %w", err)
	}
	return nil
}

func (s *Store) historyPath(slug string) string {
	digest := sha256.Sum256([]byte(slug))
	return filepath.Join(s.dir, hex.EncodeToString(digest[:])+".json")
}

func (s *Store) withSlugLock(slug string, fn func(string) error) error {
	if err := os.MkdirAll(s.dir, 0700); err != nil {
		return fmt.Errorf("create article history directory: %w", err)
	}
	path := s.historyPath(slug)
	lockPath := path + ".lock"
	if err := os.Mkdir(lockPath, 0700); err != nil {
		if os.IsExist(err) {
			return ErrStoreBusy
		}
		return fmt.Errorf("lock article history: %w", err)
	}
	defer func() { _ = os.Remove(lockPath) }()
	return fn(path)
}

func readHistory(path string) ([]Snapshot, error) {
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("open article history directory: %w", err)
	}
	defer func() { _ = root.Close() }()
	data, err := root.ReadFile(filepath.Base(path))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("read article history: %w", err)
	}
	var history []Snapshot
	if err := json.Unmarshal(data, &history); err != nil {
		return nil, fmt.Errorf("parse article history: %w", err)
	}
	return history, nil
}

func writeHistory(path string, history []Snapshot) error {
	data, err := json.MarshalIndent(history, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal article history: %w", err)
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".article-history-*.tmp")
	if err != nil {
		return fmt.Errorf("create history temp file: %w", err)
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }()
	if err := tmp.Chmod(0600); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("set history permissions: %w", err)
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write article history: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("sync article history: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("close article history: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("save article history: %w", err)
	}
	return nil
}

func hashPage(page api.PageData) (string, error) {
	citations := page.Citations
	if len(citations) == 0 {
		citations = nil
	}
	images := page.Images
	if len(images) == 0 {
		images = nil
	}
	metadata := page.Metadata
	if len(metadata.Categories) == 0 {
		metadata.Categories = nil
	}
	linkedPages := page.LinkedPages
	if len(linkedPages.IndexedSlugs) == 0 {
		linkedPages.IndexedSlugs = nil
	}
	if len(linkedPages.UnindexedSlugs) == 0 {
		linkedPages.UnindexedSlugs = nil
	}
	canonical := struct {
		Title       string           `json:"title"`
		Slug        string           `json:"slug"`
		Content     string           `json:"content"`
		Description string           `json:"description"`
		Citations   []api.Citation   `json:"citations"`
		Images      []api.Image      `json:"images"`
		Metadata    api.PageMetadata `json:"metadata"`
		LinkedPages api.LinkedPages  `json:"linkedPages"`
	}{
		Title: page.Title, Slug: page.Slug, Content: page.Content,
		Description: page.Description, Citations: citations,
		Images: images, Metadata: metadata, LinkedPages: linkedPages,
	}
	data, err := json.Marshal(canonical)
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(data)
	return hex.EncodeToString(digest[:]), nil
}

func lineDelta(previous, current string) (added, removed int) {
	counts := make(map[string]int)
	for _, line := range splitLines(previous) {
		counts[line]++
	}
	for _, line := range splitLines(current) {
		if counts[line] > 0 {
			counts[line]--
		} else {
			added++
		}
	}
	for _, count := range counts {
		removed += count
	}
	return added, removed
}

func splitLines(content string) []string {
	if content == "" {
		return nil
	}
	lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	return lines
}

func renderMarkdown(snapshot Snapshot) string {
	var out strings.Builder
	out.WriteString("# ")
	out.WriteString(snapshot.Page.Title)
	out.WriteString("\n\n")
	if snapshot.Page.Description != "" {
		out.WriteString(snapshot.Page.Description)
		out.WriteString("\n\n")
	}
	fmt.Fprintf(&out, "- Slug: `%s`\n- Captured: %s\n- Content hash: `%s`\n", snapshot.Page.Slug, snapshot.CapturedAt.Format(time.RFC3339), snapshot.ContentHash)
	if snapshot.Page.Metadata.Version != "" {
		fmt.Fprintf(&out, "- Source version: %s\n", snapshot.Page.Metadata.Version)
	}
	out.WriteString("\n---\n\n")
	out.WriteString(snapshot.Page.Content)
	if !strings.HasSuffix(snapshot.Page.Content, "\n") {
		out.WriteByte('\n')
	}
	if len(snapshot.Page.Citations) > 0 {
		out.WriteString("\n## Citations\n\n")
		for _, citation := range snapshot.Page.Citations {
			fmt.Fprintf(&out, "- [%s](%s)\n", citation.Title, citation.URL)
		}
	}
	return out.String()
}

func renderHTML(snapshot Snapshot) ([]byte, error) {
	const pageTemplate = `<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>{{.Page.Title}}</title>
<style>body{font:16px/1.6 system-ui,sans-serif;max-width:800px;margin:2rem auto;padding:0 1rem;color:#222}pre{white-space:pre-wrap;overflow-wrap:anywhere;font:inherit}.meta{color:#555;font-size:.9rem}</style></head>
<body><article><h1>{{.Page.Title}}</h1>{{if .Page.Description}}<p>{{.Page.Description}}</p>{{end}}
<p class="meta">Slug: {{.Page.Slug}} · Captured: {{.CapturedAt.Format "2006-01-02 15:04:05 MST"}} · Hash: {{.ContentHash}}</p>
<pre>{{.Page.Content}}</pre>{{if .Page.Citations}}<h2>Citations</h2><ul>{{range .Page.Citations}}<li><a href="{{.URL}}">{{.Title}}</a></li>{{end}}</ul>{{end}}</article></body></html>`
	tmpl, err := template.New("article").Parse(pageTemplate)
	if err != nil {
		return nil, err
	}
	var out strings.Builder
	if err := tmpl.Execute(&out, snapshot); err != nil {
		return nil, fmt.Errorf("render HTML export: %w", err)
	}
	return []byte(out.String()), nil
}
