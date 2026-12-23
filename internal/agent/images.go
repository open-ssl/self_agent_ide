package agent

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"

	"selfide/internal/imgctx"
)

// ProcessObjects is the post-turn pass over loaded objects in a CLI session transcript (JSONL):
//   - base64 images (tool results and pasted images) over the limits are shrunk locally;
//   - a repeated image or document (same content) becomes a short note pointing at the first copy;
//   - identical bulky text tool results: only the latest copy stays, older ones become notes
//     (the latest one is what the agent works with).
//
// Sidechain lines and lines it does not understand stay as they are.
func ProcessObjects(data []byte, o imgctx.Options) ([]byte, imgctx.Stats) {
	var st imgctx.Stats
	o = o.Normalize()
	if !o.Enabled {
		return data, st
	}
	lines := bytes.Split(data, []byte("\n"))
	type tu struct{ name, path string }
	tools := map[string]tu{}
	docs := make([]map[string]any, len(lines))
	lastText := map[string]int{} // text hash → index of its latest occurrence
	for i, l := range lines {
		if len(bytes.TrimSpace(l)) == 0 || !bytes.Contains(l, []byte(`"type"`)) {
			continue
		}
		var d map[string]any
		if json.Unmarshal(l, &d) != nil {
			continue
		}
		if side, _ := d["isSidechain"].(bool); side {
			continue
		}
		docs[i] = d
		msg, _ := d["message"].(map[string]any)
		blocks, _ := msg["content"].([]any)
		for _, b := range blocks {
			blk, _ := b.(map[string]any)
			switch {
			case d["type"] == "assistant" && blk["type"] == "tool_use":
				id, _ := blk["id"].(string)
				n, _ := blk["name"].(string)
				in, _ := blk["input"].(map[string]any)
				p, _ := in["file_path"].(string)
				tools[id] = tu{n, p}
			case d["type"] == "user" && blk["type"] == "tool_result":
				if s, ok := blk["content"].(string); ok && len(s) >= dupTextMin {
					lastText[imgctx.Hash([]byte(s))] = i
				}
			}
		}
	}
	seen := map[string]string{} // content hash (original or shrunk) → label of the first copy
	for i, d := range docs {
		if d == nil || d["type"] != "user" {
			continue
		}
		msg, _ := d["message"].(map[string]any)
		blocks, ok := msg["content"].([]any)
		if !ok {
			continue
		}
		changed := false
		label := "a pasted image"
		// one object block (image/document) → its replacement (nil = keep)
		object := func(blk map[string]any, label string) map[string]any {
			src, _ := blk["source"].(map[string]any)
			b64, _ := src["data"].(string)
			if src["type"] != "base64" || b64 == "" {
				return nil
			}
			kind, _ := blk["type"].(string)
			h := imgctx.Hash([]byte(b64))
			if first, dup := seen[h]; dup {
				st.Duplicates++
				st.DupChars += len(b64)
				return noteBlock(fmt.Sprintf("[%s already loaded earlier in this session: %s (sha %s); duplicate removed by Self IDE]", kind, first, h))
			}
			seen[h] = label
			if kind != "image" {
				return nil
			}
			raw, err := base64.StdEncoding.DecodeString(b64)
			if err != nil {
				return nil
			}
			mt, _ := src["media_type"].(string)
			if len(b64) <= o.MaxBase64Chars/4 && !imgctx.OverSide(raw, o.MaxSide) {
				return nil
			}
			r, err := imgctx.Shrink(raw, mt, o)
			if err != nil || !r.Changed {
				if len(b64) > o.MaxBase64Chars {
					st.Warnings++
				}
				return nil
			}
			nb := base64.StdEncoding.EncodeToString(r.Data)
			nh := imgctx.Hash([]byte(nb))
			if first, dup := seen[nh]; dup { // the same picture, shrunk earlier
				st.Duplicates++
				st.DupChars += len(b64)
				return noteBlock(fmt.Sprintf("[image already loaded earlier in this session: %s (sha %s); duplicate removed by Self IDE]", first, nh))
			}
			seen[nh] = label
			st.Shrunk++
			st.SavedChars += len(b64) - len(nb)
			return map[string]any{"type": "image", "source": map[string]any{"type": "base64", "media_type": r.MediaType, "data": nb}}
		}
		for bi, b := range blocks {
			blk, _ := b.(map[string]any)
			switch blk["type"] {
			case "image", "document":
				if nb := object(blk, label); nb != nil {
					blocks[bi], changed = nb, true
				}
			case "tool_result":
				id, _ := blk["tool_use_id"].(string)
				t := tools[id]
				l := t.name + " result"
				if t.path != "" {
					l = t.path
				}
				switch c := blk["content"].(type) {
				case []any:
					for ci, x := range c {
						inner, _ := x.(map[string]any)
						if inner["type"] == "image" || inner["type"] == "document" {
							if nb := object(inner, l); nb != nil {
								c[ci], changed = nb, true
							}
						}
					}
				case string:
					if len(c) < dupTextMin {
						continue
					}
					if last, ok := lastText[imgctx.Hash([]byte(c))]; ok && last != i {
						st.Duplicates++
						st.DupChars += len(c)
						blk["content"] = fmt.Sprintf("[identical %s output repeated later in this session (~%.1fk chars); older copy removed by Self IDE]", t.name, float64(len(c))/1000)
						changed = true
					}
				}
			}
		}
		if changed {
			delete(d, "toolUseResult") // the raw copy (with its base64) is not needed for the API
			if out, err := json.Marshal(d); err == nil {
				lines[i] = out
			}
		}
	}
	if st.Shrunk+st.Duplicates == 0 {
		return data, st
	}
	return bytes.Join(lines, []byte("\n")), st
}

// dupTextMin: text results shorter than this are never deduplicated.
const dupTextMin = 2000

func noteBlock(s string) map[string]any { return map[string]any{"type": "text", "text": s} }
