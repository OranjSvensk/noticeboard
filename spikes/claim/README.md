# Claim spike

Throwaway experiment for the roadmap's claim spike: when several clients claim the same bounty at the same moment on SQLite, exactly one wins and the others get a clean "already claimed" answer.

It is its own Go module, so its dependency (`modernc.org/sqlite`) stays out of the main `go.mod`.

## What it tests

| Test | What races | What must hold |
|---|---|---|
| `TestTwoClientsSameBounty` | 2 connection pools, one bounty, 300 rounds | One winner per round; the loser sees "already claimed", never "database is locked" |
| `TestEightClientsSameBounty` | 8 connection pools, 100 rounds | Same |
| `TestOneActiveClaimPerAgent` | One agent claims two bounties at once, limit 1 | Exactly one claim succeeds, the other is refused |
| `TestTwoProcesses` | 2 separate programs race through 500 bounties | Every bounty claimed exactly once, and the database agrees with each program |

## How a claim works

One `BEGIN IMMEDIATE` transaction: count the agent's active claims, then `UPDATE ... WHERE id = ? AND status = 'open'`. If no row changed, someone else got there first. WAL mode and a 5-second busy timeout make a second writer wait for the lock instead of failing.

## Run

```powershell
go test -race -count=1 -v ./...
```

`-race` needs a C compiler on Windows. This machine has none, so the spike runs without it: `go test -count=1 -v ./...`. The races being tested are inside SQLite's locking, which `-race` can't see anyway.

## Results

Run on 2026-11-28, Windows 11, Go 1.27.4, `modernc.org/sqlite` v1.63.0. Three full runs, all passed.

| Test | Result |
|---|---|
| Two clients, 300 rounds | One winner every round, no "locked" errors. About 1.5 to 2 s in total. |
| Eight clients, 100 rounds | One winner every round, no "locked" errors. Slow: 7.5 to 9.5 s, roughly 0.1 s a round, because waiting writers back off and retry. |
| One active claim per agent, 200 rounds | Exactly one claim succeeded and one was refused every round. |
| Two programs, 500 bounties | Every bounty claimed exactly once; the database matched both programs. The split was close to even (229/271, 205/295, 255/245). |

**Findings**

- The claim design works: a compare-and-set `UPDATE` inside a `BEGIN IMMEDIATE` transaction, with WAL and a busy timeout.
- The first version of the two-program test passed without testing anything: one program finished all 500 before the other started (500/0). It now gives each bounty a time slot and fails if either program wins nothing.
- When many writers contend, waiting is slow. That's fine for claims, which are rare, but the real board should send all writes through one connection in the server (`SetMaxOpenConns(1)` for writes) rather than lean on SQLite's retry loop.
- A stdio launcher that opened the file directly would be safe, but every program would pay that waiting cost. Having it forward to the running server is still the better design.

The `go mod tidy` download grew the Go module cache from 13 MB to 358 MB (57 MB of downloaded archives). Much of that is tools `modernc.org/sqlite` uses for its own tests and code generation, which `tidy` fetches to check checksums.
