package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/larmic/fwcheck/internal/draft"
	"github.com/larmic/fwcheck/internal/snapshot"
	"github.com/larmic/fwcheck/internal/specfile"
)

// runDraft derives the desired state from the newest snapshot and writes it into that snapshot's
// directory. The draft follows from the snapshot alone, so writing it again replaces it; the
// reviewed fwcheck.yaml is never written by fwcheck.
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

	// write to a temporary file first, so an interrupted run never leaves half a draft behind
	f, err := os.CreateTemp(dir, ".tmp-"+snapshot.DraftFile+"-")
	if err != nil {
		return fmt.Errorf("draft: %w", err)
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, os.Remove(f.Name()))
		}
	}()
	if err := specfile.Write(f, s); err != nil {
		return errors.Join(fmt.Errorf("draft: %w", err), f.Close())
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("draft: %w", err)
	}
	path := filepath.Join(dir, snapshot.DraftFile)
	if err := os.Rename(f.Name(), path); err != nil {
		return fmt.Errorf("draft: %w", err)
	}

	if _, err := fmt.Fprintf(con.Err, "draft from %s: %d expectations, %d not tested, %d devices\n",
		dir, len(s.Expect), len(s.NotTested), len(s.Devices)); err != nil {
		return fmt.Errorf("draft: %w", err)
	}
	_, err = fmt.Fprintln(con.Out, path)
	return err
}
