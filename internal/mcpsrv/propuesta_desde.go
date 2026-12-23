package mcpsrv

import (
	"context"
	"net/url"
	"strconv"
	"strings"
)

// proposalSince es get_review con `since`: solo lo que cambió desde una versión anterior (GET …/proposals/{n}/diff?since=…).
func (s *session) proposalSince(ctx context.Context, base string, in reviewInput) (string, error) {
	var d struct {
		Number  int      `json:"number"`
		Version int      `json:"version"`
		Since   int      `json:"since"`
		Diff    string   `json:"diff"`
		Omitted []string `json:"omitted"`
		Mixed   []string `json:"mixed"`
		Hidden  int      `json:"hidden_lines"`
		Only    []string `json:"space_only"`
	}
	q := url.Values{"since": {strings.TrimSpace(in.Since)}}
	if in.Path != "" {
		q.Set("path", in.Path)
	}
	in.trimInput.set(q)
	if err := s.get(ctx, base+"/proposals/"+strconv.Itoa(in.Proposal)+"/diff?"+q.Encode(), &d); err != nil {
		return "", err
	}
	t := newText(ctx, in.textInput)
	if in.DiffFrom > 1 {
		t.diffPage([]diffPart{{"", d.Diff}}, in.DiffFrom)
		return t.finish(), nil
	}
	if d.Since == d.Version {
		t.line("Propuesta #%d: no cambió nada, la versión %d es la actual.", d.Number, d.Version)
		return t.finish(), nil
	}
	t.line("Propuesta #%d: lo que cambió de la versión %d a la %d.", d.Number, d.Since, d.Version)
	if n := spaceNote(d.Hidden, false); n != "" {
		t.line("%s", n)
	}
	// Las rutas y el diff los escribió quien propone.
	t.open()
	for _, p := range d.Only {
		t.line("Solo cambió en espacios, sin diff: %s", t.path(p))
	}
	for _, p := range d.Omitted {
		t.line("Sin diff (binario, demasiado grande o ilegible): %s", t.path(p))
	}
	for _, p := range d.Mixed {
		t.line("El tronco también lo cambió, su diff trae líneas ajenas: %s", t.path(p))
	}
	if d.Diff == "" && len(d.Omitted) == 0 {
		t.line("Los archivos quedan igual.")
	}
	t.close()
	t.diffPage([]diffPart{{"", d.Diff}}, 1)
	return t.finish(), nil
}
