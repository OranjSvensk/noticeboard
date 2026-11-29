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
| `parent` | Optional: the bounty this one was split from (see sub-bounties in section 5) |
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
- **needs_review:** the agent says it's finished; a person checks it. From 0.3, a project may name a review agent to do this instead.
- **done:** accepted.
- **blocked:** waiting on something; a note says what. It goes back to `in_progress` when the wait is over, or is released or cancelled.
- **cancelled:** dropped.

### Who may do what

| Move | Agent | Person |
|---|---|---|
| Create as `proposed` | yes | |
| Create as `open`, approve `proposed` | | yes |
| `open` to `claimed` | yes (claim) | yes (assign) |
| `claimed` to `in_progress`, add notes | yes (holder only) | yes |
| `in_progress` to `needs_review` | yes (holder only) | yes |
| `needs_review` to `done` | no in 0.1; from 0.3, only a project's named review agent, never on its own bounty | yes |
| `needs_review` back to `in_progress` (not finished yet) | no | yes |
| Release a claim (back to `open`) | yes (holder only) | yes |
| Mark `blocked`, `cancelled` | holder only | yes |
| `blocked` back to `in_progress` | yes (holder only) | yes |

An agent can never edit a bounty it doesn't hold.

## 3. Claiming rules

1. **Atomic.** A claim is one database transaction that checks the bounty is `open`, unblocked by dependencies, and sets the holder. If two agents claim at once, one gets it and the other gets a clear "already claimed" answer.
2. **Leases.** A claim has an expiry: 30 minutes by default, and a project can set its own length. Any progress note renews it. Agents can't ask for a longer lease in 0.1; the project setting is the only knob. Only `claimed` and `in_progress` work has a lease. Work in `needs_review` or `blocked` keeps its holder and never lapses; moving it back to `in_progress` starts a fresh lease. If it lapses, the bounty goes back to `open` with a note, so a crashed agent doesn't hold work forever.
3. **One active claim per agent** by default, so an agent can't hoard. A project may raise this limit (a kanban "work in progress" limit).
4. **Scope overlap warning.** Claiming a bounty whose `scope` overlaps another active claim (`claimed` or `in_progress`) returns a warning (and, by project setting, a refusal: `noticeboard project add … --refuse-overlap`). Scopes are slash-separated globs: `**` matches any number of folders, `*` and `?` work within one name. Two scopes overlap if some file could match both; when that can't be told for sure, the board warns. The claim's note names the overlap, and both cards show a dot while both are active.

## 4. How agents reach the board (MCP)

The board runs an MCP server on loopback at `/mcp`, on its own agent port, separate from the browser UI (see [architecture](architecture.md)). It uses the streamable HTTP transport, plus a stdio launcher for CLIs that prefer it. Tools:

| Tool | What it does |
|---|---|
| `list_bounties` | List by status, label or claimant; open ones that are claimable by default |
| `get_bounty` | One bounty with its notes |
| `claim_bounty` | Atomic claim; returns the lease |
| `update_bounty` | Add a progress note and renew the lease; optionally move to `in_progress` (start or resume), `needs_review` or `blocked`, in the same change |
| `release_bounty` | Give a claim back |
| `propose_bounty` | Create a `proposed` bounty (for example a follow-up the agent found), optionally with a `parent` to split a task |
| `whoami` | Say which agent the board knows the caller as; used to check a CLI's setup |

Board errors such as "already claimed" come back as tool errors the agent can read, not as protocol failures. Unexpected errors are logged on the board and reach the agent only as a plain message.

**Identity.** Every agent connects with its own token, so the board knows who is calling and an agent can't pretend to be another.

- noticeboard issues and revokes the tokens. A revoked token stops working at once: every request is checked against the board.
- Only a hash (SHA-256) of each token is stored. A token is shown once, when it is issued. Each agent has at most one.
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

**Sub-bounties.** A bounty with children shows a small badge such as "2/3 done", and opening it lists them. Children are ordinary cards in their own columns, linked by `parent`. There is no nesting or tree view. If the parent has to wait for its children, that is a `depends_on`, set like any other.

**Boards and filters.** One board per project, with a project switcher. Filters by agent, label and priority. An optional swimlane view groups cards by agent.

**Who moves cards.**
- Agents move their own cards only through MCP; the UI updates live when they do.
- A person can drag cards, but only along moves the table in section 2 allows; the allowed columns light up while dragging. A drop the board refuses leaves the card where it was and opens it with the reason. Dropping an open card on Claimed opens its Assign form, since a claim needs an agent.
- People also get buttons for the common moves: post, approve, assign, release, accept, cancel.

**Live updates.** The UI subscribes to a server-sent-events stream, so a claim made by an agent moves its card within a second, with no page reload. Every change carries the bounty's `version`. A person's drag based on an old version is rejected, and the card refreshes.

**How it is built (see [ADR 0001](decisions/0001-go-and-htmx.md)).** Server-rendered HTML with htmx for actions and live fragments, and the browser's built-in drag-and-drop (no library: cards only move between columns, never within one). If this ever limits the UI, the same server API can feed a React build without changing the board.

**Version plan.** 0.1 ships the board, filters and button actions with live updates. 0.1.x adds drag-and-drop and setup in the UI (projects, settings, tokens). Swimlanes and WIP limits per project follow.

## 6. Storage

SQLite (a single file in the user's app-data folder, never in the project repo), using a pure-Go driver so no C compiler is needed. There is no per-repo database: a binary file in git can't be merged.

**`BOARD.md`.** A project can have a folder, usually its repo (`noticeboard project add KEY --folder PATH`, or `noticeboard project folder KEY PATH` later). While `noticeboard serve` runs, it rewrites `<folder>/BOARD.md` half a second after changes, replacing the file in one step so no one reads half of it. The snapshot shows what any agent may see (no unapproved proposals), keeps every title on one line, and says it is read-only. noticeboard never edits `.gitignore`: committing or ignoring `BOARD.md` is the project's choice. `noticeboard export KEY` prints the same snapshot on demand. A project's bounties are exported to `BOARD.md` on every change; the file is a snapshot, never read back as the source of truth.

## 7. Settled questions

These were open until 2026-11-28. No open questions are left for 0.1.

1. **Review.** In 0.1 only a person moves `needs_review` to `done`. From 0.3, a project may name a review agent, which can never accept its own bounty (section 2).
2. **Lease length.** 30 minutes by default, set per project, renewed by any note. Agents can't ask for longer in 0.1 (section 3).
3. **Storage.** App data only, plus the `BOARD.md` snapshot (section 6).
4. **Sub-bounties.** One optional `parent` field and a badge on the parent card. No nesting (sections 1 and 5).
