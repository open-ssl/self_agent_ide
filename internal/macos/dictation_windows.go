//go:build windows

package macos

import (
	"bufio"
	"errors"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"
)

const dictationScript = `
$ErrorActionPreference='Stop'
[Console]::OutputEncoding=[System.Text.Encoding]::UTF8
try {
  Add-Type -AssemblyName System.Speech
  $c=New-Object System.Globalization.CultureInfo($args[0])
  $e=New-Object System.Speech.Recognition.SpeechRecognitionEngine($c)
  $e.LoadGrammar((New-Object System.Speech.Recognition.DictationGrammar))
  $e.SetInputToDefaultAudioDevice()
  Register-ObjectEvent $e SpeechHypothesized -Action { [Console]::Out.WriteLine('HYP:'+$EventArgs.Result.Text); [Console]::Out.Flush() } | Out-Null
  Register-ObjectEvent $e SpeechRecognized -Action { [Console]::Out.WriteLine('TEXT:'+$EventArgs.Result.Text); [Console]::Out.Flush() } | Out-Null
  $e.RecognizeAsync([System.Speech.Recognition.RecognizeMode]::Multiple)
  [Console]::Out.WriteLine('READY'); [Console]::Out.Flush()
  while($true){ Start-Sleep -Milliseconds 200 }
} catch { [Console]::Out.WriteLine('ERR:'+$_.Exception.Message); [Console]::Out.Flush() }
`

var (
	dictMu    sync.Mutex
	dictCmd   *exec.Cmd
	dictState *dictationState
	availOnce sync.Once
	availOK   bool
)

// StartDictation is a no-op on Windows (nothing to warm up).
func StartDictation() {}

// DictationAvailable: powershell.exe exists and System.Speech loads (probed once).
func DictationAvailable() bool {
	availOnce.Do(func() {
		ps, err := exec.LookPath("powershell.exe")
		if err != nil {
			return
		}
		cmd := exec.Command(ps, "-NoProfile", "-NonInteractive", "-Command", "Add-Type -AssemblyName System.Speech")
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
		availOK = cmd.Run() == nil
	})
	return availOK
}

// DictationStart starts recognition for locale ("ru-RU", "en-US"; empty = en-US).
func DictationStart(locale string) error {
	if !DictationAvailable() {
		return errors.New("speech recognition is not available (powershell.exe or System.Speech missing)")
	}
	if locale == "" {
		locale = "en-US"
	}
	dictMu.Lock()
	defer dictMu.Unlock()
	if dictCmd != nil {
		return errors.New("dictation is already running")
	}
	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-Command", dictationScript, locale)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	st := &dictationState{}
	ready := make(chan struct{})
	var once sync.Once
	go func() {
		sc := bufio.NewScanner(out)
		for sc.Scan() {
			line := sc.Text()
			if strings.HasPrefix(line, "READY") {
				once.Do(func() { close(ready) })
				continue
			}
			dictMu.Lock()
			st.feed(line)
			dictMu.Unlock()
			if strings.HasPrefix(line, "ERR:") {
				once.Do(func() { close(ready) })
			}
		}
		once.Do(func() { close(ready) })
	}()
	dictCmd, dictState = cmd, st
	dictMu.Unlock()
	select {
	case <-ready:
	case <-time.After(10 * time.Second):
	}
	dictMu.Lock()
	if st.err != "" {
		msg := st.err
		killDictation()
		return errors.New(msg)
	}
	return nil
}

// killDictation stops the helper; dictMu must be held.
func killDictation() {
	if dictCmd != nil && dictCmd.Process != nil {
		_ = dictCmd.Process.Kill()
		go func(c *exec.Cmd) { _ = c.Wait() }(dictCmd)
	}
	dictCmd = nil
}

// DictationActive reports whether recognition is running.
func DictationActive() bool {
	dictMu.Lock()
	defer dictMu.Unlock()
	return dictCmd != nil
}

// DictationPartial returns the text recognized so far.
func DictationPartial() string {
	dictMu.Lock()
	defer dictMu.Unlock()
	if dictState == nil {
		return ""
	}
	return dictState.partial()
}

// DictationStop stops recognition and returns the full text.
func DictationStop(locale string) (string, error) {
	time.Sleep(300 * time.Millisecond) // let the last phrase arrive
	dictMu.Lock()
	defer dictMu.Unlock()
	if dictCmd == nil {
		return "", nil
	}
	text := dictState.partial()
	killDictation()
	return text, nil
}

// DictationCancel stops recognition and drops the text.
func DictationCancel() {
	dictMu.Lock()
	defer dictMu.Unlock()
	killDictation()
}
