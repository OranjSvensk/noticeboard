# Roadmap

Each version has to be useful alone and prove one thing. If a version runs long, the next one waits.

| Version | Delivers | Proves |
|---|---|---|
| **0.1 Board** | SQLite board, state machine, atomic claims with leases, MCP server, web UI with a live kanban view (buttons first, drag-and-drop in 0.1.x), `BOARD.md` snapshot, example MCP configs for each supported CLI (Claude Code, Codex, Antigravity, Qwen Code to start) | Two real agents can share a project without colliding |
| **0.2 Tabs** | Embedded terminals (one tab per agent) beside the board; launch presets for each CLI | One window really replaces the window-swapping |
| **0.3 Worktrees** | One git worktree and branch per agent; a review and merge gate, where a project may name a review agent | Parallel agents can edit code safely |
| **0.4 Boxes** | Local-model agents as ezbx boxes, reaching the board through ezbx's board route (needs ezbx v0.7.0 with the `board-route` feature; per-box folder fallback before that); Linux forwarder; optional web-page tabs | Local models join the same board |

## Before 0.1: spikes

Short experiments, thrown away or kept as examples, to remove risk before building:

1. **MCP spike:** a tiny Go MCP server with one tool, called from Claude Code, Codex CLI and Antigravity CLI, then from any other CLI that qualifies under [ADR 0002](decisions/0002-official-clis-and-mcp.md). Confirms each can connect over HTTP with a token, that DELETE ends a session, and (if the SDK keeps sessions) that a session opened with one token is refused with another.
2. **Claim spike:** two clients claiming the same bounty at the same moment; exactly one wins.
3. **Terminal spike (before 0.2):** Windows ConPTY in Go streaming to xterm.js over a WebSocket.
4. **Box-to-board spike (before 0.4; needs ezbx v0.7.0, now released):** a boxed agent claims a bounty through `http://gateway:8001/mcp`; a token the box sends itself is ignored. See [ADR 0003](decisions/0003-box-to-board-link.md).

## Later ideas (not planned)

Optional sync with GitHub Issues, macOS and Linux polish beyond what Go gives for free.
