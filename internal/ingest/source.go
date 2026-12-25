package ingest

import (
	"net/url"
	"strings"
)

// Source reduces where a visit came from to a category. Only the category is
// stored, never the referring address. ref is the referring page or its host;
// own reports whether a host belongs to the site itself.
func Source(ref string, own func(host string) bool) string {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return "direct"
	}
	host := ref
	if strings.Contains(ref, "://") {
		u, err := url.Parse(ref)
		if err != nil {
			return "other"
		}
		host = u.Hostname()
	}
	host = strings.ToLower(host)
	if host == "" {
		return "direct"
	}
	if own(host) {
		return "internal"
	}
	host = strings.TrimPrefix(host, "www.")
	has := func(names ...string) bool {
		for _, n := range names {
			if host == n || strings.HasSuffix(host, "."+n) {
				return true
			}
		}
		return false
	}
	switch {
	case has("instagram.com"):
		return "instagram"
	case has("x.com", "twitter.com", "t.co"):
		return "x"
	case has("tiktok.com"):
		return "tiktok"
	case has("threads.net", "threads.com"):
		return "threads"
	case has("facebook.com", "fb.com", "messenger.com"):
		return "facebook"
	case has("linkedin.com", "lnkd.in"):
		return "linkedin"
	case has("reddit.com"):
		return "reddit"
	case has("youtube.com", "youtu.be"):
		return "youtube"
	case has("whatsapp.com", "t.me", "telegram.org", "discord.com", "slack.com"):
		return "chat"
	case has("chatgpt.com", "claude.ai", "perplexity.ai", "gemini.google.com", "copilot.microsoft.com"):
		return "ai"
	case strings.HasPrefix(host, "google.") || strings.Contains(host, ".google.") || has("bing.com", "duckduckgo.com", "search.yahoo.com", "ecosia.org", "search.brave.com"):
		return "search"
	}
	return "other"
}
