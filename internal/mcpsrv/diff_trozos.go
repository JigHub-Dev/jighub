package mcpsrv

// El diff que lee quien revisa: numerado, para poder comentar una línea sin contar, y por trozos, para poder seguir uno que no
// cabe en una respuesta (diff_from).

import (
	"context"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"unicode/utf8"

	"jighub/internal/difftext"
	"jighub/internal/md"
)

// diffLineLimit corta una línea suelta (un archivo minificado) para que no se lleve la respuesta entera.
const diffLineLimit = 1000

// diffPart es un tramo de diff con su encabezado (vacío si no lleva).
type diffPart struct{ title, diff string }

// diffPage escribe, desde la línea from (desde 1), las líneas de los diffs que quepan en diffLimit. El texto es ajeno y va entre
// marcas; si queda algo, fuera de ellas dice con qué diff_from sigue.
func (t *text) diffPage(parts []diffPart, from int) {
	var rows []string
	for _, p := range parts {
		if p.title != "" {
			rows = append(rows, p.title)
		}
		diff := p.diff
		if !t.raw {
			clean, removed := md.CopyableText(diff)
			diff, t.removed = clean, t.removed || removed
		}
		for _, l := range difftext.Number(diff) {
			rows = append(rows, "  "+clip(l, diffLineLimit))
		}
	}
	if len(rows) == 0 {
		return
	}
	start := max(from, 1) - 1
	if start >= len(rows) {
		t.line("El diff tiene %d líneas: no hay nada desde la %d.", len(rows), from)
		return
	}
	end, size := start, 0
	for end < len(rows) {
		size += utf8.RuneCountInString(rows[end]) + 1
		if size > diffLimit && end > start {
			break
		}
		end++
	}
	t.open()
	for _, r := range rows[start:end] {
		t.line("%s", r)
	}
	t.close()
	switch {
	case end < len(rows):
		t.line("(el diff sigue: van las líneas %d a %d de %d; repite con diff_from=%d)", start+1, end, len(rows), end+1)
	case start > 0:
		t.line("(fin del diff: líneas %d a %d de %d)", start+1, end, len(rows))
	}
}

// changeDiffParts es el diff de path (un archivo o una carpeta) en el @N de sheet, recortado como pida trim.
func (s *session) changeDiffParts(ctx context.Context, t *text, sheet, path string, trim trimInput) ([]diffPart, error) {
	var d struct {
		Files []struct {
			Path   string `json:"path"`
			Diff   string `json:"diff"`
			Note   string `json:"note"`
			Hidden int    `json:"hidden_lines"`
			Only   bool   `json:"space_only"`
		} `json:"files"`
	}
	s.drop()
	if err := s.get(ctx, sheet+"/diff?path="+url.QueryEscape(path)+trim.suffix(), &d); err != nil {
		return nil, err
	}
	parts := make([]diffPart, 0, len(d.Files))
	for _, f := range d.Files {
		title := fmt.Sprintf("Diff de %s:", t.path(f.Path))
		if f.Note != "" {
			title += " " + t.inline(f.Note, 300)
		}
		if n := spaceNote(f.Hidden, f.Only); n != "" {
			title += " " + n
		}
		parts = append(parts, diffPart{title, f.Diff})
	}
	return parts, nil
}

// diffRest sigue el diff cortado de get_review, sin repetir la ficha ni la conversación.
func (s *session) diffRest(ctx context.Context, base string, in reviewInput) (string, error) {
	if in.Path == "" || in.Cells || in.Missing || in.Impact {
		return "", fmt.Errorf("diff_from va con path (o con since), sin cells, missing ni impact")
	}
	t := newText(ctx, in.textInput)
	if in.Change > 0 {
		parts, err := s.changeDiffParts(ctx, t, base+"/changes/"+strconv.FormatUint(in.Change, 10), in.Path, in.trimInput)
		if err != nil {
			return "", err
		}
		if len(parts) == 0 {
			t.line("Ese archivo no está entre los que cambió @%d.", in.Change)
		}
		t.diffPage(parts, in.DiffFrom)
		return t.finish(), nil
	}
	var p struct {
		Version int `json:"version"`
		Changes []struct {
			Path   string `json:"path"`
			Diff   string `json:"diff"`
			Hidden int    `json:"hidden_lines"`
			Only   bool   `json:"space_only"`
		} `json:"changes"`
		Incomplete []string `json:"incomplete"`
	}
	if err := s.get(ctx, base+"/proposals/"+strconv.Itoa(in.Proposal)+"?diff="+url.QueryEscape(in.Path)+in.trimInput.suffix(), &p); err != nil {
		return "", err
	}
	t.line("Propuesta #%d, versión %d.", in.Proposal, p.Version)
	for _, c := range p.Changes {
		if c.Path == in.Path {
			title := fmt.Sprintf("Diff de %s:", t.path(c.Path))
			if n := spaceNote(c.Hidden, c.Only); n != "" {
				title += " " + n
			}
			t.diffPage([]diffPart{{title, c.Diff}}, in.DiffFrom)
			return t.finish(), nil
		}
	}
	if slices.Contains(p.Incomplete, "los cambios") {
		t.unread(p.Incomplete)
		return t.finish(), nil
	}
	t.line("Ese archivo no está en la propuesta.")
	return t.finish(), nil
}
