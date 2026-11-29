# 0002: Official CLIs, coordinated through MCP

**Status:** accepted, 2026-11-28.

## Choice

Subscription-based agents (Claude Code, Codex CLI, Antigravity CLI and similar) are run through their official command-line tools. They coordinate through a board exposed as an MCP server.

## Why

- A subscription is meant to be used through the vendor's own apps and tools. Official CLIs are the supported, autonomous route.
- These CLIs all support MCP, so one board server works with all of them, with no per-vendor integration.
- A web chat page can't call a local tool, so it can't take part in the board. It could still be shown in a tab as a convenience (0.4), with the person copying text by hand.

## Not done

- No scraping of web chats.
- No reuse of subscription login tokens in our own code. That risks account bans and breaks vendor terms.
- No own agent harness. Local models use existing harnesses, run inside ezbx boxes.
