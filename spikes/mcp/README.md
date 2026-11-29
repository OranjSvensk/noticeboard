# MCP spike

Throwaway experiment for the roadmap's MCP spike: a tiny Go MCP server on loopback with one tool (`whoami`), one bearer token per agent, and nothing but the exact path `/mcp`. It checks that the official Go SDK can do what [board-spec section 4](../../docs/board-spec.md) and [ADR 0003](../../docs/decisions/0003-box-to-board-link.md) need.

It is its own Go module, so the SDK stays out of the main `go.mod`.

## Run

```powershell
go test -count=1 -v ./...
```

To try it from a CLI, start it with `NB_SPIKE_TOKENS` set to `agent=token` pairs (tokens at least 16 characters), then point the CLI at `http://127.0.0.1:8765/mcp` with an `Authorization: Bearer <token>` header.

## Tests

| Test | What must hold |
|---|---|
| `TestIdentityComesFromToken` | `whoami` returns the agent the token belongs to |
| `TestMissingOrWrongToken` | No token or an unknown token gets 401 |
| `TestSessionBelongsToItsToken` | Another agent's token on someone's session id gets 403; the owner's session keeps working |
| `TestDeleteEndsSession` | Another agent can't DELETE the session (403); the owner can; the session is then gone (404) |
| `TestOnlyExactPath` | `/`, `/mcp/`, `/mcp/x`, `/admin` all get 404 |
| `TestNonLoopbackHostRefused` | A request reaching loopback with `Host: host.docker.internal`, `gateway:8001` or another name gets 403; `localhost` is allowed |

## Results

Run on 2026-11-28, Windows 11, Go 1.27.4, `github.com/modelcontextprotocol/go-sdk` v1.8.0.

- All six tests pass. `go vet` and `gofmt` are clean.
- To check the session tests can fail, I removed the agent name from the token check (`TokenInfo.UserID`). Three tests then failed: one agent could use another's session (200) and even delete it (204).
- **Claude Code 2.1.325:** connected over HTTP with a bearer header from a throwaway `--mcp-config` file and called `whoami`; the answer was `wren`.
- **Codex CLI 0.172.0:** connected with `codex exec`, using `-c` overrides only (no change to `~/.codex/config.toml`), and the answer was `nyx`. A wrong token got `HTTP 401: invalid token`, and Codex reported it couldn't reach the tool. Settings used:

  ```text
  -c 'mcp_servers.nbspike.url="http://127.0.0.1:8765/mcp"'
  -c 'mcp_servers.nbspike.bearer_token_env_var="NB_SPIKE_TOKEN"'
  -c 'mcp_servers.nbspike.default_tools_approval_mode="approve"'
  ```

  Without the last line, a scripted run refuses the call ("MCP tool call requires approval"). The allowed values are `auto`, `prompt`, `writes` and `approve`. `approve` is right for the board, whose tools only touch the board.
- **Antigravity CLI (`agy`) 1.5.20:** connected with `agy -p` from a throwaway folder and the answer was `kit`. A wrong token failed at `initialize` with `Unauthorized`. (Antigravity CLI replaces Gemini CLI, which no longer serves personal accounts.) Nothing global changed:
  - The server came from a workspace-only `<folder>/.agents/mcp_config.json`:

    ```json
    { "mcpServers": { "nbspike": {
        "serverUrl": "http://127.0.0.1:8765/mcp",
        "headers": { "Authorization": "Bearer <token>" } } } }
    ```

  - Headless mode denies MCP calls unless allowed. The allow-rule was passed for that run only, with `--settings '{"permissions":{"allow":["mcp(nbspike/whoami)"]}}'`. The format is `mcp(server/tool)`, `mcp(server/*)` or `mcp(*)`. No need for `--dangerously-skip-permissions`.
  - `agy` caches each tool's schema in `~/.gemini/antigravity-cli/mcp/<server>/` (no token in it).

**Findings**

1. **The SDK is good enough for 0.1.** Version 1.x, with streamable HTTP, bearer-token middleware (`auth.RequireBearerToken`), session ids, and DELETE all built in.
2. **Setting `UserID` is essential.** The SDK ties a session to the token's `UserID` and refuses (403) a different token on it. Leave `UserID` empty and any agent with any valid token can take over or end another agent's session. The real board must always set it.
3. **DNS-rebinding protection is on by default.** A request that arrives on a loopback address with a non-loopback `Host` header is refused. Good for the browser threat, but **the ezbx board route must forward with a loopback `Host`** (for example `127.0.0.1:<port>`), or every boxed request will get 403. The board shouldn't switch the protection off. ezbx v0.7.0 handles this when the board URL uses `127.0.0.1`, `localhost` or `::1` (Docker Desktop) or a bridge address (native Linux). If the URL is written with `host.docker.internal` itself, v0.7.0 forwards that name as the `Host`, and the board would refuse it, so noticeboard must always pass a loopback URL.
4. **Open event streams delay shutdown.** A client's standing event stream keeps `httptest.Server.Close` (and so a plain `http.Server` shutdown) waiting. The real board needs a shutdown with a deadline and a session timeout (`StreamableHTTPOptions.SessionTimeout`).
5. **Expiry.** The SDK's token middleware rejects tokens without an expiry unless `AllowMissingExpiration` is set. Board tokens last until revoked, so the spike sets it; revocation then has to be a check in the verifier, which is where it belongs anyway.
