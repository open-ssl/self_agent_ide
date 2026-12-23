package safeguard

import (
	"bufio"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"testing"
)

func fakeIDE(t *testing.T, answer string) string {
	t.Helper()
	p := filepath.Join(os.TempDir(), "sg-"+filepath.Base(t.Name())+".sock")
	_ = os.Remove(p)
	ln, err := net.Listen("unix", p)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close(); os.Remove(p) })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			line, _ := bufio.NewReader(c).ReadBytes('\n')
			var req map[string]string
			_ = json.Unmarshal(line, &req)
			if req["rule"] == "" || req["chatId"] != "c1" {
				answer = `{"allow":false,"choice":"no"}`
			}
			_, _ = c.Write([]byte(answer + "\n"))
			c.Close()
		}
	}()
	return p
}

func TestAskIDE(t *testing.T) {
	t.Setenv("SELF_IDE_CHAT", "c1")
	t.Setenv("SELF_IDE_APPROVE", "")
	if askIDE("ssh h", "ssh", "x") != "" {
		t.Fatal("no IDE: block as before")
	}
	t.Setenv("SELF_IDE_APPROVE", fakeIDE(t, `{"allow":true,"choice":"once"}`))
	if got := askIDE("ssh h", "ssh", "x"); got != "allow" {
		t.Fatal(got)
	}
}

func TestAskIDEDeclinedAndExpired(t *testing.T) {
	t.Setenv("SELF_IDE_CHAT", "c1")
	t.Setenv("SELF_IDE_APPROVE", fakeIDE(t, `{"allow":false,"choice":"no"}`))
	if got := askIDE("ssh h", "ssh", "x"); got != "declined" {
		t.Fatal(got)
	}
}

func TestAskIDEExpired(t *testing.T) {
	t.Setenv("SELF_IDE_CHAT", "c1")
	t.Setenv("SELF_IDE_APPROVE", fakeIDE(t, `{"allow":false,"choice":"expired"}`))
	if got := askIDE("ssh h", "ssh", "x"); got != "" {
		t.Fatal(got)
	}
}
