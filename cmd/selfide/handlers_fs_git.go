package main

import (
	"encoding/base64"
	"errors"
	"os"
	"strings"

	"selfide/internal/format"
	"selfide/internal/macos"

	"selfide/internal/bridge"
	"selfide/internal/gitx"
)

func registerFsHandlers(r *bridge.Registry, s *services) {
	type A = bridge.Args
	abs := bridge.AbsPath
	f := s.fs
	one := func(fn func(string) (any, error)) bridge.Handler {
		return func(a A) (any, error) {
			p, err := abs(a, 0)
			if err != nil {
				return nil, err
			}
			return fn(p)
		}
	}
	r.Handle("fs.list", one(func(p string) (any, error) { return f.List(p) }))
	r.Handle("fs.read", one(func(p string) (any, error) { return f.Read(p) }))
	r.Handle("fs.write", func(a A) (any, error) {
		p, err := abs(a, 0)
		if err != nil {
			return nil, err
		}
		c, err := bridge.Arg[string](a, 1)
		if err != nil {
			return nil, err
		}
		return nil, f.Write(p, c)
	})
	r.Handle("fs.create", func(a A) (any, error) {
		p, err := abs(a, 0)
		if err != nil {
			return nil, err
		}
		d, _ := bridge.Arg[bool](a, 1)
		return nil, f.Create(p, d)
	})
	r.Handle("fs.rename", func(a A) (any, error) {
		from, err := abs(a, 0)
		if err != nil {
			return nil, err
		}
		to, err := abs(a, 1)
		if err != nil {
			return nil, err
		}
		return nil, f.Rename(from, to)
	})
	r.Handle("fs.copy", func(a A) (any, error) {
		from, err := abs(a, 0)
		if err != nil {
			return nil, err
		}
		to, err := abs(a, 1)
		if err != nil {
			return nil, err
		}
		return nil, f.Copy(from, to)
	})
	r.Handle("fs.dataUrl", one(func(p string) (any, error) { return f.DataURL(p) }))
	// Copy Image: the system pasteboard is written natively; WebKit's navigator.clipboard.write
	// is refused (NotAllowedError) once the user gesture is lost.
	r.Handle("fs.copyImage", one(func(p string) (any, error) {
		b, err := os.ReadFile(p)
		if err != nil {
			return nil, err
		}
		return nil, macos.CopyImage(b)
	}))
	r.Handle("fs.copyImageData", func(a A) (any, error) {
		u, err := bridge.Arg[string](a, 0)
		if err != nil {
			return nil, err
		}
		_, enc, ok := strings.Cut(u, ";base64,")
		if !ok {
			return nil, errors.New("not a base64 data URL")
		}
		b, err := base64.StdEncoding.DecodeString(enc)
		if err != nil {
			return nil, err
		}
		return nil, macos.CopyImage(b)
	})
	r.Handle("fs.remove", one(func(p string) (any, error) { return f.Remove(p) }))
	r.Handle("fs.clipboardFiles", func(A) (any, error) {
		return map[string]any{"paths": macos.PasteboardFiles(), "change": macos.PasteboardChangeCount()}, nil
	})
	r.Handle("fs.allFiles", one(func(p string) (any, error) { return f.AllFiles(p), nil }))
	r.Handle("fs.exists", one(func(p string) (any, error) { return f.Exists(p), nil }))
	r.Handle("fs.watch", one(func(p string) (any, error) {
		s.config.WatchProject(p) // its .self_ide configs apply live too
		return nil, f.Watch(p)
	}))
	r.Handle("fs.unwatch", one(func(p string) (any, error) { f.Unwatch(p); return nil, nil }))
	// Search helpers live in src/shared/search.ts; the renderer builds args, the backend runs them.
	r.Handle("fs.grep", func(a A) (any, error) {
		useGit, _ := bridge.Arg[bool](a, 0)
		cwd, err := abs(a, 1)
		if err != nil {
			return nil, err
		}
		args, err := bridge.Arg[[]string](a, 2)
		if err != nil {
			return nil, err
		}
		out, noMatch, err := f.Grep(useGit, cwd, args)
		if err != nil {
			return nil, err
		}
		return map[string]any{"out": out, "noMatch": noMatch}, nil
	})
}

func registerGitHandlers(r *bridge.Registry, s *services) {
	type A = bridge.Args
	abs := bridge.AbsPath
	g := s.git
	root := func(fn func(string, A) (any, error)) bridge.Handler {
		return func(a A) (any, error) {
			p, err := abs(a, 0)
			if err != nil {
				return nil, err
			}
			return fn(p, a)
		}
	}
	paths := func(a A) ([]string, error) { return bridge.Arg[[]string](a, 1) }
	r.Handle("git.status", root(func(p string, _ A) (any, error) { return g.Status(p) }))
	r.Handle("git.ignored", root(func(p string, _ A) (any, error) { return g.Ignored(p), nil }))
	r.Handle("git.diff", root(func(p string, a A) (any, error) {
		file, err := bridge.Arg[string](a, 1)
		if err != nil {
			return nil, err
		}
		staged, _ := bridge.Arg[bool](a, 2)
		return g.Diff(p, file, staged), nil
	}))
	r.Handle("git.stage", root(func(p string, a A) (any, error) {
		ps, err := paths(a)
		if err != nil {
			return nil, err
		}
		return nil, g.Stage(p, ps)
	}))
	r.Handle("git.unstage", root(func(p string, a A) (any, error) {
		ps, err := paths(a)
		if err != nil {
			return nil, err
		}
		return nil, g.Unstage(p, ps)
	}))
	r.Handle("git.discard", root(func(p string, a A) (any, error) {
		ps, err := paths(a)
		if err != nil {
			return nil, err
		}
		return nil, g.Discard(p, ps)
	}))
	r.Handle("git.commit", root(func(p string, a A) (any, error) {
		m, err := bridge.NonEmpty(a, 1)
		if err != nil {
			return nil, err
		}
		amend, _ := bridge.Arg[bool](a, 2)
		return g.Commit(p, m, amend)
	}))
	r.Handle("git.commitWith", root(func(p string, a A) (any, error) {
		m, err := bridge.NonEmpty(a, 1)
		if err != nil {
			return nil, err
		}
		o, err := bridge.Arg[gitx.CommitOptions](a, 2)
		if err != nil {
			return nil, err
		}
		return g.CommitWith(p, m, o)
	}))
	r.Handle("git.messageHistory", root(func(p string, _ A) (any, error) { return g.MessageHistory(p), nil }))
	r.Handle("git.branches", root(func(p string, _ A) (any, error) { return g.Branches(p) }))
	r.Handle("git.checkout", root(func(p string, a A) (any, error) {
		b, err := bridge.NonEmpty(a, 1)
		if err != nil {
			return nil, err
		}
		create, _ := bridge.Arg[bool](a, 2)
		return nil, g.Checkout(p, b, create)
	}))
	r.Handle("git.push", root(func(p string, _ A) (any, error) { return g.Push(p) }))
	r.Handle("git.outgoing", root(func(p string, _ A) (any, error) { return g.Outgoing(p) }))
	r.Handle("git.pushWith", root(func(p string, a A) (any, error) {
		o, err := bridge.Arg[gitx.PushOptions](a, 1)
		if err != nil {
			return nil, err
		}
		return g.PushWith(p, o)
	}))
	r.Handle("git.pull", root(func(p string, _ A) (any, error) { return g.Pull(p) }))
	r.Handle("git.log", root(func(p string, a A) (any, error) {
		n, _ := bridge.Arg[int](a, 1)
		if n <= 0 {
			n = 50
		}
		return g.Log(p, n)
	}))
	r.Handle("git.init", root(func(p string, _ A) (any, error) { return nil, g.Init(p) }))
	str := func(a A, i int) string { v, _ := bridge.Arg[string](a, i); return v }
	r.Handle("git.blame", root(func(p string, a A) (any, error) { return g.Blame(p, str(a, 1)) }))
	r.Handle("git.commitDetails", root(func(p string, a A) (any, error) { return g.CommitDetails(p, str(a, 1)) }))
	r.Handle("git.fileAt", root(func(p string, a A) (any, error) { return g.FileAt(p, str(a, 1), str(a, 2)), nil }))
}

// registerPending: misc channels that need native helpers.
func registerPending(r *bridge.Registry) {
	r.Handle("app.startDictation", func(bridge.Args) (any, error) { macos.StartDictation(); return nil, nil })
	// Own dictation (no system dictation sounds): record, then transcribe with Apple Speech.
	r.Handle("app.dictationStart", func(a bridge.Args) (any, error) {
		lang, _ := bridge.Arg[string](a, 0)
		return nil, macos.DictationStart(map[string]string{"ru": "ru-RU", "en": "en-US"}[lang])
	})
	r.Handle("app.dictationPartial", func(bridge.Args) (any, error) { return macos.DictationPartial(), nil })
	r.Handle("app.dictationCancel", func(bridge.Args) (any, error) { macos.DictationCancel(); return nil, nil })
	r.Handle("app.dictationStop", func(a bridge.Args) (any, error) {
		lang, _ := bridge.Arg[string](a, 0)
		locale := map[string]string{"ru": "ru-RU", "en": "en-US"}[lang]
		return macos.DictationStop(locale)
	})
	// Prettier runs in the renderer (prettier/standalone); the backend handles external tools.
	r.Handle("fs.formatExternal", func(a bridge.Args) (any, error) {
		p, err := bridge.AbsPath(a, 0)
		if err != nil {
			return nil, err
		}
		c, _ := bridge.Arg[string](a, 1)
		return format.External(p, c), nil
	})
	r.Handle("fs.prettierConfig", func(a bridge.Args) (any, error) {
		p, err := bridge.AbsPath(a, 0)
		if err != nil {
			return nil, err
		}
		return format.PrettierConfig(p), nil
	})
}
