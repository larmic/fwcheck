package main

import (
	"errors"
	"fmt"
	"io/fs"
	"os"

	"github.com/larmic/fwcheck/internal/draft"
	"github.com/larmic/fwcheck/internal/snapshot"
	"github.com/larmic/fwcheck/internal/specfile"
)

// runDraft derives the desired state from the newest snapshot and writes it to a new file.
// It never overwrites a file: the draft is reviewed and then saved under another name.
func runDraft(getenv func(string) string, con console) (err error) {
	cfg := loadDraftConfig(getenv)

	dir, err := snapshot.Latest(cfg.ExportDir)
	if err != nil {
		return fmt.Errorf("draft: %w", err)
	}
	snap, err := snapshot.Read(dir)
	if err != nil {
		return fmt.Errorf("draft: %w", err)
	}
	s := draft.Build(snap)

	f, err := os.OpenFile(cfg.DraftFile, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, fs.ErrExist) {
		return fmt.Errorf("draft: %s already exists; fwcheck never overwrites it, remove or rename it first", cfg.DraftFile)
	}
	if err != nil {
		return fmt.Errorf("draft: %w", err)
	}
	defer func() {
		if cerr := f.Close(); cerr != nil && err == nil {
			err = fmt.Errorf("draft: %w", cerr)
		}
		if err != nil {
			err = errors.Join(err, os.Remove(cfg.DraftFile))
		}
	}()
	if err := specfile.Write(f, s); err != nil {
		return fmt.Errorf("draft: %w", err)
	}

	if _, err := fmt.Fprintf(con.Err, "draft from %s: %d expectations, %d not tested, %d devices\n",
		dir, len(s.Expect), len(s.NotTested), len(s.Devices)); err != nil {
		return fmt.Errorf("draft: %w", err)
	}
	_, err = fmt.Fprintln(con.Out, cfg.DraftFile)
	return err
}
