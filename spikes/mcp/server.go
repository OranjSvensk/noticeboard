// Command mcp is a throwaway spike: a tiny MCP server on loopback with one
// tool, a bearer token per agent, and nothing but /mcp.
package main

import (
	"context"
	"crypto/subtle"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type whoamiIn struct{}

type whoamiOut struct {
	Agent string `json:"agent" jsonschema:"the agent name the board knows this caller by"`
}

// newHandler builds the agent endpoint. tokens maps token -> agent name.
func newHandler(tokens map[string]string) http.Handler {
	server := mcp.NewServer(&mcp.Implementation{Name: "noticeboard-spike", Version: "0.0.0"}, nil)

	mcp.AddTool(server, &mcp.Tool{
		Name:        "whoami",
		Description: "Says which agent the board thinks is calling. Takes no input.",
	}, func(ctx context.Context, req *mcp.CallToolRequest, _ whoamiIn) (*mcp.CallToolResult, whoamiOut, error) {
		// Identity comes only from the verified token, never from input.
		ti := req.Extra.TokenInfo
		if ti == nil || ti.UserID == "" {
			return nil, whoamiOut{}, fmt.Errorf("no identity")
		}
		return nil, whoamiOut{Agent: ti.UserID}, nil
	})

	verify := func(_ context.Context, token string, _ *http.Request) (*auth.TokenInfo, error) {
		for t, agent := range tokens {
			// Constant-time compare so timing doesn't leak how much matched.
			if subtle.ConstantTimeCompare([]byte(t), []byte(token)) == 1 {
				// UserID also makes the SDK refuse a session id used with
				// a different agent's token.
				return &auth.TokenInfo{UserID: agent}, nil
			}
		}
		return nil, auth.ErrInvalidToken
	}

	mcpHandler := mcp.NewStreamableHTTPHandler(
		func(*http.Request) *mcp.Server { return server }, nil)

	mux := http.NewServeMux()
	// A pattern without a trailing slash matches that exact path only.
	mux.Handle("/mcp", auth.RequireBearerToken(verify, &auth.RequireBearerTokenOptions{
		AllowMissingExpiration: true, // tokens live until revoked
	})(mcpHandler))
	return mux
}

// parseTokens reads "agent=token,agent=token".
func parseTokens(s string) (map[string]string, error) {
	out := map[string]string{}
	for _, pair := range strings.Split(s, ",") {
		agent, token, ok := strings.Cut(strings.TrimSpace(pair), "=")
		if !ok || agent == "" || len(token) < 16 {
			return nil, fmt.Errorf("bad entry %q (want agent=token, token at least 16 chars)", pair)
		}
		out[token] = agent
	}
	return out, nil
}

func main() {
	addr := flag.String("addr", "127.0.0.1:8765", "listen address (loopback only)")
	flag.Parse()

	tokens, err := parseTokens(os.Getenv("NB_SPIKE_TOKENS"))
	if err != nil {
		log.Fatalf("NB_SPIKE_TOKENS: %v", err)
	}
	log.Printf("listening on http://%s/mcp for %d agents", *addr, len(tokens))
	log.Fatal(http.ListenAndServe(*addr, newHandler(tokens)))
}
