// Command noticeboard runs the board and manages it from the terminal.
//
// The person-side commands (project, token) open the board database
// directly. They never go through the agent port, so nothing a person may
// do is reachable with an agent token.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/OranjSvensk/noticeboard/internal/board"
	"github.com/OranjSvensk/noticeboard/internal/mcp"
	"github.com/OranjSvensk/noticeboard/internal/snapshot"
	"github.com/OranjSvensk/noticeboard/internal/web"
)

// version is set at release time with -ldflags.
var version = "dev"

const usage = `noticeboard: a bounty board for AI agents

Usage:
  noticeboard serve [--db PATH] [--addr 127.0.0.1:8765] [--ui-addr 127.0.0.1:8766]
  noticeboard project add KEY [NAME] [--folder PATH] [--lease-minutes N] [--max-active N] [--refuse-overlap] [--db PATH]
  noticeboard project set KEY [--name N] [--lease-minutes N] [--max-active N] [--refuse-overlap=true|false] [--folder PATH] [--db PATH]
  noticeboard project folder KEY [PATH] [--db PATH]
  noticeboard export KEY [--out FILE] [--db PATH]
  noticeboard token add AGENT [--db PATH]
  noticeboard token list [--db PATH]
  noticeboard token revoke AGENT [--db PATH]
  noticeboard version

The board database defaults to %s.
`

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "noticeboard:", err)
		os.Exit(1)
	}
}

func run(args []string, out io.Writer) error {
	if len(args) == 0 {
		fmt.Fprintf(out, usage, defaultDBPath())
		return nil
	}
	switch args[0] {
	case "serve":
		return serve(args[1:])
	case "project":
		return project(args[1:], out)
	case "token":
		return token(args[1:], out)
	case "export":
		return export(args[1:], out)
	case "version", "--version":
		fmt.Fprintln(out, "noticeboard", version)
		return nil
	case "help", "-h", "--help":
		fmt.Fprintf(out, usage, defaultDBPath())
		return nil
	}
	return fmt.Errorf("unknown command %q; run noticeboard with no arguments for help", args[0])
}

// defaultDBPath is the board file in the usual per-user app-data folder.
func defaultDBPath() string {
	var dir string
	switch runtime.GOOS {
	case "windows":
		dir = os.Getenv("LOCALAPPDATA")
	case "darwin":
		dir, _ = os.UserConfigDir() // ~/Library/Application Support
	default:
		dir = os.Getenv("XDG_DATA_HOME")
		if dir == "" {
			if home, err := os.UserHomeDir(); err == nil {
				dir = filepath.Join(home, ".local", "share")
			}
		}
	}
	if dir == "" {
		dir = "."
	}
	return filepath.Join(dir, "noticeboard", "board.db")
}

// flags parses args, allowing flags before and after the positional ones.
func flags(fs *flag.FlagSet, args []string) ([]string, error) {
	var pos []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		args = fs.Args()
		if len(args) == 0 {
			return pos, nil
		}
		pos, args = append(pos, args[0]), args[1:]
	}
}

func openBoard(ctx context.Context, path string) (*board.Board, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	return board.Open(ctx, path, nil)
}

type serveConfig struct{ db, addr, uiAddr string }

// parseServe reads serve's flags and refuses a non-loopback address. It is
// separate from serve so tests can check the refusal without ever opening
// a port.
func parseServe(args []string) (serveConfig, error) {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	db := fs.String("db", defaultDBPath(), "board database file")
	addr := fs.String("addr", "127.0.0.1:8765", "agent port address (loopback only)")
	uiAddr := fs.String("ui-addr", "127.0.0.1:8766", "browser UI address (loopback only)")
	if pos, err := flags(fs, args); err != nil {
		return serveConfig{}, err
	} else if len(pos) > 0 {
		return serveConfig{}, fmt.Errorf("serve takes no arguments, got %q", pos)
	}
	for _, a := range []string{*addr, *uiAddr} {
		if err := checkLoopback(a); err != nil {
			return serveConfig{}, err
		}
	}
	if *addr == *uiAddr {
		return serveConfig{}, errors.New("the agent port and the UI port must differ")
	}
	return serveConfig{db: *db, addr: *addr, uiAddr: *uiAddr}, nil
}

// listenLoopback checks the address once more right before listening, so
// no other path can open the agent port on the network.
func listenLoopback(addr string) (net.Listener, error) {
	if err := checkLoopback(addr); err != nil {
		return nil, err
	}
	return net.Listen("tcp", addr)
}

func serve(args []string) error {
	cfg, err := parseServe(args)
	if err != nil {
		return err
	}
	db, addr := &cfg.db, &cfg.addr

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	b, err := openBoard(ctx, *db)
	if err != nil {
		return err
	}
	defer b.Close()

	// Keep each project's BOARD.md (if it has a folder) up to date.
	go snapshot.Keep(ctx, b, 500*time.Millisecond, log.Printf)

	// Return lapsed claims once a minute, so the board catches up even when
	// no one writes.
	go func() {
		tick := time.NewTicker(time.Minute)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				if n, err := b.ExpireLeases(ctx); err != nil && ctx.Err() == nil {
					log.Printf("lease sweep: %v", err)
				} else if n > 0 {
					log.Printf("returned %d lapsed claims to open", n)
				}
			}
		}
	}()

	// done tells the UI's live-update streams to end at shutdown.
	done := make(chan struct{})
	uiHandler, err := web.NewHandler(b, web.Options{Done: done})
	if err != nil {
		return err
	}

	agentLn, err := listenLoopback(*addr)
	if err != nil {
		return err
	}
	uiLn, err := listenLoopback(cfg.uiAddr)
	if err != nil {
		agentLn.Close()
		return err
	}
	servers := []*http.Server{
		{Handler: mcp.NewHandler(b, mcp.Options{Version: version}), ReadHeaderTimeout: 10 * time.Second},
		{Handler: uiHandler, ReadHeaderTimeout: 10 * time.Second},
	}
	log.Printf("noticeboard %s (board %s)", version, *db)
	log.Printf("agents connect to http://%s/mcp", agentLn.Addr())
	log.Printf("open http://%s/ in your browser", uiLn.Addr())

	errc := make(chan error, 2)
	go func() { errc <- servers[0].Serve(agentLn) }()
	go func() { errc <- servers[1].Serve(uiLn) }()

	select {
	case err := <-errc:
		for _, s := range servers {
			s.Close()
		}
		return err
	case <-ctx.Done():
	}
	log.Print("shutting down")
	close(done)
	// Open event streams would hold Shutdown forever, so give it a deadline
	// and then close what is left.
	sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for _, s := range servers {
		if err := s.Shutdown(sctx); err != nil {
			s.Close()
		}
	}
	for range servers {
		if err := <-errc; err != nil && !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	}
	return nil
}

// checkLoopback refuses any address that isn't loopback, so the board never
// listens on the network by mistake.
func checkLoopback(addr string) error {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("address %q: %w", addr, err)
	}
	if host == "localhost" {
		return nil
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		return nil
	}
	return fmt.Errorf("address %q is not loopback; noticeboard only listens on 127.0.0.1, ::1 or localhost", addr)
}

// folderArg checks a project folder and makes it absolute. "" clears it.
func folderArg(f string) (string, error) {
	if f == "" {
		return "", nil
	}
	abs, err := filepath.Abs(f)
	if err != nil {
		return "", err
	}
	if st, err := os.Stat(abs); err != nil || !st.IsDir() {
		return "", fmt.Errorf("folder %s doesn't exist", abs)
	}
	return abs, nil
}

func project(args []string, out io.Writer) error {
	if len(args) > 0 && args[0] == "folder" {
		return projectFolder(args[1:], out)
	}
	if len(args) > 0 && args[0] == "set" {
		return projectSet(args[1:], out)
	}
	if len(args) == 0 || args[0] != "add" {
		return errors.New("usage: noticeboard project add KEY [NAME] [flags] | project set KEY [flags] | project folder KEY [PATH]")
	}
	fs := flag.NewFlagSet("project add", flag.ContinueOnError)
	db := fs.String("db", defaultDBPath(), "board database file")
	lease := fs.Int("lease-minutes", 0, "how long a claim lasts without a note (default 30)")
	maxActive := fs.Int("max-active", 0, "claims one agent may hold at once (default 1, -1 for no limit)")
	refuse := fs.Bool("refuse-overlap", false, "refuse claims whose scope overlaps active work (default: warn)")
	folder := fs.String("folder", "", "folder for the project's BOARD.md snapshot, usually its repo")
	pos, err := flags(fs, args[1:])
	if err != nil {
		return err
	}
	if len(pos) < 1 || len(pos) > 2 {
		return errors.New("usage: noticeboard project add KEY [NAME]")
	}
	dir, err := folderArg(*folder)
	if err != nil {
		return err
	}
	p := board.Project{Key: pos[0], LeaseMinutes: *lease, MaxActive: *maxActive, RefuseOverlap: *refuse, Folder: dir}
	if len(pos) == 2 {
		p.Name = pos[1]
	}
	ctx := context.Background()
	b, err := openBoard(ctx, *db)
	if err != nil {
		return err
	}
	defer b.Close()
	p, err = b.CreateProject(ctx, board.PersonActor(), p)
	if err != nil {
		return err
	}
	describeProject(out, "Added project", p)
	return nil
}

// describeProject prints one project's settings in a sentence.
func describeProject(out io.Writer, what string, p board.Project) {
	fmt.Fprintf(out, "%s %s (%s): leases %d minutes, ", what, p.Key, p.Name, p.LeaseMinutes)
	if p.MaxActive < 0 {
		fmt.Fprint(out, "no claim limit, ")
	} else {
		fmt.Fprintf(out, "%d active claim(s) per agent, ", p.MaxActive)
	}
	if p.RefuseOverlap {
		fmt.Fprintln(out, "overlapping scopes refused.")
	} else {
		fmt.Fprintln(out, "overlapping scopes warned about.")
	}
	if p.Folder != "" {
		fmt.Fprintf(out, "noticeboard serve keeps %s up to date.\n", filepath.Join(p.Folder, snapshot.FileName))
	}
}

// projectSet changes a project's settings. Only the flags given change.
func projectSet(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("project set", flag.ContinueOnError)
	db := fs.String("db", defaultDBPath(), "board database file")
	name := fs.String("name", "", "the project's display name (empty: its key)")
	lease := fs.Int("lease-minutes", 0, "how long a claim lasts without a note (0: the default, 30)")
	maxActive := fs.Int("max-active", 0, "claims one agent may hold at once (0: the default, 1; -1: no limit)")
	refuse := fs.Bool("refuse-overlap", false, "refuse claims whose scope overlaps active work (--refuse-overlap=false: warn)")
	folder := fs.String("folder", "", "folder for the project's BOARD.md snapshot (--folder= stops it)")
	pos, err := flags(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return errors.New("usage: noticeboard project set KEY [--name N] [--lease-minutes N] [--max-active N] [--refuse-overlap=true|false] [--folder PATH]")
	}
	// fs.Visit walks only the flags that were given, so a flag left out
	// stays nil and the setting stays as it is.
	var s board.ProjectSettings
	var visitErr error
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "name":
			s.Name = name
		case "lease-minutes":
			s.LeaseMinutes = lease
		case "max-active":
			s.MaxActive = maxActive
		case "refuse-overlap":
			s.RefuseOverlap = refuse
		case "folder":
			dir, err := folderArg(*folder)
			if err != nil {
				visitErr = err
			}
			s.Folder = &dir
		}
	})
	if visitErr != nil {
		return visitErr
	}
	if s == (board.ProjectSettings{}) {
		return errors.New("nothing to change; give at least one of --name, --lease-minutes, --max-active, --refuse-overlap, --folder")
	}
	ctx := context.Background()
	b, err := openBoard(ctx, *db)
	if err != nil {
		return err
	}
	defer b.Close()
	p, err := b.SetProjectSettings(ctx, board.PersonActor(), pos[0], s)
	if err != nil {
		return err
	}
	describeProject(out, "Project", p)
	return nil
}

// projectFolder sets or clears where a project's BOARD.md goes.
func projectFolder(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("project folder", flag.ContinueOnError)
	db := fs.String("db", defaultDBPath(), "board database file")
	pos, err := flags(fs, args)
	if err != nil {
		return err
	}
	if len(pos) < 1 || len(pos) > 2 {
		return errors.New(`usage: noticeboard project folder KEY [PATH]   (no PATH: stop writing BOARD.md)`)
	}
	dir := ""
	if len(pos) == 2 {
		if dir, err = folderArg(pos[1]); err != nil {
			return err
		}
	}
	ctx := context.Background()
	b, err := openBoard(ctx, *db)
	if err != nil {
		return err
	}
	defer b.Close()
	if err := b.SetProjectFolder(ctx, board.PersonActor(), pos[0], dir); err != nil {
		return err
	}
	if dir == "" {
		fmt.Fprintf(out, "%s no longer writes BOARD.md. An existing file is left as it is.\n", pos[0])
	} else {
		fmt.Fprintf(out, "noticeboard serve keeps %s up to date.\n", filepath.Join(dir, snapshot.FileName))
	}
	return nil
}

// export prints a project's snapshot, or writes it with --out.
func export(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("export", flag.ContinueOnError)
	db := fs.String("db", defaultDBPath(), "board database file")
	to := fs.String("out", "", "write to this file instead of printing")
	pos, err := flags(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 1 {
		return errors.New("usage: noticeboard export KEY [--out FILE]")
	}
	ctx := context.Background()
	b, err := openBoard(ctx, *db)
	if err != nil {
		return err
	}
	defer b.Close()
	projects, err := b.ListProjects(ctx, board.PersonActor())
	if err != nil {
		return err
	}
	for _, p := range projects {
		if p.Key != pos[0] {
			continue
		}
		data, err := snapshot.Render(ctx, b, p, time.Now())
		if err != nil {
			return err
		}
		if *to != "" {
			return os.WriteFile(*to, data, 0o644)
		}
		_, err = out.Write(data)
		return err
	}
	return fmt.Errorf("no project %s", pos[0])
}

func token(args []string, out io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: noticeboard token add|list|revoke")
	}
	fs := flag.NewFlagSet("token "+args[0], flag.ContinueOnError)
	db := fs.String("db", defaultDBPath(), "board database file")
	pos, err := flags(fs, args[1:])
	if err != nil {
		return err
	}
	ctx := context.Background()
	b, err := openBoard(ctx, *db)
	if err != nil {
		return err
	}
	defer b.Close()
	person := board.PersonActor()

	switch args[0] {
	case "add":
		if len(pos) != 1 {
			return errors.New("usage: noticeboard token add AGENT")
		}
		tok, err := b.IssueToken(ctx, person, pos[0])
		if err != nil {
			return err
		}
		fmt.Fprintf(out, "Token for %s (shown once; noticeboard keeps only a hash):\n\n  %s\n\n", pos[0], tok)
		fmt.Fprintln(out, "Set it in the terminal you start the agent's CLI from, for example:")
		fmt.Fprintf(out, "  $env:NOTICEBOARD_TOKEN = \"%s\"\n", tok)
		return nil
	case "list":
		list, err := b.ListTokens(ctx, person)
		if err != nil {
			return err
		}
		if len(list) == 0 {
			fmt.Fprintln(out, "No tokens.")
		}
		for _, t := range list {
			fmt.Fprintf(out, "%-20s issued %s\n", t.Agent, t.CreatedAt.Local().Format("2006-01-02 15:04"))
		}
		return nil
	case "revoke":
		if len(pos) != 1 {
			return errors.New("usage: noticeboard token revoke AGENT")
		}
		if err := b.RevokeToken(ctx, person, pos[0]); err != nil {
			return err
		}
		fmt.Fprintf(out, "Revoked the token for %s. It stops working on its next request.\n", pos[0])
		return nil
	}
	return fmt.Errorf("unknown token command %q (want %s)", args[0], strings.Join([]string{"add", "list", "revoke"}, ", "))
}
