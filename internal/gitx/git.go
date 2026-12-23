// Package gitx: git operations on top of the git CLI.
package gitx

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"selfide/internal/macos"
)

type FileStatus struct {
	Path       string `json:"path"`
	Index      string `json:"index"`
	WorkingDir string `json:"workingDir"`
	Staged     bool   `json:"staged"`
}

type Status struct {
	IsRepo bool         `json:"isRepo"`
	Branch *string      `json:"branch"`
	Ahead  int          `json:"ahead"`
	Behind int          `json:"behind"`
	Files  []FileStatus `json:"files"`
}

// EnvFor adds per-project environment (workspace accounts) to every git command.
var EnvFor func(root string) []string

func projectEnv(root string) []string {
	if EnvFor == nil {
		return nil
	}
	return EnvFor(root)
}

type Service struct{}

func New() *Service { return &Service{} }

// Run executes git in root and returns stdout; stderr becomes the error text.
func Run(root string, timeout time.Duration, args ...string) (string, error) {
	return RunEnv(root, timeout, nil, args...)
}

// RunEnv is Run with extra environment (e.g. GIT_INDEX_FILE for a temporary index).
func RunEnv(root string, timeout time.Duration, extra []string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = root
	cmd.Env = append(append(append(os.Environ(), projectEnv(root)...), "GIT_TERMINAL_PROMPT=0", "LC_ALL=C"), extra...)
	var out, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return out.String(), errors.New(msg)
	}
	return out.String(), nil
}

func git(root string, args ...string) (string, error) { return Run(root, 60*time.Second, args...) }

func isRepo(root string) bool {
	out, err := git(root, "rev-parse", "--is-inside-work-tree")
	return err == nil && strings.TrimSpace(out) == "true"
}

func (s *Service) Status(root string) (Status, error) {
	if !isRepo(root) {
		return Status{Files: []FileStatus{}}, nil
	}
	out, err := git(root, "-c", "core.quotepath=off", "status", "--porcelain=v1", "-z", "--branch", "--untracked-files=all")
	if err != nil {
		return Status{}, err
	}
	st := Status{IsRepo: true, Files: []FileStatus{}}
	parts := strings.Split(out, "\x00")
	for i := 0; i < len(parts); i++ {
		e := parts[i]
		if len(e) < 3 {
			continue
		}
		if strings.HasPrefix(e, "## ") {
			parseBranch(e[3:], &st)
			continue
		}
		x, y, p := e[0:1], e[1:2], e[3:]
		if x == "R" || x == "C" {
			i++ // next entry is the original path
		}
		st.Files = append(st.Files, FileStatus{Path: p, Index: x, WorkingDir: y, Staged: x != " " && x != "?"})
	}
	return st, nil
}

var aheadRe = regexp.MustCompile(`ahead (\d+)`)
var behindRe = regexp.MustCompile(`behind (\d+)`)

func parseBranch(h string, st *Status) {
	name := h
	if strings.HasPrefix(h, "No commits yet on ") {
		name = strings.TrimPrefix(h, "No commits yet on ")
	} else if strings.HasPrefix(h, "HEAD (no branch)") {
		name = "HEAD"
	}
	if i := strings.Index(name, "..."); i >= 0 {
		name = name[:i]
	} else if i := strings.Index(name, " ["); i >= 0 {
		name = name[:i]
	}
	st.Branch = &name
	if m := aheadRe.FindStringSubmatch(h); m != nil {
		st.Ahead, _ = strconv.Atoi(m[1])
	}
	if m := behindRe.FindStringSubmatch(h); m != nil {
		st.Behind, _ = strconv.Atoi(m[1])
	}
}

// Ignored: ignored paths relative to root; directories end with "/".
func (s *Service) Ignored(root string) []string {
	if !isRepo(root) {
		return []string{}
	}
	out, _ := git(root, "ls-files", "--others", "--ignored", "--exclude-standard", "--directory", "-z")
	return splitNonEmpty(out, "\x00")
}

func splitNonEmpty(s, sep string) []string {
	out := []string{}
	for _, p := range strings.Split(s, sep) {
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

type Diff struct {
	Original string `json:"original"`
	Modified string `json:"modified"`
}

func show(root, spec string) (string, error) { return git(root, "show", spec) }

func (s *Service) Diff(root, path string, staged bool) Diff {
	head, _ := show(root, "HEAD:"+path)
	if staged {
		idx, _ := show(root, ":"+path)
		return Diff{head, idx}
	}
	idx, err := show(root, ":"+path)
	if err != nil {
		idx = head
	}
	work, _ := os.ReadFile(filepath.Join(root, path))
	return Diff{idx, string(work)}
}

func (s *Service) Stage(root string, paths []string) error {
	return stagePaths(root, nil, paths)
}

func (s *Service) Unstage(root string, paths []string) error {
	if _, err := git(root, append([]string{"restore", "--staged", "--"}, paths...)...); err != nil {
		_, err = git(root, append([]string{"reset", "--"}, paths...)...)
		return err
	}
	return nil
}

// Discard: tracked files restored from the index; untracked files go to Trash.
func (s *Service) Discard(root string, paths []string) error {
	st, err := s.Status(root)
	if err != nil {
		return err
	}
	untracked := map[string]bool{}
	for _, f := range st.Files {
		if f.Index == "?" {
			untracked[f.Path] = true
		}
	}
	var tracked []string
	for _, p := range paths {
		if untracked[p] {
			if err := macos.Trash(filepath.Join(root, p)); err != nil {
				return err
			}
		} else {
			tracked = append(tracked, p)
		}
	}
	if len(tracked) > 0 {
		_, err = git(root, append([]string{"restore", "--"}, tracked...)...)
	}
	return err
}

func headHash(root string) string {
	out, _ := git(root, "rev-parse", "HEAD")
	return strings.TrimSpace(out)
}

func (s *Service) Commit(root, message string, amend bool) (string, error) {
	args := []string{"commit", "-m", message}
	if amend {
		args = append(args, "--amend")
	}
	if _, err := git(root, args...); err != nil {
		return "", err
	}
	return headHash(root), nil
}

type Branches struct {
	Current *string  `json:"current"`
	All     []string `json:"all"`
}

func (s *Service) Branches(root string) (Branches, error) {
	out, err := git(root, "branch", "-a", "--format=%(HEAD)%(refname)")
	if err != nil {
		return Branches{}, err
	}
	b := Branches{All: []string{}}
	for _, l := range splitNonEmpty(out, "\n") {
		ref := l[1:]
		var name string
		switch {
		case strings.HasPrefix(ref, "refs/heads/"):
			name = strings.TrimPrefix(ref, "refs/heads/")
		case strings.HasPrefix(ref, "refs/remotes/") && !strings.HasSuffix(ref, "/HEAD"):
			name = "remotes/" + strings.TrimPrefix(ref, "refs/remotes/")
		default:
			continue
		}
		if l[0] == '*' {
			n := name
			b.Current = &n
		}
		b.All = append(b.All, name)
	}
	return b, nil
}

func (s *Service) Checkout(root, branch string, create bool) error {
	var err error
	if create {
		_, err = git(root, "checkout", "-b", branch)
	} else {
		_, err = git(root, "checkout", branch)
	}
	return err
}

func (s *Service) Push(root string) (string, error) {
	out, err := Run(root, 10*time.Minute, "push", "--porcelain")
	if err != nil {
		return "", err
	}
	var res []string
	for _, l := range strings.Split(out, "\n") {
		if f := strings.Split(l, "\t"); len(f) >= 3 && f[0] != "=" {
			res = append(res, strings.Replace(f[1], ":", " → ", 1))
		}
	}
	if len(res) == 0 {
		return "Up to date", nil
	}
	return strings.Join(res, "\n"), nil
}

type Outgoing struct {
	Branch       string           `json:"branch"`
	Remote       string           `json:"remote"`
	RemoteBranch string           `json:"remoteBranch"`
	NewBranch    bool             `json:"newBranch"`
	Commits      []OutgoingCommit `json:"commits"`
}

type OutgoingCommit struct {
	Hash    string         `json:"hash"`
	Subject string         `json:"subject"`
	Files   []OutgoingFile `json:"files"`
}

type OutgoingFile struct {
	Status string `json:"status"`
	Path   string `json:"path"`
}

// Outgoing lists commits a push would send, with each commit's changed files.
func (s *Service) Outgoing(root string) (Outgoing, error) {
	b, err := git(root, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return Outgoing{}, err
	}
	o := Outgoing{Branch: strings.TrimSpace(b), Commits: []OutgoingCommit{}}
	if o.Branch == "HEAD" {
		return o, errors.New("Detached HEAD: nothing to push")
	}
	up, _ := git(root, "rev-parse", "--abbrev-ref", "--symbolic-full-name", "@{u}")
	up = strings.TrimSpace(up)
	var rng []string
	if up != "" {
		i := strings.Index(up, "/")
		o.Remote, o.RemoteBranch = up[:i], up[i+1:]
		rng = []string{up + "..HEAD"}
	} else {
		rs, _ := git(root, "remote")
		remotes := splitNonEmpty(rs, "\n")
		if len(remotes) == 0 {
			return o, errors.New("No remote configured")
		}
		o.Remote = remotes[0]
		for _, r := range remotes {
			if r == "origin" {
				o.Remote = r
			}
		}
		o.RemoteBranch, o.NewBranch = o.Branch, true
		rng = []string{"HEAD", "--not", "--remotes"}
	}
	out, err := git(root, append([]string{"-c", "core.quotepath=off", "log", "--format=%x01%H%x00%s", "--name-status", "-n", "200"}, rng...)...)
	if err != nil {
		return o, err
	}
	for _, block := range strings.Split(out, "\x01") {
		if strings.TrimSpace(block) == "" {
			continue
		}
		lines := strings.Split(block, "\n")
		hs := strings.SplitN(lines[0], "\x00", 2)
		c := OutgoingCommit{Hash: hs[0], Files: []OutgoingFile{}}
		if len(hs) > 1 {
			c.Subject = hs[1]
		}
		for _, l := range lines[1:] {
			f := strings.Split(l, "\t")
			if len(f) >= 2 && f[0] != "" {
				c.Files = append(c.Files, OutgoingFile{Status: f[0][:1], Path: f[len(f)-1]})
			}
		}
		o.Commits = append(o.Commits, c)
	}
	return o, nil
}

type PushOptions struct {
	Tags     bool `json:"tags"`
	NoVerify bool `json:"noVerify"`
}

func (s *Service) PushWith(root string, opts PushOptions) (string, error) {
	info, err := s.Outgoing(root)
	if err != nil {
		return "", err
	}
	args := []string{"push"}
	if opts.NoVerify {
		args = append(args, "--no-verify")
	}
	if opts.Tags {
		args = append(args, "--follow-tags")
	}
	if info.NewBranch {
		args = append(args, "-u")
	}
	args = append(args, info.Remote, info.Branch+":"+info.RemoteBranch)
	if _, err := Run(root, 10*time.Minute, args...); err != nil {
		return "", err
	}
	return fmt.Sprintf("%s → %s/%s", info.Branch, info.Remote, info.RemoteBranch), nil
}

var shortstatRe = regexp.MustCompile(`(\d+) files? changed(?:, (\d+) insertions?\(\+\))?(?:, (\d+) deletions?\(-\))?`)

func (s *Service) Pull(root string) (string, error) {
	before := headHash(root)
	if _, err := Run(root, 10*time.Minute, "pull"); err != nil {
		return "", err
	}
	changes, ins, del := "0", "0", "0"
	if before != "" {
		out, _ := git(root, "diff", "--shortstat", before, "HEAD")
		if m := shortstatRe.FindStringSubmatch(out); m != nil {
			changes, ins, del = m[1], or0(m[2]), or0(m[3])
		}
	}
	return fmt.Sprintf("%s changes, +%s -%s", changes, ins, del), nil
}

func or0(s string) string {
	if s == "" {
		return "0"
	}
	return s
}

type LogEntry struct {
	Hash    string `json:"hash"`
	Message string `json:"message"`
	Author  string `json:"author"`
	Date    string `json:"date"`
}

func (s *Service) Log(root string, limit int) ([]LogEntry, error) {
	out, err := git(root, "log", "-n", strconv.Itoa(limit), "--format=%H%x00%s%x00%an%x00%aI%x01")
	if err != nil {
		return nil, err
	}
	res := []LogEntry{}
	for _, rec := range strings.Split(out, "\x01") {
		f := strings.Split(strings.TrimLeft(rec, "\n"), "\x00")
		if len(f) == 4 {
			res = append(res, LogEntry{f[0], f[1], f[2], f[3]})
		}
	}
	return res, nil
}

type CommitOptions struct {
	Amend   bool     `json:"amend"`
	SignOff bool     `json:"signOff"`
	Author  string   `json:"author"`
	Paths   []string `json:"paths"`
	Push    bool     `json:"push"`
	// Partial: path → exact content to commit (some hunks excluded in the commit dialog).
	Partial map[string]string `json:"partial"`
}

var authorRe = regexp.MustCompile(`^[^<>]+\s<[^<>\s]+@[^<>\s]+>$`)

// CommitWith commits exactly opts.Paths (pathspec commit; other staged changes stay staged).
// Empty paths = commit what is already staged. Returns the new HEAD hash (+ push summary line).
func (s *Service) CommitWith(root, message string, opts CommitOptions) (string, error) {
	if strings.TrimSpace(message) == "" {
		return "", errors.New("Commit message is empty")
	}
	author := strings.TrimSpace(opts.Author)
	if author != "" && !authorRe.MatchString(author) {
		return "", errors.New(`Author must look like "Name <email>"`)
	}
	args := []string{"commit", "-m", message}
	if opts.Amend {
		args = append(args, "--amend")
	}
	if opts.SignOff {
		args = append(args, "--signoff")
	}
	if author != "" {
		args = append(args, "--author="+author)
	}
	if len(opts.Partial) > 0 {
		if err := commitPartial(root, args, opts); err != nil {
			return "", err
		}
		return s.afterCommit(root, opts.Push)
	}
	if len(opts.Paths) > 0 {
		if err := commitInTempIndex(root, args, opts.Paths); err != nil {
			return "", err
		}
		return s.afterCommit(root, opts.Push)
	} else if !opts.Amend {
		out, _ := git(root, "diff", "--cached", "--name-only")
		if strings.TrimSpace(out) == "" {
			return "", errors.New("Nothing to commit")
		}
	}
	if _, err := Run(root, 10*time.Minute, args...); err != nil {
		return "", err
	}
	return s.afterCommit(root, opts.Push)
}

func (s *Service) afterCommit(root string, push bool) (string, error) {
	hash := headHash(root)
	if !push {
		return hash, nil
	}
	p, err := s.Push(root)
	if err != nil {
		return "", err
	}
	return hash + "\n" + p, nil
}

// runEnv runs git with extra environment and optional stdin.
func runEnv(root string, env []string, stdin string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = root
	cmd.Env = append(append(append(os.Environ(), projectEnv(root)...), "GIT_TERMINAL_PROMPT=0", "LC_ALL=C"), env...)
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(errb.String())
		if msg == "" {
			msg = err.Error()
		}
		return out.String(), errors.New(msg)
	}
	return out.String(), nil
}

// commitPartial commits the selected paths through a temporary index: whole files from the
// working tree, partial files from the given content. The real index keeps unrelated staged
// changes; committed paths are then synced to the new HEAD.
func commitPartial(root string, commitArgs []string, opts CommitOptions) error {
	gitDir, err := git(root, "rev-parse", "--absolute-git-dir")
	if err != nil {
		return err
	}
	tmp := filepath.Join(strings.TrimSpace(gitDir), fmt.Sprintf("selfide-index-%d", time.Now().UnixNano()))
	defer os.Remove(tmp)
	env := []string{"GIT_INDEX_FILE=" + tmp}
	if headHash(root) != "" {
		if _, err := runEnv(root, env, "", "read-tree", "HEAD"); err != nil {
			return err
		}
	}
	var whole []string
	for _, p := range opts.Paths {
		if _, ok := opts.Partial[p]; !ok {
			whole = append(whole, p)
		}
	}
	if err := stagePaths(root, env, whole); err != nil {
		return err
	}
	for p, content := range opts.Partial {
		blob, err := runEnv(root, nil, content, "hash-object", "-w", "--stdin")
		if err != nil {
			return err
		}
		mode := "100644"
		if st, err := os.Stat(filepath.Join(root, p)); err == nil && st.Mode()&0o111 != 0 {
			mode = "100755"
		}
		if _, err := runEnv(root, env, "", "update-index", "--add", "--cacheinfo", mode+","+strings.TrimSpace(blob)+","+p); err != nil {
			return err
		}
	}
	if _, err := runEnv(root, env, "", commitArgs...); err != nil {
		return err
	}
	// Real index: committed paths now match HEAD (partial files keep their excluded hunks unstaged).
	_, _ = git(root, append([]string{"reset", "-q", "--"}, opts.Paths...)...)
	return nil
}

// MessageHistory: unique messages of the last 50 commits, newest first.
func (s *Service) MessageHistory(root string) []string {
	out, _ := git(root, "log", "-n", "50", "--format=%B%x00")
	seen := map[string]bool{}
	res := []string{}
	for _, m := range strings.Split(out, "\x00") {
		t := strings.TrimSpace(m)
		if t != "" && !seen[t] {
			seen[t] = true
			res = append(res, t)
		}
	}
	return res
}

func (s *Service) Init(root string) error {
	_, err := git(root, "init")
	return err
}

func Clone(url, target string) error {
	_, err := Run("", 10*time.Minute, "clone", url, target)
	return err
}

// stagePaths records the selected paths in an index (env may point GIT_INDEX_FILE elsewhere):
// changes, new files and deletions via `git add -A`; paths matched by .gitignore are recorded as
// removed from git (`git rm --cached`), never added — `git add` refuses them, and they must not
// come back from disk. Works the same whether the files exist on disk or not.
func stagePaths(root string, env []string, paths []string) error {
	if len(paths) == 0 {
		return nil
	}
	ignored := map[string]bool{}
	// --no-index: check the rules even for paths still in the index. Exit 1 = none ignored.
	if out, _ := runEnv(root, env, strings.Join(paths, "\x00")+"\x00", "check-ignore", "--no-index", "-z", "--stdin"); out != "" {
		for _, p := range strings.Split(out, "\x00") {
			if p != "" {
				ignored[p] = true
			}
		}
	}
	var add, drop []string
	for _, p := range paths {
		if ignored[p] {
			drop = append(drop, p)
		} else if _, err := os.Lstat(filepath.Join(root, p)); err != nil {
			// Gone from disk: stage the deletion only if the index still knows it;
			// otherwise `git add` fails with "pathspec did not match any files".
			if out, _ := runEnv(root, env, "", "ls-files", "--", p); strings.TrimSpace(out) != "" {
				add = append(add, p)
			}
		} else {
			add = append(add, p)
		}
	}
	if len(drop) > 0 {
		if _, err := runEnv(root, env, "", append([]string{"rm", "--cached", "-r", "--quiet", "--ignore-unmatch", "--"}, drop...)...); err != nil {
			return err
		}
	}
	if len(add) > 0 {
		if _, err := runEnv(root, env, "", append([]string{"add", "-A", "--"}, add...)...); err != nil {
			return err
		}
	}
	return nil
}

// commitInTempIndex commits exactly the selected paths: a temporary index starts from HEAD, the
// selected changes are recorded in it (stagePaths) and the commit is made from it. The real index
// then gets the same entries, so other staged work stays staged and is not committed.
func commitInTempIndex(root string, commitArgs, paths []string) error {
	gitDir, err := git(root, "rev-parse", "--absolute-git-dir")
	if err != nil {
		return err
	}
	tmp := filepath.Join(strings.TrimSpace(gitDir), fmt.Sprintf("selfide-commit-index-%d", time.Now().UnixNano()))
	defer os.Remove(tmp)
	env := []string{"GIT_INDEX_FILE=" + tmp}
	if headHash(root) != "" {
		if _, err := runEnv(root, env, "", "read-tree", "HEAD"); err != nil {
			return err
		}
	}
	if err := stagePaths(root, env, paths); err != nil {
		return err
	}
	if _, err := runEnv(root, env, "", commitArgs...); err != nil {
		return err
	}
	return stagePaths(root, nil, paths)
}
