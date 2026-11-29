package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

var testTokens = map[string]string{
	"wren-token-0123456789": "wren",
	"nyx-token-0123456789":  "nyx",
}

// bearer adds a fixed Authorization header to every request.
type bearer struct {
	token string
	next  http.RoundTripper
}

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.token)
	return b.next.RoundTrip(r)
}

func connect(t *testing.T, url, token string) *mcp.ClientSession {
	t.Helper()
	client := mcp.NewClient(&mcp.Implementation{Name: "spike-client", Version: "0"}, nil)
	cs, err := client.Connect(context.Background(), &mcp.StreamableClientTransport{
		Endpoint:   url + "/mcp",
		HTTPClient: &http.Client{Transport: bearer{token, http.DefaultTransport}},
	}, nil)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	// Cleanups run last-in first-out, so this closes the session (and its
	// open event stream) before the server shuts down. Otherwise a failing
	// test leaves the stream open and srv.Close waits forever.
	t.Cleanup(func() { cs.Close() })
	return cs
}

func newServer(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(newHandler(testTokens))
	t.Cleanup(srv.Close)
	return srv
}

func whoami(t *testing.T, cs *mcp.ClientSession) string {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "whoami"})
	if err != nil {
		t.Fatalf("call: %v", err)
	}
	if res.IsError {
		t.Fatalf("tool error: %+v", res.Content)
	}
	b, _ := json.Marshal(res.StructuredContent)
	var out whoamiOut
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out.Agent
}

// rawClient has a timeout so a request the server answers with an open
// stream fails the test instead of hanging it.
var rawClient = &http.Client{Timeout: 5 * time.Second}

// raw sends one request by hand, for the cases the SDK client won't produce.
func raw(t *testing.T, method, url, token, sessionID, host string) int {
	t.Helper()
	body := `{"jsonrpc":"2.0","id":99,"method":"tools/list"}`
	req, _ := http.NewRequest(method, url, strings.NewReader(body))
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
	srv := newServer(t)

	for token, want := range testTokens {
		cs := connect(t, srv.URL, token)
		if got := whoami(t, cs); got != want {
			t.Errorf("token for %s: whoami says %q", want, got)
		}
	}
}

func TestMissingOrWrongToken(t *testing.T) {
	srv := newServer(t)

	for _, token := range []string{"", "not-a-real-token-at-all"} {
		if code := raw(t, "POST", srv.URL+"/mcp", token, "", ""); code != http.StatusUnauthorized {
			t.Errorf("token %q: got %d, want 401", token, code)
		}
	}
}

func TestSessionBelongsToItsToken(t *testing.T) {
	srv := newServer(t)

	cs := connect(t, srv.URL, "wren-token-0123456789")
	id := cs.ID()
	if id == "" {
		t.Fatal("server gave no session id")
	}
	if code := raw(t, "POST", srv.URL+"/mcp", "nyx-token-0123456789", id, ""); code != http.StatusForbidden {
		t.Errorf("nyx using wren's session: got %d, want 403", code)
	}
	// wren's own session still works afterwards.
	if got := whoami(t, cs); got != "wren" {
		t.Errorf("wren after the hijack attempt: %q", got)
	}
}

func TestDeleteEndsSession(t *testing.T) {
	srv := newServer(t)

	cs := connect(t, srv.URL, "wren-token-0123456789")
	id := cs.ID()

	if code := raw(t, "DELETE", srv.URL+"/mcp", "nyx-token-0123456789", id, ""); code != http.StatusForbidden {
		t.Errorf("nyx deleting wren's session: got %d, want 403", code)
	}
	if code := raw(t, "DELETE", srv.URL+"/mcp", "wren-token-0123456789", id, ""); code/100 != 2 {
		t.Errorf("wren deleting own session: got %d, want 2xx", code)
	}
	if code := raw(t, "POST", srv.URL+"/mcp", "wren-token-0123456789", id, ""); code != http.StatusNotFound {
		t.Errorf("using a deleted session: got %d, want 404", code)
	}
}

func TestOnlyExactPath(t *testing.T) {
	srv := newServer(t)

	for _, path := range []string{"/", "/mcp/", "/mcp/x", "/admin"} {
		if code := raw(t, "POST", srv.URL+path, "wren-token-0123456789", "", ""); code != http.StatusNotFound {
			t.Errorf("%s: got %d, want 404", path, code)
		}
	}
}

// The SDK refuses a request that reaches a loopback address with a
// non-loopback Host header (DNS-rebinding protection). A gateway that
// forwards with Host: host.docker.internal would be refused, so the ezbx
// board route must send a loopback Host, or the board must allow it.
func TestNonLoopbackHostRefused(t *testing.T) {
	srv := newServer(t)

	for _, host := range []string{"host.docker.internal:8765", "gateway:8001", "evil.example"} {
		if code := raw(t, "POST", srv.URL+"/mcp", "wren-token-0123456789", "", host); code != http.StatusForbidden {
			t.Errorf("Host %s: got %d, want 403", host, code)
		}
	}
	if code := raw(t, "POST", srv.URL+"/mcp", "wren-token-0123456789", "", "localhost:8765"); code == http.StatusForbidden {
		t.Errorf("Host localhost: refused, want allowed")
	}
}
