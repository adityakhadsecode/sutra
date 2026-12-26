package sutra

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestNewClientURL(t *testing.T) {
	for _, tt := range []struct {
		name     string
		url      string
		wantBase string
		wantErr  bool
	}{
		{name: "empty", url: "", wantErr: true},
		{name: "missing scheme with port", url: "localhost:7233", wantErr: true},
		{name: "missing scheme bare host", url: "sutra.internal", wantErr: true},
		{name: "unsupported scheme", url: "ftp://host", wantErr: true},
		{name: "missing host", url: "http://", wantErr: true},
		{name: "port without host", url: "http://:7233", wantErr: true},
		{name: "http localhost", url: "http://localhost:7233", wantBase: "http://localhost:7233"},
		{name: "http localhost trailing slash", url: "http://localhost:7233/", wantBase: "http://localhost:7233"},
		{name: "https with base path", url: "https://host/base", wantBase: "https://host/base"},
		{name: "https with base path trailing slash", url: "https://host/base/", wantBase: "https://host/base"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c, err := NewClient(ClientOptions{URL: tt.url})
			if tt.wantErr {
				if err == nil {
					t.Fatalf("NewClient(%q) succeeded with base %q, want error", tt.url, c.t.base)
				}
				if !strings.Contains(err.Error(), "http://") {
					t.Errorf("error %q should include an example URL", err.Error())
				}
				return
			}
			if err != nil {
				t.Fatalf("NewClient(%q) unexpected error: %v", tt.url, err)
			}
			if c.t.base != tt.wantBase {
				t.Errorf("base = %q, want %q", c.t.base, tt.wantBase)
			}
		})
	}

	for _, tt := range []struct {
		name     string
		suffix   string
		wantPath string
	}{
		{name: "trailing slash sends single slash path", suffix: "/", wantPath: "/api/v1/namespaces/default/workflows"},
		{name: "base path preserved", suffix: "/base", wantPath: "/base/api/v1/namespaces/default/workflows"},
		{name: "base path with trailing slash preserved", suffix: "/base/", wantPath: "/base/api/v1/namespaces/default/workflows"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var gotURI string
			var calls int
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls++
				if calls == 1 {
					gotURI = r.RequestURI
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"runs":[]}`))
			}))
			defer srv.Close()

			c, err := NewClient(ClientOptions{URL: srv.URL + tt.suffix, HTTPClient: srv.Client()})
			if err != nil {
				t.Fatalf("NewClient(%q): %v", srv.URL+tt.suffix, err)
			}
			if _, err := c.ListWorkflows(context.Background(), ListOptions{}); err != nil {
				t.Fatalf("ListWorkflows: %v", err)
			}
			if calls != 1 {
				t.Errorf("request count = %d, want 1", calls)
			}
			gotPath, _, _ := strings.Cut(gotURI, "?")
			if gotPath != tt.wantPath {
				t.Errorf("first request path = %q (raw URI %q), want %q", gotPath, gotURI, tt.wantPath)
			}
		})
	}
}
