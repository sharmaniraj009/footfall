package ingest

import (
	"net/url"
	"strings"
)

// Source is where a visit came from, as a word. The referring address itself is
// never stored. A link's own utm_source says it best. Apps such as Instagram
// open links in a browser of their own and often give no referrer, but that
// browser names the app. own reports whether a host belongs to the site itself.
func Source(utm, ref, ua string, own func(host string) bool) string {
	if s := fromTag(utm); s != "" {
		return s
	}
	if s := fromHost(ref, own); s != "direct" {
		return s
	}
	for _, app := range [][2]string{
		{"Instagram", "instagram"}, {"Barcelona", "threads"}, {"FBAN", "facebook"}, {"FBAV", "facebook"},
		{"musical_ly", "tiktok"}, {"BytedanceWebview", "tiktok"}, {"LinkedInApp", "linkedin"},
	} {
		if strings.Contains(ua, app[0]) {
			return app[1]
		}
	}
	return "direct"
}

// fromTag reads a utm_source. Known names join the category the site itself
// has; others, such as "newsletter", are kept as they are.
func fromTag(utm string) string {
	t := Tag(utm)
	switch t {
	case "ig", "insta":
		return "instagram"
	case "fb", "meta":
		return "facebook"
	case "twitter":
		return "x"
	case "google", "bing", "duckduckgo":
		return "search"
	case "whatsapp", "telegram", "discord", "slack":
		return "chat"
	case "chatgpt", "claude", "perplexity", "gemini", "copilot":
		return "ai"
	}
	if strings.Contains(t, ".") { // instagram.com, chatgpt.com
		if s := fromHost(t, func(string) bool { return false }); s != "other" {
			return s
		}
	}
	return t
}

// Tag tidies a utm value: lowercase, up to 60 characters. Something that looks
// like an email address isn't kept.
func Tag(v string) string {
	v = strings.ToLower(strings.TrimSpace(v))
	if strings.Contains(v, "@") || !Plain(v, 60) {
		return ""
	}
	return v
}

// fromHost reduces a referring page, or its host, to a category.
func fromHost(ref string, own func(host string) bool) string {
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
