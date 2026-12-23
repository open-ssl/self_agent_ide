package sysmap

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const cliUsage = `usage: <self-ide> --sysmap <command> [-C <folder>] [args]
  units                 the units of the folder (monorepo / multi-repo aware)
  status [--json]       freshness of every map: stale nodes, broken paths, uncovered code, invariants without tests
  stale                 nodes that must be rewritten ("unit:node", one per line); exit 1 when there are any
  seal [unit:node ...]  store the current source hash in the nodes (no ids = every stale node); run it after the node text is up to date
  init [unit]           write a skeleton map from the folder structure (only where no map exists)
  index                 regenerate the _index.md files
  impact <task text>    nodes the text probably touches (dimensions, names, linked units)`

// ref: "unit:node" or a bare node id when the folder has one unit.
func splitRef(units []Unit, ref string) (Unit, string, bool) {
	if i := strings.Index(ref, ":"); i > 0 {
		for _, u := range units {
			if u.ID == ref[:i] {
				return u, ref[i+1:], true
			}
		}
		return Unit{}, "", false
	}
	if len(units) == 1 {
		return units[0], ref, true
	}
	return Unit{}, "", false
}

// CLI runs `--sysmap`: the deterministic part of the map for agents and scripts. Returns the exit code.
func CLI(args []string, out, errw io.Writer) int {
	root := ""
	var rest []string
	for i := 0; i < len(args); i++ {
		if args[i] == "-C" && i+1 < len(args) {
			root = args[i+1]
			i++
			continue
		}
		rest = append(rest, args[i])
	}
	if len(rest) == 0 {
		fmt.Fprintln(errw, cliUsage)
		return 2
	}
	if root == "" {
		root, _ = os.Getwd()
	}
	root, _ = filepath.Abs(root)
	cmd, rest := rest[0], rest[1:]
	units := Discover(root)
	switch cmd {
	case "units":
		for _, u := range units {
			fmt.Fprintf(out, "%s\t%s\tmap=%v\n", u.ID, u.Rel, HasMap(u))
		}
	case "status":
		reps := Check(root)
		if len(rest) > 0 && rest[0] == "--json" {
			b, _ := json.MarshalIndent(reps, "", "  ")
			fmt.Fprintln(out, string(b))
			return 0
		}
		if len(reps) == 0 {
			fmt.Fprintln(out, "no map in this folder (run: init)")
			return 0
		}
		fmt.Fprintln(out, Summary(reps))
		for _, r := range reps {
			for _, id := range r.Need() {
				fmt.Fprintf(out, "stale: %s:%s\n", r.Unit.ID, id)
			}
			for _, s := range r.Missing {
				fmt.Fprintf(out, "broken path: %s:%s\n", r.Unit.ID, s)
			}
			for _, s := range r.Uncovered {
				fmt.Fprintf(out, "uncovered: %s:%s\n", r.Unit.ID, s)
			}
			for _, s := range r.NoTest {
				fmt.Fprintf(out, "no test: %s:%s\n", r.Unit.ID, s)
			}
		}
	case "stale":
		n := 0
		for _, r := range Check(root) {
			for _, id := range r.Need() {
				fmt.Fprintf(out, "%s:%s\n", r.Unit.ID, id)
				n++
			}
		}
		if n > 0 {
			return 1
		}
	case "seal":
		if len(rest) == 0 {
			for _, r := range Check(root) {
				done, err := Seal(r.Unit, nil)
				if err != nil {
					fmt.Fprintln(errw, err)
					return 1
				}
				for _, id := range done {
					fmt.Fprintf(out, "sealed %s:%s\n", r.Unit.ID, id)
				}
			}
			_ = Refresh(root)
			return 0
		}
		by := map[string][]string{}
		for _, ref := range rest {
			u, id, ok := splitRef(units, ref)
			if !ok {
				fmt.Fprintln(errw, "unknown node (use unit:node): "+ref)
				return 2
			}
			by[u.ID] = append(by[u.ID], id)
		}
		for _, u := range units {
			if ids := by[u.ID]; len(ids) > 0 {
				done, err := Seal(u, ids)
				if err != nil {
					fmt.Fprintln(errw, err)
					return 1
				}
				for _, id := range done {
					fmt.Fprintf(out, "sealed %s:%s\n", u.ID, id)
				}
			}
		}
		_ = Refresh(root)
	case "init":
		made := 0
		for _, u := range units {
			if len(rest) > 0 && rest[0] != u.ID {
				continue
			}
			n, err := Init(u)
			if err != nil {
				fmt.Fprintln(errw, err)
				continue
			}
			fmt.Fprintf(out, "%s: %d nodes\n", u.ID, n)
			made += n
		}
		if len(units) > 1 {
			_ = Refresh(root)
		}
		if made == 0 {
			return 1
		}
	case "index":
		if err := Refresh(root); err != nil {
			fmt.Fprintln(errw, err)
			return 1
		}
	case "impact":
		hits := Impact(root, strings.Join(rest, " "))
		for _, h := range hits {
			fmt.Fprintf(out, "%s:%s\t%s\n", h.Unit, h.Node, h.Why)
		}
	default:
		fmt.Fprintln(errw, cliUsage)
		return 2
	}
	return 0
}
