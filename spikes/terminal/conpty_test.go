//go:build windows

package conpty

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

// screen collects everything a PTY prints, from a reader goroutine that
// runs until EOF (ConPTY needs its output drained, see Close).
type screen struct {
	mu   sync.Mutex
	buf  strings.Builder
	eof  chan struct{}
	rerr error
}

func watchScreen(p *PTY) *screen {
	s := &screen{eof: make(chan struct{})}
	go func() {
		defer close(s.eof)
		b := make([]byte, 4096)
		for {
			n, err := p.Read(b)
			s.mu.Lock()
			s.buf.Write(b[:n])
			s.mu.Unlock()
			if err != nil {
				if !errors.Is(err, io.EOF) && !errors.Is(err, os.ErrClosed) {
					s.rerr = err
				}
				return
			}
		}
	}()
	return s
}

func (s *screen) text() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.String()
}

// waitFor polls until the output matches re, or fails after d.
func (s *screen) waitFor(t *testing.T, re *regexp.Regexp, d time.Duration) {
	t.Helper()
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		if re.MatchString(s.text()) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("output never matched %q; got %q", re, s.text())
}

func (s *screen) waitEOF(t *testing.T, d time.Duration) {
	t.Helper()
	select {
	case <-s.eof:
		if s.rerr != nil {
			t.Fatalf("read error: %v", s.rerr)
		}
	case <-time.After(d):
		t.Fatalf("output never reached EOF")
	}
}

func waitExit(t *testing.T, p *PTY, d time.Duration) uint32 {
	t.Helper()
	select {
	case <-p.Exited():
	case <-time.After(d):
		t.Fatalf("program %d still running after %v", p.Pid(), d)
	}
	code, err := p.Wait()
	if err != nil {
		t.Fatal(err)
	}
	return code
}

func cmdExe(t *testing.T) string {
	t.Helper()
	return filepath.Join(os.Getenv("SystemRoot"), "System32", "cmd.exe")
}

// A one-shot program: its output arrives, its exit code comes back, and the
// output pipe stays open until Close even though the program is gone.
func TestOneShotOutputAndExitCode(t *testing.T) {
	p, err := Start([]string{cmdExe(t), "/c", "echo hello-spike& exit 7"}, 80, 25)
	if err != nil {
		t.Fatal(err)
	}
	s := watchScreen(p)

	if code := waitExit(t, p, 5*time.Second); code != 7 {
		t.Fatalf("exit code %d, want 7", code)
	}
	s.waitFor(t, regexp.MustCompile(`hello-spike`), 5*time.Second)

	select {
	case <-s.eof:
		t.Log("output reached EOF on its own after exit")
	case <-time.After(300 * time.Millisecond):
		t.Log("output still open after exit, as expected; Close ends it")
	}
	p.Close()
	s.waitEOF(t, 5*time.Second)
}

// Typing: keystrokes reach an interactive shell and its answer comes back.
func TestTypingIntoShell(t *testing.T) {
	p, err := Start([]string{cmdExe(t), "/q", "/k"}, 80, 25)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	s := watchScreen(p)

	if _, err := p.Write([]byte("echo typed-%USERNAME:~0,0%ok\r")); err != nil {
		t.Fatal(err)
	}
	// %USERNAME:~0,0% expands to nothing, so "typed-ok" appears only in the
	// shell's answer, never in the echo of what was typed.
	s.waitFor(t, regexp.MustCompile(`typed-ok`), 5*time.Second)

	p.Write([]byte("exit 3\r"))
	if code := waitExit(t, p, 5*time.Second); code != 3 {
		t.Fatalf("exit code %d, want 3", code)
	}
	p.Close()
	s.waitEOF(t, 5*time.Second)
}

// Resize: the program sees the new size.
func TestResize(t *testing.T) {
	p, err := Start([]string{cmdExe(t), "/q", "/k"}, 80, 25)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	s := watchScreen(p)

	if err := p.Resize(123, 40); err != nil {
		t.Fatal(err)
	}
	p.Write([]byte("mode con\r"))
	// ConPTY may draw a run of spaces as a cursor move (ESC [ n C).
	gap := `(?:\s|\x1b\[\d*C)*`
	s.waitFor(t, regexp.MustCompile(`Columns:`+gap+`123`), 5*time.Second)
	s.waitFor(t, regexp.MustCompile(`Lines:`+gap+`40`), 5*time.Second)
}

// Close while the program is still running: it exits and the output ends,
// so a closed tab never leaves a process behind.
func TestCloseEndsRunningProgram(t *testing.T) {
	p, err := Start([]string{cmdExe(t), "/q", "/k"}, 80, 25)
	if err != nil {
		t.Fatal(err)
	}
	s := watchScreen(p)
	time.Sleep(300 * time.Millisecond) // let it settle into waiting for input

	start := time.Now()
	p.Close()
	s.waitEOF(t, 5*time.Second)
	waitExit(t, p, 5*time.Second)
	t.Logf("closed and exited in %v", time.Since(start))
}

// A missing program fails at Start, cleanly.
func TestMissingProgram(t *testing.T) {
	_, err := Start([]string{`C:\Users\Example\not-here.exe`}, 80, 25)
	if err == nil {
		t.Fatal("expected an error")
	}
	t.Log(err)
}

// The test process's own stdout is a pipe, not a console. The child must
// still write into the pseudo console, not into our stdout.
func TestChildDoesNotUseOurStdout(t *testing.T) {
	p, err := Start([]string{cmdExe(t), "/c", "echo only-in-pty"}, 80, 25)
	if err != nil {
		t.Fatal(err)
	}
	s := watchScreen(p)
	waitExit(t, p, 5*time.Second)
	s.waitFor(t, regexp.MustCompile(`only-in-pty`), 5*time.Second)
	p.Close()
	s.waitEOF(t, 5*time.Second)
}

// A real agent CLI, opt-in: set NB_SPIKE_CLI to a command such as
// "claude --version". Only a version flag: nothing that signs in or uses a
// plan.
func TestRealCLI(t *testing.T) {
	line := os.Getenv("NB_SPIKE_CLI")
	if line == "" {
		t.Skip("set NB_SPIKE_CLI, for example: claude --version")
	}
	fields := strings.Fields(line)
	exe, err := exec.LookPath(fields[0])
	if err != nil {
		t.Fatal(err)
	}
	args := append([]string{exe}, fields[1:]...)
	switch strings.ToLower(filepath.Ext(exe)) {
	case ".cmd", ".bat":
		// CreateProcess runs only real programs; a script shim needs cmd.exe.
		args = append([]string{cmdExe(t), "/c"}, args...)
	}
	t.Logf("running %q", args)

	p, err := Start(args, 100, 30)
	if err != nil {
		t.Fatal(err)
	}
	s := watchScreen(p)
	code := waitExit(t, p, 30*time.Second)
	time.Sleep(200 * time.Millisecond)
	p.Close()
	s.waitEOF(t, 5*time.Second)
	t.Logf("exit %d, output %q", code, s.text())
	if code != 0 {
		t.Fatalf("exit code %d", code)
	}
	if !regexp.MustCompile(`\d+\.\d+`).MatchString(s.text()) {
		t.Fatal("no version number in the output")
	}
}

// Ctrl+C: typing \x03 interrupts a running program, as in a real console.
func TestCtrlC(t *testing.T) {
	p, err := Start([]string{cmdExe(t), "/c", "ping -t 127.0.0.1"}, 80, 25)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	s := watchScreen(p)
	s.waitFor(t, regexp.MustCompile(`Reply from`), 10*time.Second)

	p.Write([]byte{0x03})
	select {
	case <-p.Exited():
		code, _ := p.Wait()
		t.Logf("ping stopped by Ctrl+C, exit code %#x", code)
	case <-time.After(5 * time.Second):
		t.Fatal("Ctrl+C didn't stop ping")
	}
}
