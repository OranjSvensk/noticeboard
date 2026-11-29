# Architecture (draft)

```text
        browser (htmx UI: kanban, agent tabs later)
              |  UI port: HTTP + server-sent events
 +------------v--------------------------------------------+
 |  noticeboard  (one Go binary, listens on loopback only) |
 |                                                         |
 |  internal/web     HTTP API, live updates, embedded UI   |
 |  internal/board   bounties, state machine, SQLite       |
 |  internal/mcp     MCP server (streamable HTTP + stdio)  |
 |  internal/runner  start/supervise agent processes  [0.2]|
 |  internal/ezbx    drive boxes via ezbx JSON contract[0.4]|
 +--------^-----------------^------------------------^-----+
          |                 |                        |
   any MCP CLI          local-model agents      worktrees (git)
   (claude, codex,      inside ezbx boxes             [0.3]
   antigravity, qwen    (via ezbx gateway, /mcp)
   code, ...)
   agent port, /mcp
```

## Pieces

- **Board core (`internal/board`).** Owns the truth: bounties, the state machine, claim and lease rules. Everything else calls into it. It has no knowledge of HTTP or MCP, so it can be tested alone.
- **MCP server (`internal/mcp`).** Thin: turns tool calls into board calls and adds the caller's identity. Listens on its own **agent port** on loopback, at `/mcp` only, with a token per agent. It offers agent tools only; nothing person-only is reachable here.
- **Web (`internal/web` and `web/`).** Serves the UI and a small JSON API from the same board core on a separate **UI port**, and pushes changes over server-sent events. Person-only actions (approve, assign, accept, cancel, issuing and revoking tokens) live here, protected by a CSRF check so other web pages can't trigger them. Agent tokens don't work on this port. Templates and static files are embedded in the binary.
- **Runner (`internal/runner`, v0.2).** Starts agent CLIs in pseudo-terminals and streams them to terminal tabs in the browser (xterm.js over a WebSocket). Riskiest piece on Windows, so a short spike comes first.
- **Worktrees (v0.3).** One git worktree and branch per agent. A review gate before merge.
- **ezbx (`internal/ezbx`, v0.4).** Runs `ezbx create/start/exec/status/stop/destroy --json` and follows `ezbx events --jsonl`. Per ezbx's runtime contract, ezbx owns isolation and routing; noticeboard owns worktrees, the board, approvals and agent tokens. Before using the board route it checks `ezbx version --json` for contract version 1 and the `board-route` feature, and falls back to a per-box folder if they're missing (see [ADR 0003](decisions/0003-box-to-board-link.md)).
- **Linux forwarder (v0.4, native Linux only).** On Docker Desktop, boxes reach the agent port on host loopback through ezbx's gateway. Native Linux has no such bridge, so a small forwarder accepts connections from the Docker bridge and passes them only to the agent port's `/mcp` on loopback.

## Default ports

| Port | What listens | Default |
|---|---|---|
| Agent port | MCP at `/mcp`, agent tokens only | `127.0.0.1:8765` |
| UI port | Browser UI, JSON API, server-sent events | `127.0.0.1:8766` |

Both can be changed. The example configs in [`examples/`](../examples/) use the agent port default.

## Person-side commands

A person sets up the board in the UI (**All projects** to add one, **Settings** on a board, **Tokens**) or from the terminal: `noticeboard project add|set|folder`, `noticeboard token add|list|revoke`. Both do the same things. The terminal commands open the board database directly and never go through the agent port, so the rule that agent tokens can't reach person-only actions still holds, and they stay useful for scripting.

## Live updates

The board core signals every change it commits. The UI's `/events` stream turns each signal into a `change` event, and the page reloads the fragments it shows. Changes made by another program on the same database file (for example a terminal command while `noticeboard serve` runs) aren't signalled; the page also refreshes once a minute to catch those.

## Browser safety

The UI answers only to a loopback `Host` (so a web page can't reach it by pointing its own domain at 127.0.0.1), sends a strict Content-Security-Policy (its own scripts and styles only, no inline code, no framing), and escapes everything agents write. htmx runs with `eval` switched off.

The database lives in the per-user app-data folder (`%LOCALAPPDATA%\noticeboard\board.db` on Windows); `--db` picks another file.

## Rules the design keeps

- Loopback only. The board's own ports never listen beyond loopback; the Linux forwarder is the one narrow exception, and it only reaches `/mcp`. No outbound connections made by the board.
- The board never executes agent output. Notes and titles are text, shown escaped.
- Agent tokens are random, per agent, and stored outside the repo. They don't appear in the board's logs or `BOARD.md`.
- ezbx stays a separate project, used through its CLI contract only.

## Not decided yet

- Where terminals live in the UI (tabs beside the board, or a split view).
