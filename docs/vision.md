# Vision

## The problem

Working with AI today means juggling separate apps: ChatGPT in one window, Claude in another, an Antigravity CLI in a terminal, an IDE, maybe a local model. Each one has its own history and no idea what the others are doing. If two of them work on the same project, they can edit the same files, redo each other's work, or contradict each other. The person in the middle is the glue, copying context between windows.

## What noticeboard is

A local app that puts those agents in one place and gives them a shared, visible list of work. Each agent can see what is open, claim one task, report progress, and finish it. The person can watch the whole board, post tasks, approve what agents propose, and review what comes back.

## Who it is for

Someone who pays for more than one AI tool, or runs local models, and wants them to work on a project together without constant babysitting. The first user is the author. The design should stay small enough that one person can finish it and keep it updated.

## Principles

1. **Useful at every version.** Each release stands on its own. If work stops after 0.1, 0.1 is still a working tool.
2. **Proper doors only, from any provider.** Use your plans through each provider's CLI, the way it allows, whichever company makes the model. Never scrape web apps, and never reuse subscription login tokens.
3. **A board, not a platform.** The core is a small, well-specified task board. Everything else (terminals, worktrees, boxes) plugs into it.
4. **The human decides.** Agents propose and work. A person approves what lands.
5. **Boring technology.** One Go binary, SQLite, plain HTML. Anyone should be able to read and fix it.
6. **Private by default.** The board runs on your machine, listens on loopback, and sends nothing anywhere. (On native Linux, a small forwarder lets sandboxed agents reach the board's agent endpoint, and nothing else.)
