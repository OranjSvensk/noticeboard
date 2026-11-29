package claim

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

const lease = int64(1 << 40) // far future; leases aren't under test here

const slot = 4 * time.Millisecond // TestTwoProcesses: time between bounties

func newBoard(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "board.db")
	db := mustOpen(t, path)
	if err := Init(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	return path
}

func mustOpen(t *testing.T, path string) *sql.DB {
	t.Helper()
	db, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

// Two separate connection pools to one file race for the same bounty, many
// times over. Exactly one must win each round, and the loser must get a clean
// ErrAlreadyClaimed, never a "database is locked" error.
func TestTwoClientsSameBounty(t *testing.T) {
	ctx := context.Background()
	path := newBoard(t)
	clients := []*sql.DB{mustOpen(t, path), mustOpen(t, path)}

	const rounds = 300
	for r := 0; r < rounds; r++ {
		if err := AddOpen(ctx, clients[0], "NB-1"); err != nil {
			t.Fatal(err)
		}
		errs := race(ctx, clients, "NB-1", 0)
		checkOneWinner(t, r, errs)
	}
}

// Same idea with eight clients, to make collisions more likely.
func TestEightClientsSameBounty(t *testing.T) {
	ctx := context.Background()
	path := newBoard(t)
	var clients []*sql.DB
	for i := 0; i < 8; i++ {
		clients = append(clients, mustOpen(t, path))
	}
	for r := 0; r < 100; r++ {
		if err := AddOpen(ctx, clients[0], "NB-1"); err != nil {
			t.Fatal(err)
		}
		checkOneWinner(t, r, race(ctx, clients, "NB-1", 0))
	}
}

// One agent claims two different bounties at once from two connections.
// With a limit of one active claim, exactly one may succeed. This tests the
// transaction, not just the single UPDATE.
func TestOneActiveClaimPerAgent(t *testing.T) {
	ctx := context.Background()
	path := newBoard(t)
	a, b := mustOpen(t, path), mustOpen(t, path)

	for r := 0; r < 200; r++ {
		for _, id := range []string{"NB-1", "NB-2"} {
			if err := AddOpen(ctx, a, id); err != nil {
				t.Fatal(err)
			}
		}
		var wg sync.WaitGroup
		start := make(chan struct{})
		errs := make([]error, 2)
		for i, pair := range []struct {
			db *sql.DB
			id string
		}{{a, "NB-1"}, {b, "NB-2"}} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				errs[i] = Claim(ctx, pair.db, pair.id, "wren", lease, 1)
			}()
		}
		close(start)
		wg.Wait()

		wins, limited := 0, 0
		for _, err := range errs {
			switch {
			case err == nil:
				wins++
			case errors.Is(err, ErrTooManyClaims):
				limited++
			default:
				t.Fatalf("round %d: unexpected error: %v", r, err)
			}
		}
		if wins != 1 || limited != 1 {
			t.Fatalf("round %d: %d wins, %d refused (want 1 and 1)", r, wins, limited)
		}
	}
}

// Two separate OS processes (this test binary, started twice) race through
// the same list of bounties. Every bounty must end up claimed exactly once,
// and what each process says it won must match the database.
func TestTwoProcesses(t *testing.T) {
	ctx := context.Background()
	path := newBoard(t)
	db := mustOpen(t, path)

	const n = 500
	for i := 0; i < n; i++ {
		if err := AddOpen(ctx, db, fmt.Sprintf("NB-%d", i)); err != nil {
			t.Fatal(err)
		}
	}

	// Starting a process on Windows can take most of a second, so give both
	// children time to be ready. Each child then waits for bounty i's time
	// slot, so both reach the same bounty at about the same moment.
	startAt := time.Now().Add(3 * time.Second).UnixNano()
	agents := []string{"nyx", "kit"}
	outs := make([]bytes.Buffer, len(agents))
	cmds := make([]*exec.Cmd, len(agents))
	for i, agent := range agents {
		cmd := exec.Command(os.Args[0], "-test.run=^TestChildClaimer$")
		cmd.Env = append(os.Environ(),
			"NB_CLAIM_CHILD=1",
			"NB_DB="+path,
			"NB_AGENT="+agent,
			"NB_COUNT="+strconv.Itoa(n),
			"NB_START="+strconv.FormatInt(startAt, 10),
		)
		cmd.Stdout = &outs[i]
		cmd.Stderr = &outs[i]
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		cmds[i] = cmd
	}
	for i, cmd := range cmds {
		if err := cmd.Wait(); err != nil {
			t.Fatalf("%s failed: %v\n%s", agents[i], err, outs[i].String())
		}
	}

	won := map[string]string{} // bounty -> agent, from the children's reports
	for i, agent := range agents {
		sc := bufio.NewScanner(&outs[i])
		count := 0
		for sc.Scan() {
			id, ok := strings.CutPrefix(sc.Text(), "WON ")
			if !ok {
				continue
			}
			if other, dup := won[id]; dup {
				t.Fatalf("%s claimed by both %s and %s", id, other, agent)
			}
			won[id] = agent
			count++
		}
		t.Logf("%s won %d of %d", agent, count, n)
		if count == 0 {
			t.Errorf("%s won nothing, so the processes never really raced", agent)
		}
	}
	if len(won) != n {
		t.Fatalf("%d bounties reported won, want %d", len(won), n)
	}

	rows, err := db.QueryContext(ctx, `SELECT id, status, claimed_by FROM bounties`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var id, status, by string
		if err := rows.Scan(&id, &status, &by); err != nil {
			t.Fatal(err)
		}
		if status != "claimed" || by != won[id] {
			t.Fatalf("%s: database says %s by %q, child reported %q", id, status, by, won[id])
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
}

// Not a real test: the body of each child process in TestTwoProcesses.
func TestChildClaimer(t *testing.T) {
	if os.Getenv("NB_CLAIM_CHILD") != "1" {
		t.Skip("only runs as a child of TestTwoProcesses")
	}
	ctx := context.Background()
	db, err := Open(os.Getenv("NB_DB"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	agent := os.Getenv("NB_AGENT")
	n, _ := strconv.Atoi(os.Getenv("NB_COUNT"))
	startAt, _ := strconv.ParseInt(os.Getenv("NB_START"), 10, 64)

	if err := db.PingContext(ctx); err != nil {
		t.Fatal(err)
	}
	if time.Now().UnixNano() > startAt {
		t.Fatal("started too late to race")
	}
	for i := 0; i < n; i++ {
		time.Sleep(time.Until(time.Unix(0, startAt+int64(i)*int64(slot))))
		id := fmt.Sprintf("NB-%d", i)
		err := Claim(ctx, db, id, agent, lease, 0)
		switch {
		case err == nil:
			fmt.Println("WON " + id)
		case errors.Is(err, ErrAlreadyClaimed):
		default:
			t.Fatalf("%s: %v", id, err)
		}
	}
}

func race(ctx context.Context, clients []*sql.DB, id string, maxActive int) []error {
	var wg sync.WaitGroup
	start := make(chan struct{})
	errs := make([]error, len(clients))
	for i, db := range clients {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			errs[i] = Claim(ctx, db, id, fmt.Sprintf("agent-%d", i), lease, maxActive)
		}()
	}
	close(start)
	wg.Wait()
	return errs
}

func checkOneWinner(t *testing.T, round int, errs []error) {
	t.Helper()
	wins := 0
	for _, err := range errs {
		switch {
		case err == nil:
			wins++
		case errors.Is(err, ErrAlreadyClaimed):
		default:
			t.Fatalf("round %d: unexpected error: %v", round, err)
		}
	}
	if wins != 1 {
		t.Fatalf("round %d: %d winners, want exactly 1", round, wins)
	}
}
