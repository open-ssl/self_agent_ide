package macos

import "strings"

// dictationState accumulates the lines a speech helper process prints:
// "HYP:<text>" (current hypothesis), "TEXT:<text>" (finalized phrase), "ERR:<message>".
type dictationState struct {
	final []string
	hyp   string
	err   string
}

func (d *dictationState) feed(line string) {
	line = strings.TrimRight(line, "\r\n")
	switch {
	case strings.HasPrefix(line, "TEXT:"):
		if t := strings.TrimSpace(line[5:]); t != "" {
			d.final = append(d.final, t)
		}
		d.hyp = ""
	case strings.HasPrefix(line, "HYP:"):
		d.hyp = strings.TrimSpace(line[4:])
	case strings.HasPrefix(line, "ERR:"):
		d.err = strings.TrimSpace(line[4:])
	}
}

// partial is everything recognized so far, including the current hypothesis.
func (d *dictationState) partial() string {
	parts := append([]string(nil), d.final...)
	if d.hyp != "" {
		parts = append(parts, d.hyp)
	}
	return strings.Join(parts, " ")
}
