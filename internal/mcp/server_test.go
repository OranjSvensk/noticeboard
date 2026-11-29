package mcp_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/OranjSvensk/noticeboard/internal/board"
	"github.com/OranjSvensk/noticeboard/internal/mcp"
)

var (
	ctx    = context.Background()
	person = board.PersonActor()
)

type env struct {
	b      *board.Board
	url    string
	tokens map[string]string // agent -> token
	logs   *logSink
}

type logSink struct {
	mu    sync.Mutex
	lines []string
}

func (l *logSink) logf(format string, args ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.lines = append(l.lines, fmt.Sprintf(format, args...))
}

// newEnv starts a board with project NB, tokens for wren and nyx, and the
// agent endpoint on a test server.
func newEnv(t *testing.T) *env {
	t.Helper()
	b, err := board.Open(ctx, filepath.Join(t.TempDir(), "board.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Close() })
	if _, err := b.CreateProject(ctx, person, board.Project{Key: "NB"}); err != nil {
		t.Fatal(err)
	}
	e := &env{b: b, tokens: map[string]string{}, logs: &logSink{}}
	for _, agent := range []string{"wren", "nyx"} {
		tok, err := b.IssueToken(ctx, person, agent)
		if err != nil {
			t.Fatal(err)
		}
		e.tokens[agent] = tok
	}
	srv := httptest.NewServer(mcp.NewHandler(b, mcp.Options{Logf: e.logs.logf}))
	t.Cleanup(srv.Close)
	e.url = srv.URL
	return e
}

type bearer struct {
	token string
	next  http.RoundTripper
}

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.token)
	return b.next.RoundTrip(r)
}

func (e *env) connect(t *testing.T, agent string) *sdk.ClientSession {
	t.Helper()
	client := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "0"}, nil)
	cs, err := client.Connect(ctx, &sdk.StreamableClientTransport{
		Endpoint:   e.url + "/mcp",
		HTTPClient: &http.Client{Transport: bearer{e.tokens[agent], http.DefaultTransport}},
	}, nil)
	if err != nil {
		t.Fatalf("connect as %s: %v", agent, err)
	}
	// Close the session (and its event stream) before the server stops,
	// or a failing test hangs in srv.Close.
	t.Cleanup(func() { cs.Close() })
	return cs
}

// call runs a tool and decodes its structured result into out. It returns
// the error text if the tool reported an error.
func call(t *testing.T, cs *sdk.ClientSession, tool string, args map[string]any, out any) string {
	t.Helper()
	res, err := cs.CallTool(ctx, &sdk.CallToolParams{Name: tool, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", tool, err)
	}
	if res.IsError {
		var parts []string
		for _, c := range res.Content {
			if tc, ok := c.(*sdk.TextContent); ok {
				parts = append(parts, tc.Text)
			}
		}
		return strings.Join(parts, " ")
	}
	if out != nil {
		data, _ := json.Marshal(res.StructuredContent)
		if err := json.Unmarshal(data, out); err != nil {
			t.Fatalf("%s: decode %s: %v", tool, data, err)
		}
	}
	return ""
}

func mustCall(t *testing.T, cs *sdk.ClientSession, tool string, args map[string]any, out any) {
	t.Helper()
	if msg := call(t, cs, tool, args, out); msg != "" {
		t.Fatalf("%s: tool error: %s", tool, msg)
	}
}

type bountyOut struct {
	Bounty struct {
		ID           string `json:"id"`
		Status       string `json:"status"`
		ClaimedBy    string `json:"claimed_by"`
		LeaseExpires string `json:"lease_expires"`
		Parent       string `json:"parent"`
	} `json:"bounty"`
}

type listOut struct {
	Bounties []struct {
		ID     string `json:"id"`
		Status string `json:"status"`
	} `json:"bounties"`
}

func ids(l listOut) []string {
	var out []string
	for _, b := range l.Bounties {
		out = append(out, b.ID)
	}
	return out
}

var rawClient = &http.Client{Timeout: 5 * time.Second}

// raw sends one request by hand, for the cases the SDK client won't make.
func raw(t *testing.T, method, url, token, sessionID, host string) int {
	t.Helper()
	req, _ := http.NewRequest(method, url, strings.NewReader(`{"jsonrpc":"2.0","id":9,"method":"tools/list"}`))
	if method == http.MethodDelete {
		req.Body = http.NoBody
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if sessionID != "" {
		req.Header.Set("Mcp-Session-Id", sessionID)
	}
	if host != "" {
		req.Host = host
	}
	resp, err := rawClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

func TestIdentityComesFromToken(t *testing.T) {
	e := newEnv(t)
	for _, agent := range []string{"wren", "nyx"} {
		var out struct {
			Agent string `json:"agent"`
		}
		mustCall(t, e.connect(t, agent), "whoami", nil, &out)
		if out.Agent != agent {
			t.Errorf("token for %s: whoami says %q", agent, out.Agent)
		}
	}
}

func TestOnlyAgentTools(t *testing.T) {
	e := newEnv(t)
	res, err := e.connect(t, "wren").ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range res.Tools {
		names = append(names, tool.Name)
	}
	sort.Strings(names)
	want := "claim_bounty get_bounty list_bounties propose_bounty release_bounty update_bounty whoami"
	if got := strings.Join(names, " "); got != want {
		t.Fatalf("tools = %s\nwant    %s", got, want)
	}
}

func TestMissingOrWrongToken(t *testing.T) {
	e := newEnv(t)
	for _, tok := range []string{"", "nb_not-a-real-token", e.tokens["wren"] + "x"} {
		if code := raw(t, "POST", e.url+"/mcp", tok, "", ""); code != http.StatusUnauthorized {
			t.Errorf("token %q: got %d, want 401", tok, code)
		}
	}
}

func TestRevokedTokenStopsAtOnce(t *testing.T) {
	e := newEnv(t)
	cs := e.connect(t, "wren")
	mustCall(t, cs, "whoami", nil, nil)
	if err := e.b.RevokeToken(ctx, person, "wren"); err != nil {
		t.Fatal(err)
	}
	if _, err := cs.CallTool(ctx, &sdk.CallToolParams{Name: "whoami"}); err == nil {
		t.Fatal("call with a revoked token succeeded")
	}
	if code := raw(t, "POST", e.url+"/mcp", e.tokens["wren"], "", ""); code != http.StatusUnauthorized {
		t.Fatalf("revoked token: got %d, want 401", code)
	}
}

func TestSessionBelongsToItsToken(t *testing.T) {
	e := newEnv(t)
	cs := e.connect(t, "wren")
	if code := raw(t, "POST", e.url+"/mcp", e.tokens["nyx"], cs.ID(), ""); code != http.StatusForbidden {
		t.Fatalf("nyx on wren's session: got %d, want 403", code)
	}
	if code := raw(t, "DELETE", e.url+"/mcp", e.tokens["nyx"], cs.ID(), ""); code != http.StatusForbidden {
		t.Fatalf("nyx deleting wren's session: got %d, want 403", code)
	}
	mustCall(t, cs, "whoami", nil, nil) // still works for its owner
}

func TestNonLoopbackHostRefused(t *testing.T) {
	e := newEnv(t)
	for _, host := range []string{"host.docker.internal:8765", "gateway:8001", "evil.example"} {
		if code := raw(t, "POST", e.url+"/mcp", e.tokens["wren"], "", host); code != http.StatusForbidden {
			t.Errorf("Host %s: got %d, want 403", host, code)
		}
	}
}

func TestOnlyExactPath(t *testing.T) {
	e := newEnv(t)
	for _, p := range []string{"/", "/mcp/", "/mcp/x", "/admin", "/api/tokens"} {
		if code := raw(t, "POST", e.url+p, e.tokens["wren"], "", ""); code != http.StatusNotFound {
			t.Errorf("%s: got %d, want 404", p, code)
		}
	}
}

func TestWorkFlow(t *testing.T) {
	e := newEnv(t)
	first, err := e.b.Create(ctx, person, board.NewBounty{Project: "NB", Title: "first"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.b.Create(ctx, person, board.NewBounty{Project: "NB", Title: "later", DependsOn: []string{first.ID}}); err != nil {
		t.Fatal(err)
	}
	wren, nyx := e.connect(t, "wren"), e.connect(t, "nyx")

	var l listOut
	mustCall(t, wren, "list_bounties", nil, &l)
	if got := ids(l); len(got) != 1 || got[0] != "NB-1" {
		t.Fatalf("claimable = %v, want [NB-1]", got)
	}
	mustCall(t, wren, "list_bounties", map[string]any{"all": true}, &l)
	if len(l.Bounties) != 2 {
		t.Fatalf("all = %v, want 2", ids(l))
	}

	var b bountyOut
	mustCall(t, wren, "claim_bounty", map[string]any{"id": "NB-1"}, &b)
	if b.Bounty.Status != "claimed" || b.Bounty.ClaimedBy != "wren" || b.Bounty.LeaseExpires == "" {
		t.Fatalf("after claim: %+v", b.Bounty)
	}
	if msg := call(t, nyx, "claim_bounty", map[string]any{"id": "NB-1"}, nil); !strings.Contains(msg, "already claimed") {
		t.Fatalf("second claim: %q, want already claimed", msg)
	}
	if msg := call(t, nyx, "update_bounty", map[string]any{"id": "NB-1", "note": "mine now"}, nil); !strings.Contains(msg, "not allowed") {
		t.Fatalf("nyx noting wren's bounty: %q, want not allowed", msg)
	}

	mustCall(t, wren, "update_bounty", map[string]any{"id": "NB-1", "move_to": "in_progress", "note": "starting"}, &b)
	mustCall(t, wren, "update_bounty", map[string]any{"id": "NB-1", "note": "halfway"}, &b)
	if b.Bounty.Status != "in_progress" {
		t.Fatalf("note changed status to %s", b.Bounty.Status)
	}
	mustCall(t, wren, "update_bounty", map[string]any{"id": "NB-1", "move_to": "needs_review", "note": "done, please check"}, &b)

	// Agents can't accept work, and update_bounty won't try.
	if msg := call(t, wren, "update_bounty", map[string]any{"id": "NB-1", "move_to": "done"}, nil); !strings.Contains(msg, "move_to must be") {
		t.Fatalf("move_to done: %q", msg)
	}
	if msg := call(t, wren, "update_bounty", map[string]any{"id": "NB-1"}, nil); msg == "" {
		t.Fatal("empty update accepted")
	}

	var g struct {
		Notes []struct {
			Author string `json:"author"`
			Text   string `json:"text"`
		} `json:"notes"`
	}
	mustCall(t, nyx, "get_bounty", map[string]any{"id": "NB-1"}, &g)
	var authors []string
	for _, n := range g.Notes {
		authors = append(authors, n.Author)
	}
	if strings.Join(authors, ",") != "wren,wren,wren,wren" || !strings.Contains(g.Notes[3].Text, "please check") {
		t.Fatalf("notes = %+v", g.Notes)
	}
	if msg := call(t, nyx, "get_bounty", map[string]any{"id": "NB-99"}, nil); !strings.Contains(msg, "not found") {
		t.Fatalf("missing bounty: %q", msg)
	}
}

func TestReleaseAndPropose(t *testing.T) {
	e := newEnv(t)
	if _, err := e.b.Create(ctx, person, board.NewBounty{Project: "NB", Title: "big"}); err != nil {
		t.Fatal(err)
	}
	wren, nyx := e.connect(t, "wren"), e.connect(t, "nyx")

	var b bountyOut
	mustCall(t, wren, "claim_bounty", map[string]any{"id": "NB-1"}, nil)
	mustCall(t, wren, "release_bounty", map[string]any{"id": "NB-1", "note": "too big; splitting"}, &b)
	if b.Bounty.Status != "open" || b.Bounty.ClaimedBy != "" {
		t.Fatalf("after release: %+v", b.Bounty)
	}

	mustCall(t, wren, "propose_bounty", map[string]any{"project": "NB", "title": "part 1", "parent": "NB-1"}, &b)
	if b.Bounty.Status != "proposed" || b.Bounty.Parent != "NB-1" {
		t.Fatalf("proposal: %+v", b.Bounty)
	}
	var l listOut
	mustCall(t, nyx, "list_bounties", map[string]any{"all": true}, &l)
	for _, id := range ids(l) {
		if id == b.Bounty.ID {
			t.Fatalf("nyx sees wren's unapproved proposal %s", id)
		}
	}
	if msg := call(t, wren, "propose_bounty", map[string]any{"project": "NB", "title": " "}, nil); !strings.Contains(msg, "invalid") {
		t.Fatalf("empty title: %q", msg)
	}
}

// Two agents race for each bounty through the endpoint. Exactly one claim
// may win, and the loser gets a readable "already claimed".
func TestClaimRaceThroughMCP(t *testing.T) {
	e := newEnv(t)
	sessions := []*sdk.ClientSession{e.connect(t, "wren"), e.connect(t, "nyx")}
	for r := 0; r < 30; r++ {
		bt, err := e.b.Create(ctx, person, board.NewBounty{Project: "NB", Title: "race"})
		if err != nil {
			t.Fatal(err)
		}
		msgs := make([]string, 2)
		var wg sync.WaitGroup
		start := make(chan struct{})
		for i, cs := range sessions {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				res, err := cs.CallTool(ctx, &sdk.CallToolParams{Name: "claim_bounty", Arguments: map[string]any{"id": bt.ID}})
				switch {
				case err != nil:
					msgs[i] = "transport: " + err.Error()
				case res.IsError:
					msgs[i] = res.Content[0].(*sdk.TextContent).Text
				}
			}()
		}
		close(start)
		wg.Wait()
		wins := 0
		for _, m := range msgs {
			switch {
			case m == "":
				wins++
			case !strings.Contains(m, "already claimed"):
				t.Fatalf("round %d: unexpected %q", r, m)
			}
		}
		if wins != 1 {
			t.Fatalf("round %d: %d winners (%q)", r, wins, msgs)
		}
		// Hand it back so each agent stays under its one-claim limit.
		if _, err := e.b.Move(ctx, person, bt.ID, board.StatusCancelled, "", 0); err != nil {
			t.Fatal(err)
		}
	}
}

// When the database fails, the caller gets a plain message and the details
// go to the log only. Closing the board makes even the token check fail,
// so this covers the path the SDK would otherwise echo to the caller.
func TestInternalErrorsStayInTheLog(t *testing.T) {
	e := newEnv(t)
	e.b.Close()
	req, _ := http.NewRequest("POST", e.url+"/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Authorization", "Bearer "+e.tokens["wren"])
	resp, err := rawClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	var body strings.Builder
	_, _ = io.Copy(&body, resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusInternalServerError || strings.TrimSpace(body.String()) != "token check failed" {
		t.Fatalf("caller got %d %q", resp.StatusCode, body.String())
	}
	e.logs.mu.Lock()
	defer e.logs.mu.Unlock()
	if len(e.logs.lines) == 0 || !strings.Contains(e.logs.lines[0], "token check failed: ") {
		t.Fatalf("log = %q", e.logs.lines)
	}
}

func TestClaimOverlapWarning(t *testing.T) {
	e := newEnv(t)
	for _, scope := range []string{"internal/web/**", "internal/web/server.go"} {
		if _, err := e.b.Create(ctx, person, board.NewBounty{Project: "NB", Title: "x", Scope: []string{scope}}); err != nil {
			t.Fatal(err)
		}
	}
	var first, second struct {
		Bounty struct {
			Overlaps []string `json:"overlaps"`
		} `json:"bounty"`
		Warning string `json:"warning"`
	}
	mustCall(t, e.connect(t, "wren"), "claim_bounty", map[string]any{"id": "NB-1"}, &first)
	if first.Warning != "" {
		t.Fatalf("first claim warned: %q", first.Warning)
	}
	mustCall(t, e.connect(t, "nyx"), "claim_bounty", map[string]any{"id": "NB-2"}, &second)
	if !strings.Contains(second.Warning, "overlaps NB-1") || len(second.Bounty.Overlaps) != 1 {
		t.Fatalf("second claim: %+v", second)
	}
}
