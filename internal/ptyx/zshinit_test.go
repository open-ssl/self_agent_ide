//go:build !windows

package ptyx

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

func TestZshFixPwd(t *testing.T) {
	dir := t.TempDir() + "/w"
	os.MkdirAll(dir, 0o755)
	script := `cd ` + dir + `; mv ` + dir + ` ` + dir + `.old; mkdir ` + dir + `; touch ` + dir + `/NEW; __selfide_fix_pwd; ls`
	cmd := exec.Command("/bin/zsh", "-i", "-c", script)
	cmd.Env = append(os.Environ(), zshEnv("/bin/zsh", os.Environ())...)
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "NEW") {
		t.Fatalf("%v %s", err, out)
	}
}
