// Package export writes a dated JSON snapshot of the UniFi firewall configuration.
package export

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/larmic/fwcheck/internal/unifi"
)

// Resource is one collection of the Integration API that ends up in its own file.
type Resource struct {
	File string
	Path []string
}

// Resources are the collections every snapshot contains.
var Resources = []Resource{
	{File: "zones.json", Path: []string{"firewall", "zones"}},
	{File: "policies.json", Path: []string{"firewall", "policies"}},
	{File: "traffic-matching-lists.json", Path: []string{"traffic-matching-lists"}},
	{File: "networks.json", Path: []string{"networks"}},
	{File: "clients.json", Path: []string{"clients"}},
}

// ManifestFile describes the snapshot it is part of.
const ManifestFile = "snapshot.json"

// timeLayout names snapshot directories; it sorts chronologically and contains no colons.
const timeLayout = "2006-01-02T150405Z"

// Manifest is written to ManifestFile.
type Manifest struct {
	ExportedAt         time.Time      `json:"exportedAt"`
	FwcheckVersion     string         `json:"fwcheckVersion"`
	Console            string         `json:"console"`
	ApplicationVersion string         `json:"applicationVersion"`
	Site               unifi.Site     `json:"site"`
	Counts             map[string]int `json:"counts"`
}

// Options control a single export.
type Options struct {
	Site       string    // site ID, internal reference or name
	OutDir     string    // parent directory of the snapshot directories
	Console    string    // console URL for the manifest, without credentials
	Version    string    // fwcheck version for the manifest
	ExportedAt time.Time // also names the snapshot directory
}

// Run fetches all Resources of the site and writes them to OutDir/<timestamp>/.
// The directory appears only once every file has been written, so a failed export
// never leaves a half-written snapshot behind. It returns the snapshot directory.
func Run(ctx context.Context, client *unifi.Client, opts Options) (string, error) {
	info, err := client.Info(ctx)
	if err != nil {
		return "", fmt.Errorf("read application info: %w", err)
	}
	site, err := client.FindSite(ctx, opts.Site)
	if err != nil {
		return "", err
	}

	exportedAt := opts.ExportedAt.UTC()
	manifest := Manifest{
		ExportedAt:         exportedAt,
		FwcheckVersion:     opts.Version,
		Console:            opts.Console,
		ApplicationVersion: info.ApplicationVersion,
		Site:               site,
		Counts:             make(map[string]int, len(Resources)),
	}
	files := make(map[string]any, len(Resources)+1)
	for _, r := range Resources {
		items, err := client.List(ctx, unifi.SitePath(site.ID, r.Path...)...)
		if err != nil {
			return "", fmt.Errorf("export %s: %w", r.File, err)
		}
		files[r.File] = items
		manifest.Counts[r.File] = len(items)
	}
	files[ManifestFile] = manifest

	return write(opts.OutDir, exportedAt.Format(timeLayout), files)
}

// write creates dir/name atomically: all files go to a temporary directory that is renamed at the end.
func write(dir, name string, files map[string]any) (_ string, err error) {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return "", fmt.Errorf("create output directory: %w", err)
	}
	target := filepath.Join(dir, name)
	if _, err := os.Stat(target); err == nil {
		return "", fmt.Errorf("snapshot %s already exists", target)
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("check snapshot directory: %w", err)
	}

	tmp, err := os.MkdirTemp(dir, ".tmp-"+name+"-")
	if err != nil {
		return "", fmt.Errorf("create temporary directory: %w", err)
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, os.RemoveAll(tmp))
		}
	}()

	for file, v := range files {
		data, err := json.MarshalIndent(v, "", "  ")
		if err != nil {
			return "", fmt.Errorf("encode %s: %w", file, err)
		}
		if err := os.WriteFile(filepath.Join(tmp, file), append(data, '\n'), 0o600); err != nil {
			return "", fmt.Errorf("write %s: %w", file, err)
		}
	}
	if err := os.Rename(tmp, target); err != nil {
		return "", fmt.Errorf("move snapshot into place: %w", err)
	}
	return target, nil
}
