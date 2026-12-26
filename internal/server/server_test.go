package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/jackc/pgx/v5"

	"footfall/internal/config"
	"footfall/internal/ingest"
	"footfall/internal/store"
)

const (
	secret    = "0123456789abcdef0123456789abcdef"
	password  = "correct horse"
	origin    = "https://shop.example.com"
	browserUA = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 Chrome/140.0 Safari/537.36"
	visitA    = "aaaaaaaaaaaaaaaaaaaa"
	visitB    = "bbbbbbbbbbbbbbbbbbbb"
	testConf  = `{"sites": {
		"shop": {"origins": ["https://shop.example.com"], "paths": ["/", "/login", "/p/:slug"],
			"events": {"login_start": {}, "signup_done": {"news": "bool"}, "cart_add": {"size": ["s", "m"], "n": "number"}}},
		"land": {"origins": ["*"], "lite": true, "goal": "signup"},
		"blog": {"origins": ["*"]}}}`
)

type obj = map[string]any

type env struct {
	*testing.T
	url string
	st  *store.Store
	rec *ingest.Recorder
}

// newEnv runs a server on a schema of its own, so tests can run side by side.
func newEnv(t *testing.T) *env {
	t.Helper()
	t.Parallel()
	base := os.Getenv("FOOTFALL_TEST_DATABASE_URL")
	if base == "" {
		t.Skip("FOOTFALL_TEST_DATABASE_URL not set")
	}
	ctx := context.Background()
	schema := fmt.Sprintf("test_%d", rand.Uint64())
	exec := func(sql string) {
		c, err := pgx.Connect(ctx, base)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close(ctx)
		if _, err := c.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	exec("CREATE SCHEMA " + schema)
	t.Cleanup(func() { exec("DROP SCHEMA " + schema + " CASCADE") })
	u, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	st, err := store.Open(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(st.Close)
	cfg, err := config.Parse([]byte(testConf))
	if err != nil {
		t.Fatal(err)
	}
	rec := ingest.NewRecorder(st)
	web := fstest.MapFS{"index.html": {Data: []byte("<title>Footfall</title>")}, "t.js": {Data: []byte("//")}}
	srv := httptest.NewServer(New(cfg, st, rec, web, Options{Secret: secret, Password: password}).Handler())
	t.Cleanup(srv.Close)
	return &env{t, srv.URL, st, rec}
}

func (e *env) do(method, path string, body any, want int, headers ...string) obj {
	e.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = strings.NewReader(string(b))
	}
	req, _ := http.NewRequest(method, e.url+path, rd)
	req.Header.Set("User-Agent", browserUA)
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		e.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	if res.StatusCode != want {
		e.Fatalf("%s %s: %d, want %d: %s", method, path, res.StatusCode, want, raw)
	}
	out := obj{}
	_ = json.Unmarshal(raw, &out)
	return out
}

// send posts a browser batch with debug on and returns how many were kept.
func (e *env) send(site, session, user, sig string, events []obj, headers ...string) (int, string) {
	e.Helper()
	if headers == nil {
		headers = []string{"Origin", origin}
	}
	out := e.do("POST", "/e", obj{"site": site, "session": session, "user": user, "sig": sig, "debug": true, "events": events}, 200, headers...)
	return int(out["kept"].(float64)), fmt.Sprint(out["notes"])
}

func (e *env) read(path string) obj {
	e.Helper()
	return e.do("GET", path, nil, 200, "Authorization", "Bearer "+ReadToken(secret))
}

func (e *env) site(method, path string, body any, want int) obj {
	e.Helper()
	return e.do(method, path, body, want, "Authorization", "Bearer "+SiteSecret(secret, "shop"))
}

func ev(name, path string, ago int, props ...any) obj {
	p := obj{}
	for i := 0; i+1 < len(props); i += 2 {
		p[props[i].(string)] = props[i+1]
	}
	return obj{"name": name, "path": path, "ago": ago, "props": p}
}

func sign(user string) string { return Sign(SiteSecret(secret, "shop"), user) }

// One story: a visit signs up, and everything on the dashboard reads it right.
func TestStory(t *testing.T) {
	e := newEnv(t)
	first := ev("pageview", "/", 9000)
	first["first"], first["ref"] = true, "www.google.com"
	e.send("shop", visitA, "", "", []obj{first, ev("login_start", "/login", 8000)})
	kept, _ := e.send("shop", visitA, "42", sign("42"), []obj{
		ev("signup_done", "/", 5000, "news", false),
		ev("cart_add", "/p/red-shoe?x=1", 3000, "size", "m", "n", 2, "email", "anna@example.com"),
		ev("cart_add", "/p/blue-shoe", 2000, "size", "her secret"),
		ev("made_up", "/", 1000),
	})
	if kept != 3 {
		t.Errorf("kept %d, want 3", kept)
	}
	e.send("shop", visitB, "", "", []obj{ev("pageview", "/", 2000), ev("login_start", "/login", 1000)})

	sum := e.read("/api/summary?site=shop&days=7")["summary"].(obj)
	if tot := sum["totals"].(obj); tot["events"] != 7.0 || tot["people"] != 1.0 || tot["visits"] != 2.0 {
		t.Errorf("totals = %v, want 7 events, 1 person, 2 visits", tot)
	}
	if prev := sum["previous"].(obj); prev["events"] != 0.0 {
		t.Errorf("previous = %v", prev)
	}
	if src := sum["sources"].([]any); len(src) != 1 || src[0].(obj)["name"] != "search" {
		t.Errorf("sources = %v", src)
	}

	// What came before the sign-in is hers too; nothing unlisted was stored.
	tl := e.read("/api/timeline?site=shop&user=42")["events"].([]any)
	if len(tl) != 5 {
		t.Fatalf("timeline has %d events, want 5", len(tl))
	}
	if all := fmt.Sprint(tl); strings.Contains(all, "secret") || strings.Contains(all, "anna") || strings.Contains(all, "shoe") {
		t.Errorf("stored something unlisted: %s", all)
	}
	if p := tl[1].(obj); p["path"] != "/p/:slug" || p["props"].(obj)["n"] != 2.0 || p["props"].(obj)["size"] != "m" {
		t.Errorf("second newest = %v", p)
	}

	steps := e.read("/api/funnel?site=shop&days=7&step=pageview@/&step=login_start&step=signup_done")["steps"].([]any)
	for i, want := range []float64{2, 2, 1} {
		if got := steps[i].(obj)["count"]; got != want {
			t.Errorf("funnel step %d = %v, want %v", i+1, got, want)
		}
	}
	if m := steps[2].(obj)["medianSeconds"].(float64); math.Abs(m-3) > 0.5 {
		t.Errorf("median = %v, want about 3 s", m)
	}
	if s := e.read("/api/funnel?site=shop&step=signup_done&step=login_start")["steps"].([]any); s[1].(obj)["count"] != 0.0 {
		t.Errorf("a funnel must respect the order: %v", s)
	}

	after := fmt.Sprint(e.read("/api/paths?site=shop&step=login_start")["after"])
	if !strings.Contains(after, "count:1 step:signup_done") || !strings.Contains(after, "count:1 step:]") {
		t.Errorf("after login_start = %s", after)
	}
	co := e.read("/api/retention?site=shop")["cohorts"].([]any)
	if len(co) != 1 || co[0].(obj)["size"] != 1.0 || co[0].(obj)["active"].([]any)[0] != 1.0 {
		t.Errorf("retention = %v", co)
	}
	pv := e.read("/api/people?site=shop")
	if len(pv["people"].([]any)) != 1 || len(pv["visits"].([]any)) != 2 {
		t.Errorf("people = %v", pv)
	}
	// Another site sees none of it.
	if tot := e.read("/api/summary?site=blog")["summary"].(obj)["totals"].(obj); tot["events"] != 0.0 {
		t.Errorf("events leaked into another site: %v", tot)
	}
}

func TestWhoMaySend(t *testing.T) {
	e := newEnv(t)
	one := []obj{ev("pageview", "/", 0)}
	for _, c := range []struct {
		name, site, session, why string
		headers                  []string
	}{
		{"another origin", "shop", visitA, "origin", []string{"Origin", "https://evil.example"}},
		{"no origin", "shop", visitA, "origin", []string{"X-A", "b"}},
		{"unknown site", "nope", visitA, "no site", nil},
		{"bot", "shop", visitA, "bot", []string{"Origin", origin, "User-Agent", "Googlebot/2.1"}},
		{"bad session", "shop", "short", "session", nil},
	} {
		if kept, notes := e.send(c.site, c.session, "", "", one, c.headers...); kept != 0 || !strings.Contains(notes, c.why) {
			t.Errorf("%s: kept %d, notes %s", c.name, kept, notes)
		}
	}
	// A made-up user id, or one signed for another site, is kept as signed out.
	for _, sig := range []string{"", "00", Sign(SiteSecret(secret, "blog"), "42")} {
		if kept, notes := e.send("shop", visitA, "42", sig, one); kept != 1 || !strings.Contains(notes, "signature") {
			t.Errorf("sig %q: kept %d, notes %s", sig, kept, notes)
		}
	}
	if p := e.read("/api/people?site=shop")["people"].([]any); len(p) != 0 {
		t.Errorf("an unsigned user was believed: %v", p)
	}
	// identify() with nothing else to send still claims the visit.
	e.send("shop", visitA, "42", sign("42"), nil)
	if tl := e.read("/api/timeline?site=shop&user=42")["events"].([]any); len(tl) != 3 {
		t.Errorf("the visit has %d events of theirs, want 3", len(tl))
	}
	// Without debug the answer says nothing.
	e.do("POST", "/e", obj{"site": "nope"}, 204)
}

func TestOpenSite(t *testing.T) {
	e := newEnv(t)
	kept, notes := e.send("blog", visitA, "", "", []obj{
		ev("read_more", "/posts/123", 0, "topic", "go", "depth", 3, "nested", obj{"a": 1}, "nul", "a\x00b"),
		ev("Bad Name", "/", 0),
	}, "Origin", "https://anywhere.example")
	if kept != 1 || !strings.Contains(notes, "nested") {
		t.Errorf("kept %d, notes %s", kept, notes)
	}
	out := e.read("/api/summary?site=blog")
	if fmt.Sprint(out["eventNames"]) != "[read_more]" {
		t.Errorf("eventNames = %v", out["eventNames"])
	}
	row := e.read("/api/timeline?site=blog&session=" + visitA)["events"].([]any)[0].(obj)
	if row["path"] != "/posts/:id" || len(row["props"].(obj)) != 2 {
		t.Errorf("stored %v", row)
	}
}

func TestSiteServerAPI(t *testing.T) {
	e := newEnv(t)
	at := time.Now().Add(-48 * time.Hour).UTC().Format(time.RFC3339)
	out := e.site("POST", "/api/v1/events", obj{"events": []obj{
		{"name": "cart_add", "user": "7", "at": at},
		{"name": "cart_add"},
		{"name": "cart_add", "user": "7", "at": "2999-01-01T00:00:00Z"},
	}}, 200)
	if out["kept"] != 1.0 || len(out["notes"].([]any)) != 2 {
		t.Errorf("answer = %v", out)
	}
	e.do("POST", "/api/v1/events", obj{"events": []obj{{"name": "cart_add", "user": "7"}}}, 401, "Authorization", "Bearer "+ReadToken(secret))
	// Without a session it counts for the person, not as a visit.
	if tot := e.read("/api/summary?site=shop")["summary"].(obj)["totals"].(obj); tot["people"] != 1.0 || tot["visits"] != 0.0 {
		t.Errorf("totals = %v", tot)
	}
	e.site("PUT", "/api/v1/people/7", obj{"label": "anna", "joinedAt": "2026-01-01T00:00:00Z"}, 200)
	got := e.site("GET", "/api/v1/people/7", nil, 200)
	if p := got["person"].(obj); p["label"] != "anna" || p["joinedAt"] != "2026-01-01T00:00:00Z" || len(got["events"].([]any)) != 1 {
		t.Errorf("person = %v", got)
	}

	// Off: what was stored is deleted and nothing more is kept.
	e.send("shop", visitA, "7", sign("7"), []obj{ev("pageview", "/", 0)}) // still queued
	e.site("PUT", "/api/v1/people/7", obj{"tracking": false}, 200)
	e.send("shop", visitA, "7", sign("7"), []obj{ev("pageview", "/", 0)})
	if got := e.site("GET", "/api/v1/people/7", nil, 200); len(got["events"].([]any)) != 0 || got["person"].(obj)["label"] != "anna" {
		t.Errorf("after tracking off: %v", got)
	}

	// Deleted: they and their events go, queued ones included.
	e.site("PUT", "/api/v1/people/7", obj{"tracking": true}, 200)
	e.send("shop", visitA, "7", sign("7"), []obj{ev("pageview", "/", 0)})
	e.site("DELETE", "/api/v1/people/7", nil, 204)
	e.site("GET", "/api/v1/people/7", nil, 404)
	if tl := e.read("/api/timeline?site=shop&session=" + visitA)["events"].([]any); len(tl) != 0 {
		t.Errorf("%d events left after deletion", len(tl))
	}
}

func TestSignIn(t *testing.T) {
	e := newEnv(t)
	for _, p := range []string{"sites", "summary?site=shop", "people?site=shop"} {
		e.do("GET", "/api/"+p, nil, 401)
		e.do("GET", "/api/"+p, nil, 401, "Cookie", "footfall=9999999999.abc")
		e.do("GET", "/api/"+p, nil, 401, "Authorization", "Bearer "+SiteSecret(secret, "shop"))
	}
	e.do("POST", "/api/login", obj{"password": "wrong"}, 401)
	b, _ := json.Marshal(obj{"password": password})
	res, err := http.Post(e.url+"/api/login", "application/json", strings.NewReader(string(b)))
	if err != nil || res.StatusCode != 204 || len(res.Cookies()) != 1 {
		t.Fatalf("login: %v %v", res, err)
	}
	c := res.Cookies()[0]
	if !c.HttpOnly || c.SameSite != http.SameSiteStrictMode {
		t.Errorf("cookie = %v", c)
	}
	e.do("GET", "/api/sites", nil, 200, "Cookie", c.Name+"="+c.Value)
	for i := 0; i < 8; i++ {
		e.do("POST", "/api/login", obj{"password": "wrong"}, 401)
	}
	e.do("POST", "/api/login", obj{"password": password}, 429)
}

func TestMCP(t *testing.T) {
	e := newEnv(t)
	e.send("shop", visitA, "", "", []obj{ev("pageview", "/", 1000), ev("login_start", "/login", 0)})
	e.do("POST", "/mcp", obj{"jsonrpc": "2.0", "id": 1, "method": "tools/list"}, 401)
	e.do("POST", "/mcp", obj{}, 403, "Origin", origin, "Authorization", "Bearer "+ReadToken(secret))
	call := func(method string, params obj) obj {
		return e.do("POST", "/mcp", obj{"jsonrpc": "2.0", "id": 1, "method": method, "params": params}, 200, "Authorization", "Bearer "+ReadToken(secret))
	}
	if r := call("initialize", obj{"protocolVersion": "2025-06-18"})["result"].(obj); r["protocolVersion"] != "2025-06-18" {
		t.Errorf("initialize = %v", r)
	}
	if tools := call("tools/list", obj{})["result"].(obj)["tools"].([]any); len(tools) != 8 {
		t.Errorf("%d tools, want 8", len(tools))
	}
	r := fmt.Sprint(call("tools/call", obj{"name": "get_funnel", "arguments": obj{"site": "shop", "days": 7, "steps": []string{"pageview@/", "login_start"}}})["result"])
	if strings.Count(r, `"count":1`) != 2 {
		t.Errorf("funnel = %s", r)
	}
	if r := call("tools/call", obj{"name": "get_summary", "arguments": obj{"site": "nope"}})["result"].(obj); r["isError"] != true {
		t.Errorf("unknown site = %v", r)
	}
	if r := call("tools/call", obj{"name": "nope"}); r["error"] == nil {
		t.Errorf("unknown tool = %v", r)
	}
}

func TestLanding(t *testing.T) {
	e := newEnv(t)
	first := func(ref string) obj {
		v := ev("pageview", "/", 5000)
		v["first"], v["ref"] = true, ref
		return v
	}
	ad := first("t.co")
	ad["utmSource"], ad["utmCampaign"] = "ig", "Diwali Reel"
	e.send("land", visitA, "", "", []obj{ad, ev("scroll", "/", 4000, "depth", 25), ev("scroll", "/", 3000, "depth", 50),
		ev("click", "/", 2000, "on", "Pricing"), ev("click", "/", 1500, "on", "Pricing"), ev("signup", "/", 1000)})
	e.send("land", visitB, "", "", []obj{first(""), ev("scroll", "/", 4000, "depth", 25), ev("scroll", "/", 0, "depth", "lots")})
	got := e.read("/api/landing?site=land&days=7")
	for k, want := range map[string]string{
		"totals":    "map[name: reached:1 visits:2]",
		"sources":   "[map[name:direct reached:0 visits:1] map[name:instagram reached:1 visits:1]]",
		"campaigns": "[map[name:diwali reel reached:1 visits:1]]",
		"devices":   "[map[name:desktop reached:1 visits:2]]",
		"clicks":    "[map[name:Pricing times:2 visits:1]]",
		"scroll":    "[map[depth:25 visits:2] map[depth:50 visits:1] map[depth:75 visits:0] map[depth:100 visits:0]]",
	} {
		if s := fmt.Sprint(got[k]); s != want {
			t.Errorf("%s = %s, want %s", k, s, want)
		}
	}
	if d := got["daily"].([]any); len(d) == 0 {
		t.Error("no daily numbers")
	}
	e.do("GET", "/api/landing?site=shop", nil, 400, "Authorization", "Bearer "+ReadToken(secret))
}

// Without keepDays nothing is too old to store or to ask for.
func TestKeptForGood(t *testing.T) {
	e := newEnv(t)
	at := time.Now().AddDate(-3, 0, 0).UTC().Format(time.RFC3339)
	if out := e.site("POST", "/api/v1/events", obj{"events": []obj{{"name": "cart_add", "user": "7", "at": at}}}, 200); out["kept"] != 1.0 {
		t.Errorf("answer = %v", out)
	}
	for days, want := range map[string]float64{"365": 0, "1500": 1, "9999999": 1} {
		if tot := e.read("/api/summary?site=shop&days=" + days)["summary"].(obj)["totals"].(obj); tot["events"] != want {
			t.Errorf("%s days: %v, want %v events", days, tot, want)
		}
	}
}

// A row Postgres can't take must not hold back the others.
func TestBadRowAndPurge(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	now := time.Now().UTC()
	good := func(name string, at time.Time, user string) store.Event {
		return store.Event{Site: "shop", At: at, User: user, Session: visitA, Name: name}
	}
	e.rec.Add(good("login_start", now, ""), good("a\x00b", now, ""), good("cart_add", now, ""))
	if err := e.rec.Flush(ctx); err != nil {
		t.Fatal(err)
	}
	if rows, _ := e.st.EventTimeline(ctx, "shop", "", visitA, 10); len(rows) != 2 {
		t.Errorf("%d rows stored, want 2", len(rows))
	}
	old := now.AddDate(0, 0, -200)
	if err := e.st.AddEvents(ctx, []store.Event{{Site: "shop", At: old, User: "old", Session: visitB, Name: "cart_add"}}); err != nil {
		t.Fatal(err)
	}
	if n, err := e.st.Purge(ctx, 180); err != nil || n != 1 {
		t.Errorf("purged %d (%v), want 1", n, err)
	}
	if _, err := e.st.Person(ctx, "shop", "old"); err != store.ErrNotFound {
		t.Errorf("someone with nothing left should go too: %v", err)
	}
	if rows, _ := e.st.EventTimeline(ctx, "shop", "", visitA, 10); len(rows) != 2 {
		t.Errorf("purge took recent events: %d left", len(rows))
	}
}
