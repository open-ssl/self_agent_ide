// Package small: short requests (titles, completions) via
// Apple Intelligence on-device when enabled/supported, else the provider's light model.
package small

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"selfide/internal/toolout"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"

	"selfide/internal/claude"
)

// AppleSupported: macOS 26 = Darwin 25 (Foundation Models).
func AppleSupported() bool {
	rel, err := syscall.Sysctl("kern.osrelease")
	if err != nil {
		return false
	}
	major, _ := strconv.Atoi(strings.Split(rel, ".")[0])
	return major >= 25
}

func helperPath() string {
	exe, _ := os.Executable()
	cands := []string{filepath.Join(filepath.Dir(exe), "..", "Resources", "ai-helper")}
	if wd, err := os.Getwd(); err == nil {
		cands = append(cands, filepath.Join(wd, "native", "ai-helper", ".build", "release", "ai-helper"))
	}
	for _, c := range cands {
		if _, err := os.Stat(c); err == nil {
			return c
		}
	}
	return ""
}

func AskApple(ctx context.Context, prompt string) (string, error) {
	bin := helperPath()
	if bin == "" {
		return "", errors.New("ai-helper is not built (make ai-helper)")
	}
	r := claude.Exec(ctx, 20*time.Second, prompt, bin)
	if r.Code != 0 {
		if msg := strings.TrimSpace(r.Stderr); msg != "" {
			return "", errors.New(msg)
		}
		return "", errors.New("ai-helper failed")
	}
	return strings.TrimSpace(r.Stdout), nil
}

type Config struct {
	Apple bool
	Model string
	// Ollama: local server tried first when PreferOllama is on and the model is pulled.
	Ollama       Ollama
	PreferOllama bool
	// CloudFree: the configured light model has a free tier, so background helpers may use it.
	CloudFree bool
}

// AskOptions of one request.
type AskOptions struct {
	// Timeout of the cloud (light model) call.
	Timeout time.Duration
	// LocalTimeout of the Ollama call (cold start included); 0 = 6s.
	LocalTimeout time.Duration
	// JSON: structured answer (Ollama format "json").
	JSON bool
	// Chain: which backends may answer. "" = auto (Ollama → Apple → Claude); "ollama", "apple" or
	// "claude" = only that one (no fallback to the others).
	Chain string
	// LocalOnly: with Chain "", stop after Ollama and Apple Intelligence (no cloud call). For
	// background helpers that have a free fallback (router heuristics, the first-message title).
	LocalOnly bool
}

// AskWith tries Ollama → Apple Intelligence → the light model; source names the one that answered
// ("ollama:qwen2.5:1.5b", "apple", "claude:haiku").
func (m *Model) AskWith(prompt string, o AskOptions) (text, source string, err error) {
	c := m.cfg()
	if (o.Chain == "" && c.PreferOllama || o.Chain == "ollama") && c.Ollama.Ready() {
		lt := o.LocalTimeout
		if lt == 0 {
			lt = 6 * time.Second
		}
		if s, err := c.Ollama.Chat(context.Background(), prompt, o.JSON, lt); err == nil {
			return s, c.Ollama.Source(), nil
		} else if o.Chain == "ollama" {
			return "", "", err
		}
	} else if o.Chain == "ollama" {
		return "", "", errors.New("ollama unavailable")
	}
	if (o.Chain == "" && c.Apple || o.Chain == "apple") && AppleSupported() {
		ctx, cancel := context.WithTimeout(context.Background(), o.Timeout)
		s, err := AskApple(ctx, prompt)
		cancel()
		if err == nil {
			return s, "apple", nil
		} else if o.Chain == "apple" {
			return "", "", err
		}
	} else if o.Chain == "apple" {
		return "", "", errors.New("apple intelligence unavailable")
	}
	if o.Chain == "ollama" || o.Chain == "apple" || o.Chain == "" && o.LocalOnly && !c.CloudFree {
		return "", "", errors.New("no local model answered")
	}
	if m.cloud == nil {
		return "", "", errors.New("no light model available")
	}
	// A model removed from Claude/OpenCode: do not run, send the user to Settings to pick another.
	if m.Validate != nil {
		if err := m.Validate(c.Model); err != nil {
			if m.OnProblem != nil {
				m.OnProblem(err.Error())
			}
			return "", "", err
		}
	}
	s, err := m.cloud(prompt, c.Model, o.Timeout)
	return s, "claude:" + c.Model, err
}

// Status of the local backends for the settings UI.
type Status struct {
	OllamaModel string `json:"ollamaModel"`
	OllamaReady bool   `json:"ollamaReady"`
	AppleOn     bool   `json:"appleOn"`
	AppleReady  bool   `json:"appleReady"`
	CloudModel  string `json:"cloudModel"`
}

// Status reports whether Ollama and Apple Intelligence can answer now (no request is sent to them).
func (m *Model) Status() Status {
	c := m.cfg()
	// Ollama disabled = not reported and not probed (re-checked on every call).
	om, ready := "", false
	if c.PreferOllama {
		om, ready = c.Ollama.model(), c.Ollama.Ready()
	}
	return Status{
		OllamaModel: om,
		OllamaReady: ready,
		AppleOn:     c.Apple,
		AppleReady:  c.Apple && AppleSupported(),
		CloudModel:  c.Model,
	}
}

type Model struct {
	// cloud: the light model call (claude.Adapter.Ask); replaceable in tests.
	cloud func(prompt, model string, timeout time.Duration) (string, error)
	cfg   func() Config
	// Validate checks the configured light model still exists; OnProblem tells the user.
	Validate  func(model string) error
	OnProblem func(msg string)
}

// SetCloud replaces the light-model call (e.g. to route OpenCode models).
func (m *Model) SetCloud(f func(prompt, model string, timeout time.Duration) (string, error)) { m.cloud = f }

func New(p *claude.Adapter, cfg func() Config) *Model {
	m := &Model{cfg: cfg}
	if p != nil {
		m.cloud = p.Ask
	}
	return m
}

func (m *Model) Ask(prompt string) (string, error) {
	s, _, err := m.AskWith(prompt, AskOptions{Timeout: 60 * time.Second})
	return s, err
}

// AskRouter: the router's structured classification, local only (the router falls back to its
// heuristics, which cost nothing); routingBackend "claude" asks the cloud explicitly.
func (m *Model) AskRouter(prompt string, timeout time.Duration) (string, string, error) {
	return m.AskRouterChain(prompt, timeout, "")
}

// AskRouterChain: AskRouter limited to one backend ("" = auto, see AskOptions.Chain).
func (m *Model) AskRouterChain(prompt string, timeout time.Duration, chain string) (string, string, error) {
	return m.AskWith(prompt, AskOptions{Timeout: timeout, LocalTimeout: 2 * time.Second, JSON: true, Chain: chain, LocalOnly: true})
}

var quoteRe = regexp.MustCompile(`^["'«]|["'»]$`)

// Title returns "" on any failure.
func (m *Model) Title(context string) string {
	t, _, _ := m.TitleWith(context)
	return t
}

// TitleWith also returns who answered and the characters processed (prompt + answer).
func (m *Model) TitleWith(context string) (title, source string, chars int) {
	r := []rune(context)
	if len(r) > 900 {
		context = string(r[:900])
	}
	prompt := TitlePrompt(context)
	// Local models first; without one the light cloud model names the chat, so the title is the essence, not the first question.
	t, source, err := m.AskWith(prompt, AskOptions{Timeout: 60 * time.Second})
	if err != nil {
		return "", "", 0
	}
	chars = len([]rune(prompt)) + len([]rune(t))
	t = quoteRe.ReplaceAllString(strings.Split(t, "\n")[0], "")
	if rr := []rune(t); len(rr) > 80 {
		t = string(rr[:80])
	}
	return t, source, chars
}

// lang: the user's language, decided locally (Cyrillic → Russian) so the model need not guess.
func lang(s string) string {
	for _, r := range s {
		if unicode.Is(unicode.Cyrillic, r) {
			return "Russian"
		}
	}
	return "English"
}

// TitlePrompt asks for the essence of a chat as a short noun phrase, not a paraphrase of the request.
func TitlePrompt(context string) string {
	return "Name this chat by its essence: a noun phrase of 3-6 words (never more than 6), like a document title. " +
		"Write it in the SAME language the user wrote in: English request → English title, Russian request → Russian title. " +
		"Capture the topic or goal, not the wording or the symptom: no imperative verbs (show, make, покажи, сделай), " +
		"no quotes, no trailing period, no emoji.\n" +
		"Examples:\n" +
		"- \"покажи сколько памяти едят редактор и терминал\" → Потребление ресурсов редактора и терминала\n" +
		"- \"в этом месте не давай добавлять новый проект\" → Запрет добавления проектов в списке\n" +
		"- \"стрелками не могу дойти до папки в дереве\" → Клавиатурная навигация в дереве файлов\n" +
		"- \"the login button crashes on safari, fix it\" → Safari login button crash\n" +
		"- \"add a dark mode toggle to settings\" → Dark mode setting\n\n" +
		"Chat:\n" + context + "\n\nReply with the title only, in " + lang(context) + "."
}

// Ladder: the rungs for processing tool output, local only: Ollama (when preferred), then Apple
// Intelligence (when enabled and supported). Never a cloud model: when no local rung answers in
// time the caller falls back to deterministic clipping.
func (m *Model) Ladder(jsonOut bool) []toolout.Stage {
	c := m.cfg()
	return LocalLadder(c.Ollama, c.PreferOllama, c.Apple && AppleSupported(), jsonOut)
}

// LocalLadder builds the local rungs (shared with the MCP server's smart_bash).
func LocalLadder(o Ollama, preferOllama, apple, jsonOut bool) []toolout.Stage {
	var st []toolout.Stage
	if preferOllama {
		st = append(st, OllamaStage(o, jsonOut))
	}
	if apple {
		st = append(st, AppleStage())
	}
	return st
}

// LocalTimeout: a local rung that does not answer by then is skipped.
const LocalTimeout = 8 * time.Second

// AppleStage: Apple Intelligence on-device (ai-helper).
var AppleStage = func() toolout.Stage {
	return toolout.Stage{Level: "apple", Timeout: LocalTimeout, Ask: func(ctx context.Context, p string) (string, error) {
		return AskApple(ctx, p)
	}}
}

// OllamaStage: the local rung (short timeout: a cold or busy server falls through).
func OllamaStage(o Ollama, jsonOut bool) toolout.Stage {
	return toolout.Stage{Level: "ollama", Timeout: LocalTimeout, Ask: func(ctx context.Context, p string) (string, error) {
		if !o.Ready() {
			return "", errors.New("ollama unavailable")
		}
		return o.Chat(ctx, p, jsonOut, LocalTimeout)
	}}
}
