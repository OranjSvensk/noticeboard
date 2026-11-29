# 0003: How a boxed agent reaches the board

**Status:** accepted, 2026-11-28. Option A, delivered by ezbx v0.7.0 (released 2026-11-28). Option B is the fallback for older ezbx installs.

## The problem

Local-model agents run in ezbx boxes. A box can only reach the model route and the proxy on ezbx's gateway. The board's MCP server runs on the host. ezbx's proxy refuses local, private and Docker Desktop addresses and allows only ports 80 and 443, and that refusal should stay.

## Options

**A. A "board route" on the ezbx gateway.** A third gateway listener with a fixed upstream (the host's board), switched on per box, off by default. Like the model route, it can't be used as a general relay. The gateway adds a per-box token so the box never holds a credential and the board knows which agent is calling. Needs a new ezbx release.

**B. A mounted folder.** A folder in the box holds a read-only `BOARD.md` snapshot plus an inbox and outbox that noticeboard watches. Needs no ezbx change and keeps isolation as it is. Claims can still be safe if only noticeboard decides them and the agent waits for its answer before starting work. But updates are slow, every step is a round trip through files, and the host has to parse files an untrusted agent wrote.

## Decision

A, built in ezbx v0.7.0. B is used only until that release is available.

### How it works

- **Per box.** For each boxed agent, noticeboard issues a distinct token and creates the box with `ezbx create --board-url URL --board-key-env NAME`. The token is passed through the named environment variable to the gateway only, never into the box.
- **Inside the box.** The agent's MCP client uses `http://gateway:8001/mcp`. The gateway strips any `Authorization` header the client sends and adds the box's own bearer token.
- **What passes.** POST, GET (server-sent events) and DELETE, on one exact path. Nothing else.
- **Network modes.** Opt-in. Works in ezbx's `off`, `allow` and `on` modes; closed in `airgap`.
- **Host header.** The board's MCP server refuses requests whose `Host` isn't a loopback name (protection against DNS rebinding). ezbx sends a loopback `Host` when `--board-url` uses `127.0.0.1`, `localhost` or `::1`, or a bridge address on Linux, so noticeboard always passes one of those, never `host.docker.internal`.
- **Where the board listens.** On Docker Desktop the board's agent endpoint stays on host loopback. On native Linux, a small host-side forwarder accepts connections from the Docker bridge and passes them only to the agent endpoint on loopback, so the board itself never listens beyond loopback.
- **Version check.** Before using the new flags, noticeboard runs `ezbx version --json` and checks for contract version 1 and the `board-route` feature. If it is missing, it falls back to B.

### Who owns what

- **noticeboard:** worktrees, approvals, issuing and revoking tokens, atomic claims with leases. It takes the caller's identity and permissions only from the token, and if it keeps MCP sessions, each session belongs to the token that opened it.
- **ezbx:** container isolation and routing, including stripping and adding the token.
- The browser UI and person-only actions are never reachable through the agent endpoint (see [architecture](../architecture.md)).

### Rule for both options

An agent starts work only after noticeboard has confirmed its claim.
