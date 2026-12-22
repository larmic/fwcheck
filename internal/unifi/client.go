// Package unifi is a read-only client for the official UniFi Network Integration API
// (https://<console>/proxy/network/integration/v1, authenticated with an X-API-KEY header).
package unifi

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	// integrationPath is appended to the console URL.
	integrationPath = "/proxy/network/integration/v1"
	// pageSize is the number of items requested per page.
	pageSize = 200
	// maxBodySize limits how much of a single response is read.
	maxBodySize = 16 << 20 // 16 MiB
	// maxErrorBody limits how much of an error response ends up in an error message.
	maxErrorBody = 512
)

// Client calls the UniFi Network Integration API.
type Client struct {
	http   *http.Client
	base   *url.URL
	apiKey string
}

// New returns a Client for the console at consoleURL (for example https://192.168.1.1).
// The caller is responsible for configuring a timeout on httpClient, see NewHTTPClient.
func New(httpClient *http.Client, consoleURL *url.URL, apiKey string) *Client {
	base := *consoleURL
	base.Path = strings.TrimSuffix(base.Path, "/") + integrationPath
	base.RawPath = ""
	base.RawQuery = ""
	base.Fragment = ""
	return &Client{http: httpClient, base: &base, apiKey: apiKey}
}

// NewHTTPClient returns an HTTP client for the Integration API that verifies the server
// certificate with tlsConfig (see TLSConfig); nil means the system trust store.
// Redirects are never followed, so the API key cannot leak to another host.
func NewHTTPClient(timeout time.Duration, tlsConfig *tls.Config) *http.Client {
	if tlsConfig == nil {
		tlsConfig = &tls.Config{MinVersion: tls.VersionTLS12}
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.TLSClientConfig = tlsConfig
	return &http.Client{
		Timeout:   timeout,
		Transport: tr,
		CheckRedirect: func(req *http.Request, _ []*http.Request) error {
			return fmt.Errorf("refusing to follow redirect to %s", req.URL.Redacted())
		},
	}
}

// Info describes the Network application.
type Info struct {
	ApplicationVersion string `json:"applicationVersion"`
}

// Site is a UniFi site. InternalReference is the short name used in the UniFi UI URLs, e.g. "default".
type Site struct {
	ID                string `json:"id"`
	InternalReference string `json:"internalReference"`
	Name              string `json:"name"`
}

// Info returns information about the Network application.
func (c *Client) Info(ctx context.Context) (Info, error) {
	var info Info
	if err := c.get(ctx, []string{"info"}, nil, &info); err != nil {
		return Info{}, err
	}
	return info, nil
}

// FindSite returns the site whose ID, internal reference or name equals ref.
func (c *Client) FindSite(ctx context.Context, ref string) (Site, error) {
	items, err := c.List(ctx, "sites")
	if err != nil {
		return Site{}, err
	}
	names := make([]string, 0, len(items))
	for _, raw := range items {
		var s Site
		if err := json.Unmarshal(raw, &s); err != nil {
			return Site{}, fmt.Errorf("decode site: %w", err)
		}
		if s.ID == ref || s.InternalReference == ref || s.Name == ref {
			return s, nil
		}
		names = append(names, fmt.Sprintf("%q (%s)", s.InternalReference, s.Name))
	}
	return Site{}, fmt.Errorf("site %q not found, available: %s", ref, strings.Join(names, ", "))
}

// SitePath returns the path segments of a resource below a site,
// e.g. SitePath(id, "firewall", "zones").
func SitePath(siteID string, resource ...string) []string {
	return append([]string{"sites", siteID}, resource...)
}

// page is the envelope of every paginated Integration API response.
type page struct {
	Offset     int               `json:"offset"`
	Count      int               `json:"count"`
	TotalCount int               `json:"totalCount"`
	Data       []json.RawMessage `json:"data"`
}

// Get fetches the single resource at the given path segments, e.g. the details of one network,
// and returns it unchanged.
func (c *Client) Get(ctx context.Context, path ...string) (json.RawMessage, error) {
	var raw json.RawMessage
	if err := c.get(ctx, path, nil, &raw); err != nil {
		return nil, err
	}
	return raw, nil
}

// StatusError is an answer of the API other than 200 OK.
type StatusError struct {
	Path   string
	Status string
	Code   int
	Body   string
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("GET %s: %s: %s", e.Path, e.Status, e.Body)
}

// List fetches all pages of the collection at the given path segments and returns its items
// unchanged. Each segment is escaped, so a segment can never add or leave a path level.
func (c *Client) List(ctx context.Context, path ...string) ([]json.RawMessage, error) {
	items := []json.RawMessage{}
	for {
		q := url.Values{}
		q.Set("offset", strconv.Itoa(len(items)))
		q.Set("limit", strconv.Itoa(pageSize))

		var p page
		if err := c.get(ctx, path, q, &p); err != nil {
			return nil, err
		}
		items = append(items, p.Data...)
		if len(p.Data) == 0 || len(items) >= p.TotalCount {
			return items, nil
		}
	}
}

func (c *Client) get(ctx context.Context, segments []string, query url.Values, into any) error {
	escaped := make([]string, len(segments))
	for i, s := range segments {
		if s == "" || s == "." || s == ".." {
			return fmt.Errorf("invalid path segment %q", s)
		}
		escaped[i] = url.PathEscape(s)
	}
	path := strings.Join(escaped, "/")
	target := c.base.String() + "/" + path
	if len(query) > 0 {
		target += "?" + query.Encode()
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return fmt.Errorf("build request for %s: %w", path, err)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("X-API-KEY", c.apiKey)

	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("GET %s: %w", path, err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBody))
		return &StatusError{Path: path, Status: resp.Status, Code: resp.StatusCode, Body: string(bytes.TrimSpace(msg))}
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBodySize+1))
	if err != nil {
		return fmt.Errorf("GET %s: read body: %w", path, err)
	}
	if len(body) > maxBodySize {
		return fmt.Errorf("GET %s: response larger than %d bytes", path, maxBodySize)
	}
	if err := json.Unmarshal(body, into); err != nil {
		return fmt.Errorf("GET %s: decode body: %w", path, err)
	}
	return nil
}
