# Terminal spike

Throwaway experiment for the roadmap's terminal spike (before 0.2): can Go run an agent CLI inside a Windows pseudo console (ConPTY), show it in the browser with xterm.js, and pass typing, resizing and Ctrl+C both ways, under the board's security rules?

Two halves:

- **Go side** (`conpty_windows.go`, tests in `conpty_test.go`): the pseudo console.
- **Browser side** (`cmd/termdemo`): a small loopback server with one page and one xterm.js terminal.

It is its own Go module. Its one Go dependency, `golang.org/x/sys` v0.49.0, is the same version the main module already uses, so it builds offline. The browser side vendors xterm.js 6.0.0 and `@xterm/addon-fit` 0.11.0 (both MIT, licenses next to them in `cmd/termdemo/web/`), taken from the npm tarballs after checking them against the registry's sha512.

## How it works

A pseudo console sits between two pipes. noticeboard writes keystrokes into one and reads the program's screen from the other:

```text
Write  -> [input pipe]  -> ConPTY -> the program's keyboard
Read   <- [output pipe] <- ConPTY <- the program's screen
```

`Start` makes both pipes, calls `CreatePseudoConsole`, and starts the program with the console attached through a process attribute (`PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE`). The output is plain text mixed with VT escape sequences (colours, cursor moves, the window title), which is what xterm.js draws.

## What it tests

| Test | What must hold |
|---|---|
| `TestOneShotOutputAndExitCode` | Output arrives, the exit code (7) comes back, and the output only ends after `Close` |
| `TestTypingIntoShell` | Keystrokes reach an interactive `cmd.exe` and its answer comes back |
| `TestResize` | After `Resize(123, 40)`, `mode con` reports 123 columns and 40 lines |
| `TestCloseEndsRunningProgram` | Closing while a shell waits for input ends the shell and the output |
| `TestMissingProgram` | A missing program fails cleanly at `Start` |
| `TestChildDoesNotUseOurStdout` | The program writes into the pseudo console even when our own stdout is a pipe |
| `TestCtrlC` | Writing `\x03` stops a running `ping -t` (exit `0xC000013A`, Windows' "ended by Ctrl+C") |
| `TestRealCLI` | Opt-in: a real CLI's version flag runs and prints a version (`NB_SPIKE_CLI="claude --version"`) |

## Run

```powershell
$env:GOPROXY = "off"; go test -count=1 -v ./...
```

```powershell
$env:NB_SPIKE_CLI = "claude --version"; go test -count=1 -run TestRealCLI -v ./...
```

The browser demo, then open <http://127.0.0.1:8799/>:

```powershell
go run ./cmd/termdemo -styles elem
```

`-styles` picks the style rules of the CSP: `strict` (the board's own), `elem` (inline `<style>` tags allowed, inline `style=""` attributes still blocked) or `all`. `-cmd` picks the program (default `cmd.exe`).

### How the demo talks

| Way | What travels |
|---|---|
| `GET /out?csrf=…&cols=…&rows=…` | Starts the program at the page's size, then streams its output as server-sent events, each chunk base64 |
| `POST /in` | Keystrokes, raw bytes, batched for 5 ms and sent one request at a time |
| `POST /resize` | `{"cols":N,"rows":N}` from xterm.js's fit addon |
| page leaves | The stream's request ends, so the server closes the console and the program ends |

All of it sits behind the board's loopback Host guard and CSP. The POSTs need `X-CSRF-Token`. `GET /out` starts a program, so it needs the CSRF value too, in the query, because `EventSource` can't send headers.

## Results

Run on 2026-11-29, Windows 11 (build 26300), Go 1.27.4, offline.

**Go side**

- All seven tests passed, and so did repeat runs (three and five in a row).
- `TestRealCLI` passed for Claude Code 2.1.325, Codex CLI 0.172.0 and Antigravity CLI 1.5.20, each with `--version` only (nothing signed in or used a plan).
- Deliberate breaks, each caught:
  - Without `STARTF_USESTDHANDLES`, the program printed into the test's own output instead of the pseudo console. Four tests failed.
  - Without closing our copies of ConPTY's pipe ends, the output never reached end-of-file. Four tests failed.
  - Without re-enabling Ctrl+C (see finding 9), `TestCtrlC` failed: ping kept running.

**Browser side** (built-in Chromium-based browser pane)

| Check | Strict CSP | `-styles elem` |
|---|---|---|
| CSP violations | 8, all `style-src-elem` (xterm.js's `<style>` tags) | 0 |
| Terminal size | 2×1: without its style tags xterm.js can't measure a character | 122×45, fits the box |
| Output | Arrived, but unreadable at that size | Correct |

With `-styles elem`:

- Typing worked. Colours worked (red, green on dark blue), and so did `café ✓ 日本`, though cmd.exe was on code page 437.
- Resizing the window refit the terminal to 116×41, the server resized the console, and `mode con` reported 116 columns and 41 lines.
- Ctrl+C: xterm.js sent `\x03` for a Ctrl+C key event, and ping stopped with its statistics, `Control-C` and a fresh prompt. The browser tool's own Ctrl+C key never reached the page (probably taken as "copy"), so a real keypress still needs a person to try it.
- Leaving the page ended `cmd.exe` and the `ping` running under it, within a second.
- Guards, checked with `curl`: a wrong Host, `/out` without the CSRF value, `/out` marked cross-site, and `/in` or `/resize` without or with a wrong token were all refused with 403.
- Killing the server itself mid-session also ended its `cmd.exe`: Windows closes a console when the process that owns it dies.

## Findings

1. **ConPTY in Go works with what we already have.** `golang.org/x/sys` covers `CreatePseudoConsole`, `ResizePseudoConsole`, `ClosePseudoConsole` and the attribute list. About 210 lines with comments, no cgo, no new dependency. With the browser side below, the risk ADR 0001 named is retired.
2. **Set `STARTF_USESTDHANDLES` with empty handles.** Without it, a program started from a process whose stdout is a pipe (a test, or noticeboard run as a background service) inherits that pipe and bypasses the terminal. Microsoft's sample leaves this out because it runs from a console.
3. **Close our copies of ConPTY's pipe ends right after `CreatePseudoConsole`,** or the output pipe never ends.
4. **The output doesn't end when the program exits.** It ends only after `ClosePseudoConsole`. So a tab learns "program exited" from the process (`Wait`), and then the runner closes the console.
5. **One reader must drain the output until end-of-file,** even while closing (older Windows versions block in `ClosePseudoConsole` otherwise). The first version closed the read end itself, which hid a leaked handle; the reader now gets end-of-file from ConPTY.
6. **ConPTY speaks first.** It sends `ESC[?9001h` (asks for "win32 input mode") and `ESC[?1004h` (focus events) at start, then a screen clear and the window title. xterm.js ignores what it doesn't know, and plain VT input still works, as the typing test shows.
7. **npm-installed CLIs are `.cmd` shims.** `CreateProcess` runs only real programs, so Codex (`codex.cmd`) has to be started as `cmd.exe /c codex.cmd`. Claude Code and Antigravity are real `.exe` files. Launch presets need to resolve the path (`exec.LookPath`) and wrap scripts.
8. **Closing a tab ends its program.** `ClosePseudoConsole` ended a waiting shell at once (about 2 ms), and in the browser test it also ended the `ping` the shell had started.
9. **Ctrl+C is inherited, and can arrive switched off.** Windows passes "ignore Ctrl+C" from parent to child. A program started from a background shell job, a new process group or a service may have it on, and then `\x03` does nothing. `SetConsoleCtrlHandler(NULL, FALSE)` in our own process before starting the child fixes it. `x/sys` doesn't wrap that call, so it goes through `kernel32` directly.
10. **xterm.js 6.0.0 needs inline `<style>` tags.** It creates four kinds of them (theme colours, cell size and others) and has no nonce option. Under the board's `style-src 'self'` it shrinks to 2×1. Allowing only `style-src-elem 'unsafe-inline'`, with `style-src-attr 'none'`, was enough: zero violations. The style attributes it sets from JavaScript don't count as inline under CSP. Scripts stay `'self'` only. Inline styles can restyle a page but can't run code, so this is a much smaller opening than inline scripts would be.
11. **SSE out plus POST in is enough.** No WebSocket library was needed: typing felt immediate on loopback, and the board's existing Host and CSRF guards cover it unchanged. Two details matter. Keystroke POSTs must go one at a time (two in flight can arrive out of order), and output goes as base64 bytes so a character split across two reads arrives whole.
12. **A GET that starts something needs CSRF protection too.** Any web page can send a GET to `127.0.0.1`, and the Host guard lets it in because the Host really is loopback. `/out` checks the CSRF value in its query and refuses a cross-site `Sec-Fetch-Site`.
13. **No reconnect, on purpose.** `EventSource` reconnects by itself after an error, which here would start a fresh program each time, so the page turns that off. 0.2 needs a decision on what a reload means: re-attach to the running program with a scrollback buffer, or start over.

## What this means for 0.2

- ConPTY plus xterm.js works on Windows with no cgo, one vendored script (about 500 KB), and no new Go module.
- The transport is SSE plus POST, through the same guards as the board.
- The terminal page needs `style-src-elem 'self' 'unsafe-inline'`, ideally on that page only. That should be written down as a decision (an ADR) rather than slipped into the CSP.
- The runner (`internal/runner`) needs to: resolve `.cmd` shims, re-enable Ctrl+C before starting a child, drain output until end-of-file, close the console when the tab closes, and decide what reconnecting means.

## Not tested yet

- A real Ctrl+C keypress from a person in the browser (the browser tool's key didn't reach the page; a synthetic key event and a direct `\x03` both worked).
- A full-screen interactive CLI session, such as `claude` with no flags. It would use a plan, so a person should try it.
- Firefox, and the board's own UI with a terminal next to it.
- Several terminals at once. The demo runs one.
- Grandchildren that detach from the console. A job object would make sure they end too.
- Older Windows 10 builds, where `ClosePseudoConsole` behaves differently.
