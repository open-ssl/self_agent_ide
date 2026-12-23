package agent

import (
	"context"
	"log"
	"math"
	"os"
	"sync"
	"time"

	"selfide/internal/claude"
	"selfide/internal/imgctx"
	"selfide/internal/store"
	"selfide/internal/toolout"
)

// After each turn the IDE runs the Tool Output Processor over the CLI session transcript: bulky
// Bash/Grep/Read/Glob/WebFetch results are replaced by prefiltered or summarized versions (the
// ladder Ollama → light → mid; the heavy model never processes output), so the next --resume
// does not re-read raw output. Read results of the last turn stay exact (the agent may be about
// to edit that code). The next turn waits for the job briefly, then cancels it.

var (
	// postTurnBudget: the most one pass may take; postTurnWait: how long a new turn waits for it.
	postTurnBudget = 40 * time.Second
	postTurnWait   = 15 * time.Second
)

type postJob struct {
	done      chan struct{}
	cancel    context.CancelFunc
	mu        sync.Mutex // held while the transcript is written
	cancelled bool
}

// ToolOutUse: results processed at one level of the ladder in this chat.
type ToolOutUse struct {
	Results  int `json:"results"`
	RawChars int `json:"rawChars"`
	OutChars int `json:"outChars"`
}

// toolStages: the ladder for this chat's mode (nil = deterministic only).
func (m *Manager) toolStages(md claude.Mode) []toolout.Stage {
	if m.small == nil {
		return nil
	}
	return m.small.Ladder(false)
}

// startPostTurn processes the finished turn's tool results in the background. Caller holds m.mu.
func (m *Manager) startPostTurn(c *Chat, md claude.Mode) {
	sid := sessionIDOf(c)
	if sid == "" {
		return
	}
	if m.post == nil {
		m.post = map[string]*postJob{}
	}
	if old := m.post[c.ID]; old != nil {
		old.cancel()
	}
	ctx, cancel := context.WithTimeout(context.Background(), postTurnBudget)
	j := &postJob{done: make(chan struct{}), cancel: cancel}
	m.post[c.ID] = j
	root, stages := c.ProjectRoot, m.toolStages(md)
	imgOpts := m.imageOptions()
	go func() {
		defer close(j.done)
		defer cancel()
		path := m.sessionFile(root, sid)
		if path == "" {
			return
		}
		info, err := os.Stat(path)
		if err != nil {
			return
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return
		}
		objs, ist := ProcessObjects(data, imgOpts)
		out, res := ProcessTranscript(ctx, objs, stages)
		// Older turns are never folded here: the cache is warm right after a turn, and changing an
		// early message re-writes everything after it (hundreds of k tokens to save a few k per
		// request). Folding happens when the session is cold anyway (foldCold, next turn).
		fst := FoldStats{}
		hook := imgctx.SessionStats(sid)
		if len(res) == 0 && ist.Shrunk+ist.Duplicates == 0 && fst.Calls == 0 {
			if !ist.Empty() || !hook.Empty() {
				m.mu.Lock()
				m.recordImages(c, ist, hook)
				m.mu.Unlock()
			}
			return
		}
		j.mu.Lock()
		defer j.mu.Unlock()
		if j.cancelled {
			return // a new turn already started: its CLI owns the file now
		}
		// Rollback = not writing: the original stays when the rewrite would break the
		// tool_use/tool_result pairs or the file changed meanwhile.
		if err := CheckIntegrity(data, out); err != nil {
			log.Printf("[postturn] chat %s: rewrite dropped: %v", c.ID, err)
			return
		}
		if now, err := os.Stat(path); err != nil || now.Size() != info.Size() || !now.ModTime().Equal(info.ModTime()) {
			return
		}
		if err := store.WriteAtomic(path, out); err != nil {
			return
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		m.recordFold(c, fst)
		m.recordImages(c, ist, hook)
		m.recordToolOut(c, res, true)
	}()
}

// waitPostTurn: called before a new turn's process starts; waits for the job briefly and makes
// sure it never writes the transcript afterwards.
func (m *Manager) waitPostTurn(chatID string) {
	m.mu.Lock()
	j := m.post[chatID]
	delete(m.post, chatID)
	m.mu.Unlock()
	if j == nil {
		return
	}
	select {
	case <-j.done:
	case <-time.After(postTurnWait):
	}
	j.cancel()
	j.mu.Lock()
	j.cancelled = true
	j.mu.Unlock()
}

// ProcessTranscript runs the processor over the transcript's bulky tool results.
func ProcessTranscript(ctx context.Context, data []byte, stages []toolout.Stage) ([]byte, []toolout.Result) {
	var res []toolout.Result
	out := rewriteToolResults(data, 1, func(tool, text string, isErr, old bool) (string, bool) {
		if !toolout.Processable(tool) || (tool == "Read" && !old) || len(text) <= toolout.ShortLimit {
			return "", false
		}
		r := toolout.Process(ctx, tool, text, isErr, stages)
		if r.Level == toolout.LevelNone || r.Saved() == 0 {
			return "", false
		}
		res = append(res, r)
		return r.Text, true
	})
	return out, res
}

// recordToolOut adds processed results to the chat's stats; inContext: the raw output was in the
// context (a rewritten transcript), so the estimate shrinks too. Caller holds m.mu.
func (m *Manager) recordToolOut(c *Chat, res []toolout.Result, inContext bool) {
	if len(res) == 0 {
		return
	}
	if c.ToolOutput == nil {
		c.ToolOutput = map[string]*ToolOutUse{}
	}
	saved := 0
	for _, r := range res {
		u := c.ToolOutput[r.Level]
		if u == nil {
			u = &ToolOutUse{}
			c.ToolOutput[r.Level] = u
		}
		u.Results++
		u.RawChars += r.RawChars
		u.OutChars += r.OutChars
		saved += r.Saved()
	}
	tok := estTokens(saved)
	if inContext && c.Context != nil {
		c.Context.UsedTokens = math.Max(0, c.Context.UsedTokens-tok)
		if b := c.Context.Breakdown; b != nil {
			b.LastCtx = math.Max(0, b.LastCtx-tok)
			b.Categories[CatToolResults] = math.Max(0, b.Categories[CatToolResults]-tok)
		}
		m.emit(Event{"type": "context", "chatId": c.ID, "context": c.Context.snapshot()})
	}
	m.emit(Event{"type": "toolOutput", "chatId": c.ID, "toolOutput": c.ToolOutput})
	m.persist(c, false)
}

// ImageUse: images shrunk and duplicates prevented in this chat. Hook: inside turns (the Read
// hook, cumulative per CLI session); Transcript: the post-turn pass (summed over turns).
type ImageUse struct {
	Hook       imgctx.Stats `json:"hook"`
	Transcript imgctx.Stats `json:"transcript"`
}

// recordImages updates the chat's image stats. The context estimate is not adjusted: the API
// bills images by pixels, not by base64 length (the next turn's usage shows the real effect).
// Caller holds m.mu.
func (m *Manager) recordImages(c *Chat, tr, hook imgctx.Stats) {
	if c.Images == nil {
		c.Images = &ImageUse{}
	}
	c.Images.Hook = hook
	c.Images.Transcript = c.Images.Transcript.Add(tr)
	log.Printf("[images] chat %s: transcript shrunk=%d saved=%d dup=%d dupChars=%d warn=%d; hook shrunk=%d saved=%d dup=%d",
		c.ID, tr.Shrunk, tr.SavedChars, tr.Duplicates, tr.DupChars, tr.Warnings, hook.Shrunk, hook.SavedChars, hook.Duplicates)
	m.emit(Event{"type": "images", "chatId": c.ID, "images": c.Images})
	m.persist(c, false)
}

func (m *Manager) imageOptions() imgctx.Options {
	if m.settings == nil {
		return imgctx.Defaults()
	}
	return m.settings.Images()
}

// recordFold adds folded tool-call arguments to the chat's stats; they leave the context, so the
// estimate shrinks. Caller holds m.mu.
func (m *Manager) recordFold(c *Chat, st FoldStats) {
	if st.Calls == 0 {
		return
	}
	c.Folded.Calls += st.Calls
	c.Folded.Chars += st.Chars
	if c.Context != nil {
		tok := estTokens(st.Chars)
		c.Context.UsedTokens = math.Max(0, c.Context.UsedTokens-tok)
		if b := c.Context.Breakdown; b != nil {
			b.LastCtx = math.Max(0, b.LastCtx-tok)
		}
		m.emit(Event{"type": "context", "chatId": c.ID, "context": c.Context.snapshot()})
	}
	m.emitSessionStats(c)
	m.persist(c, false)
}

func (m *Manager) emitSessionStats(c *Chat) {
	m.emit(Event{"type": "sessionStats", "chatId": c.ID, "sessionToolCalls": c.SessionToolCalls, "folded": c.Folded})
}

// foldCold folds spent tool-call arguments of older turns when the session's cache has expired:
// the next request re-writes the whole prefix anyway, so the smaller history costs nothing extra.
// Caller holds m.mu (a quick file pass).
func (m *Manager) foldCold(c *Chat, root, sid string) {
	path := m.sessionFile(root, sid)
	if path == "" {
		return
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return
	}
	out, fst := FoldInputs(data, foldKeepTurns)
	if fst.Calls == 0 || CheckIntegrity(data, out) != nil {
		return
	}
	if store.WriteAtomic(path, out) == nil {
		m.recordFold(c, fst)
	}
}

// leadImageOptions: the image hook limits; a lead that reads through the light model (LightReads)
// does not Read images itself, the hook sends it to claude_ask.
func (m *Manager) leadImageOptions(md claude.Mode) imgctx.Options {
	o := m.imageOptions()
	o.LightReads = o.Enabled && LightReads(md)
	return o
}
