package ingest

import (
	"testing"

	"footfall/internal/config"
)

func TestPath(t *testing.T) {
	listed := &config.Site{Paths: []string{"/", "/products", "/products/:slug", "/products/new", "/docs/*"}}
	free := &config.Site{}
	for _, c := range []struct {
		site     *config.Site
		in, want string
	}{
		{listed, "/", "/"},
		{listed, "/products/", "/products"},
		{listed, "/products/red-shoe?ref=anna", "/products/:slug"},
		{listed, "/products/new", "/products/new"},
		{listed, "/products/a/b", "(other)"},
		{listed, "/docs", "/docs/*"},
		{listed, "/docs/a/b", "/docs/*"},
		{listed, "/secret", "(other)"},
		{free, "/blog/hello-world/?q=x#y", "/blog/hello-world"},
		{free, "/users/42/edit", "/users/:id/edit"},
		{free, "/o/3f2b8c1e-9d4a-4c1b-8e2f-1a2b3c4d5e6f", "/o/:id"},
		{free, "/u/anna%40example.com", "/u/:id"},
		{free, "/x%00y", "/:id"},
		{free, "https://example.com/a", "(other)"},
	} {
		if got := Path(c.site, c.in); got != c.want {
			t.Errorf("Path(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestSource(t *testing.T) {
	own := func(h string) bool { return h == "www.example.com" }
	for ref, want := range map[string]string{
		"": "direct", "www.example.com": "internal", "https://www.google.co.in/": "search", "l.instagram.com": "instagram",
		"t.co": "x", "chatgpt.com": "ai", "gemini.google.com": "ai", "news.ycombinator.com": "other", "notx.com": "other",
	} {
		if got := Source("", ref, "", own); got != want {
			t.Errorf("Source(%q) = %q, want %q", ref, got, want)
		}
	}
	const app = "Mozilla/5.0 (iPhone) Mobile/15E148 Instagram 350.0"
	for _, c := range [][4]string{
		{"", "", app, "instagram"}, {"", "t.co", app, "x"}, {"IG", "www.google.com", "", "instagram"},
		{"chatgpt.com", "", "", "ai"}, {"Newsletter", "", app, "newsletter"}, {"anna@example.com", "", "", "direct"},
	} {
		if got := Source(c[0], c[1], c[2], own); got != c[3] {
			t.Errorf("Source(%q, %q, %q) = %q, want %q", c[0], c[1], c[2], got, c[3])
		}
	}
}
