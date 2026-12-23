package agent

import (
	"bufio"
	"encoding/json"
	"net"
	"slices"
	"testing"
	"time"
)

func askSock(t *testing.T, sock string, req ApprovalRequest) (net.Conn, <-chan ApprovalAnswer) {
	t.Helper()
	conn, err := net.Dial("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(req)
	_, _ = conn.Write(append(b, '\n'))
	out := make(chan ApprovalAnswer, 1)
	go func() {
		var a ApprovalAnswer
		if line, err := bufio.NewReader(conn).ReadBytes('\n'); err == nil {
			_ = json.Unmarshal(line, &a)
		}
		out <- a
	}()
	return conn, out
}

func waitPending(t *testing.T, m *Manager, c *Chat, n int) *Item {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		m.mu.Lock()
		var live []*Item
		for _, it := range c.Items {
			if it.Permission != nil && it.Permission.Live {
				live = append(live, it)
			}
		}
		m.mu.Unlock()
		if len(live) >= n {
			return live[n-1]
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("no live card #%d", n)
	return nil
}

// The hook waits until the user answers in the chat; "always" also extends the mode and lets the
// same rule through without asking again in this turn; "no" declines; a killed hook expires.
func TestLiveApproval(t *testing.T) {
	m := newTestManager(t, &fakeProvider{})
	c := m.NewChat("/tmp/approve")
	sock := m.approvalSock()
	if sock == "" {
		t.Fatal("no socket")
	}
	req := ApprovalRequest{ChatID: c.ID, ModeID: "safe", ModeLabel: "Safe", Tool: "Bash", Rule: "ssh", Command: "ssh host 'psql -c \"select 1\"'"}

	conn, ans := askSock(t, sock, req)
	defer conn.Close()
	card := waitPending(t, m, c, 1)
	select {
	case <-ans:
		t.Fatal("the hook must wait for the user")
	case <-time.After(100 * time.Millisecond):
	}
	if err := m.ResolvePermission(c.ID, card.ID, "always", nil); err != nil {
		t.Fatal(err)
	}
	if a := <-ans; !a.Allow || a.Choice != "always" {
		t.Fatalf("answer %+v", a)
	}
	if !slices.Contains(modeByID(m, "safe").BashAllowlist, "ssh") {
		t.Fatal("always: the rule goes into the mode")
	}

	conn2, ans2 := askSock(t, sock, req) // same rule, same turn: no new card
	defer conn2.Close()
	if a := <-ans2; !a.Allow {
		t.Fatalf("already allowed: %+v", a)
	}

	conn3, ans3 := askSock(t, sock, ApprovalRequest{ChatID: c.ID, ModeID: "safe", Rule: "docker exec", Command: "docker exec db psql"})
	defer conn3.Close()
	card3 := waitPending(t, m, c, 2)
	_ = m.ResolvePermission(c.ID, card3.ID, "no", nil)
	if a := <-ans3; a.Allow || a.Choice != "no" {
		t.Fatalf("declined: %+v", a)
	}

	conn4, _ := askSock(t, sock, ApprovalRequest{ChatID: c.ID, ModeID: "safe", Rule: "kubectl exec", Command: "kubectl exec x"})
	card4 := waitPending(t, m, c, 3)
	conn4.Close() // the turn was stopped
	deadline := time.Now().Add(2 * time.Second)
	for {
		m.mu.Lock()
		st := card4.Permission.Status
		m.mu.Unlock()
		if st == "expired" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("status %q", st)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if m.ResolvePermission(c.ID, card4.ID, "once", nil) == nil {
		t.Fatal("an expired card cannot be answered")
	}
}
