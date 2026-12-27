package mcpsrv

// Un texto largo llega cortado y dice con qué «text_from» sigue: «cuál@carácter». La herramienta que lo cortó lo acepta y
// devuelve solo ese texto desde ahí. Se cuenta sobre lo que se enseña (sin raw, lo que ve la web).

import (
	"context"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"time"

	"jighub/internal/issues"
	"jighub/internal/md"
)

type textFromInput struct {
	TextFrom string `json:"text_from,omitempty" jsonschema:"para seguir un texto cortado: el valor del aviso"`
}

// noteID es el «cuál» de una nota de incidente: su hora, que no cambia aunque entren otras.
func noteID(at time.Time) string { return "note:" + at.UTC().Format(time.RFC3339Nano) }

// restChunk es cuánto llega en cada trozo que se pide con text_from.
const restChunk = 10000

// splitTextFrom parte «cuál@carácter». Manda el último @: un nombre de archivo puede llevar otros.
func splitTextFrom(v string) (string, int, error) {
	k := strings.LastIndexByte(v, '@')
	if k > 0 {
		if from, err := strconv.Atoi(v[k+1:]); err == nil && from >= 0 {
			return v[:k], from, nil
		}
	}
	return "", 0, errors.New("«text_from» es el valor que dio el aviso de corte, como «body@4000»")
}

// part escribe, sangrado, lo que cabe en limit caracteres de s desde from; si sobra, dice con qué text_from sigue (id es «cuál»).
func (t *text) part(s string, from, limit int, id string) {
	r := []rune(strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n")))
	if from > 0 && from >= len(r) {
		t.line("No hay texto desde el carácter %d: tiene %d.", from, len(r))
		return
	}
	if len(r) == 0 {
		return
	}
	end := min(from+limit, len(r))
	for _, l := range strings.Split(breaks.Replace(string(r[from:end])), "\n") {
		t.line("  %s", l)
	}
	t.cutHint(len(r), end, id)
}

// cutHint dice con qué se sigue un texto del que van shown de sus total caracteres; nada si fue entero.
func (t *text) cutHint(total, shown int, id string) {
	if total <= shown {
		return
	}
	raw := ""
	if t.raw {
		raw = t.dice(" y raw=true")
	}
	t.line("[faltan %d caracteres: repite con text_from=%q%s]", total-shown, id+"@"+strconv.Itoa(shown), raw)
}

// logTail escribe el final de un registro, que es donde está el fallo; lo anterior se pide desde el principio con text_from.
func (t *text) logTail(s string, limit int) {
	if !t.raw {
		clean, removed := md.CopyableText(s)
		s, t.removed = clean, t.removed || removed
	}
	r := []rune(strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n")))
	if len(r) > limit {
		t.line("[antes van %d caracteres: desde el principio, con text_from=\"log@0\"]", len(r)-limit)
		r = r[len(r)-limit:]
	}
	t.indented(string(r), limit)
}

// longMarkdown es markdown para un texto que se puede seguir con text_from.
func (t *text) longMarkdown(s string, from, limit int, id string) {
	if !t.raw && s != "" {
		clean, removed, ok := issues.VisibleText(t.ctx, s, t.project)
		if !ok { // sin saber qué enseña la web no va nada
			t.line("  (no se pudo comprobar qué enseña la web: léelo en el enlace, o pide raw=true)")
			return
		}
		s, t.removed = clean, t.removed || removed
	}
	t.part(s, from, limit, id)
}

// longCode es code para un texto que se puede seguir con text_from.
func (t *text) longCode(s string, from, limit int, id string) {
	if !t.raw {
		clean, removed := md.CopyableText(s)
		s, t.removed = clean, t.removed || removed
	}
	t.part(s, from, limit, id)
}

// reviewTextRest sigue un texto cortado de get_review o trunk_status. sheet es la ruta del cambio o la propuesta y query, la de su
// ficha. «cuál» es body, notes, description, noteN (una nota de jig), review:id o hilo/comentario.
func (s *session) reviewTextRest(ctx context.Context, sheet, query, textFrom string, in textInput) (string, error) {
	id, from, err := splitTextFrom(textFrom)
	if err != nil {
		return "", err
	}
	missing := errors.New("aquí no hay ese texto: usa el valor de «text_from» tal como lo dio el aviso")
	t := newText(ctx, in)
	write := func(title, author, body string) {
		t.line("%s, desde el carácter %d:", title, from)
		t.open()
		if author != "" {
			t.line("de %s:", author)
		}
		t.longMarkdown(body, from, restChunk, id)
		t.close()
	}
	if threadID, commentID, ok := strings.Cut(id, "/"); ok {
		path := sheet + "/comments?limit=30&thread_id=" + url.QueryEscape(threadID)
		cursor := ""
		for pages := 0; pages < 100; pages++ {
			var th page[struct {
				Comments []struct {
					ID     string `json:"id"`
					Author person `json:"author"`
					Body   string `json:"body"`
				} `json:"comments"`
			}]
			s.drop()
			if err := s.get(ctx, withCursor(path, cursor), &th); err != nil {
				return "", err
			}
			for _, h := range th.Data {
				for _, c := range h.Comments {
					if c.ID == commentID {
						write("Comentario "+c.ID, t.who(c.Author), c.Body)
						return t.finish(), nil
					}
				}
			}
			if cursor = th.Next; cursor == "" {
				break
			}
		}
		return "", missing
	}
	if review, ok := strings.CutPrefix(id, "review:"); ok {
		cursor := ""
		for pages := 0; pages < 100; pages++ {
			var rv page[reviewRow]
			s.drop()
			if err := s.get(ctx, withCursor(sheet+"/reviews?limit=100", cursor), &rv); err != nil {
				return "", err
			}
			for _, r := range rv.Data {
				if r.ID == review {
					write("Revisión", "@"+t.inline(r.Reviewer, 80), r.Body)
					return t.finish(), nil
				}
			}
			if cursor = rv.Next; cursor == "" {
				break
			}
		}
		return "", missing
	}
	// La propuesta solo tiene body; lo demás es de la ficha de un @N, que es otra forma de respuesta.
	if id == "body" {
		var p struct {
			Body string `json:"body"`
			URL  string `json:"url"`
		}
		if err := s.get(ctx, sheet+query, &p); err != nil {
			return "", err
		}
		t.inProject(p.URL)
		if p.Body == "" {
			return "", missing
		}
		write("Descripción", "", p.Body)
		return t.finish(), nil
	}
	var d changeSheet
	if err := s.get(ctx, sheet+query, &d); err != nil {
		return "", err
	}
	t.inProject(d.URL)
	var body string
	switch {
	case id == "notes":
		body = d.Says.Notes
	case id == "description":
		body = d.Description
	default:
		n, err := strconv.Atoi(strings.TrimPrefix(id, "note"))
		if !strings.HasPrefix(id, "note") || err != nil || n < 0 || n >= len(d.JigNotes) {
			return "", missing
		}
		body = d.JigNotes[n].Text
	}
	if body == "" {
		return "", missing
	}
	write("Texto «"+id+"»", "", body)
	return t.finish(), nil
}

// threadTextRest sigue un texto cortado de la ficha de un issue o de una discusión: la descripción («body») o un comentario (su id).
func (s *session) threadTextRest(ctx context.Context, sheet, textFrom string, in textInput) (string, error) {
	id, from, err := splitTextFrom(textFrom)
	if err != nil {
		return "", err
	}
	type answer struct {
		URL    string    `json:"url"`
		Body   string    `json:"body"`
		Thread []comment `json:"thread"`
		Next   string    `json:"thread_next_cursor"`
	}
	var d answer
	if err := s.get(ctx, sheet+"?limit=100", &d); err != nil {
		return "", err
	}
	t := s.sheet(ctx, in)
	t.inProject(d.URL)
	if id == "body" {
		t.line("Descripción, desde el carácter %d:", from)
		t.open()
		t.longMarkdown(d.Body, from, restChunk, id)
		t.close()
		return t.finish(), nil
	}
	for pages := 0; ; pages++ {
		for _, c := range d.Thread {
			if c.ID != id {
				continue
			}
			t.line("Comentario %s, %s, desde el carácter %d:", c.ID, c.CreatedAt.Format(time.DateOnly), from)
			t.open()
			t.line("de %s:", t.who(c.Author))
			t.longMarkdown(c.Body, from, restChunk, id)
			t.close()
			return t.finish(), nil
		}
		if d.Next == "" || pages >= 100 {
			return "", errors.New("aquí no hay ningún comentario con ese id: usa el valor de «text_from» tal como lo dio el aviso")
		}
		next := d.Next
		d = answer{}
		s.drop()
		if err := s.get(ctx, sheet+"?limit=100&cursor="+url.QueryEscape(next), &d); err != nil {
			return "", err
		}
	}
}
