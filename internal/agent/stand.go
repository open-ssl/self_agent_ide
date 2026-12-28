package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"selfide/internal/shell"
)

// A project's stand: where the developed UI is tested through the GUI (<project>/.self_ide/stand.json).
// Nothing about a project is built into the IDE: the file says where the stand is, how to log in
// (names of the workspace's Keychain secrets, never the values) and, optionally, how to put the
// work there.
//
//	{
//	  "url": "https://dev.example.com",
//	  "accounts": [{"role": "admin", "login_secret": "APP_DEV_LOGIN", "password_secret": "APP_DEV_PASSWORD"}],
//	  "deploy": "make deploy-dev",            // optional: run in the project root before the test
//	  "start": "pnpm dev", "start_url": "http://localhost:5173",   // optional: a local server instead of deploy
//	  "ui_paths": ["web/", "templates/"],     // optional: extra path parts that count as frontend
//	  "view": "background",                   // background (default) | live
//	  "notes": "Admin sees /app; test data must be prefixed [auto-test]."
//	}
type Stand struct {
	URL      string         `json:"url"`
	Accounts []StandAccount `json:"accounts,omitempty"`
	// LoginSecret / PasswordSecret: the single-account shorthand.
	LoginSecret    string   `json:"login_secret,omitempty"`
	PasswordSecret string   `json:"password_secret,omitempty"`
	Deploy         string   `json:"deploy,omitempty"`
	Start          string   `json:"start,omitempty"`
	StartURL       string   `json:"start_url,omitempty"`
	UIPaths        []string `json:"ui_paths,omitempty"`
	View           string   `json:"view,omitempty"`
	Notes          string   `json:"notes,omitempty"`
}

type StandAccount struct {
	Role           string `json:"role,omitempty"`
	LoginSecret    string `json:"login_secret"`
	PasswordSecret string `json:"password_secret"`
}

func standPath(root string) string { return filepath.Join(root, ".self_ide", "stand.json") }

// loadStand: the project's stand; (nil, nil) when the project has none.
func loadStand(root string) (*Stand, error) {
	b, err := os.ReadFile(standPath(root))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var s Stand
	if err := json.Unmarshal(b, &s); err != nil {
		return nil, fmt.Errorf("%s: %w", standPath(root), err)
	}
	if s.LoginSecret != "" || s.PasswordSecret != "" {
		s.Accounts = append([]StandAccount{{Role: "default", LoginSecret: s.LoginSecret, PasswordSecret: s.PasswordSecret}}, s.Accounts...)
	}
	if s.target() == "" {
		return nil, fmt.Errorf("%s: \"url\" is required", standPath(root))
	}
	return &s, nil
}

// target: the URL the GUI test opens: the local server when the stand starts one, else the stand.
func (s *Stand) target() string {
	if s.Deploy == "" && s.Start != "" && s.StartURL != "" {
		return s.StartURL
	}
	return s.URL
}

// background: the GUI test runs in the headless browser unless the stand asks for the live screen.
func (s *Stand) background() bool { return s.View != "live" }

// secretEnv: the accounts' secrets from the workspace env, the only ones the test process gets.
func (s *Stand) secretEnv(env map[string]string) map[string]string {
	out := map[string]string{}
	for _, a := range s.Accounts {
		for _, k := range []string{a.LoginSecret, a.PasswordSecret} {
			if k == "" {
				continue
			}
			if v, ok := env[k]; ok && v != "" {
				out[k] = v
			} else if v := os.Getenv(k); v != "" {
				// not in the workspace Keychain: the IDE process environment holds it
				out[k] = v
			}
		}
	}
	return out
}

// describe: the <stand> block of the GUI tester's input (names only, never secret values).
func (s *Stand) describe() string {
	var b strings.Builder
	fmt.Fprintf(&b, "url: %s\n", s.target())
	for _, a := range s.Accounts {
		role := a.Role
		if role == "" {
			role = "account"
		}
		fmt.Fprintf(&b, "account %s: login in $%s, password in $%s\n", role, a.LoginSecret, a.PasswordSecret)
	}
	if s.Notes != "" {
		fmt.Fprintf(&b, "notes: %s\n", s.Notes)
	}
	return strings.TrimSpace(b.String())
}

var (
	uiExt = map[string]bool{".tsx": true, ".jsx": true, ".vue": true, ".svelte": true, ".astro": true, ".html": true, ".htm": true,
		".css": true, ".scss": true, ".sass": true, ".less": true, ".erb": true, ".hbs": true, ".ejs": true, ".twig": true, ".j2": true, ".jinja": true, ".xaml": true}
	// scriptExt files count only inside a UI directory (a .ts file may be a server).
	scriptExt = map[string]bool{".ts": true, ".js": true, ".mjs": true, ".py": true, ".php": true, ".rb": true, ".go": true}
	uiDirs    = []string{"/components/", "/pages/", "/views/", "/templates/", "/static/", "/public/", "/frontend/", "/web/", "/ui/", "/client/", "/app/routes/", "/src/renderer/"}
)

// touchesFrontend: some changed path is UI code (by extension or UI directory, or a stand "ui_paths" part).
func touchesFrontend(paths []string, extra []string) bool {
	for _, p := range paths {
		q := "/" + filepath.ToSlash(p)
		ext := strings.ToLower(filepath.Ext(p))
		if uiExt[ext] {
			return true
		}
		for _, x := range extra {
			if x != "" && strings.Contains(q, "/"+strings.Trim(filepath.ToSlash(x), "/")) {
				return true
			}
		}
		if scriptExt[ext] {
			for _, d := range uiDirs {
				if strings.Contains(q, d) {
					return true
				}
			}
		}
	}
	return false
}

// standTimeout bounds a deploy; a start waits this long for the server.
const (
	standDeployTimeout = 15 * time.Minute
	standStartTimeout  = 90 * time.Second
)

// prepareStand puts the work on the stand when the project says how: runs "deploy" in the project
// root, or starts the local server and waits for it. stop ends a started server. A failure is
// returned as text for the chat; the GUI test is then skipped, not failed.
func prepareStand(ctx context.Context, root string, s *Stand, env []string) (stop func(), note string, err error) {
	stop = func() {}
	switch {
	case s.Deploy != "":
		c, cancel := context.WithTimeout(ctx, standDeployTimeout)
		defer cancel()
		cmd := shell.Command(c, "", nil, s.Deploy)
		cmd.Dir, cmd.Env = root, env
		out, e := cmd.CombinedOutput()
		if e != nil {
			return stop, "", fmt.Errorf("deploy failed: %v: %s", e, tailChars(string(out), 800))
		}
		return stop, "deployed: " + s.Deploy, nil
	case s.Start != "":
		cmd := shell.Command(context.Background(), "", nil, s.Start)
		cmd.Dir, cmd.Env = root, env
		cmd.SysProcAttr = standProcAttr()
		if e := cmd.Start(); e != nil {
			return stop, "", fmt.Errorf("start failed: %w", e)
		}
		stop = func() { killGroup(cmd) }
		if e := waitHTTP(ctx, s.target(), standStartTimeout); e != nil {
			stop()
			return func() {}, "", fmt.Errorf("the local server did not come up at %s: %w", s.target(), e)
		}
		return stop, "started: " + s.Start, nil
	}
	return stop, "", nil
}

// waitHTTP: until the URL answers (any status below 500) or the time is up.
func waitHTTP(ctx context.Context, url string, d time.Duration) error {
	deadline := time.Now().Add(d)
	client := &http.Client{Timeout: 3 * time.Second}
	var last error
	for time.Now().Before(deadline) {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		resp, err := client.Get(url)
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode < 500 {
				return nil
			}
			last = fmt.Errorf("HTTP %d", resp.StatusCode)
		} else {
			last = err
		}
		time.Sleep(time.Second)
	}
	return last
}
