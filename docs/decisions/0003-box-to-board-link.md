# 0003: How a boxed agent reaches the board

**Status:** open. Needs a spike and an ezbx change before 0.4.

## The problem

Local-model agents run in ezbx boxes. A box can only reach the model route and the proxy on ezbx's gateway. The board's MCP server runs on the host. ezbx's proxy refuses local, private and Docker Desktop addresses and allows only ports 80 and 443, and that refusal should stay.

## Options

**A. A "board route" on the ezbx gateway (preferred).** A third gateway listener with a fixed upstream (the host's board), switched on per box, off by default. Like the model route, it can't be used as a general relay. The gateway can add a per-box token so the box never holds a credential and the board knows which agent is calling. Needs a new ezbx release; planned for ezbx v0.6.3 (open points: allowed request types, `airgap` behaviour, threat model and tests).

**B. A mounted folder.** A folder in the box holds a `BOARD.md` snapshot plus an inbox and outbox that noticeboard watches. Needs no ezbx change and keeps isolation as it is. But claims are not atomic (two boxes can both think they won), updates are delayed, and the host has to parse files an untrusted agent wrote.

## Leaning

A. Atomic claims are the point of the board, and B can't give them. B stays documented as a fallback.
