package workspaces

import (
	"bytes"
	"io"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"time"
)

// Child CLIs (claude, opencode) are run in their own process group so that a stop, a timeout or a
// finished run takes their children (opencode's serve --stdio, shells, test runs) with them: a
// child that outlives its parent would keep our pipes open and hold sockets and memory. WaitDelay
// frees Wait when such a child still holds a pipe.

// prepareCmd: own process group, kill the whole group on cancel, bounded wait for pipes.
func prepareCmd(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	cmd.WaitDelay = 2 * time.Second
}

// reapCmd: after the command ended, kill whatever it left in its group.
func reapCmd(cmd *exec.Cmd) {
	if cmd.Process != nil {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
}

// runPiped runs cmd with stdout and stderr copied to the given writers. Unlike cmd.Run it returns when
// the process itself has ended: a child that inherited the pipes and keeps them open is killed (its
// group) instead of making Wait hang or fail with "WaitDelay expired" after a successful run.
func runPiped(cmd *exec.Cmd, stdout, stderr io.Writer) error {
	outR, outW, err := os.Pipe()
	if err != nil {
		return err
	}
	errR, errW, err := os.Pipe()
	if err != nil {
		outR.Close()
		outW.Close()
		return err
	}
	cmd.Stdout, cmd.Stderr = outW, errW
	if err := cmd.Start(); err != nil {
		outR.Close()
		outW.Close()
		errR.Close()
		errW.Close()
		return err
	}
	outW.Close() // the child holds the only write ends now
	errW.Close()
	var wg sync.WaitGroup
	for _, c := range []struct {
		r *os.File
		w io.Writer
	}{{outR, stdout}, {errR, stderr}} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = io.Copy(c.w, c.r)
		}()
	}
	err = cmd.Wait()
	reapCmd(cmd) // strays holding the pipes die here, the readers see EOF
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second): // a daemon in its own session still holds a pipe: let go of it
		outR.Close()
		errR.Close()
		<-done
	}
	outR.Close()
	errR.Close()
	return err
}

// tailBuffer keeps the last max bytes written (the end of a long output is what matters).
type tailBuffer struct {
	mu  sync.Mutex
	max int
	buf []byte
}

func (b *tailBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.buf = append(b.buf, p...)
	if over := len(b.buf) - b.max; over > 0 {
		b.buf = append(b.buf[:0], b.buf[over:]...)
	}
	return len(p), nil
}

func (b *tailBuffer) Bytes() []byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]byte(nil), b.buf...)
}

func (b *tailBuffer) String() string { return string(b.Bytes()) }

// lineWriter splits what a command writes into lines for each. A line longer than max is dropped
// (never an error: a stuck reader would block the child on a full pipe).
type lineWriter struct {
	max      int
	each     func([]byte)
	buf      []byte
	overflow bool
}

func (w *lineWriter) Write(p []byte) (int, error) {
	n := len(p)
	for len(p) > 0 {
		i := bytes.IndexByte(p, '\n')
		if i < 0 {
			if !w.overflow {
				if len(w.buf)+len(p) > w.max {
					w.buf, w.overflow = nil, true
				} else {
					w.buf = append(w.buf, p...)
				}
			}
			break
		}
		if !w.overflow {
			if len(w.buf)+i <= w.max {
				w.buf = append(w.buf, p[:i]...)
				w.each(w.buf)
			}
		}
		w.buf, w.overflow = w.buf[:0], false
		p = p[i+1:]
	}
	return n, nil
}

// Flush delivers a last line without a trailing newline.
func (w *lineWriter) Flush() {
	if !w.overflow && len(w.buf) > 0 {
		w.each(w.buf)
	}
	w.buf = nil
}
