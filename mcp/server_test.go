package main

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	gt "github.com/DACdigital/gitlab-code-search/internal/gitlab/gitlabtest"
	"github.com/DACdigital/gitlab-code-search/internal/search"
	"github.com/DACdigital/gitlab-code-search/internal/search/searchtest"
)

// harness runs the MCP server against the fixture GitLab (gitlabtest, the GIT-5 access
// matrix) and a real Zoekt index of the fixture repos (searchtest), like the API tests.
type harness struct {
	t     *testing.T
	gl    *gt.Server
	zk    *searchtest.Server
	tools *tools
	srv   *httptest.Server
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	gl := gt.New(nil)
	t.Cleanup(gl.Close)
	zk := searchtest.New(t, nil)
	tl, err := newTools(slog.New(slog.NewTextHandler(io.Discard, nil)), "http://gitlab.test", gl.URL, time.Minute, zk.URL, 5*time.Second, 500)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(newMux(tl))
	t.Cleanup(srv.Close)
	return &harness{t: t, gl: gl, zk: zk, tools: tl, srv: srv}
}

// bearerRT adds the user's token to every request, as an MCP client configured with an
// Authorization header does.
type bearerRT struct{ token string }

func (b bearerRT) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.token)
	return http.DefaultTransport.RoundTrip(r)
}

// connect opens an MCP client session over streamable HTTP with token.
func (h *harness) connect(token string) (*mcp.ClientSession, error) {
	c := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "1"}, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return c.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint:   h.srv.URL + "/mcp",
		HTTPClient: &http.Client{Transport: bearerRT{token}},
		MaxRetries: -1,
	}, nil)
}

func (h *harness) session(token string) *mcp.ClientSession {
	h.t.Helper()
	cs, err := h.connect(token)
	if err != nil {
		h.t.Fatalf("connect: %v", err)
	}
	h.t.Cleanup(func() { cs.Close() })
	return cs
}

func call(t *testing.T, cs *mcp.ClientSession, tool string, args map[string]any) *mcp.CallToolResult {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: tool, Arguments: args})
	if err != nil {
		t.Fatalf("%s %v: protocol error %v", tool, args, err)
	}
	return res
}

// body is everything the client receives: text content and structured content.
func body(t *testing.T, res *mcp.CallToolResult) string {
	t.Helper()
	var b strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			b.WriteString(tc.Text)
		}
	}
	sc, _ := json.Marshal(res.StructuredContent)
	b.Write(sc)
	return b.String()
}

func markers(t *testing.T, res *mcp.CallToolResult) string {
	return strings.Join(searchtest.Markers(body(t, res)), ",")
}

func TestToolListing(t *testing.T) {
	h := newHarness(t)
	cs := h.session(gt.Alice.Token)
	if got := cs.InitializeResult().ServerInfo.Name; got != serverName {
		t.Errorf("server name %q", got)
	}
	res, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]struct{ props, required []string }{
		"search_code": {[]string{"query", "regex", "case_sensitive", "repo", "language", "path", "limit", "page"}, []string{"query"}},
		"get_file":    {[]string{"project", "path", "ref"}, []string{"project", "path"}},
	}
	if len(res.Tools) != len(want) {
		t.Fatalf("%d tools, want %d", len(res.Tools), len(want))
	}
	for _, tool := range res.Tools {
		w, ok := want[tool.Name]
		if !ok {
			t.Fatalf("unexpected tool %q", tool.Name)
		}
		if len(tool.Description) < 100 {
			t.Errorf("%s: description too short: %q", tool.Name, tool.Description)
		}
		if tool.Annotations == nil || !tool.Annotations.ReadOnlyHint {
			t.Errorf("%s: not annotated read-only", tool.Name)
		}
		raw, _ := json.Marshal(tool.InputSchema)
		var schema struct {
			Type       string `json:"type"`
			Required   []string
			Properties map[string]struct {
				Type        any    `json:"type"`
				Description string `json:"description"`
			}
		}
		if err := json.Unmarshal(raw, &schema); err != nil {
			t.Fatal(err)
		}
		if schema.Type != "object" {
			t.Errorf("%s: schema type %q", tool.Name, schema.Type)
		}
		for _, p := range w.props {
			prop, ok := schema.Properties[p]
			if !ok || prop.Description == "" {
				t.Errorf("%s: property %q missing or undocumented (%s)", tool.Name, p, raw)
			}
		}
		if len(schema.Properties) != len(w.props) {
			t.Errorf("%s: properties %v, want %v", tool.Name, schema.Properties, w.props)
		}
		slices.Sort(schema.Required)
		slices.Sort(w.required)
		if !slices.Equal(schema.Required, w.required) {
			t.Errorf("%s: required %v, want %v", tool.Name, schema.Required, w.required)
		}
		if tool.OutputSchema == nil {
			t.Errorf("%s: no output schema", tool.Name)
		}
	}
}

// TestSearchFixtureMatrix: the GIT-13 acceptance test. dev-alice finds the private marker,
// outsider-carol and guest-bob never do, the admin sees everything.
func TestSearchFixtureMatrix(t *testing.T) {
	h := newHarness(t)
	want := map[string]string{
		"dev-alice":      "MARKER_PUBLIC_GAMMA,MARKER_INTERNAL_BETA,MARKER_PRIVATE_ALPHA",
		"guest-bob":      "MARKER_PUBLIC_GAMMA,MARKER_INTERNAL_BETA",
		"outsider-carol": "MARKER_PUBLIC_GAMMA,MARKER_INTERNAL_BETA",
		"admin-user":     "MARKER_PUBLIC_GAMMA,MARKER_INTERNAL_BETA,MARKER_PRIVATE_ALPHA,MARKER_PRIVATE_DELTA",
	}
	for _, u := range []gt.User{gt.Alice, gt.Bob, gt.Carol, gt.Admin} {
		cs := h.session(u.Token)
		res := call(t, cs, "search_code", map[string]any{"query": "MARKER_", "limit": 100})
		if res.IsError {
			t.Fatalf("%s: %s", u.Username, body(t, res))
		}
		if got := markers(t, res); got != want[u.Username] {
			t.Errorf("%s: markers %s, want %s", u.Username, got, want[u.Username])
		}
		for _, args := range []map[string]any{
			{"query": "MARKER_PRIVATE_ALPHA"},
			{"query": "MARKER_PRIVATE_ALPHA", "repo": []string{"acme/private-alpha"}},
			{"query": "marker_private.*", "regex": true},
			{"query": "MARKER_PRIVATE_DELTA", "repo": []string{"admin-user/private-delta"}},
		} {
			res := call(t, cs, "search_code", args)
			for _, m := range searchtest.Markers(body(t, res)) {
				if !strings.Contains(want[u.Username], m) {
					t.Errorf("%s %v: LEAK of %s", u.Username, args, m)
				}
			}
		}
	}
	alice := call(t, h.session(gt.Alice.Token), "search_code", map[string]any{"query": "MARKER_PRIVATE_ALPHA"})
	if !strings.Contains(markers(t, alice), "MARKER_PRIVATE_ALPHA") {
		t.Errorf("dev-alice does not find the private marker: %s", body(t, alice))
	}
	carol := call(t, h.session(gt.Carol.Token), "search_code", map[string]any{"query": "MARKER_PRIVATE_ALPHA"})
	if carol.IsError || strings.Contains(body(t, carol), "MARKER_PRIVATE_ALPHA") {
		t.Errorf("outsider-carol: %s", body(t, carol))
	}
}

func TestSearchFiltersAndOutput(t *testing.T) {
	h := newHarness(t)
	cs := h.session(gt.Alice.Token)
	res := call(t, cs, "search_code", map[string]any{"query": "MARKER_PRIVATE_ALPHA_PY", "language": []string{"python"}})
	var out search.Response
	raw, _ := json.Marshal(res.StructuredContent)
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	if res.IsError || len(out.Results) != 1 || out.Results[0].Repo != "acme/private-alpha" || out.Results[0].Path != "python/app.py" {
		t.Fatalf("result = %s", body(t, res))
	}
	text := res.Content[0].(*mcp.TextContent).Text
	if !strings.Contains(text, "acme/private-alpha:python/app.py") || !strings.Contains(text, "  1: # MARKER_PRIVATE_ALPHA_PY") {
		t.Errorf("text = %q", text)
	}
	// path filter and pagination.
	res = call(t, cs, "search_code", map[string]any{"query": "MARKER_", "path": []string{"go/"}, "limit": 1})
	raw, _ = json.Marshal(res.StructuredContent)
	out = search.Response{}
	_ = json.Unmarshal(raw, &out)
	if len(out.Results) != 1 || !out.HasMore || !strings.HasPrefix(out.Results[0].Path, "go/") || out.PerPage != 1 {
		t.Errorf("path+limit = %s", raw)
	}
	// Request errors are tool errors with the API's messages.
	for _, c := range []struct {
		args map[string]any
		want string
	}{
		{map[string]any{"query": "a(", "regex": true}, "invalid regex in q"},
		{map[string]any{"query": "a", "language": []string{"nope"}}, `unknown language "nope"`},
		{map[string]any{"query": "a", "limit": 101}, "per_page must be between 1 and 100"},
		{map[string]any{"query": "a", "limit": -1}, "limit must be between 1 and 100"},
		{map[string]any{"query": " "}, "q is required"},
	} {
		res := call(t, cs, "search_code", c.args)
		if !res.IsError || !strings.Contains(body(t, res), c.want) {
			t.Errorf("%v: %s, want error containing %q", c.args, body(t, res), c.want)
		}
	}
	// Missing required argument: rejected by the schema.
	if res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "search_code", Arguments: map[string]any{}}); err == nil && !res.IsError {
		t.Error("search_code without query accepted")
	}
}

func TestGetFile(t *testing.T) {
	h := newHarness(t)
	alice := h.session(gt.Alice.Token)
	res := call(t, alice, "get_file", map[string]any{"project": "acme/private-alpha", "path": "README.md"})
	if res.IsError || !strings.Contains(body(t, res), "MARKER_PRIVATE_ALPHA") {
		t.Fatalf("dev-alice get_file: %s", body(t, res))
	}
	var f search.File
	raw, _ := json.Marshal(res.StructuredContent)
	if err := json.Unmarshal(raw, &f); err != nil || f.Ref != "master" || f.Repo != "acme/private-alpha" || f.URL == "" {
		t.Errorf("file = %s (%v)", raw, err)
	}
	// By numeric ID and explicit ref.
	if res := call(t, alice, "get_file", map[string]any{"project": "13", "path": "go/main.go", "ref": "master"}); res.IsError {
		t.Errorf("by id: %s", body(t, res))
	}
	// outsider-carol and guest-bob: same "not found" as for a missing project.
	for _, u := range []gt.User{gt.Carol, gt.Bob} {
		cs := h.session(u.Token)
		for _, args := range []map[string]any{
			{"project": "acme/private-alpha", "path": "README.md"},
			{"project": "13", "path": "README.md"},
			{"project": "admin-user/private-delta", "path": "README.md"},
			{"project": "acme/does-not-exist", "path": "README.md"},
		} {
			res := call(t, cs, "get_file", args)
			if !res.IsError || !strings.Contains(body(t, res), "not found") || len(searchtest.Markers(body(t, res))) > 0 {
				t.Errorf("%s %v: %s", u.Username, args, body(t, res))
			}
		}
		if res := call(t, cs, "get_file", map[string]any{"project": "acme/public-gamma", "path": "README.md"}); res.IsError {
			t.Errorf("%s public file: %s", u.Username, body(t, res))
		}
	}
	if res := call(t, alice, "get_file", map[string]any{"project": "acme/private-alpha", "path": "../etc/passwd"}); !res.IsError {
		t.Error("path traversal accepted")
	}
}

// TestAuth: no token, a malformed header, an invalid or revoked token and a blocked user's
// token are all rejected with 401 before any tool runs.
func TestAuth(t *testing.T) {
	h := newHarness(t)
	for _, tok := range []string{"invalid-token", gt.Dave.Token} {
		if _, err := h.connect(tok); err == nil {
			t.Errorf("token %q: connected", tok)
		}
	}
	init := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"curl","version":"1"}}}`
	for _, hdr := range []string{"", "Basic abc", "Bearer", "Bearer invalid-token", "Bearer " + gt.Dave.Token} {
		req, _ := http.NewRequest("POST", h.srv.URL+"/mcp", strings.NewReader(init))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		if hdr != "" {
			req.Header.Set("Authorization", hdr)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("Authorization %q: %d %s", hdr, resp.StatusCode, b)
		}
		if !strings.HasPrefix(resp.Header.Get("WWW-Authenticate"), "Bearer") {
			t.Errorf("Authorization %q: WWW-Authenticate %q, want the Bearer scheme", hdr, resp.Header.Get("WWW-Authenticate"))
		}
		if strings.HasPrefix(hdr, "Bearer ") && !strings.Contains(resp.Header.Get("WWW-Authenticate"), `error="invalid_token"`) {
			t.Errorf("Authorization %q: WWW-Authenticate %q", hdr, resp.Header.Get("WWW-Authenticate"))
		}
	}
	// A valid token works over plain JSON-RPC too (what curl-style clients send).
	req, _ := http.NewRequest("POST", h.srv.URL+"/mcp", strings.NewReader(init))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Authorization", "Bearer "+gt.Carol.Token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("valid token: %d", resp.StatusCode)
	}

	// GitLab down: 503, fail closed (Bob is not cached yet).
	h.gl.Down.Store(true)
	req, _ = http.NewRequest("POST", h.srv.URL+"/mcp", strings.NewReader(init))
	req.Header.Set("Authorization", "Bearer "+gt.Bob.Token)
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("GitLab down: %d", resp.StatusCode)
	}
}

// TestStdio runs the same tools over an in-memory transport with the token from
// GITLAB_TOKEN, as the stdio mode does.
func TestStdio(t *testing.T) {
	h := newHarness(t)
	run := func(token string) *mcp.ClientSession {
		tl := *h.tools
		tl.stdioToken = token
		st, ct := mcp.NewInMemoryTransports()
		ctx, cancel := context.WithCancel(context.Background())
		t.Cleanup(cancel)
		ss, err := tl.newServer().Connect(ctx, st, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { ss.Close() })
		cs, err := mcp.NewClient(&mcp.Implementation{Name: "stdio-test", Version: "1"}, nil).Connect(ctx, ct, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { cs.Close() })
		return cs
	}
	args := map[string]any{"query": "MARKER_PRIVATE_ALPHA"}
	if res := call(t, run(gt.Alice.Token), "search_code", args); res.IsError || !strings.Contains(markers(t, res), "MARKER_PRIVATE_ALPHA") {
		t.Errorf("stdio dev-alice: %s", body(t, res))
	}
	if res := call(t, run(gt.Carol.Token), "search_code", args); res.IsError || strings.Contains(body(t, res), "MARKER_PRIVATE_ALPHA") {
		t.Errorf("stdio outsider-carol: %s", body(t, res))
	}
	for _, tok := range []string{"invalid-token", gt.Dave.Token, ""} {
		res := call(t, run(tok), "search_code", args)
		if !res.IsError || !strings.Contains(body(t, res), "authentication failed") || len(searchtest.Markers(body(t, res))) > 0 {
			t.Errorf("stdio token %q: %s", tok, body(t, res))
		}
	}
}

// TestSearchConcurrencyLimit: search_code of a token already running MaxConcurrentPerToken
// searches is a tool error; other users and get_file are not affected.
func TestSearchConcurrencyLimit(t *testing.T) {
	h := newHarness(t)
	alice := h.session(gt.Alice.Token)
	var releases []func()
	for range search.MaxConcurrentPerToken {
		r, ok := h.tools.limit.Acquire(gt.Alice.Token)
		if !ok {
			t.Fatal("acquire")
		}
		releases = append(releases, r)
	}
	res := call(t, alice, "search_code", map[string]any{"query": "MARKER_"})
	if !res.IsError || !strings.Contains(body(t, res), "too many concurrent searches") {
		t.Fatalf("over the limit: %s", body(t, res))
	}
	if res := call(t, h.session(gt.Bob.Token), "search_code", map[string]any{"query": "MARKER_"}); res.IsError {
		t.Fatalf("other user: %s", body(t, res))
	}
	for _, r := range releases {
		r()
	}
	if res := call(t, alice, "search_code", map[string]any{"query": "MARKER_"}); res.IsError {
		t.Fatalf("after release: %s", body(t, res))
	}
}

// TestRequestBodyCapped: POST /mcp bodies over 1 MiB are refused with 413 before reaching a tool.
func TestRequestBodyCapped(t *testing.T) {
	h := newHarness(t)
	big := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"search_code","arguments":{"query":"` +
		strings.Repeat("a", maxRequestBody) + `"}}}`
	req, _ := http.NewRequest("POST", h.srv.URL+"/mcp", strings.NewReader(big))
	req.Header.Set("Authorization", "Bearer "+gt.Alice.Token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("status %d, want 413", resp.StatusCode)
	}
}
