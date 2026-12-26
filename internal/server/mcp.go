package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
)

// POST /mcp speaks the Model Context Protocol (Streamable HTTP, stateless, JSON
// answers), so Claude or another client can ask the dashboard's questions. It
// needs the read token and can only read.

var mcpVersions = []string{"2025-11-25", "2025-06-18", "2025-03-26"}

const mcpInstructions = `Footfall records what people do on one or more websites. Call list_sites first: it names
the sites, their events and the values each may carry. Steps are written as an event name, or
pageview@/path for one page. A visit is one browser tab until it closes; people are signed-in users
only. Days are UTC. Present numbers with their period.`

type object = map[string]any

type mcpTool struct {
	name, title, description string
	props                    object
	required                 []string
	run                      query
}

func (s *Server) mcpTools() []mcpTool {
	site := object{"type": "string", "enum": s.cfg.SiteKeys(), "description": "The site's key, from list_sites."}
	days := object{"type": "integer", "minimum": 1, "maximum": s.cfg.Period(), "description": "Period in days, counted back from now. Default 30."}
	stepProp := object{"type": "string", "description": "An event name, or pageview@/path."}
	return []mcpTool{
		{"list_sites", "Sites and events", "Every site, the events it records with the props and values each may carry, its page paths, and how many days events are kept (0: for good). Read this first. If a site's events are null, any event is accepted: get_summary shows which have been seen.",
			object{}, nil, s.qSites},
		{"get_summary", "Summary", "Totals for a period and for the one before (visits, people, events), a daily series, counts for every event and page, and where visits came from.",
			object{"site": site, "days": days}, []string{"site"}, s.qSummary},
		{"get_landing", "Landing page", "Only for sites with lite: true. Visits, how many reached the goal, per day and by source, campaign (utm_campaign) and device, how far down people scrolled, and what they clicked.",
			object{"site": site, "days": days}, []string{"site"}, s.qLanding},
		{"get_funnel", "Funnel", "How many went through 2 to 8 steps in order, and the typical time between steps. A signed-in person counts once; a signed-out visit counts by itself.",
			object{"site": site, "days": days, "steps": object{"type": "array", "items": stepProp, "minItems": 2, "maxItems": 8}}, []string{"site", "steps"}, s.qFunnel},
		{"get_paths", "Before and after", "What people did just before and just after an event, inside the same visit. An empty step is the start or end of the visit.",
			object{"site": site, "days": days, "step": stepProp}, []string{"site", "step"}, s.qPaths},
		{"get_retention", "Retention", "Of the people who joined in each of the last 12 weeks, how many did anything in each week since.",
			object{"site": site}, []string{"site"}, s.qRetention},
		{"list_people", "People and visits", "People (up to 200) and visits (up to 100) seen in the period, newest first.",
			object{"site": site, "days": days}, []string{"site"}, s.qPeople},
		{"get_timeline", "One person's timeline", "Every event of one person (user) or one visit (session), newest first, up to 500. Give one of the two, from list_people.",
			object{"site": site, "user": object{"type": "string"}, "session": object{"type": "string"}}, []string{"site"}, s.qTimeline},
	}
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (s *Server) mcp(w http.ResponseWriter, r *http.Request) {
	// A page in someone's browser must not reach this, even with the token.
	if r.Header.Get("Origin") != "" {
		writeErr(w, http.StatusForbidden, "Not from a browser page.")
		return
	}
	if !same(bearer(r), ReadToken(s.opt.Secret)) {
		w.Header().Set("WWW-Authenticate", `Bearer realm="footfall"`)
		writeErr(w, http.StatusUnauthorized, "Send the read token: Authorization: Bearer ffr_…")
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		writeErr(w, http.StatusRequestEntityTooLarge, "The request is too large.")
		return
	}
	var req struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Params struct {
			ProtocolVersion string         `json:"protocolVersion"`
			Name            string         `json:"name"`
			Arguments       map[string]any `json:"arguments"`
		} `json:"params"`
	}
	resp := object{"jsonrpc": "2.0"}
	if err := json.Unmarshal(body, &req); err != nil {
		resp["id"], resp["error"] = nil, rpcError{-32700, "Parse error."}
		writeJSON(w, http.StatusOK, resp)
		return
	}
	if len(req.ID) == 0 || string(req.ID) == "null" { // a notification: nothing to answer
		w.WriteHeader(http.StatusAccepted)
		return
	}
	resp["id"] = req.ID
	switch req.Method {
	case "initialize":
		version := mcpVersions[0]
		for _, v := range mcpVersions {
			if v == req.Params.ProtocolVersion {
				version = v
			}
		}
		resp["result"] = object{
			"protocolVersion": version,
			"capabilities":    object{"tools": object{}},
			"serverInfo":      object{"name": "footfall", "title": "Footfall", "version": "1.0.0"},
			"instructions":    mcpInstructions,
		}
	case "ping":
		resp["result"] = object{}
	case "tools/list":
		list := []object{}
		for _, t := range s.mcpTools() {
			schema := object{"type": "object", "properties": t.props, "additionalProperties": false}
			if t.required != nil {
				schema["required"] = t.required
			}
			list = append(list, object{"name": t.name, "title": t.title, "description": t.description, "inputSchema": schema,
				"annotations": object{"readOnlyHint": true, "openWorldHint": false}})
		}
		resp["result"] = object{"tools": list}
	case "tools/call":
		resp["error"] = rpcError{-32602, "Unknown tool: " + req.Params.Name}
		for _, t := range s.mcpTools() {
			if t.name == req.Params.Name {
				delete(resp, "error")
				resp["result"] = runTool(r.Context(), t, req.Params.Arguments)
			}
		}
	default:
		resp["error"] = rpcError{-32601, "Method not found: " + req.Method}
	}
	writeJSON(w, http.StatusOK, resp)
}

func runTool(ctx context.Context, t mcpTool, args map[string]any) object {
	q := url.Values{}
	add := func(k string, v any) {
		switch x := v.(type) {
		case string:
			q.Add(k, x)
		case float64:
			q.Add(k, strconv.FormatFloat(x, 'f', -1, 64))
		}
	}
	for k, v := range args {
		if list, ok := v.([]any); ok && k == "steps" {
			for _, x := range list {
				add("step", x)
			}
			continue
		}
		add(k, v)
	}
	text := func(s string, isError bool) object {
		return object{"content": []object{{"type": "text", "text": s}}, "isError": isError}
	}
	out, err := t.run(ctx, q)
	var bad badRequest
	if errors.As(err, &bad) {
		return text(bad.Error(), true)
	}
	if err != nil {
		slog.Error("mcp tool failed", "tool", t.name, "err", err)
		return text("Something went wrong. It has been logged.", true)
	}
	b, err := json.Marshal(out)
	if err != nil {
		return text("Could not encode the result.", true)
	}
	return text(string(b), false)
}
