// Package config reads footfall.json: the sites being tracked and, for each,
// which events, values and routes may be stored.
package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strings"
)

// OtherPath stands for an address that matches none of a site's listed paths.
const OtherPath = "(other)"

var (
	siteRE = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)
	// NameRE is what an event or prop name may look like.
	NameRE = regexp.MustCompile(`^[a-z][a-z0-9_]{0,39}$`)
)

type Config struct {
	KeepDays int              `json:"keepDays"` // delete events older than this; 0 keeps them for good
	Sites    map[string]*Site `json:"sites"`
}

type Site struct {
	Key     string   `json:"-"`
	Name    string   `json:"name"`
	Origins []string `json:"origins"` // where browsers may send events from
	// Paths are route patterns: /products/:slug, or /docs/* for everything below.
	// Empty: addresses are stored, with parts that look like ids replaced by :id.
	Paths []string `json:"paths"`
	// Events lists what may be stored. Absent: any well-formed event is accepted.
	Events  map[string]map[string]Prop `json:"events"`
	Funnels []Funnel                   `json:"funnels"` // ready-made funnels on the dashboard
	// Lite is for a landing page: one screen instead of the whole dashboard.
	Lite bool   `json:"lite"`
	Goal string `json:"goal"` // lite: the event that counts as success
}

type Funnel struct {
	Name  string   `json:"name"`
	Steps []string `json:"steps"`
}

// Prop is what values a prop may have: "bool", "number", or a list of words.
type Prop struct {
	Kind   string // "bool", "number" or "list"
	Values []string
}

func (p *Prop) UnmarshalJSON(b []byte) error {
	var s string
	if json.Unmarshal(b, &s) == nil {
		if s != "bool" && s != "number" {
			return fmt.Errorf(`a prop is "bool", "number" or a list of allowed values, not %q`, s)
		}
		p.Kind = s
		return nil
	}
	p.Kind = "list"
	if err := json.Unmarshal(b, &p.Values); err != nil || len(p.Values) == 0 {
		return fmt.Errorf(`a prop is "bool", "number" or a list of allowed values, not %s`, b)
	}
	return nil
}

func (p Prop) MarshalJSON() ([]byte, error) {
	if p.Kind == "list" {
		return json.Marshal(p.Values)
	}
	return json.Marshal(p.Kind)
}

func Load(file string) (*Config, error) {
	b, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	c, err := Parse(b)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	return c, nil
}

func Parse(b []byte) (*Config, error) {
	c := &Config{}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields() // a misspelt key would otherwise be ignored
	if err := d.Decode(c); err != nil {
		return nil, err
	}
	if c.KeepDays < 0 || c.KeepDays > MaxDays {
		return nil, fmt.Errorf("keepDays is a number of days, or 0 to keep events for good")
	}
	if len(c.Sites) == 0 {
		return nil, fmt.Errorf("no sites")
	}
	for key, s := range c.Sites {
		if s == nil {
			return nil, fmt.Errorf("site %q is empty", key)
		}
		s.Key = key
		if err := s.check(); err != nil {
			return nil, fmt.Errorf("site %q: %w", key, err)
		}
	}
	return c, nil
}

func (s *Site) check() error {
	if !siteRE.MatchString(s.Key) {
		return fmt.Errorf("a site's key is up to 40 lowercase letters, digits and hyphens")
	}
	if s.Name == "" {
		s.Name = s.Key
	}
	if len(s.Origins) == 0 {
		return fmt.Errorf(`list its origins, e.g. "https://example.com" ("*" accepts any)`)
	}
	for i, o := range s.Origins {
		o = strings.ToLower(strings.TrimSuffix(o, "/"))
		s.Origins[i] = o
		if o == "*" {
			continue
		}
		u, err := url.Parse(o)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.Path != "" ||
			strings.Contains(strings.TrimPrefix(u.Host, "*."), "*") {
			return fmt.Errorf(`origin %q should look like "https://example.com" or "https://*.example.com"`, o)
		}
	}
	for _, p := range s.Paths {
		if !strings.HasPrefix(p, "/") || strings.ContainsAny(p, "?#@ ") {
			return fmt.Errorf("path %q should start with / and hold no spaces, ?, # or @", p)
		}
	}
	for name, props := range s.Events {
		if !NameRE.MatchString(name) {
			return fmt.Errorf("event %q: use lowercase letters, digits and _, up to 40", name)
		}
		for p := range props {
			if !NameRE.MatchString(p) {
				return fmt.Errorf("event %q, prop %q: use lowercase letters, digits and _, up to 40", name, p)
			}
		}
	}
	if s.Lite && (s.Events != nil || s.Funnels != nil) {
		return fmt.Errorf("a lite site has a goal instead of events and funnels")
	}
	if s.Goal != "" && (!s.Lite || !NameRE.MatchString(s.Goal)) {
		return fmt.Errorf("goal %q: a lite site's goal is an event name in lowercase letters, digits and _", s.Goal)
	}
	if s.Events != nil && s.Events["pageview"] == nil {
		s.Events["pageview"] = map[string]Prop{}
	}
	for _, f := range s.Funnels {
		if f.Name == "" || len(f.Steps) < 2 || len(f.Steps) > 8 {
			return fmt.Errorf("funnel %q needs a name and 2 to 8 steps", f.Name)
		}
		for _, st := range f.Steps {
			if _, _, ok := s.ParseStep(st); !ok {
				return fmt.Errorf("funnel %q: unknown step %q", f.Name, st)
			}
		}
	}
	return nil
}

// Strict reports whether only listed events are stored.
func (s *Site) Strict() bool { return s.Events != nil }

// AllowsOrigin reports whether a browser page at origin may send events.
func (s *Site) AllowsOrigin(origin string) bool {
	origin = strings.ToLower(origin)
	for _, o := range s.Origins {
		if o == "*" || (origin != "" && o == origin) {
			return true
		}
		if scheme, host, ok := strings.Cut(o, "://*."); ok &&
			strings.HasPrefix(origin, scheme+"://") && strings.HasSuffix(origin, "."+host) {
			return true
		}
	}
	return false
}

// ParseStep reads "signup_done" or "pageview@/pricing".
func (s *Site) ParseStep(v string) (name, path string, ok bool) {
	name, path, _ = strings.Cut(v, "@")
	if !NameRE.MatchString(name) || len(path) > 300 {
		return "", "", false
	}
	if s.Strict() {
		if _, known := s.Events[name]; !known {
			return "", "", false
		}
	}
	if path == "" || path == OtherPath {
		return name, path, true
	}
	if !strings.HasPrefix(path, "/") {
		return "", "", false
	}
	if len(s.Paths) > 0 {
		for _, p := range s.Paths {
			if p == path {
				return name, path, true
			}
		}
		return "", "", false
	}
	return name, path, true
}

// MaxDays is the longest period that can be asked for: a hundred years.
const MaxDays = 36500

// Period is the longest period there can be events for.
func (c *Config) Period() int {
	if c.KeepDays == 0 {
		return MaxDays
	}
	return c.KeepDays
}

// SiteKeys lists the sites in a fixed order.
func (c *Config) SiteKeys() []string {
	keys := make([]string, 0, len(c.Sites))
	for k := range c.Sites {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
