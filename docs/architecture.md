# Architecture (draft)

```text
        browser (htmx UI: kanban, agent tabs later)
              |  HTTP + server-sent events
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
   claude / codex /     local-model agents      worktrees (git)
   gemini CLIs (MCP)    inside ezbx boxes             [0.3]
```

## Pieces

- **Board core (`internal/board`).** Owns the truth: bounties, the state machine, claim and lease rules. Everything else calls into it. It has no knowledge of HTTP or MCP, so it can be tested alone.
- **MCP server (`internal/mcp`).** Thin: turns tool calls into board calls and adds the caller's identity. Binds to loopback, with a token per agent.
- **Web (`internal/web` and `web/`).** Serves the UI and a small JSON API from the same board core, and pushes changes over server-sent events. Templates and static files are embedded in the binary.
- **Runner (`internal/runner`, v0.2).** Starts agent CLIs in pseudo-terminals and streams them to terminal tabs in the browser (xterm.js over a WebSocket). Riskiest piece on Windows, so a short spike comes first.
- **Worktrees (v0.3).** One git worktree and branch per agent. A review gate before merge.
- **ezbx (`internal/ezbx`, v0.4).** Runs `ezbx create/start/exec/status/stop/destroy --json` and follows `ezbx events --jsonl`. Per ezbx's runtime contract, ezbx owns isolation and noticeboard owns worktrees, the board and approvals.

## Rules the design keeps

- Loopback only. No outbound connections made by the board.
- The board never executes agent output. Notes and titles are text, shown escaped.
- Agent tokens are random, per agent, and stored outside the repo. They don't appear in the board's logs or `BOARD.md`.
- ezbx stays a separate project, used through its CLI contract only.

## Not decided yet

- How a boxed agent reaches the host's MCP server: see [ADR 0003](decisions/0003-box-to-board-link.md).
- Where terminals live in the UI (tabs beside the board, or a split view).
