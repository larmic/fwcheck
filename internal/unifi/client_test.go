package unifi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"
)

const testKey = "secret-key"

// fakeAPI serves paginated collections under /proxy/network/integration/v1 and
// records every request path.
type fakeAPI struct {
	collections map[string][]any // path below v1 → items
	resources   map[string]any   // path below v1 → a single resource
	maxLimit    int              // server-side page size cap, like the real API
	paths       []string
}

func (f *fakeAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.paths = append(f.paths, r.URL.EscapedPath())
	if r.Header.Get("X-API-KEY") != testKey {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = fmt.Fprint(w, `{"statusCode":401,"statusName":"UNAUTHORIZED","message":"bad key"}`)
		return
	}
	path, ok := strings.CutPrefix(r.URL.EscapedPath(), integrationPath+"/")
	if !ok {
		http.NotFound(w, r)
		return
	}
	if path == "info" {
		_, _ = fmt.Fprint(w, `{"applicationVersion":"10.1.85"}`)
		return
	}
	if res, ok := f.resources[path]; ok {
		_ = json.NewEncoder(w).Encode(res)
		return
	}
	items, ok := f.collections[path]
	if !ok {
		http.NotFound(w, r)
		return
	}
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if f.maxLimit > 0 && limit > f.maxLimit {
		limit = f.maxLimit
	}
	end := min(offset+limit, len(items))
	data := items[min(offset, len(items)):end]
	_ = json.NewEncoder(w).Encode(map[string]any{
		"offset": offset, "limit": limit, "count": len(data), "totalCount": len(items), "data": data,
	})
}

func newTestClient(t *testing.T, h http.Handler, key string) *Client {
	t.Helper()
	ts := httptest.NewServer(h)
	t.Cleanup(ts.Close)
	u, err := url.Parse(ts.URL)
	if err != nil {
		t.Fatal(err)
	}
	return New(NewHTTPClient(5*time.Second, nil), u, key)
}

func items(n int) []any {
	out := make([]any, n)
	for i := range out {
		out[i] = map[string]any{"id": fmt.Sprintf("item-%d", i)}
	}
	return out
}

func TestList(t *testing.T) {
	tests := []struct {
		name      string
		items     []any
		maxLimit  int
		wantCount int
		wantCalls int
	}{
		{name: "empty collection", items: []any{}, wantCount: 0, wantCalls: 1},
		{name: "single page", items: items(3), wantCount: 3, wantCalls: 1},
		{name: "exactly one full page", items: items(pageSize), wantCount: pageSize, wantCalls: 1},
		{name: "several pages", items: items(2*pageSize + 1), wantCount: 2*pageSize + 1, wantCalls: 3},
		{name: "server caps the page size", items: items(25), maxLimit: 10, wantCount: 25, wantCalls: 3},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			api := &fakeAPI{collections: map[string][]any{"sites/s1/clients": tt.items}, maxLimit: tt.maxLimit}
			c := newTestClient(t, api, testKey)

			got, err := c.List(context.Background(), SitePath("s1", "clients")...)
			if err != nil {
				t.Fatalf("List: %v", err)
			}
			if len(got) != tt.wantCount {
				t.Errorf("got %d items, want %d", len(got), tt.wantCount)
			}
			if len(api.paths) != tt.wantCalls {
				t.Errorf("got %d requests, want %d", len(api.paths), tt.wantCalls)
			}
			for i, raw := range got {
				if want := fmt.Sprintf(`{"id":"item-%d"}`, i); string(raw) != want {
					t.Fatalf("item %d = %s, want %s", i, raw, want)
				}
			}
		})
	}
}

func TestListErrors(t *testing.T) {
	tests := []struct {
		name    string
		handler http.HandlerFunc
		key     string
		path    []string
		wantErr string
	}{
		{
			name:    "wrong api key",
			handler: (&fakeAPI{collections: map[string][]any{"sites": {}}}).ServeHTTP,
			key:     "wrong",
			path:    []string{"sites"},
			wantErr: `401 Unauthorized: {"statusCode":401,"statusName":"UNAUTHORIZED","message":"bad key"}`,
		},
		{
			name:    "unknown resource",
			handler: (&fakeAPI{}).ServeHTTP,
			key:     testKey,
			path:    []string{"sites"},
			wantErr: "404 Not Found",
		},
		{
			name: "invalid json",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				_, _ = fmt.Fprint(w, `<html>`)
			},
			key:     testKey,
			path:    []string{"sites"},
			wantErr: "decode body",
		},
		{
			name: "response too large",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				_, _ = fmt.Fprint(w, strings.Repeat(" ", maxBodySize+1))
			},
			key:     testKey,
			path:    []string{"sites"},
			wantErr: "response larger than",
		},
		{
			name: "redirects are not followed",
			handler: func(w http.ResponseWriter, r *http.Request) {
				http.Redirect(w, r, "https://elsewhere.example/steal", http.StatusFound)
			},
			key:     testKey,
			path:    []string{"sites"},
			wantErr: "refusing to follow redirect to https://elsewhere.example/steal",
		},
		{
			name:    "dot dot segment",
			handler: (&fakeAPI{}).ServeHTTP,
			key:     testKey,
			path:    SitePath("..", "clients"),
			wantErr: `invalid path segment ".."`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := newTestClient(t, tt.handler, tt.key)
			_, err := c.List(context.Background(), tt.path...)
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("err = %v, want it to contain %q", err, tt.wantErr)
			}
		})
	}
}

func TestSitePathIsEscaped(t *testing.T) {
	api := &fakeAPI{collections: map[string][]any{"sites/a%2Fb/clients": items(1)}}
	c := newTestClient(t, api, testKey)

	if _, err := c.List(context.Background(), SitePath("a/b", "clients")...); err != nil {
		t.Fatalf("List: %v", err)
	}
	if want := integrationPath + "/sites/a%2Fb/clients"; api.paths[0] != want {
		t.Errorf("path = %s, want %s", api.paths[0], want)
	}
}

func TestNewKeepsConsolePathPrefix(t *testing.T) {
	api := &fakeAPI{}
	ts := httptest.NewServer(api)
	t.Cleanup(ts.Close)
	u, err := url.Parse(ts.URL + "/unifi/?x=1#frag")
	if err != nil {
		t.Fatal(err)
	}
	c := New(NewHTTPClient(5*time.Second, nil), u, testKey)

	_, _ = c.Info(context.Background())
	if want := "/unifi" + integrationPath + "/info"; api.paths[0] != want {
		t.Errorf("path = %s, want %s", api.paths[0], want)
	}
}

func TestInfo(t *testing.T) {
	c := newTestClient(t, &fakeAPI{}, testKey)
	info, err := c.Info(context.Background())
	if err != nil {
		t.Fatalf("Info: %v", err)
	}
	if info.ApplicationVersion != "10.1.85" {
		t.Errorf("ApplicationVersion = %q", info.ApplicationVersion)
	}

	if _, err := newTestClient(t, &fakeAPI{}, "wrong").Info(context.Background()); err == nil {
		t.Error("Info with wrong key: want error")
	}
}

func TestFindSite(t *testing.T) {
	sites := []any{
		map[string]any{"id": "uuid-1", "internalReference": "default", "name": "Default"},
		map[string]any{"id": "uuid-2", "internalReference": "a1b2c3", "name": "Garden house"},
	}
	tests := []struct {
		ref     string
		wantID  string
		wantErr string
	}{
		{ref: "default", wantID: "uuid-1"},
		{ref: "uuid-2", wantID: "uuid-2"},
		{ref: "Garden house", wantID: "uuid-2"},
		{ref: "missing", wantErr: `site "missing" not found, available: "default" (Default), "a1b2c3" (Garden house)`},
	}
	for _, tt := range tests {
		t.Run(tt.ref, func(t *testing.T) {
			c := newTestClient(t, &fakeAPI{collections: map[string][]any{"sites": sites}}, testKey)
			site, err := c.FindSite(context.Background(), tt.ref)
			if tt.wantErr != "" {
				if err == nil || err.Error() != tt.wantErr {
					t.Fatalf("err = %v, want %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("FindSite: %v", err)
			}
			if site.ID != tt.wantID {
				t.Errorf("ID = %q, want %q", site.ID, tt.wantID)
			}
		})
	}
}

func TestFindSiteErrors(t *testing.T) {
	c := newTestClient(t, &fakeAPI{collections: map[string][]any{"sites": {"not an object"}}}, testKey)
	if _, err := c.FindSite(context.Background(), "default"); err == nil || !strings.Contains(err.Error(), "decode site") {
		t.Errorf("err = %v, want decode error", err)
	}

	c = newTestClient(t, &fakeAPI{}, testKey)
	if _, err := c.FindSite(context.Background(), "default"); err == nil {
		t.Error("want error when sites cannot be listed")
	}
}

func TestGet(t *testing.T) {
	api := &fakeAPI{resources: map[string]any{
		"sites/s1/networks/n1": map[string]any{"id": "n1", "ipv4Configuration": map[string]any{"prefixLength": 24}},
	}}
	c := newTestClient(t, api, testKey)

	raw, err := c.Get(context.Background(), SitePath("s1", "networks", "n1")...)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(raw), `{"id":"n1","ipv4Configuration":{"prefixLength":24}}`; got != want {
		t.Errorf("Get = %s, want %s", got, want)
	}
}

func TestGetErrors(t *testing.T) {
	tests := []struct {
		name     string
		key      string
		path     []string
		wantCode int
	}{
		{name: "not found", key: testKey, path: SitePath("s1", "networks", "missing"), wantCode: http.StatusNotFound},
		{name: "wrong key", key: "wrong", path: SitePath("s1", "networks", "n1"), wantCode: http.StatusUnauthorized},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			api := &fakeAPI{resources: map[string]any{"sites/s1/networks/n1": map[string]any{"id": "n1"}}}
			c := newTestClient(t, api, tt.key)

			_, err := c.Get(context.Background(), tt.path...)
			statusErr, ok := errors.AsType[*StatusError](err)
			if !ok {
				t.Fatalf("Get error = %v, want a *StatusError", err)
			}
			if statusErr.Code != tt.wantCode {
				t.Errorf("Code = %d, want %d", statusErr.Code, tt.wantCode)
			}
			if !strings.Contains(err.Error(), "GET sites/s1/networks/") {
				t.Errorf("error %q does not name the path", err)
			}
		})
	}
}
