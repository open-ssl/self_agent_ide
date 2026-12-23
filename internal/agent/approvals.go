package agent

import (
	"bufio"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"

	"selfide/internal/store"
)

// Live approvals: the Safe hook (a child of the claude process) asks the IDE over a unix socket
// when it would block a command an allowlist entry could allow. The chat shows the permission
// card at once and the hook, hence the whole agent, waits for the answer:
//   - "Yes, always": the rule goes into the mode and the command runs now;
//   - "Yes, only this time": the command runs now;
//   - "No" / "No, don't ask again": the agent is told the user declined.
// If the turn is stopped while waiting, the card expires.

// Env names passed to the claude process (and so to its hooks).
const (
	EnvApproveSock = "SELF_IDE_APPROVE"
	EnvChatID      = "SELF_IDE_CHAT"
	EnvModeID      = "SELF_IDE_MODE"
	EnvModeLabel   = "SELF_IDE_MODE_LABEL"
)

// ApprovalRequest: what the hook asks.
type ApprovalRequest struct {
	ChatID    string `json:"chatId"`
	ModeID    string `json:"modeId"`
	ModeLabel string `json:"modeLabel"`
	Tool      string `json:"tool"`
	Rule      string `json:"rule"`    // allowlist entry that would allow it
	Command   string `json:"command"` // the full command
	Reason    string `json:"reason"`
}

// ApprovalAnswer: the user's decision.
type ApprovalAnswer struct {
	Allow  bool   `json:"allow"`
	Choice string `json:"choice"`
}

// approvalSock starts the approval server once; "" when it cannot run (approvals then fall back
// to the end-of-turn offer).
func (m *Manager) approvalSock() string {
	m.approveOnce.Do(func() {
		dir := filepath.Join(store.AppDir(), "run")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return
		}
		p := filepath.Join(dir, fmt.Sprintf("approve-%d.sock", os.Getpid()))
		if len(p) > 100 { // unix socket paths are limited to 104 bytes on macOS
			p = filepath.Join(os.TempDir(), fmt.Sprintf("sa-%d-%d-%d.sock", os.Getuid(), os.Getpid(), time.Now().UnixNano()%1_000_000))
		}
		_ = os.Remove(p)
		ln, err := net.Listen("unix", p)
		if err != nil {
			log.Printf("[approvals] %v", err)
			return
		}
		_ = os.Chmod(p, 0o600)
		m.approvePath = p
		go func() {
			for {
				conn, err := ln.Accept()
				if err != nil {
					return
				}
				go m.serveApproval(conn)
			}
		}()
	})
	return m.approvePath
}

func (m *Manager) serveApproval(conn net.Conn) {
	defer conn.Close()
	r := bufio.NewReader(conn)
	line, err := r.ReadBytes('\n')
	if err != nil {
		return
	}
	var req ApprovalRequest
	if json.Unmarshal(line, &req) != nil {
		return
	}
	ans := m.askApproval(req, conn, r)
	b, _ := json.Marshal(ans)
	_, _ = conn.Write(append(b, '\n'))
}

// askApproval shows the card and waits for the user, or for the hook to go away (turn stopped).
func (m *Manager) askApproval(req ApprovalRequest, conn net.Conn, r *bufio.Reader) ApprovalAnswer {
	m.mu.Lock()
	c := m.load(req.ChatID)
	if c == nil {
		m.mu.Unlock()
		return ApprovalAnswer{Choice: "no"}
	}
	// Already allowed "always" earlier in this turn (the process still has the old allowlist).
	if m.liveAllowed[req.ChatID+"\x00"+req.ModeID][req.Rule] {
		m.mu.Unlock()
		return ApprovalAnswer{Allow: true, Choice: "always"}
	}
	it := &Item{Kind: "permission", ID: newID(), Ts: now(), Text: "Waiting for your answer: " + req.Rule,
		Permission: &PermissionAsk{ModeID: req.ModeID, ModeLabel: req.ModeLabel, Status: "pending", Live: true,
			Rules: []PermissionRule{{Kind: "bash", Rule: req.Rule, Command: clip(req.Command, 400), Reason: clip(req.Reason, 300), Full: req.Command}}}}
	ch := make(chan string, 1)
	if m.waiters == nil {
		m.waiters = map[string]chan string{}
	}
	m.waiters[it.ID] = ch
	m.push(c, it)
	m.mu.Unlock()

	gone := make(chan struct{})
	go func() { _, _ = r.ReadByte(); close(gone) }() // EOF: the hook was killed (turn stopped)

	var choice string
	select {
	case choice = <-ch:
	case <-gone:
		choice = "expired"
	}
	m.mu.Lock()
	delete(m.waiters, it.ID)
	if choice == "expired" {
		p := *it.Permission
		p.Status = "expired"
		it.Permission = &p
		m.emit(Event{"type": "itemUpdate", "chatId": c.ID, "id": it.ID, "patch": map[string]any{"permission": it.Permission}})
		m.persist(c, true)
	}
	if choice == "always" || choice == "global" {
		k := req.ChatID + "\x00" + req.ModeID
		if m.liveAllowed == nil {
			m.liveAllowed = map[string]map[string]bool{}
		}
		if m.liveAllowed[k] == nil {
			m.liveAllowed[k] = map[string]bool{}
		}
		m.liveAllowed[k][req.Rule] = true
	}
	m.mu.Unlock()
	return ApprovalAnswer{Allow: choice == "always" || choice == "global" || choice == "once", Choice: choice}
}

// liveWaiter: the channel of a card a hook is waiting on. Caller holds m.mu.
func (m *Manager) liveWaiter(itemID string) chan string { return m.waiters[itemID] }

// approvalEnv: the env a turn's claude process needs to ask for approvals.
func (m *Manager) approvalEnv(chatID, modeID, modeLabel string) map[string]string {
	p := m.approvalSock()
	if p == "" || strings.TrimSpace(chatID) == "" {
		return nil
	}
	return map[string]string{EnvApproveSock: p, EnvChatID: chatID, EnvModeID: modeID, EnvModeLabel: modeLabel}
}
