# 0002: Official CLIs, coordinated through MCP

**Status:** accepted, 2026-11-28. Widened the same day so that no single provider is required, then given the plan-usage rule (see "Which CLIs qualify").

## Choice

Hosted-model agents (Claude Code, Codex CLI, Antigravity CLI, Qwen Code and similar, from any provider) are run through command-line tools, used the way each provider allows. They coordinate through a board exposed as an MCP server.

## Which CLIs qualify

A CLI can join the board when all of these hold:

1. **Plan usage through the CLI.** It can run on your own subscription plan with the provider, signed in through the CLI itself. A CLI that offers a plan and an API key is fine. A CLI or route that works only with pay-per-use API keys doesn't qualify. It can be the provider's own CLI, or another CLI the provider officially supports for its plan.
2. **The plan allows the way noticeboard runs it.** The plan's terms must allow the CLI to be used the way noticeboard runs it. If a plan allows only interactive sessions, noticeboard runs that CLI only in a terminal tab where a person can step in, never headless (in scripted, no-terminal mode).
3. **Your own login, never borrowed.** A CLI that borrows a subscription login it wasn't made for doesn't qualify.
4. **HTTP MCP with a token.** It can connect to an MCP server over streamable HTTP and send an `Authorization` header.

A CLI that qualifies is listed in the README as **not tested yet**. It becomes **tested** once it passes the MCP spike's `whoami` check: it connects with its own token and the board recognises it as the right agent. Supporting a CLI means an example config and that check. Launch presets (0.2) are added only for CLIs people actually use. No CLI gets code of its own on the board side.

## Why

- A subscription is meant to be used through the provider's own apps and tools. noticeboard is for people who already pay for plans and want those agents to share work, so it is built around plan usage, not pay-per-use API keys.
- Plans differ in what they allow. Some allow only interactive use, so the rule asks how noticeboard runs each CLI, not only whether it can.
- Providers that publish open-weight models can still join without a plan, as local models run inside ezbx boxes (0.4).
- These CLIs support MCP, so one board server works with all of them, with no per-provider integration. That is also what keeps the list open: adding a provider is a check against the rule above, not new code.
- The rule is the same for every provider, wherever it is based.
- A web chat page can't call a local tool, so it can't take part in the board. It could still be shown in a tab as a convenience (0.4), with the person copying text by hand.

## Not done

- No scraping of web chats.
- No reuse of subscription login tokens in our own code. That risks account bans and breaks vendor terms.
- No own agent harness. Local models use existing harnesses, run inside ezbx boxes.
