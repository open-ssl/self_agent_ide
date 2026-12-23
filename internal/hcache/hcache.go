// Package hcache is the local hash cache of read/search/prepare results plus the batch and
// prepare tools built on it. Every entry has a key (sha256 of the request) and a stamp (sha256 of
// the state it was computed from: file content, the searched files' path+size+mtime, or the
// inputs+task+model of a local-model digest). A stored entry is served only when its stamp is
// equal to the current one, so a changed file never yields stale data. Full artifacts stay on
// disk; the agent gets compact text plus the short key.
package hcache

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// Store is a directory of entries (default ~/.self_ide/cache).
type Store struct{ Dir string }

// DefaultDir is ~/.self_ide/cache.
func DefaultDir() string {
	h, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(h, ".self_ide", "cache")
}

// Sum is the hex sha256 of the parts joined by NUL.
func Sum(parts ...string) string {
	h := sha256.New()
	for _, p := range parts {
		h.Write([]byte(p))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}

// Short is the key form shown to the agent.
func Short(key string) string {
	if len(key) > 10 {
		return key[:10]
	}
	return key
}

type entry struct {
	Stamp string `json:"stamp"`
	Body  string `json:"body"`
}

func (s Store) path(key string) string { return filepath.Join(s.Dir, key[:2], key+".json") }

// Get returns the body when an entry for key exists and was built from the same stamp.
func (s Store) Get(key, stamp string) (string, bool) {
	if s.Dir == "" || len(key) < 2 {
		return "", false
	}
	b, err := os.ReadFile(s.path(key))
	if err != nil {
		return "", false
	}
	var e entry
	if json.Unmarshal(b, &e) != nil || e.Stamp != stamp {
		return "", false
	}
	return e.Body, true
}

// Put stores body atomically (temp + rename). Failures are ignored: the cache is optional.
func (s Store) Put(key, stamp, body string) {
	if s.Dir == "" || len(key) < 2 {
		return
	}
	p := s.path(key)
	if os.MkdirAll(filepath.Dir(p), 0o755) != nil {
		return
	}
	b, _ := json.Marshal(entry{stamp, body})
	tmp, err := os.CreateTemp(filepath.Dir(p), ".tmp-*")
	if err != nil {
		return
	}
	_, werr := tmp.Write(b)
	cerr := tmp.Close()
	if werr != nil || cerr != nil || os.Rename(tmp.Name(), p) != nil {
		_ = os.Remove(tmp.Name())
	}
}

// Stats of one server process (one agent turn); printed as the footer of batch/prepare results.
type Stats struct {
	Hits        int    `json:"hits"`
	Misses      int    `json:"misses"`
	Invalidated int    `json:"invalidated"` // an entry existed but its stamp changed
	Repeats     int    `json:"repeats"`     // same key already given to the agent in this turn
	Calls       int    `json:"calls"`       // operations done in one tool call (calls saved = Calls-1)
	Local       string `json:"local,omitempty"`
	Fallback    bool   `json:"fallback,omitempty"`
	RawChars    int    `json:"rawChars,omitempty"`
	OutChars    int    `json:"outChars,omitempty"`
}

// Footer is the machine-readable last line of a result (parsed by the IDE for the context report).
func (st Stats) Footer() string {
	b, _ := json.Marshal(st)
	return "[hcache " + string(b) + "]"
}

// ParseFooter extracts Stats from a result text.
func ParseFooter(text string) (Stats, bool) {
	i := strings.LastIndex(text, "[hcache {")
	if i < 0 {
		return Stats{}, false
	}
	j := strings.Index(text[i:], "}]")
	if j < 0 {
		return Stats{}, false
	}
	var st Stats
	if json.Unmarshal([]byte(text[i+len("[hcache "):i+j+1]), &st) != nil {
		return Stats{}, false
	}
	return st, true
}

// Session: per-process memory of which keys were already shown to the agent.
type Session struct {
	mu   sync.Mutex
	seen map[string]string // key → stamp
}

// Shown reports whether key with this stamp was already returned in full this turn; it marks it.
func (s *Session) Shown(key, stamp string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.seen == nil {
		s.seen = map[string]string{}
	}
	was := s.seen[key] == stamp
	s.seen[key] = stamp
	return was
}
