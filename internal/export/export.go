// Package export writes a dated JSON snapshot of the UniFi firewall configuration.
package export

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/larmic/fwcheck/internal/snapshot"
	"github.com/larmic/fwcheck/internal/unifi"
)

// Resource is one collection of the Integration API that ends up in its own file.
type Resource struct {
	File string
	Path []string
	// Details replaces every item of the list with its details (GET Path/<id>), which carry more
	// than the list: for networks the IPv4 configuration that fwcheck netns needs. A version of
	// UniFi Network without the details endpoint keeps the list item.
	Details bool
}

// Resources are the collections every snapshot contains.
var Resources = []Resource{
	{File: snapshot.ZonesFile, Path: []string{"firewall", "zones"}},
	{File: snapshot.PoliciesFile, Path: []string{"firewall", "policies"}},
	{File: snapshot.TrafficMatchingListsFile, Path: []string{"traffic-matching-lists"}},
	{File: snapshot.NetworksFile, Path: []string{"networks"}, Details: true},
	{File: snapshot.ClientsFile, Path: []string{"clients"}},
	{File: snapshot.DevicesFile, Path: []string{"devices"}},
}

// ManifestFile describes the snapshot it is part of.
const ManifestFile = snapshot.ManifestFile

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
	manifest := snapshot.Manifest{
		ExportedAt:         exportedAt,
		FwcheckVersion:     opts.Version,
		Console:            opts.Console,
		ApplicationVersion: info.ApplicationVersion,
		Site:               snapshot.Site(site),
		Counts:             make(map[string]int, len(Resources)),
	}
	files := make(map[string]any, len(Resources)+1)
	for _, r := range Resources {
		items, err := client.List(ctx, unifi.SitePath(site.ID, r.Path...)...)
		if err == nil && r.Details {
			err = details(ctx, client, unifi.SitePath(site.ID, r.Path...), items)
		}
		if err != nil {
			return "", fmt.Errorf("export %s: %w", r.File, err)
		}
		files[r.File] = items
		manifest.Counts[r.File] = len(items)
	}
	files[ManifestFile] = manifest

	return write(opts.OutDir, exportedAt.Format(snapshot.DirLayout), files)
}

// details replaces every item of a list with its details from path/<id>. A 404 keeps the list
// item: that version of UniFi Network has no details endpoint, and the snapshot simply lacks what
// only the details carry. Every other error fails the export.
func details(ctx context.Context, client *unifi.Client, path []string, items []json.RawMessage) error {
	for i, item := range items {
		var ref struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(item, &ref); err != nil || ref.ID == "" {
			return fmt.Errorf("item %d has no id", i)
		}
		detail, err := client.Get(ctx, append(slices.Clone(path), ref.ID)...)
		if statusErr, ok := errors.AsType[*unifi.StatusError](err); ok && statusErr.Code == http.StatusNotFound {
			continue
		}
		if err != nil {
			return fmt.Errorf("details of %s: %w", ref.ID, err)
		}
		items[i] = detail
	}
	return nil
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
