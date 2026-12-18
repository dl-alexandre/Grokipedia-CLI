package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/dl-alexandre/Grokipedia-CLI/internal/api"
	"github.com/dl-alexandre/Grokipedia-CLI/internal/article"
)

type TrackArticleCmd struct {
	Slug string `arg:"" help:"Article slug to fetch and save locally"`
}

func (c *TrackArticleCmd) Run(globals *Globals) error {
	if globals.getClient() == nil {
		return errors.New("API client is not initialized")
	}
	result, err := globals.getClient().Page(c.Slug, true, false)
	if err != nil {
		return fmt.Errorf("fetch article: %w", err)
	}
	if !result.Found {
		return &api.NotFoundError{Resource: c.Slug}
	}
	if result.Page.Slug == "" {
		result.Page.Slug = c.Slug
	}

	store, err := articleStore(globals)
	if err != nil {
		return err
	}
	previous, historyErr := store.History(result.Page.Slug)
	if historyErr != nil && !errors.Is(historyErr, article.ErrNoHistory) {
		return historyErr
	}
	snapshot, changed, err := store.Record(result.Page)
	if err != nil {
		return fmt.Errorf("save article snapshot: %w", err)
	}
	if !changed {
		fmt.Printf("No article changes detected; keeping existing snapshot for %s.\n", snapshot.Page.Slug)
		return nil
	}
	if len(previous) > 0 {
		fmt.Printf("Article changed since the previous snapshot: %s\n", snapshot.Page.Title)
	} else {
		fmt.Printf("Saved first local snapshot: %s\n", snapshot.Page.Title)
	}
	fmt.Printf("  Slug: %s\n  Captured: %s\n  Content hash: %s\n", snapshot.Page.Slug, snapshot.CapturedAt.Format("2006-01-02 15:04:05 MST"), snapshot.ContentHash)
	return nil
}

type ArticleHistoryCmd struct {
	Slug   string `arg:"" help:"Article slug"`
	Format string `help:"Output format: text or json" default:"text"`
}

func (c *ArticleHistoryCmd) Run(globals *Globals) error {
	store, err := articleStore(globals)
	if err != nil {
		return err
	}
	history, err := store.History(c.Slug)
	if err != nil {
		return err
	}
	switch c.Format {
	case "json":
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(history)
	case "text":
		fmt.Printf("Local snapshots for %s (%d):\n", c.Slug, len(history))
		for i, snapshot := range history {
			version := snapshot.Page.Metadata.Version
			if version == "" {
				version = "unknown"
			}
			fmt.Printf("%d. %s  version=%s  hash=%s\n", i+1, snapshot.CapturedAt.Format("2006-01-02 15:04:05 MST"), version, snapshot.ContentHash)
		}
		return nil
	default:
		return fmt.Errorf("format must be text or json")
	}
}

type ArticleChangesCmd struct {
	Slug   string `arg:"" help:"Article slug"`
	Format string `help:"Output format: text or json" default:"text"`
}

func (c *ArticleChangesCmd) Run(globals *Globals) error {
	store, err := articleStore(globals)
	if err != nil {
		return err
	}
	history, err := store.History(c.Slug)
	if err != nil {
		return err
	}
	if len(history) < 2 {
		fmt.Printf("Only one local snapshot exists for %s. Run `grokipedia track %s` again after the article may have changed.\n", c.Slug, c.Slug)
		return nil
	}
	change, err := store.Compare(c.Slug)
	if err != nil {
		return err
	}
	switch c.Format {
	case "json":
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(change)
	case "text":
		fmt.Printf("Latest change summary for %s\n", change.Title)
		fmt.Printf("  Previous: %s\n", change.PreviousAt.Format("2006-01-02 15:04:05 MST"))
		fmt.Printf("  Current:  %s\n", change.CurrentAt.Format("2006-01-02 15:04:05 MST"))
		fmt.Printf("  Added lines: %d\n  Removed lines: %d\n", change.AddedLines, change.RemovedLines)
		fmt.Printf("  Hash: %s → %s\n", change.PreviousHash, change.CurrentHash)
		return nil
	default:
		return fmt.Errorf("format must be text or json")
	}
}

type ArticleExportCmd struct {
	Slug   string `arg:"" help:"Slug of a locally saved article"`
	Format string `help:"Export format: markdown, html, or json" default:"markdown"`
	Output string `help:"Write to this file; omit to write the export to stdout" name:"output" short:"o"`
}

func (c *ArticleExportCmd) Run(globals *Globals) error {
	store, err := articleStore(globals)
	if err != nil {
		return err
	}
	if strings.TrimSpace(c.Output) != "" {
		if err := store.ExportToFile(c.Slug, c.Format, c.Output); err != nil {
			return err
		}
		fmt.Printf("Exported local snapshot to %s\n", c.Output)
		return nil
	}
	data, err := store.Export(c.Slug, c.Format)
	if err != nil {
		return err
	}
	_, err = os.Stdout.Write(data)
	return err
}

func articleStore(globals *Globals) (*article.Store, error) {
	if globals.articleHistoryDir != "" {
		return article.NewStoreAt(globals.articleHistoryDir)
	}
	return article.NewStore()
}
