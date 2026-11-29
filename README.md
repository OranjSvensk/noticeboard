# noticeboard

**One window for all your AI agents, and a bounty board so they stop tripping over each other.**

noticeboard is a local app for working with several AI tools on the same project. Your AI command-line tools (Claude Code, Codex, Antigravity, Qwen Code, or any other provider's CLI that speaks MCP) and your local models sit side by side. A shared **bounty board** lets each agent pick a task, post progress as it works, and finish it, so the others can see where things stand and don't start the same job.

It is named after the notice boards in the Witcher games: contracts get posted, someone takes one, and everyone can see which are still open.

> **Status: pre-alpha, [v0.1.1](https://github.com/OranjSvensk/noticeboard/releases/tag/v0.1.1) released.** The board, the agent endpoint (MCP) and a live kanban UI work and are tested, and two real agents have shared one board without colliding. v0.1.1 adds drag-and-drop and setup in the UI: projects, their settings and agent tokens. Expect changes before 1.0. The plan is in [`docs/`](docs/).

## The idea in short

- **A board, not a chat.** Tasks ("bounties") move through a simple lifecycle: open, claimed, in progress, needs review, done. A kanban view shows them as columns.
- **Agents talk to it through MCP.** Most AI coding CLIs support MCP, so one small server on your machine works with all of them, whichever company's models they use. Claiming a task is atomic: if two agents try at once, exactly one wins.
- **The plans you already pay for.** noticeboard works with your AI subscriptions through each provider's CLI, the way each provider allows. It doesn't scrape web chats and doesn't reuse your subscription logins.
- **Local models run boxed.** Local-model agents run inside [ezbx](https://github.com/OranjSvensk/ezbx) sandboxes, which noticeboard drives through ezbx's JSON command-line contract.
- **One binary.** Written in Go, with the web UI built into the program. No Node, no Docker needed for the board itself.

## Getting started

Download the archive for your system from the [latest release](https://github.com/OranjSvensk/noticeboard/releases/latest) and check it against `checksums.txt`. Or, with [Go](https://go.dev/dl/) 1.27 or newer:

```powershell
go install github.com/OranjSvensk/noticeboard/cmd/noticeboard@latest
```

1. Add a project. `--folder` is optional; it is where the read-only `BOARD.md` snapshot goes, usually the project's repo.

   ```powershell
   noticeboard project add NB "My project" --folder C:\Users\Example\my-project
   ```

2. Give each agent its own token. It is shown once. (The UI can do steps 1 and 2 too: **All projects** and **Tokens**.)

   ```powershell
   noticeboard token add claude
   noticeboard token add codex
   ```

3. Start the board, then open <http://127.0.0.1:8766/> in your browser.

   ```powershell
   noticeboard serve
   ```

4. Point each CLI at `http://127.0.0.1:8765/mcp` with its token, using the files in [`examples/`](examples/). Post a bounty with **New bounty** and ask an agent to pick up work from the board.

Everything listens on your own machine only (`127.0.0.1`). The board lives in `%LOCALAPPDATA%\noticeboard\board.db` on Windows; `--db` picks another file.

## Supported CLIs

noticeboard isn't tied to any one AI company. A CLI can join the board if it runs on your own subscription plan (a plan plus API keys is fine; API keys only is not), the plan allows the way noticeboard runs it, and it can reach an MCP server over HTTP with a token. The full rule is in [ADR 0002](docs/decisions/0002-official-clis-and-mcp.md).

| Provider | CLI | Plan to sign in with | Windows | Status |
|---|---|---|---|---|
| Anthropic | Claude Code | Claude plan | Native | **Tested** (2026-11-28) |
| OpenAI | Codex CLI | ChatGPT plan | Native | **Tested** (2026-11-28) |
| Google | Antigravity CLI (`agy`) | Google AI plan on a personal Google account | Native | **Tested** (2026-11-28) |
| GitHub | Copilot CLI | Copilot plan | Native | Not tested yet |
| Alibaba | Qwen Code | Qwen plan or Alibaba Cloud Coding Plan | Native | Not tested yet |
| xAI | Grok Build | Grok plan | Native | Not tested yet |
| Mistral | Vibe | Vibe Pro or Team plan | Works, but Mistral officially targets Unix | Not tested yet |
| MiniMax | MiniMax Code | MiniMax Token Plan | Native | Not tested yet |
| Moonshot | Kimi Code | Kimi Code plan, **interactive use only** | Native (PowerShell, needs Git for Windows) | Not tested yet; terminal tab only, never headless |
| Cursor | Cursor CLI | Cursor plan | WSL only | Not tested yet |
| Z.ai | Claude Code, which Z.ai supports for its plan | GLM Coding Plan | Native | Not tested yet |

- **Tested** means it connected to the board with its own token and was recognised as the right agent. Every other row comes from the provider's own documentation as of 2026-11-28 and may have changed. Google's Antigravity CLI replaced Gemini CLI for personal accounts.
- **Interactive use only** means the plan's terms allow interactive sessions but not scripted, headless runs. noticeboard runs such a CLI only in a terminal tab where you can step in.
- **Not on the list: DeepSeek.** It has no CLI that runs on a plan; its hosted models are API-key only. Its open-weight models, like those of other providers, can still join as local models inside ezbx boxes (0.4), with no account at all.

## What it will not be

No chat UI of its own, no new agent framework, no theming or in-app economy, and nothing that resells or proxies subscriptions. The full list is in [`docs/non-goals.md`](docs/non-goals.md). Every version should be useful on its own, so the project can stop at any point and still be real.

## Roadmap

| Version | What you get |
|---|---|
| 0.1 | Board, MCP server and a web UI with a kanban view. Proof that two agents can't collide. |
| 0.2 | One window with a tab per agent (embedded terminals) beside the board. |
| 0.3 | One git worktree per agent, plus a review and merge gate. |
| 0.4 | Local-model agents through ezbx, and optional web-page tabs. |

Details: [`docs/roadmap.md`](docs/roadmap.md).

## Docs

| File | What it covers |
|---|---|
| [`docs/vision.md`](docs/vision.md) | What problem this solves and for whom |
| [`docs/architecture.md`](docs/architecture.md) | The pieces and how they fit |
| [`docs/board-spec.md`](docs/board-spec.md) | Bounties, states, claiming rules, MCP tools, the kanban view |
| [`docs/roadmap.md`](docs/roadmap.md) | Versions and what each one proves |
| [`docs/non-goals.md`](docs/non-goals.md) | What this project won't do |
| [`docs/decisions/`](docs/decisions/) | Short records of choices and why |

## Layout

```text
cmd/noticeboard/    the program's entry point
internal/board/     bounties, the state machine, SQLite storage
internal/mcp/       the MCP server agents talk to
internal/web/       HTTP API, live updates, the embedded UI server
internal/snapshot/  the read-only BOARD.md snapshot
internal/runner/    starting and supervising agent processes (later versions)
internal/ezbx/      driving ezbx boxes through its JSON contract (later versions)
web/                templates and static files, embedded into the binary
examples/           sample MCP configs for each CLI
docs/               the design
```

## License

MIT. See [LICENSE](LICENSE). Made by Ryan Ven ([OranjSvensk](https://github.com/OranjSvensk)).
