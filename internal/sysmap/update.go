package sysmap

import (
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"selfide/internal/gitx"
)

// The updater is a light read-only agent. It never writes files: it answers with node texts, and
// Apply validates and writes them atomically, then seals the hashes. A node the agent does not
// answer stays stale and is offered again on the next turn.

const (
	maxUpdateNodes = 10
	maxNodeFiles   = 40
	maxNodeDiff    = 5000
)

// UpdateInput: the task for the updater: stale nodes (text, files, the uncommitted diff of those
// files) and code that no node covers. refs lists the "unit:node" ids it is asked to rewrite;
// more is how many stale nodes did not fit into this round.
func UpdateInput(reps []UnitReport) (input string, refs []string, more int) {
	var b strings.Builder
	asked := 0
	for _, r := range reps {
		need := r.Need()
		if len(need) == 0 && len(r.Uncovered) == 0 {
			continue
		}
		u := r.Unit
		cfg := u.Config()
		fmt.Fprintf(&b, "<unit id=%q>\n", u.ID)
		if len(cfg.Dimensions) > 0 {
			b.WriteString("<dimensions>\n")
			for _, d := range cfg.Dimensions {
				fmt.Fprintf(&b, "- %s (%s): %s\n", d.ID, d.Title, strings.Join(d.Terms, ", "))
			}
			b.WriteString("</dimensions>\n")
		}
		b.WriteString("<index>\n" + Index(u) + "</index>\n")
		nodes := map[string]Node{}
		for _, n := range Load(u) {
			nodes[n.ID] = n
		}
		for _, id := range need {
			if asked >= maxUpdateNodes {
				more++
				continue
			}
			asked++
			n := nodes[id]
			refs = append(refs, u.ID+":"+id)
			cov, _ := Expand(r.files, n.Paths)
			fmt.Fprintf(&b, "<node id=%q reason=%q>\n<current>\n%s</current>\n", u.ID+":"+id, reasonOf(n), Render(n))
			b.WriteString("<files>\n")
			for i, f := range cov {
				if i >= maxNodeFiles {
					fmt.Fprintf(&b, "... and %d more\n", len(cov)-i)
					break
				}
				b.WriteString(f + "\n")
			}
			b.WriteString("</files>\n")
			if n.Hash != "" && len(cov) > 0 {
				args := append([]string{"diff", "HEAD", "--"}, cov[:min(len(cov), maxNodeFiles)]...)
				if d, err := gitx.Run(u.Path, 10*time.Second, args...); err == nil && strings.TrimSpace(d) != "" {
					if utf8.RuneCountInString(d) > maxNodeDiff {
						d = string([]rune(d)[:maxNodeDiff]) + "\n… diff cut here"
					}
					b.WriteString("<diff note=\"uncommitted changes of these files\">\n" + d + "</diff>\n")
				}
			}
			b.WriteString("</node>\n")
		}
		if len(r.Uncovered) > 0 {
			b.WriteString("<uncovered note=\"code that no node covers: add a node for each one that is a product section, ignore plumbing\">\n")
			for i, s := range r.Uncovered {
				if i >= 15 {
					break
				}
				b.WriteString(s + "\n")
			}
			b.WriteString("</uncovered>\n")
		}
		b.WriteString("</unit>\n")
	}
	return b.String(), refs, more
}

func reasonOf(n Node) string {
	if n.Hash == "" {
		return "new node without a hash: check its text against the code"
	}
	return "the code of this node changed since the text was written"
}

// Result of applying an updater's answer.
type Result struct {
	Updated   []string // rewritten, sealed
	Unchanged []string // confirmed up to date, sealed
	Created   []string // new nodes
	Failed    []string // answered but invalid: left stale
	Silent    []string // asked but not answered: left stale
}

var (
	nodeHeadRe = regexp.MustCompile(`(?m)^NODE[ \t]+(\S+)[ \t]*$`)
	fenceRe    = regexp.MustCompile("(?s)```[a-z]*\n(.*?)\n```")
)

// ParseAnswer splits an answer into "unit:node" → text ("" = UNCHANGED).
func ParseAnswer(answer string) map[string]string {
	out := map[string]string{}
	locs := nodeHeadRe.FindAllStringSubmatchIndex(answer, -1)
	for i, l := range locs {
		id := strings.Trim(answer[l[2]:l[3]], "`*")
		end := len(answer)
		if i+1 < len(locs) {
			end = locs[i+1][0]
		}
		body := strings.TrimSpace(answer[l[1]:end])
		switch {
		case strings.EqualFold(strings.SplitN(body, "\n", 2)[0], "UNCHANGED"):
			out[id] = ""
		case fenceRe.MatchString(body):
			out[id] = fenceRe.FindStringSubmatch(body)[1]
		default:
			out[id] = body
		}
	}
	return out
}

// Apply writes the updater's answer. asked: the "unit:node" refs the updater was given.
func Apply(units []Unit, answer string, asked []string) Result {
	var res Result
	got := ParseAnswer(answer)
	sealBy := map[string][]string{}
	askedSet := map[string]bool{}
	for _, a := range asked {
		askedSet[a] = true
	}
	for ref, text := range got {
		u, id, ok := splitRef(units, ref)
		if !ok || !ValidID(id) {
			res.Failed = append(res.Failed, ref)
			continue
		}
		old := ""
		if b, err := readFile(u.NodePath(id)); err == nil {
			old = b
		}
		if text == "" {
			if old == "" || !askedSet[ref] {
				res.Failed = append(res.Failed, ref)
				continue
			}
			res.Unchanged = append(res.Unchanged, ref)
			sealBy[u.ID] = append(sealBy[u.ID], id)
			continue
		}
		nn := Parse(id, text)
		if nn.Title == "" {
			res.Failed = append(res.Failed, ref)
			continue
		}
		// A rewrite by a model is not what a human confirmed.
		if old != "" {
			on := Parse(id, old)
			if on.Status == "confirmed" && (on.Body != nn.Body || len(on.Invariants) != len(nn.Invariants) || strings.Join(on.Paths, ",") != strings.Join(nn.Paths, ",")) {
				text = SetKey(text, "status", "inferred")
			}
		} else {
			text = SetKey(text, "status", "inferred")
		}
		if err := WriteText(u, id, text); err != nil {
			res.Failed = append(res.Failed, ref)
			continue
		}
		if old == "" {
			res.Created = append(res.Created, ref)
		} else {
			res.Updated = append(res.Updated, ref)
		}
		sealBy[u.ID] = append(sealBy[u.ID], id)
	}
	for _, u := range units {
		if ids := sealBy[u.ID]; len(ids) > 0 {
			_, _ = Seal(u, ids)
		}
	}
	for _, a := range asked {
		if _, ok := got[a]; !ok {
			res.Silent = append(res.Silent, a)
		}
	}
	return res
}

// Line: the result for the chat.
func (r Result) Line() string {
	var p []string
	if n := len(r.Updated); n > 0 {
		p = append(p, fmt.Sprintf("%d rewritten", n))
	}
	if n := len(r.Unchanged); n > 0 {
		p = append(p, fmt.Sprintf("%d still right", n))
	}
	if n := len(r.Created); n > 0 {
		p = append(p, fmt.Sprintf("%d new", n))
	}
	if n := len(r.Failed) + len(r.Silent); n > 0 {
		p = append(p, fmt.Sprintf("%d left stale", n))
	}
	return strings.Join(p, ", ")
}
