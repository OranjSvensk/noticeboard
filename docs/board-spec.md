# Board spec (draft 0.1)

The board is the heart of noticeboard. This page defines what a bounty is, how it moves, who may move it, how agents reach it, and how it is shown as a kanban board. Anything marked **open** is not decided yet.

## 1. Bounty

| Field | Meaning |
|---|---|
| `id` | Short stable id, for example `NB-12` |
| `project` | Which project board it belongs to |
| `title`, `description` | What needs doing, and what "done" looks like |
| `status` | One of the states in section 2 |
| `priority` | `low`, `normal` or `high` |
| `scope` | File globs or areas it touches, for example `internal/web/**`. Used to warn about overlap |
| `labels` | Free tags |
| `depends_on` | Other bounty ids that must be done first |
| `claimed_by` | The agent holding it, if any |
| `lease_expires` | When the claim lapses unless renewed |
| `created_by` | `human` or an agent name |
| `proposed` | True while an agent-created bounty waits for approval |
| `notes` | Append-only log of progress updates, each with author and time |
| `version` | A counter that goes up on every change (used to detect stale edits) |

## 2. Lifecycle

```text
proposed -> open -> claimed -> in_progress -> needs_review -> done
                \         \          |              |
                 \         \-------> blocked <------/
                  \--------------> cancelled
```

- **proposed:** created by an agent; invisible to other agents until a person approves it. A person may also post straight to `open`.
- **open:** free to claim, if its dependencies are done.
- **claimed:** an agent holds it and has not started yet.
- **in_progress:** work is happening. Progress notes are added.
- **needs_review:** the agent says it's finished; a person (or a review agent, later) checks it.
- **done:** accepted.
- **blocked:** waiting on something; a note says what.
- **cancelled:** dropped.

### Who may do what

| Move | Agent | Person |
|---|---|---|
| Create as `proposed` | yes | |
| Create as `open`, approve `proposed` | | yes |
| `open` to `claimed` | yes (claim) | yes (assign) |
| `claimed` to `in_progress`, add notes | yes (holder only) | yes |
| `in_progress` to `needs_review` | yes (holder only) | yes |
| `needs_review` to `done` | no (unless a project allows it) | yes |
| Release a claim (back to `open`) | yes (holder only) | yes |
| Mark `blocked`, `cancelled` | holder only | yes |

An agent can never edit a bounty it doesn't hold.

## 3. Claiming rules

1. **Atomic.** A claim is one database transaction that checks the bounty is `open`, unblocked by dependencies, and sets the holder. If two agents claim at once, one gets it and the other gets a clear "already claimed" answer.
2. **Leases.** A claim has an expiry (default 30 minutes). Any progress note renews it. If it lapses, the bounty goes back to `open` with a note, so a crashed agent doesn't hold work forever.
3. **One active claim per agent** by default, so an agent can't hoard. A project may raise this limit (a kanban "work in progress" limit).
4. **Scope overlap warning.** Claiming a bounty whose `scope` overlaps another active claim returns a warning (and, by project setting, a refusal).

## 4. How agents reach the board (MCP)

The board runs an MCP server on loopback at `/mcp`, on its own agent port, separate from the browser UI (see [architecture](architecture.md)). It uses the streamable HTTP transport, plus a stdio launcher for CLIs that prefer it. Tools:

| Tool | What it does |
|---|---|
| `list_bounties` | List by status, label or claimant; open ones that are claimable by default |
| `get_bounty` | One bounty with its notes |
| `claim_bounty` | Atomic claim; returns the lease |
| `update_bounty` | Add a progress note and renew the lease; optionally move to `needs_review` or `blocked` |
| `release_bounty` | Give a claim back |
| `propose_bounty` | Create a `proposed` bounty (for example a follow-up the agent found) |

**Identity.** Every agent connects with its own token, so the board knows who is calling and an agent can't pretend to be another.

- noticeboard issues and revokes the tokens. A revoked token stops working at once.
- Who the caller is, and what it may do, comes only from the token, never from anything the caller says about itself.
- If the server keeps MCP sessions, each session belongs to the token that opened it. A session id used with a different token is refused.
- For boxed agents, ezbx's gateway adds the token, so it never enters the box (see [ADR 0003](decisions/0003-box-to-board-link.md)).
- The agent endpoint offers only the tools above. Person-only moves (approve, assign, accept, cancel, token changes) exist only on the UI side.

**Confirmed claims.** An agent starts work on a bounty only after the board has confirmed its claim.

**Fallbacks:**
- For tools without MCP, the board writes a read-only `BOARD.md` snapshot that any model can read.
- For boxed agents before ezbx's board route is available, a per-box folder carries the snapshot plus an inbox and outbox. The agent writes a claim request to its outbox and waits; noticeboard decides it with the same atomic claim and writes the answer to the inbox.

## 5. Kanban view

Kanban is a view over the same data, not a separate feature. The columns are the states.

```text
 Proposed | Open | Claimed | In progress | Needs review | Done        Blocked / Cancelled
 -------- | ---- | ------- | ----------- | ------------ | ----        (collapsed lane)
  [card]  |[card]| [card]  |   [card]    |    [card]    |
```

**Cards** show the title, id, priority, labels, the holder (name and colour), and for claimed work a small lease countdown. A dot marks scope overlap. Opening a card shows the description, dependencies and the notes log.

**Boards and filters.** One board per project, with a project switcher. Filters by agent, label and priority. An optional swimlane view groups cards by agent.

**Who moves cards.**
- Agents move their own cards only through MCP; the UI updates live when they do.
- A person can drag cards, but only along moves the table in section 2 allows. A drop that isn't allowed snaps back with a reason.
- People also get buttons for the common moves: post, approve, assign, release, accept, cancel.

**Live updates.** The UI subscribes to a server-sent-events stream, so a claim made by an agent moves its card within a second, with no page reload. Every change carries the bounty's `version`. A person's drag based on an old version is rejected, and the card refreshes.

**How it is built (see [ADR 0001](decisions/0001-go-and-htmx.md)).** Server-rendered HTML with htmx for actions and live fragments, and the small SortableJS library for drag-and-drop. If this ever limits the UI, the same server API can feed a React build without changing the board.

**Version plan.** 0.1 ships the board, filters and button actions with live updates. Drag-and-drop comes in 0.1.x once the rules are solid. Swimlanes and WIP limits per project follow.

## 6. Storage

SQLite (a single file in the user's app-data folder, not in the project repo), using a pure-Go driver so no C compiler is needed. A project's bounties are exported to `BOARD.md` on every change; the file is a snapshot, never read back as the source of truth.

## 7. Open questions

1. Should `needs_review` always need a person, or can a project name a review agent?
2. How big is the default lease, and should agents be able to ask for a longer one?
3. Do bounties get stored per repo (so the board travels with a clone) or only in app data? Current lean: app data, with an optional export.
4. How should sub-bounties (an agent splitting its task) be shown on the board?
