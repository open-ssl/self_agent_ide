package agent

import (
	"fmt"

	"selfide/internal/settings"
)

// Session budget: a long thread makes every step re-read all of it. Past the configured number
// of tool calls (settings.handoverAtToolCalls) or context size (settings.newChatAtK) the chat
// gets one warning suggesting a handover to a fresh thread; the composer asks again before the
// next message (the UI side).

const (
	defaultHandoverToolCalls = 120
	defaultNewChatAtK        = 150
	// planChatAtK: a chat following a plan stays in one thread up to this context (the cache is
	// read at 0.1x; a handover would re-write it and lose the plan's working context).
	// Tool-call counts are not limited there. TS: PLAN_CHAT_AT_K.
	planChatAtK = 800
)

// chatBudget: the thresholds for this chat (plan chats get planChatAtK and no tool-call limit).
func chatBudget(c *Chat, b Budget) Budget {
	if c != nil && c.Plan != nil {
		return Budget{ToolCalls: 0, ContextK: max(b.ContextK, planChatAtK)}
	}
	return b
}

// Budget: the thresholds in effect (0 = off).
type Budget struct {
	ToolCalls int `json:"toolCalls"`
	ContextK  int `json:"contextK"`
}

func budgetFrom(g map[string]any) Budget {
	b := Budget{ToolCalls: defaultHandoverToolCalls, ContextK: defaultNewChatAtK}
	if v, ok := settings.Dig(g, "handoverAtToolCalls").(float64); ok {
		b.ToolCalls = int(v)
	}
	if v, ok := settings.Dig(g, "newChatAtK").(float64); ok {
		b.ContextK = int(v)
	}
	return b
}

// overBudget: the reason the thread should be handed over ("" = within budget).
func overBudget(c *Chat, b Budget) string {
	if b.ToolCalls > 0 && c.SessionToolCalls >= b.ToolCalls {
		return fmt.Sprintf("%d tool calls (limit %d)", c.SessionToolCalls, b.ToolCalls)
	}
	if c.Context != nil && b.ContextK > 0 && c.Context.UsedTokens >= float64(b.ContextK*1000) {
		return fmt.Sprintf("~%.0fk tokens of context (limit %dk)", c.Context.UsedTokens/1000, b.ContextK)
	}
	return ""
}

// checkBudget warns once per thread when it goes over budget. Caller holds m.mu.
func (m *Manager) checkBudget(c *Chat) {
	if c.ToolCallsWarned || m.settings == nil {
		return
	}
	why := overBudget(c, chatBudget(c, budgetFrom(m.settings.Get())))
	if why == "" {
		return
	}
	c.ToolCallsWarned = true
	m.sysItem(c, "warning", "This thread is long: "+why+". Every step re-reads it; consider Handover to continue in a fresh thread with a short summary (goal, changed files, decisions, open steps).")
}
