package agent

import (
	"strings"
	"testing"
)

func TestFactoryParseFeatures(t *testing.T) {
	wrap := func(j string) string { return "plan\n```json\n" + j + "\n```\n" }
	cases := []struct {
		name, in string
		n        int
		err      string
	}{
		{"ok", wrap(`{"features":[{"id":"f1","title":"A","request":"a","dependsOn":[]},{"id":"f2","title":"B","request":"b","dependsOn":["f1"]}]}`), 2, ""},
		{"no block", "nothing", 0, "no ```json"},
		{"bad json", wrap(`{`), 0, "invalid"},
		{"empty", wrap(`{"features":[]}`), 0, "empty"},
		{"dup", wrap(`{"features":[{"id":"a","request":"x"},{"id":"a","request":"y"}]}`), 0, "duplicate"},
		{"unknown dep", wrap(`{"features":[{"id":"a","request":"x","dependsOn":["z"]}]}`), 0, "unknown"},
		{"cycle", wrap(`{"features":[{"id":"a","request":"x","dependsOn":["b"]},{"id":"b","request":"y","dependsOn":["a"]}]}`), 0, "cycle"},
		{"self", wrap(`{"features":[{"id":"a","request":"x","dependsOn":["a"]}]}`), 0, "itself"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f, err := ParseFeatures(c.in)
			if c.err == "" {
				if err != nil || len(f) != c.n {
					t.Fatalf("got %v, %v", f, err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), c.err) {
				t.Fatalf("want error %q, got %v", c.err, err)
			}
		})
	}
}

func TestFactoryNextReady(t *testing.T) {
	feats := []Feature{{ID: "a"}, {ID: "b", DependsOn: []string{"a"}}, {ID: "c"}, {ID: "d"}}
	cases := []struct {
		name   string
		status map[string]string
		max    int
		want   string
	}{
		{"start all free", map[string]string{}, 5, "a,c,d"},
		{"limit", map[string]string{}, 2, "a,c"},
		{"running counts", map[string]string{"a": "running"}, 2, "c"},
		{"dep done", map[string]string{"a": "done", "c": "done", "d": "running"}, 3, "b"},
		{"dep failed", map[string]string{"a": "failed"}, 5, "c,d"},
		{"zero max", map[string]string{}, 0, "a"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var ids []string
			for _, f := range NextReady(feats, c.status, c.max) {
				ids = append(ids, f.ID)
			}
			if got := strings.Join(ids, ","); got != c.want {
				t.Fatalf("got %q want %q", got, c.want)
			}
		})
	}
}

func TestFactoryAggregate(t *testing.T) {
	feats := []Feature{{ID: "a", Title: "A"}, {ID: "b", Title: "B"}, {ID: "c", Title: "C"}, {ID: "d", Title: "D"}}
	out := Aggregate(feats,
		map[string]string{"a": "done", "b": "failed", "c": "running"},
		map[string]string{"a": "ok\nfine", "b": "boom"})
	for _, w := range []string{"done a: A — ok fine", "failed b: B — boom", "running c: C", "queued d: D", "Summary: 1 done, 1 failed, 1 running, 1 queued of 4"} {
		if !strings.Contains(out, w) {
			t.Errorf("missing %q in:\n%s", w, out)
		}
	}
}
