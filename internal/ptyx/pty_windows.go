//go:build windows

package ptyx

import (
	"fmt"
	"os"
	"strings"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"

	"selfide/internal/shell"
	"selfide/internal/store"
)

// term is one ConPTY session: pseudo console, our ends of the two pipes,
// the child process and a job object used to kill the whole process tree.
type term struct {
	hpc     windows.Handle
	in      windows.Handle // our write end (keyboard input)
	out     windows.Handle // our read end (console output)
	proc    windows.Handle
	job     windows.Handle
	wmu     sync.Mutex
	closed  bool
	closeHP sync.Once
}

func (t *term) closeConsole() {
	t.closeHP.Do(func() { windows.ClosePseudoConsole(t.hpc) })
}

// zshEnv: zsh integration is Unix only.
func zshEnv(sh string, env []string) []string { return nil }

func closeAll(hs ...windows.Handle) {
	for _, h := range hs {
		if h != 0 && h != windows.InvalidHandle {
			_ = windows.CloseHandle(h)
		}
	}
}

func buildEnv(extra map[string]string) []uint16 {
	var order []string
	vals := map[string]string{}
	set := func(k, v string) {
		u := strings.ToUpper(k)
		if _, ok := vals[u]; !ok {
			order = append(order, u)
		}
		vals[u] = k + "=" + v
	}
	for _, kv := range os.Environ() {
		// entries like "=C:=C:\\" start with '='; keep them as-is
		i := strings.Index(kv[min(1, len(kv)):], "=")
		if i < 0 {
			continue
		}
		i++
		set(kv[:i], kv[i+1:])
	}
	for k, v := range extra {
		set(k, v)
	}
	set("TERM", "xterm-256color")
	set("COLORTERM", "truecolor")
	set("TERM_PROGRAM", "self_ide")
	var b []uint16
	for _, u := range order {
		s := strings.ReplaceAll(vals[u], "\x00", "")
		b = append(b, windows.StringToUTF16(s)...) // includes NUL terminator
	}
	return append(b, 0)
}

func (m *Manager) Spawn(id, cwd string, cols, rows int, cfg Config) (name string, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("ptyx: spawn panic: %v", r)
		}
	}()
	m.Kill(id)
	sh := cfg.Shell
	if sh == "" || !exists(sh) {
		sh = shell.Detect()
	}
	if !exists(cwd) {
		cwd = store.Home()
	}

	var inR, inW, outR, outW windows.Handle
	if err = windows.CreatePipe(&inR, &inW, nil, 0); err != nil {
		return "", err
	}
	if err = windows.CreatePipe(&outR, &outW, nil, 0); err != nil {
		closeAll(inR, inW)
		return "", err
	}
	size := windows.Coord{X: int16(max(cols, 2)), Y: int16(max(rows, 2))}
	var hpc windows.Handle
	if err = windows.CreatePseudoConsole(size, inR, outW, 0, &hpc); err != nil {
		closeAll(inR, inW, outR, outW)
		return "", err
	}
	// The console owns its ends now.
	closeAll(inR, outW)

	fail := func(e error, extra ...windows.Handle) (string, error) {
		windows.ClosePseudoConsole(hpc)
		closeAll(inW, outR)
		closeAll(extra...)
		return "", e
	}

	attrs, err := windows.NewProcThreadAttributeList(1)
	if err != nil {
		return fail(err)
	}
	defer attrs.Delete()
	if err = attrs.Update(windows.PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE, *(*unsafe.Pointer)(unsafe.Pointer(&hpc)), unsafe.Sizeof(hpc)); err != nil {
		return fail(err)
	}

	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return fail(err)
	}
	var info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err = windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
		return fail(err, job)
	}

	cmdline, err := windows.UTF16PtrFromString(windows.ComposeCommandLine(append([]string{sh}, cfg.Args...)))
	if err != nil {
		return fail(err, job)
	}
	cwdp, err := windows.UTF16PtrFromString(cwd)
	if err != nil {
		return fail(err, job)
	}
	var app *uint16
	if app, err = windows.UTF16PtrFromString(sh); err != nil {
		return fail(err, job)
	}
	env := buildEnv(cfg.Env)

	var si windows.StartupInfoEx
	si.StartupInfo.Cb = uint32(unsafe.Sizeof(si))
	si.ProcThreadAttributeList = attrs.List()
	// Do not let the child inherit our own (possibly redirected) std handles: it must use the pseudo console.
	si.StartupInfo.Flags |= windows.STARTF_USESTDHANDLES
	var pi windows.ProcessInformation
	flags := uint32(windows.EXTENDED_STARTUPINFO_PRESENT | windows.CREATE_UNICODE_ENVIRONMENT | windows.CREATE_SUSPENDED)
	if err = windows.CreateProcess(app, cmdline, nil, nil, false, flags, &env[0], cwdp, &si.StartupInfo, &pi); err != nil {
		return fail(err, job)
	}
	// Put the process into the job before it runs, so descendants are covered too.
	_ = windows.AssignProcessToJobObject(job, pi.Process)
	_, _ = windows.ResumeThread(pi.Thread)
	_ = windows.CloseHandle(pi.Thread)

	t := &term{hpc: hpc, in: inW, out: outR, proc: pi.Process, job: job}
	m.mu.Lock()
	m.terms[id] = t
	m.mu.Unlock()
	go m.read(id, t)
	return sh, nil
}

func (m *Manager) read(id string, t *term) {
	defer func() { _ = recover() }()
	exit := make(chan int, 1)
	go func() {
		code := 0
		if ev, err := windows.WaitForSingleObject(t.proc, windows.INFINITE); err == nil && ev == windows.WAIT_OBJECT_0 {
			var c uint32
			if windows.GetExitCodeProcess(t.proc, &c) == nil {
				code = int(c)
			}
		}
		// Closing the console flushes remaining output and ends the output pipe.
		t.closeConsole()
		exit <- code
	}()
	b := make([]byte, 32*1024)
	for {
		var n uint32
		err := windows.ReadFile(t.out, b, &n, nil)
		if n > 0 {
			m.queue(id, b[:n])
		}
		if err != nil {
			break
		}
	}
	code := <-exit
	t.wmu.Lock()
	t.closed = true
	t.wmu.Unlock()
	closeAll(t.in, t.out, t.proc, t.job)
	m.finish(id, t, code)
}

func (m *Manager) Write(id, data string) {
	t := m.get(id)
	if t == nil {
		return
	}
	t.wmu.Lock()
	defer t.wmu.Unlock()
	if t.closed {
		return
	}
	b := []byte(data)
	for len(b) > 0 {
		var n uint32
		if err := windows.WriteFile(t.in, b, &n, nil); err != nil || n == 0 {
			return
		}
		b = b[n:]
	}
}

func (m *Manager) Resize(id string, cols, rows int) {
	if t := m.get(id); t != nil {
		_ = windows.ResizePseudoConsole(t.hpc, windows.Coord{X: int16(max(cols, 2)), Y: int16(max(rows, 2))})
	}
}

func (m *Manager) Kill(id string) {
	t := m.take(id)
	if t == nil {
		return
	}
	// Terminate the whole tree via the job, then close the console so the reader ends.
	// Handles are released by read() once it has finished.
	_ = windows.TerminateJobObject(t.job, 1)
	_ = windows.TerminateProcess(t.proc, 1)
	t.closeConsole()
}
