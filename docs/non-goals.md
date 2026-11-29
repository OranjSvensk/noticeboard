# Non-goals

These are fences. Adding to the project means checking this list first.

- **No chat UI of our own.** Agents keep their own interfaces. noticeboard hosts them and coordinates them; it doesn't replace them.
- **No new agent framework or harness.** Local models use existing harnesses, run inside ezbx boxes.
- **No scraping web chats, and no reusing subscription logins.** Only CLIs running on your own plans, used the way their provider allows (see [ADR 0002](decisions/0002-official-clis-and-mcp.md)).
- **No reselling, proxying or sharing of subscriptions.** Each person uses their own.
- **No cloud service.** Everything runs on the user's machine. No accounts, no telemetry.
- **No in-app economy, XP, themes or "studio" editions.** The board is a work tool.
- **No full project-management suite.** No sprints, estimates, burndown charts or time tracking. A small kanban board is the ceiling. Optional sync with outside trackers (for example GitHub Issues) is a possible later add-on, not a core feature.
- **No multi-user server in 0.x.** One person, one machine.
- **No replacing git.** Branches and worktrees are plain git. noticeboard arranges them; it doesn't hide them.
