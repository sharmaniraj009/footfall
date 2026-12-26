package config

import (
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	c, err := Load("../../footfall.example.json")
	if err != nil {
		t.Fatalf("the example config must load: %v", err)
	}
	if c.KeepDays != 0 || len(c.Sites) != 3 {
		t.Errorf("got %d days, %d sites", c.KeepDays, len(c.Sites))
	}
	for _, bad := range []struct{ json, want string }{
		{`{"sites":{}}`, "no sites"},
		{`{"sites":{"shop":{"origins":["*"],"lite":true,"events":{}}}}`, "lite"},
		{`{"sites":{"shop":{"origins":["*"],"goal":"signup"}}}`, "goal"},
		{`{"keepDays":-1,"sites":{"shop":{"origins":["*"]}}}`, "keepDays"},
		{`{"sites":{"Shop":{"origins":["*"]}}}`, "lowercase"},
		{`{"sites":{"shop":{}}}`, "origins"},
		{`{"sites":{"shop":{"origins":["example.com"]}}}`, "origin"},
		{`{"sites":{"shop":{"origins":["*"],"event":{}}}}`, "unknown field"},
		{`{"sites":{"shop":{"origins":["*"],"events":{"a":{"b":"text"}}}}}`, "bool"},
		{`{"sites":{"shop":{"origins":["*"],"events":{"a":{}},"funnels":[{"name":"x","steps":["a","b"]}]}}}`, "unknown step"},
	} {
		if _, err := Parse([]byte(bad.json)); err == nil || !strings.Contains(err.Error(), bad.want) {
			t.Errorf("%s: got %v, want an error about %q", bad.json, err, bad.want)
		}
	}
}

func TestAllowsOrigin(t *testing.T) {
	s := &Site{Origins: []string{"https://example.com", "https://*.example.org"}}
	for origin, want := range map[string]bool{
		"https://example.com": true, "https://EXAMPLE.com": true, "http://example.com": false,
		"https://a.example.org": true, "https://example.org": false, "https://badexample.org": false,
		"https://example.com.evil.net": false, "": false, "null": false,
	} {
		if got := s.AllowsOrigin(origin); got != want {
			t.Errorf("AllowsOrigin(%q) = %v", origin, got)
		}
	}
}
