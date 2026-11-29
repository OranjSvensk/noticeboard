# 0002: Official CLIs, coordinated through MCP

**Status:** accepted, 2026-11-28. Widened the same day so that no single provider is required (see "Which CLIs qualify").

## Choice

Hosted-model agents (Claude Code, Codex CLI, Antigravity CLI, Qwen Code and similar, from any provider) are run through command-line tools, used the way each provider allows. They coordinate through a board exposed as an MCP server.

## Which CLIs qualify

A CLI can join the board when both of these hold:

1. **Your own credentials, used as the provider allows.** It runs with your own subscription or API key. That can be the provider's own CLI, or another CLI the provider documents or permits for use with its API. A CLI that borrows a subscription login it wasn't made for doesn't qualify.
2. **HTTP MCP with a token.** It can connect to an MCP server over streamable HTTP and send an `Authorization` header.

A CLI that qualifies is listed in the README as **not tested yet**. It becomes **tested** once it passes the MCP spike's `whoami` check: it connects with its own token and the board recognises it as the right agent. Supporting a CLI means an example config and that check. Launch presets (0.2) are added only for CLIs people actually use. No CLI gets code of its own on the board side.

## Why

- A subscription is meant to be used through the provider's own apps and tools, and an API key under the provider's API terms. Those are the supported, autonomous routes.
- These CLIs support MCP, so one board server works with all of them, with no per-provider integration. That is also what keeps the list open: adding a provider is a check against the rule above, not new code.
- The rule is the same for every provider, wherever it is based.
- A web chat page can't call a local tool, so it can't take part in the board. It could still be shown in a tab as a convenience (0.4), with the person copying text by hand.

## Not done

- No scraping of web chats.
- No reuse of subscription login tokens in our own code. That risks account bans and breaks vendor terms.
- No own agent harness. Local models use existing harnesses, run inside ezbx boxes.
