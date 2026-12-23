package sysmap

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func write(t *testing.T, root, rel, text string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func fakeRepo(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
}

func TestDiscoverOneRepoIsOneUnit(t *testing.T) {
	root := t.TempDir()
	fakeRepo(t, root)
	write(t, root, "services/api/pyproject.toml", "")
	write(t, root, "services/web/package.json", "{}")
	us := Discover(root)
	if len(us) != 1 || us[0].Rel != "." {
		t.Fatalf("one repo with services = one unit (a section spans services), got %+v", us)
	}
}

func TestDiscoverNestedReposAreUnits(t *testing.T) {
	root := t.TempDir()
	fakeRepo(t, filepath.Join(root, "api"))
	fakeRepo(t, filepath.Join(root, "apps", "web"))
	write(t, root, "notes/readme.md", "")
	us := Discover(root)
	if len(us) != 2 || us[0].ID != "api" || us[1].ID != "apps-web" || us[1].Rel != "apps/web" {
		t.Fatalf("multi-repo folder: a unit per repo, got %+v", us)
	}
}

func TestDiscoverDeclaredUnitsInOneRepo(t *testing.T) {
	root := t.TempDir()
	fakeRepo(t, root)
	write(t, root, "bot/main.py", "x = 1\n")
	write(t, root, "site/app.ts", "export const a = 1\n")
	write(t, root, ".self_ide/map/map.json", `{"units":[{"id":"bot","path":"bot"},{"path":"site","title":"Site"},{"path":"missing"}]}`)
	us := Discover(root)
	if len(us) != 2 || us[0].ID != "bot" || us[1].ID != "site" || us[1].Title != "Site" {
		t.Fatalf("declared units (a missing one is dropped), got %+v", us)
	}
	if !strings.HasSuffix(us[0].MapDir(), filepath.FromSlash("bot/.self_ide/map")) {
		t.Fatalf("the map lives next to the unit's code: %s", us[0].MapDir())
	}
}

func TestParseRenderRoundTrip(t *testing.T) {
	n := Node{ID: "prices/matching", Title: "Сопоставление", Paths: []string{"web/Match.tsx", "api/match.py"}, Dims: []string{"direction"},
		Links: []string{"prices"}, Status: "confirmed", Hash: "abc", Body: "Сверка позиций.",
		Invariants: []Invariant{{"Позиции только своего направления", "tests/test_match.py"}, {"Без теста", ""}}}
	got := Parse(n.ID, Render(n))
	if got.Title != n.Title || len(got.Paths) != 2 || got.Dims[0] != "direction" || got.Status != "confirmed" || got.Hash != "abc" ||
		got.Body != n.Body || len(got.Invariants) != 2 || got.Invariants[0].Test != "tests/test_match.py" || got.Invariants[1].Test != "" {
		t.Fatalf("round trip: %+v", got)
	}
	y := Parse("a", "---\ntitle: A\npaths:\n  - x/y.py\n  - z\ndims: [skip]\n---\nbody\n")
	if len(y.Paths) != 2 || y.Paths[1] != "z" {
		t.Fatalf("yaml-style list: %+v", y.Paths)
	}
}

func TestSetKeyKeepsTheRest(t *testing.T) {
	src := "---\ntitle: T\nhash: old\nstatus: confirmed\n---\n\nбody  \n\n## Invariants\n- a\n"
	got := SetHash(src, "new")
	if got != strings.Replace(src, "hash: old", "hash: new", 1) {
		t.Fatalf("only the hash line changes:\n%s", got)
	}
	if !strings.Contains(SetHash("just text", "h"), "hash: h") {
		t.Fatal("a file without a header gets one")
	}
}

func project(t *testing.T) (Unit, string) {
	t.Helper()
	root := t.TempDir()
	fakeRepo(t, root)
	write(t, root, "web/pages/Prices.tsx", "export const Prices = () => 1\n")
	write(t, root, "web/pages/Match.tsx", "export const Match = () => 2\n")
	write(t, root, "api/prices.py", "def prices():\n    return 1\n")
	write(t, root, "api/orphan.py", "def lonely():\n    return 0\n")
	write(t, root, "tests/test_prices.py", "def test_a(): pass\n")
	write(t, root, ".self_ide/map/map.json", `{"dimensions":[{"id":"direction","title":"Направление","terms":["Кения","Голландия","KEN","NED"]}]}`)
	u := Discover(root)[0]
	for _, n := range []Node{
		{ID: "prices", Title: "Цены", Paths: []string{"web/pages/Prices.tsx", "api/prices.py"}, Dims: []string{"direction"}, Body: "Цены поставщиков."},
		{ID: "matching", Title: "Сопоставление", Paths: []string{"web/pages/Match.tsx"}, Dims: []string{"direction"}, Status: "confirmed",
			Invariants: []Invariant{{"Только свои позиции", ""}}},
	} {
		if err := Write(u, n); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := Seal(u, nil); err != nil {
		t.Fatal(err)
	}
	return u, root
}

func TestCheckFreshThenStale(t *testing.T) {
	u, root := project(t)
	r := CheckUnit(u)
	if !r.Fresh() || r.Nodes != 2 {
		t.Fatalf("just sealed: %+v", r)
	}
	if len(r.Uncovered) != 1 || r.Uncovered[0] != "api/orphan.py" {
		t.Fatalf("a file no node covers is reported, tests are not: %v", r.Uncovered)
	}
	if len(r.NoTest) != 1 || len(r.Unconfirmed) != 1 || r.Unconfirmed[0] != "prices" {
		t.Fatalf("soft findings: %+v", r)
	}

	// Comments, blank lines and trailing spaces do not stale a node; neither do tests.
	write(t, root, "api/prices.py", "# a note\n\ndef prices():   \n    return 1\n")
	write(t, root, "tests/test_prices.py", "def test_a(): assert 1\n")
	if r := CheckUnit(u); !r.Fresh() {
		t.Fatalf("comment/format/test-only edits keep the map fresh: %+v", r.Stale)
	}

	write(t, root, "api/prices.py", "def prices(direction):\n    return direction\n")
	r = CheckUnit(u)
	if len(r.Stale) != 1 || r.Stale[0] != "prices" {
		t.Fatalf("a code change stales exactly its node: %v", r.Stale)
	}
	if !strings.Contains(Summary([]UnitReport{r}), "1 stale") {
		t.Fatal(Summary([]UnitReport{r}))
	}

	if done, err := Seal(u, []string{"prices"}); err != nil || len(done) != 1 {
		t.Fatalf("seal: %v %v", done, err)
	}
	if r := CheckUnit(u); !r.Fresh() {
		t.Fatalf("sealed again: %+v", r)
	}

	// A deleted file is a change too.
	if err := os.Remove(filepath.Join(root, "web/pages/Match.tsx")); err != nil {
		t.Fatal(err)
	}
	r = CheckUnit(u)
	if len(r.Stale) != 1 || r.Stale[0] != "matching" || len(r.Missing) != 1 {
		t.Fatalf("deleted source: stale + broken path: %+v", r)
	}
}

func TestTouchedAndDirPaths(t *testing.T) {
	nodes := []Node{{ID: "a", Paths: []string{"web/pages"}}, {ID: "b", Paths: []string{"api/*.py"}}, {ID: "c"}}
	got := Touched(nodes, []string{"web/pages/New.tsx", "api/x.py"})
	if strings.Join(got, ",") != "a,b" {
		t.Fatalf("%v", got)
	}
}

func TestImpactByDimensionAndName(t *testing.T) {
	u, root := project(t)
	ids := func(text string) string {
		var out []string
		for _, h := range Impact(root, text) {
			out = append(out, h.Unit+":"+h.Node)
		}
		return strings.Join(out, ",")
	}
	// Declined forms still match: "Голландии" for the term "Голландия", "сопоставлении" for the node.
	if got := ids("Добавить поставки Голландии"); got != u.ID+":matching,"+u.ID+":prices" {
		t.Fatalf("the dimension crosses both nodes: %s", got)
	}
	if got := ids("Поправить опечатку в сопоставлении"); got != u.ID+":matching" {
		t.Fatalf("only the node named in the task: %s", got)
	}
	if got := ids("Поправить шрифт в шапке"); got != "" {
		t.Fatalf("nothing mentioned: %s", got)
	}
}

func TestImpactFollowsLinksBetweenUnits(t *testing.T) {
	root := t.TempDir()
	for _, d := range []string{"api", "web"} {
		fakeRepo(t, filepath.Join(root, d))
		write(t, root, d+"/app.py", "x = 1\n")
	}
	write(t, root, ".self_ide/map/map.json", `{"links":[{"from":"web","to":"api","kind":"http","note":"web calls the api"}]}`)
	web := Discover(root)[1]
	if err := Write(web, Node{ID: "cart", Title: "Cart", Paths: []string{"app.py"}}); err != nil {
		t.Fatal(err)
	}
	hits := Impact(root, "fix the cart")
	if len(hits) != 2 || hits[0].Unit != "api" || !strings.Contains(hits[0].Why, "linked to web") {
		t.Fatalf("a touched unit pulls in the unit it is linked to: %+v", hits)
	}
	if !Exists(root) {
		t.Fatal("a map in any unit counts")
	}
	if err := Refresh(root); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(root, ".self_ide/map/_index.md")); err != nil || !strings.Contains(string(b), "web → api") {
		t.Fatalf("root index: %v %s", err, b)
	}
	if IndexPath(root) != ".self_ide/map/_index.md" {
		t.Fatal(IndexPath(root))
	}
}

func TestUpdateInputAndApply(t *testing.T) {
	u, root := project(t)
	write(t, root, "api/prices.py", "def prices(direction):\n    return direction\n")
	reps := Check(root)
	in, refs, more := UpdateInput(reps)
	id := u.ID + ":prices"
	if len(refs) != 1 || refs[0] != id || more != 0 || !strings.Contains(in, "<node id=\""+id+"\"") || !strings.Contains(in, "api/orphan.py") {
		t.Fatalf("input: refs=%v\n%s", refs, in)
	}
	answer := "NODE " + id + "\n```md\n---\ntitle: Цены\npaths: web/pages/Prices.tsx, api/prices.py\ndims: direction\nstatus: confirmed\n---\nЦены по направлению.\n```\n" +
		"NODE " + u.ID + ":api\n---\ntitle: API\npaths: api\n---\nNew section.\n" +
		"NODE " + u.ID + ":../evil\n---\ntitle: x\n---\n"
	res := Apply(Discover(root), answer, refs)
	if len(res.Updated) != 1 || len(res.Created) != 1 || len(res.Failed) != 1 || len(res.Silent) != 0 {
		t.Fatalf("%+v", res)
	}
	r := CheckUnit(u)
	if !r.Fresh() {
		t.Fatalf("written nodes are sealed: %+v", r)
	}
	var prices Node
	for _, n := range Load(u) {
		if n.ID == "prices" {
			prices = n
		}
	}
	if prices.Body != "Цены по направлению." || prices.Hash == "" {
		t.Fatalf("%+v", prices)
	}

	// A confirmed node a model rewrites is no longer confirmed; "UNCHANGED" seals without touching the text.
	write(t, root, "web/pages/Match.tsx", "export const Match = () => 3\n")
	m := u.ID + ":matching"
	res = Apply(Discover(root), "NODE "+m+"\nUNCHANGED\n", []string{m})
	if len(res.Unchanged) != 1 || !CheckUnit(u).Fresh() {
		t.Fatalf("%+v", res)
	}
	if got := Load(u); got[0].ID != "api" && got[1].ID != "matching" {
		t.Fatalf("%+v", got)
	}
	write(t, root, "web/pages/Match.tsx", "export const Match = () => 4\n")
	res = Apply(Discover(root), "NODE "+m+"\n---\ntitle: Сопоставление\npaths: web/pages/Match.tsx\nstatus: confirmed\n---\nНовое.\n", []string{m})
	for _, n := range Load(u) {
		if n.ID == "matching" && n.Status != "inferred" {
			t.Fatalf("a model's rewrite drops the human confirmation: %+v", n)
		}
	}

	// Asked but not answered stays stale.
	write(t, root, "web/pages/Match.tsx", "export const Match = () => 5\n")
	res = Apply(Discover(root), "", []string{m})
	if len(res.Silent) != 1 || CheckUnit(u).Fresh() {
		t.Fatalf("%+v", res)
	}
}

func TestInitSkeleton(t *testing.T) {
	root := t.TempDir()
	fakeRepo(t, root)
	write(t, root, "services/api/a.py", "x = 1\n")
	write(t, root, "services/web/a.ts", "export const a = 1\n")
	write(t, root, "tools/run.go", "package main\n")
	u := Discover(root)[0]
	n, err := Init(u)
	if err != nil || n != 4 {
		t.Fatalf("services, services/api, services/web, tools: %d %v", n, err)
	}
	if _, err := Init(u); err == nil {
		t.Fatal("never overwrites an existing map")
	}
	r := CheckUnit(u)
	if !r.Fresh() || len(r.Uncovered) != 0 {
		t.Fatalf("the skeleton is sealed and covers every code file: %+v", r)
	}
	if b, err := os.ReadFile(filepath.Join(root, ".self_ide/map/_index.md")); err != nil || !strings.Contains(string(b), "`services/api`") {
		t.Fatalf("%v %s", err, b)
	}
}

func TestTaskContextGivesOnlyTheTouchedSections(t *testing.T) {
	root := t.TempDir()
	fakeRepo(t, root)
	write(t, root, "svc/ship/a.py", "x=1\n")
	write(t, root, "svc/price/b.py", "y=1\n")
	u := Discover(root)[0]
	if err := Write(u, Node{ID: "shipments", Title: "Shipments", Paths: []string{"svc/ship"}, Dims: []string{"direction"},
		Links: []string{"prices"}, Invariants: []Invariant{{Text: "margin is never negative", Test: "tests/test_margin.py"}}}); err != nil {
		t.Fatal(err)
	}
	if err := Write(u, Node{ID: "prices", Title: "Prices", Paths: []string{"svc/price"}}); err != nil {
		t.Fatal(err)
	}
	got := TaskContext(root, []string{"svc/ship/a.py"}, 1500)
	if !strings.Contains(got, "shipments") || !strings.Contains(got, "margin is never negative") || !strings.Contains(got, "related: prices") {
		t.Fatalf("the touched section's rules are missing: %q", got)
	}
	if strings.Contains(got, "- prices") {
		t.Fatalf("a section the files do not belong to must not be listed: %q", got)
	}
	if TaskContext(root, []string{"other/file.py"}, 1500) != "" || TaskContext(root, nil, 1500) != "" {
		t.Fatal("no node covers the files: nothing is added")
	}
}
