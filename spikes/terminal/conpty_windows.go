//go:build windows

// Package conpty is a throwaway spike: it runs a program inside a Windows
// pseudo console (ConPTY), so the program thinks it has a real terminal,
// while this code reads what it prints and types into it.
//
// A pseudo console sits between two pipes:
//
//	our writes  -> [input pipe]  -> ConPTY -> the program's keyboard
//	our reads   <- [output pipe] <- ConPTY <- the program's screen
//
// What comes out is a stream of text plus VT escape sequences (colours,
// cursor moves), which is exactly what a browser terminal such as xterm.js
// draws.
package conpty

import (
	"errors"
	"fmt"
	"os"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

// PTY is one running program inside one pseudo console.
type PTY struct {
	console windows.Handle // the pseudo console itself (an HPCON)
	in      *os.File       // we write keystrokes here
	out     *os.File       // we read the program's output here
	pid     uint32

	done     chan struct{} // closed when the program has exited
	exitCode uint32
	waitErr  error

	closeOnce sync.Once
	outOnce   sync.Once
}

// Start runs args (args[0] is the program) in a new pseudo console of
// cols x rows characters.
//
// args[0] must be a real .exe path or a name CreateProcess can find. It
// doesn't try PATHEXT, so a .cmd shim (npm installs CLIs that way) has to be
// started through cmd.exe /c.
func Start(args []string, cols, rows int16) (*PTY, error) {
	if len(args) == 0 {
		return nil, errors.New("no program given")
	}

	// Two pipes. ConPTY gets one end of each; we keep the other.
	var ptyIn, inWrite, outRead, ptyOut windows.Handle
	if err := windows.CreatePipe(&ptyIn, &inWrite, nil, 0); err != nil {
		return nil, fmt.Errorf("input pipe: %w", err)
	}
	if err := windows.CreatePipe(&outRead, &ptyOut, nil, 0); err != nil {
		closeAll(ptyIn, inWrite)
		return nil, fmt.Errorf("output pipe: %w", err)
	}

	var console windows.Handle
	err := windows.CreatePseudoConsole(windows.Coord{X: cols, Y: rows}, ptyIn, ptyOut, 0, &console)
	// ConPTY made its own copies of its two ends. Ours must be closed now,
	// or the output pipe never reports end-of-file.
	closeAll(ptyIn, ptyOut)
	if err != nil {
		closeAll(inWrite, outRead)
		return nil, fmt.Errorf("CreatePseudoConsole: %w", err)
	}

	p := &PTY{
		console: console,
		in:      os.NewFile(uintptr(inWrite), "conpty-in"),
		out:     os.NewFile(uintptr(outRead), "conpty-out"),
	}
	if err := p.spawn(args); err != nil {
		windows.ClosePseudoConsole(console)
		p.in.Close()
		p.out.Close()
		return nil, err
	}
	return p, nil
}

// spawn starts the program attached to the pseudo console. The attachment
// is one "process thread attribute" handed to CreateProcess.
func (p *PTY) spawn(args []string) error {
	attrs, err := windows.NewProcThreadAttributeList(1)
	if err != nil {
		return fmt.Errorf("attribute list: %w", err)
	}
	defer attrs.Delete()

	// The attribute's value is the console handle itself, not a pointer to
	// it. Reinterpreting the handle's bits avoids a uintptr->Pointer
	// conversion that go vet would flag.
	value := *(*unsafe.Pointer)(unsafe.Pointer(&p.console))
	if err := attrs.Update(windows.PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE, value, unsafe.Sizeof(p.console)); err != nil {
		return fmt.Errorf("attach console: %w", err)
	}

	si := new(windows.StartupInfoEx)
	si.Cb = uint32(unsafe.Sizeof(*si))
	si.ProcThreadAttributeList = attrs.List()
	// Without this, when our own stdout is a pipe (as under go test, or a
	// service), Windows hands the child our std handles and it prints there
	// instead of into the pseudo console. Empty handles plus this flag make
	// the child fall back to its console: the pseudo console.
	si.Flags = windows.STARTF_USESTDHANDLES

	cmdline, err := windows.UTF16PtrFromString(windows.ComposeCommandLine(args))
	if err != nil {
		return err
	}
	// Children inherit "ignore Ctrl+C" from us. If we were started with it
	// on (a background shell job, a new process group, a service), Ctrl+C in
	// the tab would do nothing. Turning it off for ourselves first means the
	// child starts with Ctrl+C working.
	enableCtrlC()

	var pi windows.ProcessInformation
	// inheritHandles=false: the child gets the pseudo console and nothing
	// else of ours, not even our stdout.
	err = windows.CreateProcess(nil, cmdline, nil, nil, false,
		windows.EXTENDED_STARTUPINFO_PRESENT|windows.CREATE_UNICODE_ENVIRONMENT,
		nil, nil, &si.StartupInfo, &pi)
	if err != nil {
		return fmt.Errorf("CreateProcess %q: %w", args[0], err)
	}
	windows.CloseHandle(pi.Thread)
	p.pid = pi.ProcessId
	p.done = make(chan struct{})
	go p.watch(pi.Process)
	return nil
}

// watch waits for the program to exit in the background, so Wait can be
// called any number of times and Close never races with it.
func (p *PTY) watch(process windows.Handle) {
	defer close(p.done)
	defer windows.CloseHandle(process)
	if _, err := windows.WaitForSingleObject(process, windows.INFINITE); err != nil {
		p.waitErr = err
		return
	}
	p.waitErr = windows.GetExitCodeProcess(process, &p.exitCode)
}

// Read returns the program's output: text plus VT escape sequences. It
// reports io.EOF only after Close, not when the program exits, because the
// pseudo console itself keeps the pipe open. On EOF it closes the output
// pipe, so one reader must keep reading until then.
func (p *PTY) Read(b []byte) (int, error) {
	n, err := p.out.Read(b)
	if err != nil {
		p.outOnce.Do(func() { p.out.Close() })
	}
	return n, err
}

// Write types into the program. Enter is "\r", as a real keyboard sends.
func (p *PTY) Write(b []byte) (int, error) { return p.in.Write(b) }

// Resize tells the program the terminal is now cols x rows.
func (p *PTY) Resize(cols, rows int16) error {
	return windows.ResizePseudoConsole(p.console, windows.Coord{X: cols, Y: rows})
}

// Pid is the program's process id.
func (p *PTY) Pid() uint32 { return p.pid }

// Wait blocks until the program exits and returns its exit code.
func (p *PTY) Wait() (uint32, error) {
	<-p.done
	return p.exitCode, p.waitErr
}

// Exited is closed once the program has exited.
func (p *PTY) Exited() <-chan struct{} { return p.done }

// Close shuts the pseudo console. Programs still attached get a close
// event, as when a console window is closed, and normally exit. Keep a
// reader running until it sees io.EOF: on some Windows versions
// ClosePseudoConsole waits until the remaining output has been read.
//
// Close doesn't close the output pipe itself: the reader's EOF has to come
// from ConPTY letting go of its end, which proves no handle leaked.
func (p *PTY) Close() error {
	p.closeOnce.Do(func() {
		windows.ClosePseudoConsole(p.console)
		p.in.Close()
	})
	return nil
}

var procSetConsoleCtrlHandler = windows.NewLazySystemDLL("kernel32.dll").NewProc("SetConsoleCtrlHandler")

// enableCtrlC is SetConsoleCtrlHandler(NULL, FALSE): "don't ignore Ctrl+C".
// x/sys doesn't wrap this call, so it goes through kernel32 directly.
func enableCtrlC() {
	procSetConsoleCtrlHandler.Call(0, 0)
}

func closeAll(hs ...windows.Handle) {
	for _, h := range hs {
		windows.CloseHandle(h)
	}
}
