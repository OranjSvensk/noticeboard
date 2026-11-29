# 0001: Go with an htmx UI

**Status:** accepted, 2026-11-28.

## Choice

Write noticeboard in Go as one binary. Build the UI as server-rendered HTML with htmx, with the web files embedded in the binary.

## Why

- I already build, test, release and package ezbx in Go, so the toolchain and release path are familiar.
- A single binary installs like ezbx does (Scoop, Winget, `go install`) and needs no Node.
- Go handles many processes, streams and watchers well, which is most of what noticeboard does.
- SQLite is available through a pure-Go driver, so no C compiler is needed on Windows.
- With htmx there is no JavaScript build step, so the project stays one real language.

## Alternatives considered

- **TypeScript on Node.** Largest contributor pool, the most proven Windows terminal library (`node-pty`) and the reference MCP SDK. Rejected mainly because it adds a second ecosystem to learn and needs Node to be installed.
- **Rust with Tauri.** Heavier to build and learn than this project needs.
- **Python.** Awkward to install on Windows and weak for terminal tabs.

## Risks and how they're handled

- **Terminal tabs on Windows (ConPTY) in Go are less proven.** A spike comes before 0.2.
- **htmx may limit a very interactive board.** The server exposes a plain HTTP API, so a React build can replace the UI later without touching the board.
- **The Go MCP SDK's maturity.** Checked in the MCP spike before 0.1 work starts.
