package imgctx

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"selfide/internal/store"
)

// The Read hook (`Self IDE --image-hook`, PreToolUse, matcher Read) runs inside the turn, before
// the CLI turns an image file into a base64 block:
//   - the same image (same content) already in the session transcript → the Read is blocked with
//     a short note, so no second 250–650k-char copy enters the context;
//   - an oversized image → the Read is redirected to a shrunk copy in ~/.self_ide/cache/images;
//   - anything else, or any error → the Read runs unchanged (the hook fails open).
// Per-session stats go to ~/.self_ide/cache/images/sessions/<session>.json for the IDE.

// EnvOptions: the JSON Options passed to the hook by the IDE.
const EnvOptions = "SELF_IDE_IMAGES"

// Stats: what image handling saved in one session.
type Stats struct {
	Shrunk      int `json:"shrunk"`
	SavedChars  int `json:"savedChars"` // base64 chars kept out by shrinking
	Duplicates  int `json:"duplicates"`
	DupChars    int `json:"dupChars"` // base64 chars of duplicates not loaded again
	Warnings    int `json:"warnings"` // oversized images that could not be shrunk
	Unsupported int `json:"unsupported,omitempty"`
}

// Add sums two stats.
func (s Stats) Add(o Stats) Stats {
	return Stats{s.Shrunk + o.Shrunk, s.SavedChars + o.SavedChars, s.Duplicates + o.Duplicates, s.DupChars + o.DupChars, s.Warnings + o.Warnings, s.Unsupported + o.Unsupported}
}

// Empty: nothing recorded.
func (s Stats) Empty() bool { return s == Stats{} }

// Entry: one image the hook served in a session (the registry).
type Entry struct {
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	MTime  int64  `json:"mtime"`
	Hash   string `json:"hash"`   // of the file
	Served string `json:"served"` // the file actually read (the shrunk copy or Path)
}

type sessionFile struct {
	Stats  Stats            `json:"stats"`
	Images map[string]Entry `json:"images"` // key: canonical path|size|mtime
}

// CacheDir holds shrunk copies and per-session registries.
func CacheDir() string { return filepath.Join(store.AppDir(), "cache", "images") }

func sessionPath(id string) string {
	return filepath.Join(CacheDir(), "sessions", filepath.Base(id)+".json")
}

// SessionStats reads the hook's stats for a CLI session.
func SessionStats(sessionID string) Stats {
	var f sessionFile
	if sessionID == "" || !store.ReadJSON(sessionPath(sessionID), &f) {
		return Stats{}
	}
	return f.Stats
}

// HookInput: the fields of the PreToolUse payload the hook needs.
type HookInput struct {
	SessionID      string `json:"session_id"`
	TranscriptPath string `json:"transcript_path"`
	ToolName       string `json:"tool_name"`
	ToolInput      struct {
		FilePath   string `json:"file_path"`
		Offset     any    `json:"offset"`
		Limit      any    `json:"limit"`
		Pages      any    `json:"pages"`
		Pattern    string `json:"pattern"`
		Path       string `json:"path"`
		OutputMode string `json:"output_mode"`
		HeadLimit  any    `json:"head_limit"`
		Glob       string `json:"glob"`
		Type       string `json:"type"`
	} `json:"tool_input"`
}

// HookDecision: what the hook tells the CLI.
type HookDecision struct {
	Block   string // non-empty: block the Read with this message (exit 2)
	Path    string // non-empty: read this file instead
	Context string // a note for the model
}

// Decide is the hook's logic (pure apart from the file system).
func Decide(in HookInput, o Options) HookDecision {
	o = o.Normalize()
	switch in.ToolName {
	case "Grep", "Glob":
		return decideSearch(in)
	case "Read":
	default:
		return HookDecision{}
	}
	if !IsImagePath(in.ToolInput.FilePath) {
		if d := decideText(in); d.Block != "" {
			return d
		}
		return decideRepeat(in, os.Getenv(EnvTurn))
	}
	// Images are read natively by the agent's own Read: no redirect to claude_ask, no blocking,
	// no substitution. (The shrink/dedupe path below runs only when the user switched it on.)
	if !o.Enabled || o.LightReads {
		return HookDecision{}
	}
	p := in.ToolInput.FilePath
	if abs, err := filepath.Abs(p); err == nil {
		p = abs
	}
	if real, err := filepath.EvalSymlinks(p); err == nil {
		p = real
	}
	st, err := os.Stat(p)
	if err != nil || st.IsDir() {
		return HookDecision{}
	}
	var sf sessionFile
	sp := ""
	if in.SessionID != "" {
		sp = sessionPath(in.SessionID)
		store.ReadJSON(sp, &sf)
	}
	if sf.Images == nil {
		sf.Images = map[string]Entry{}
	}
	key := fmt.Sprintf("%s|%d|%d", p, st.Size(), st.ModTime().UnixNano())
	e, known := sf.Images[key]
	if !known {
		data, err := os.ReadFile(p)
		if err != nil {
			return HookDecision{}
		}
		e = Entry{Path: p, Size: st.Size(), MTime: st.ModTime().UnixNano(), Hash: Hash(data), Served: p}
		if B64Len(len(data)) > o.MaxBase64Chars/4 || st.Size() > 256<<10 || OverSide(data, o.MaxSide) {
			r, err := Shrink(data, mime(p), o)
			switch {
			case err != nil:
				if B64Len(len(data)) > o.MaxBase64Chars {
					sf.Stats.Warnings++
				}
				if errors.Is(err, ErrUnsupported) {
					sf.Stats.Unsupported++
				}
			case r.Changed:
				cp := filepath.Join(CacheDir(), fmt.Sprintf("%s-%d-%d%s", e.Hash, o.MaxSide, o.Quality, ext(r.MediaType)))
				if _, err := os.Stat(cp); err != nil {
					_ = os.MkdirAll(CacheDir(), 0o755)
					if store.WriteAtomic(cp, r.Data) != nil {
						break
					}
				}
				e.Served = cp
				sf.Stats.Shrunk++
				sf.Stats.SavedChars += B64Len(len(data)) - B64Len(len(r.Data))
			}
		}
	}
	d := HookDecision{}
	served, err := os.ReadFile(e.Served)
	if err != nil {
		return HookDecision{}
	}
	if InTranscript(in.TranscriptPath, served) {
		sf.Stats.Duplicates++
		sf.Stats.DupChars += B64Len(len(served))
		d.Block = fmt.Sprintf("Image %s (sha %s) is already loaded in this session and has not changed since; look at the earlier Read result instead of reading it again.", in.ToolInput.FilePath, e.Hash)
	} else {
		if e.Served != p {
			d.Path = e.Served
			d.Context = fmt.Sprintf("Self IDE shrank %s to fit the context (copy: %s).", in.ToolInput.FilePath, e.Served)
		} else if B64Len(len(served)) > o.MaxBase64Chars {
			d.Context = fmt.Sprintf("Warning: %s is large (~%dk base64 chars) and could not be shrunk.", in.ToolInput.FilePath, B64Len(len(served))/1000)
		}
	}
	sf.Images[key] = e
	if sp != "" {
		_ = os.MkdirAll(filepath.Dir(sp), 0o755)
		_ = store.WriteJSON(sp, sf)
	}
	return d
}

// InTranscript: the image bytes are already in the transcript as base64 (a 256-char slice from
// the middle of the encoding identifies it).
func InTranscript(path string, img []byte) bool {
	if path == "" || len(img) < 300 {
		return false
	}
	t, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	// The transcript is append-only: what came before the last compaction is no longer in the
	// model's context, so only the part after the last compact boundary counts.
	for _, m := range [][]byte{[]byte(`"isCompactSummary":true`), []byte(`"subtype":"compact_boundary"`)} {
		if i := bytes.LastIndex(t, m); i >= 0 {
			if j := bytes.IndexByte(t[i:], '\n'); j >= 0 {
				t = t[i+j:]
			} else {
				t = nil
			}
		}
	}
	return bytes.Contains(t, []byte(Needle(base64.StdEncoding.EncodeToString(img))))
}

// Needle: a fixed, aligned slice of a base64 string used to find the same image elsewhere.
func Needle(b64 string) string {
	if len(b64) <= 256 {
		return b64
	}
	m := len(b64) / 2 / 4 * 4
	if m+256 > len(b64) {
		m = len(b64) - 256
	}
	return b64[m : m+256]
}

// OverSide: the image is wider or taller than max (false when undecodable).
func OverSide(data []byte, max int) bool {
	cfg, _, err := decodeConfig(data)
	return err == nil && (cfg.Width > max || cfg.Height > max)
}

func mime(p string) string {
	switch strings.ToLower(filepath.Ext(p)) {
	case ".png":
		return "image/png"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	}
	return "image/jpeg"
}

func ext(mediaType string) string {
	if mediaType == "image/png" {
		return ".png"
	}
	return ".jpg"
}

// RunHook is `Self IDE --image-hook`. It never blocks a Read because of its own failure.
func RunHook() int {
	raw, err := io.ReadAll(os.Stdin)
	if err != nil {
		return 0
	}
	var in HookInput
	if json.Unmarshal(raw, &in) != nil {
		return 0
	}
	o := Defaults()
	if v := os.Getenv(EnvOptions); v != "" {
		_ = json.Unmarshal([]byte(v), &o)
	}
	d := Decide(in, o)
	if d.Block != "" {
		fmt.Fprint(os.Stderr, d.Block)
		return 2
	}
	if d.Path == "" && d.Context == "" {
		return 0
	}
	out := map[string]any{"hookEventName": "PreToolUse"}
	if d.Path != "" {
		out["permissionDecision"] = "allow"
		out["updatedInput"] = map[string]any{"file_path": d.Path}
	}
	if d.Context != "" {
		out["additionalContext"] = d.Context
	}
	b, _ := json.Marshal(map[string]any{"hookSpecificOutput": out})
	fmt.Print(string(b))
	return 0
}
