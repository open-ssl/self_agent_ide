package safeguard

import (
	"reflect"
	"strings"
	"testing"

	"selfide/internal/defaults"
)

func TestClassify(t *testing.T) {
	al := defaults.BashAllowlist()
	allow := []string{
		"tail -n 100 /var/log/app.log",
		"cat a.log | grep ERROR | wc -l",
		"ssh prod 'tail -n 50 /var/log/nginx/error.log'",
		`psql -h db -c "SELECT count(*) FROM users"`,
		"git log --oneline 2>/dev/null",
		"git log 2>&1 | head",
	}
	deny := []string{
		"rm -rf /tmp/x", "ls && rm a", "ssh prod 'rm -rf /var/log'", `psql -c "DELETE FROM users"`,
		`psql -c "SELECT 1; DROP TABLE users"`, "echo hi > file.txt", "cat $(rm x)", "sed -i s/a/b/ f",
		"find . -delete", "curl -X POST http://x", "python script.py", "sudo cat /etc/shadow", "ls >> out.txt",
	}
	for _, c := range allow {
		if r := Classify(c, al); !r.Allow {
			t.Errorf("expected allow: %q (%s)", c, r.Reason)
		}
	}
	for _, c := range deny {
		if r := Classify(c, al); r.Allow {
			t.Errorf("expected deny: %q", c)
		}
	}
}

func TestSplitSegments(t *testing.T) {
	got := SplitSegments("grep 'a|b' f | wc -l")
	if want := []string{"grep 'a|b' f", "wc -l"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("got %q", got)
	}
}

func TestEditOnly(t *testing.T) {
	t.Setenv("SELF_IDE_EDIT_ONLY", "/a/plans/p.md")
	if !editOnlyAllows("Edit", "/a/plans/./p.md") || editOnlyAllows("Edit", "/a/other.md") || editOnlyAllows("Write", "/a/plans/p.md") {
		t.Fatal("only Edit of the plan file")
	}
	t.Setenv("SELF_IDE_EDIT_ONLY", "")
	if editOnlyAllows("Edit", "/a/plans/p.md") {
		t.Fatal("nothing without the env")
	}
}

var safeAllow = []string{"ls", "cat", "grep", "psql", "ssh", "git status", "docker ps"}

// The command from the chat: SQL in a here-document, sent through ssh → docker exec → sh -c → psql.
const prodQuery = `ssh ubuntu@db.example.com 'docker exec -i app-db sh -c "psql -U \$POSTGRES_USER -d \$POSTGRES_DB"' <<'SQL'
BEGIN READ ONLY;
WITH real AS (SELECT DISTINCT user_id FROM exchange_keys),
t AS (SELECT user_id, count(*) n FROM trades WHERE created_at > now() - interval '3 days' AND qty > 0 GROUP BY 1)
SELECT count(*) FROM t JOIN real USING (user_id) WHERE n > 0;
ROLLBACK;
SQL`

func TestHeredocAndWrappers(t *testing.T) {
	if r := Classify(prodQuery, safeAllow); !r.Allow {
		t.Fatalf("read-only SQL through ssh/docker exec/sh -c must pass: %s", r.Reason)
	}
	cases := map[string]string{
		// Writes hidden in the here-document are still caught.
		strings.Replace(prodQuery, "ROLLBACK;", "DELETE FROM trades;", 1): "read-only SQL",
		// docker exec does not whitelist what runs inside.
		`docker exec db rm -rf /data`:                        "modifies the system",
		`ssh h 'docker exec -i db sh -c "touch /x"'`:         "allowlist",
		`bash <<'EOF'` + "\nrm -rf /tmp/x\nEOF":              "modifies the system",
		`kubectl exec pod -- psql -c "UPDATE users SET a=1"`: "read-only",
		`cat <<EOF > out.txt` + "\nhello\nEOF":               "Writing to a file",
	}
	for cmd, want := range cases {
		if r := Classify(cmd, safeAllow); r.Allow || !strings.Contains(r.Reason, want) {
			t.Errorf("%q → %+v (want %q)", cmd, r, want)
		}
	}
	// Data for a non-shell, non-SQL reader is just data (here a comparison inside it is fine).
	if r := Classify("cat <<EOF\na > b\nEOF", safeAllow); !r.Allow {
		t.Fatalf("%+v", r)
	}
}

func TestAllowlistSuggestion(t *testing.T) {
	r := Classify(`ssh h 'docker exec -i db journalctl -u app'`, safeAllow)
	if r.Allow || !strings.Contains(r.Reason, "[allowlist: journalctl]") {
		t.Fatalf("%+v", r)
	}
	r = Classify(`kubectl get pods`, safeAllow)
	if !strings.Contains(r.Reason, "[allowlist: kubectl get]") {
		t.Fatalf("%+v", r)
	}
}
