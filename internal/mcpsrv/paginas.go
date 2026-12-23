package mcpsrv

// Seguir lo que una herramienta corta: un agente no tiene web. La herramienta acepta «cursor» (el next_cursor de la API, que es
// opaco) y la respuesta dice con qué argumento repetirla. get_review, get_issue y get_discussion juntan varias cosas: al seguir
// llega solo la parte pedida.

import (
	"context"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// cursorInput es el argumento para seguir una lista.
type cursorInput struct {
	Cursor string `json:"cursor,omitempty" jsonschema:"cursor de la respuesta anterior"`
}

// listInput es la entrada de una lista sin filtros.
type listInput struct {
	cursorInput
	textInput
}

// nextPage dice cómo pedir lo que sigue; arg es el argumento de la misma herramienta que lo recibe.
func (t *text) nextPage(arg, next string) {
	if next != "" {
		t.line("(hay más: repite con %s=%q)", arg, next)
	}
}

// reviewRow es una revisión de un cambio @N.
type reviewRow struct {
	ID          string `json:"id"`
	State       string `json:"state"`
	Reviewer    string `json:"reviewer"`
	Kind        string `json:"kind"`
	Responsible string `json:"responsible"`
	Body        string `json:"body"`
	Open        bool   `json:"open"`
	Resolution  string `json:"resolution"`
	WithdrawnAt string `json:"withdrawn_at"`
}

func (t *text) review(r reviewRow) {
	state := enClaraF(r.State)
	if r.State == "concern" {
		state = "reparo resuelto"
		if r.Open {
			state = "reparo abierto (review_id " + r.ID + ")"
		}
	}
	if r.WithdrawnAt != "" {
		state = "visto bueno retirado (no cuenta)"
	}
	t.line("\nRevisión: %s", state)
	t.open()
	switch {
	case r.Kind != "agent":
		t.line("de @%s (persona):", t.inline(r.Reviewer, 80))
	case r.Responsible == "":
		t.line("de @%s (agente: no cuenta como visto bueno de una persona):", t.inline(r.Reviewer, 80))
	default:
		t.line("de @%s (agente de @%s: no cuenta como visto bueno de una persona):", t.inline(r.Reviewer, 80), t.inline(r.Responsible, 80))
	}
	// La nota de jig solo enlaza aquí: de un reparo abierto va el texto casi entero, no un resumen.
	limit := 1200
	if r.Open {
		limit = diffLimit
	}
	t.longMarkdown(r.Body, 0, limit, "review:"+r.ID)
	if r.Resolution != "" {
		t.line("Resuelto: %s", t.inline(r.Resolution, 300))
	}
	t.close()
}

// writeReviews escribe las revisiones de un @N desde cursor. Vienen de la más vieja a la más nueva y la API corta la página por
// tamaño: se siguen hasta 100 por llamada, porque lo que no se lea puede ser un reparo abierto.
func (s *session) writeReviews(ctx context.Context, t *text, sheet, cursor string) error {
	for shown := 0; ; {
		var rv page[reviewRow]
		s.drop()
		if err := s.get(ctx, withCursor(sheet+"/reviews?limit=100", cursor), &rv); err != nil {
			return err
		}
		for _, r := range rv.Data {
			t.review(r)
		}
		shown += len(rv.Data)
		if rv.Next == "" || len(rv.Data) == 0 || shown >= 100 {
			t.nextPage("reviews_cursor", rv.Next)
			return nil
		}
		cursor = rv.Next
	}
}

// writeThreads escribe una página de la conversación de un cambio o una propuesta; con threadID, las respuestas de ese hilo.
func (s *session) writeThreads(ctx context.Context, t *text, comments, threadID, cursor string) error {
	path := comments + "?limit=30"
	if threadID != "" {
		path += "&thread_id=" + url.QueryEscape(threadID)
	}
	var th page[thread]
	s.drop()
	if err := s.get(ctx, withCursor(path, cursor), &th); err != nil {
		return err
	}
	for _, h := range th.Data {
		where := ""
		if len(h.Comments) > 0 && h.Comments[0].Anchor != nil {
			a := h.Comments[0].Anchor
			where = ", en una línea (" + a.Side + ")"
			if a.Start > 0 {
				where = ", en un rango (" + a.Side + ")"
			}
			if a.Line == 0 {
				where = ", sobre el archivo entero"
			}
			if a.Cell > 0 {
				where = ", en la celda o fila " + strconv.Itoa(a.Cell) + " (" + a.Side + ")"
			}
			// Al volver a revisar, sus números de línea son los de aquella versión, no los de la actual.
			if a.Tx > 0 && strings.Contains(comments, "/proposals/") {
				where += " de la versión " + strconv.FormatUint(a.Tx, 10)
			}
		}
		done := ""
		if h.Resolved {
			done = ", resuelto"
		}
		t.line("\nHilo %s%s%s:", h.ID, where, done)
		if len(h.Comments) > 0 && h.Comments[0].Anchor != nil {
			t.open()
			switch a := h.Comments[0].Anchor; {
			case a.Line == 0:
				t.line("%s", t.path(a.Path))
			case a.Start > 0:
				t.line("%s:%d-%d", t.path(a.Path), a.Start, a.Line)
			default:
				t.line("%s:%d", t.path(a.Path), a.Line)
			}
			t.close()
		}
		for _, c := range h.Comments {
			t.line(" Comentario %s, %s:", c.ID, day(c.CreatedAt))
			t.open()
			t.line("de %s:", t.who(c.Author))
			t.longMarkdown(c.Body, 0, 1000, h.ID+"/"+c.ID)
			t.close()
		}
		if h.MoreReplies > 0 && threadID == "" {
			t.line(" (%d respuestas más: repite con thread_id=%q)", h.MoreReplies, h.ID)
		}
	}
	th.more(t)
	return nil
}

// reviewPage sigue una parte cortada de get_review, sin repetir la ficha ni los diffs.
func (s *session) reviewPage(ctx context.Context, base string, in reviewInput) (string, error) {
	if in.Missing || in.Since != "" {
		return "", errors.New("cursor, reviews_cursor y thread_id no van con missing ni since")
	}
	sheet := base + "/proposals/" + strconv.Itoa(in.Proposal)
	if in.Change > 0 {
		sheet = base + "/changes/" + strconv.FormatUint(in.Change, 10)
	}
	t := newText(ctx, in.textInput)
	if in.ReviewsCursor != "" {
		if in.Change == 0 || in.Cursor != "" || in.ThreadID != "" {
			return "", errors.New("reviews_cursor va con change, sin cursor ni thread_id")
		}
		if err := s.writeReviews(ctx, t, sheet, in.ReviewsCursor); err != nil {
			return "", err
		}
	} else if err := s.writeThreads(ctx, t, sheet+"/comments", in.ThreadID, in.Cursor); err != nil {
		return "", err
	}
	return t.finish(), nil
}

// commentsPage es la conversación de un issue o una discusión de 20 en 20 desde el principio: lo que la ficha omite, con las
// imágenes que enseña cada comentario.
func (s *session) commentsPage(ctx context.Context, sheet, cursor string, in textInput) (string, error) {
	var d struct {
		URL    string    `json:"url"`
		Thread []comment `json:"thread"`
		Next   string    `json:"thread_next_cursor"`
	}
	if err := s.get(ctx, withCursor(sheet+"?limit=20", cursor), &d); err != nil {
		return "", err
	}
	t := newText(ctx, in)
	t.inProject(d.URL)
	if len(d.Thread) == 0 {
		t.line("No hay comentarios.")
	}
	for _, c := range d.Thread {
		arrow := ""
		if c.Reply {
			arrow = "↳ "
		}
		t.line("\n%sComentario %s, %s:", arrow, c.ID, c.CreatedAt.Format(time.DateOnly))
		t.open()
		t.line("de %s:", t.who(c.Author))
		t.longMarkdown(c.Body, 0, 1200, c.ID)
		t.close()
		s.issueImages(ctx, t, c.Body)
	}
	t.nextPage("cursor", d.Next)
	return t.finish(), nil
}
