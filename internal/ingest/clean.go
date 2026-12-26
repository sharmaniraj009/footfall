// Package ingest checks incoming events against a site's config and writes
// them to the store in batches.
package ingest

import (
	"math"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"footfall/internal/config"
)

const (
	maxProps = 20
	maxText  = 100 // characters in a free-form prop value
)

var (
	SessionRE = regexp.MustCompile(`^[A-Za-z0-9_-]{16,40}$`)
	digitsRE  = regexp.MustCompile(`^\d+$`)
	hexRE     = regexp.MustCompile(`^[0-9a-fA-F-]{12,}$`)
)

// In is one event as a browser or a server sends it.
type In struct {
	Name  string         `json:"name"`
	Path  string         `json:"path"`
	Props map[string]any `json:"props"`
	Ago   float64        `json:"ago"` // browsers: milliseconds before the batch was sent
	Ref   string         `json:"ref"` // browsers: the referring host, on a visit's first page view ("" for none)
	First bool           `json:"first"`
	// The link's utm_source and utm_campaign, on a visit's first page view.
	UTMSource   string `json:"utmSource"`
	UTMCampaign string `json:"utmCampaign"`

	// Events sent by the site's own server.
	User    string     `json:"user"`
	Session string     `json:"session"`
	At      *time.Time `json:"at"`
}

// Clean checks an event against the site's config. why says what was wrong
// when the event must be dropped, or which props were left out.
func Clean(s *config.Site, in In) (path string, props map[string]any, ok bool, why string) {
	if !config.NameRE.MatchString(in.Name) {
		return "", nil, false, "event names are lowercase letters, digits and _, up to 40"
	}
	spec, known := s.Events[in.Name]
	if s.Strict() && !known {
		return "", nil, false, "not in this site's events"
	}
	props = map[string]any{}
	var left []string
	for k, v := range in.Props {
		var val any
		var good bool
		if s.Strict() {
			p, listed := spec[k]
			if listed {
				val, good = listedValue(p, v)
			}
		} else if config.NameRE.MatchString(k) && len(props) < maxProps {
			val, good = freeValue(v)
		}
		if good {
			props[k] = val
		} else {
			left = append(left, k)
		}
	}
	if len(left) > 0 {
		why = "left out props that aren't allowed: " + strings.Join(left, ", ")
	}
	return Path(s, in.Path), props, true, why
}

// listedValue accepts only what the config allows. HTML attributes and form
// values arrive as text, so "true" and "3" are read as what they mean.
func listedValue(p config.Prop, v any) (any, bool) {
	text := ""
	switch x := v.(type) {
	case string:
		text = x
	case bool:
		text = strconv.FormatBool(x)
	case float64:
		text = strconv.FormatFloat(x, 'f', -1, 64)
	default:
		return nil, false
	}
	switch p.Kind {
	case "bool":
		return text == "true", text == "true" || text == "false"
	case "number":
		f, err := strconv.ParseFloat(text, 64)
		return f, err == nil && !math.IsNaN(f) && !math.IsInf(f, 0)
	}
	for _, a := range p.Values {
		if a == text {
			return a, true
		}
	}
	return nil, false
}

func freeValue(v any) (any, bool) {
	switch x := v.(type) {
	case bool, float64:
		return x, true
	case string:
		return x, x != "" && Plain(x, maxText)
	}
	return nil, false
}

// Plain reports valid text of at most max characters without control characters.
func Plain(s string, max int) bool {
	if !utf8.ValidString(s) || utf8.RuneCountInString(s) > max {
		return false
	}
	return strings.IndexFunc(s, unicode.IsControl) < 0
}

// Path turns an address into what is stored: the listed route it matches, or
// config.OtherPath. A site without listed paths gets the address itself, with
// the parts that look like ids, emails or tokens replaced. Never a query string.
func Path(s *config.Site, raw string) string {
	raw, _, _ = strings.Cut(raw, "?")
	raw, _, _ = strings.Cut(raw, "#")
	if raw == "" {
		return ""
	}
	if !strings.HasPrefix(raw, "/") || len(raw) > 2000 {
		return config.OtherPath
	}
	parts := strings.FieldsFunc(raw, func(r rune) bool { return r == '/' })
	if len(s.Paths) > 0 {
		best, score := config.OtherPath, -1
		for _, p := range s.Paths {
			if n := match(p, parts); n > score {
				best, score = p, n
			}
		}
		return best
	}
	for i, p := range parts {
		if d, err := url.PathUnescape(p); err == nil {
			p = d
		}
		if digitsRE.MatchString(p) || hexRE.MatchString(p) || strings.ContainsAny(p, "@/") || !Plain(p, 60) {
			p = ":id"
		}
		parts[i] = p
	}
	out := "/" + strings.Join(parts, "/")
	if len(out) > 300 {
		return config.OtherPath
	}
	return out
}

// match scores how closely a pattern fits, or -1: exact parts beat :params,
// which beat a trailing *.
func match(pattern string, parts []string) int {
	want := strings.FieldsFunc(pattern, func(r rune) bool { return r == '/' })
	score := 1
	for i, w := range want {
		if w == "*" && i == len(want)-1 {
			return score
		}
		if i >= len(parts) {
			return -1
		}
		switch {
		case strings.HasPrefix(w, ":"):
			score += 10
		case w == parts[i]:
			score += 100
		default:
			return -1
		}
	}
	if len(want) != len(parts) {
		return -1
	}
	return score + 1
}

var botMarks = []string{
	"bot", "crawl", "spider", "slurp", "preview", "facebookexternalhit", "embedly", "whatsapp", "telegram",
	"discord", "slack", "curl", "wget", "python", "go-http", "headless", "lighthouse", "pingdom", "uptime",
	"monitor", "httpclient", "okhttp", "axios", "node-fetch", "java/",
}

// IsBot reports user agents that shouldn't count as visitors.
func IsBot(ua string) bool {
	ua = strings.ToLower(ua)
	if ua == "" {
		return true
	}
	for _, m := range botMarks {
		if strings.Contains(ua, m) {
			return true
		}
	}
	return false
}

func Device(ua string) string {
	if strings.Contains(ua, "Mobi") || strings.Contains(ua, "Android") || strings.Contains(ua, "iPhone") {
		return "phone"
	}
	return "desktop"
}
