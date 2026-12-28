package shell

import (
	"reflect"
	"testing"
)

func TestCommandArgs(t *testing.T) {
	ps := []string{"-NoProfile", "-NonInteractive", "-Command", "echo hi"}
	cases := map[string][]string{
		"/bin/zsh": {"-c", "echo hi"},
		"/bin/sh":  {"-c", "echo hi"},
		"pwsh.exe": ps,
		`C:\Windows\System32\WindowsPowerShell\v1.0\powershell.exe`: ps,
		`C:\Windows\System32\cmd.exe`:                               {"/C", "echo hi"},
	}
	for sh, want := range cases {
		if got := CommandArgs(sh, "echo hi"); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: got %v want %v", sh, got, want)
		}
	}
}
