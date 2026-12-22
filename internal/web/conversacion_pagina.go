package web

import (
	"net/http"
	"strconv"

	"github.com/google/uuid"

	"jighub/internal/conv"
	"jighub/internal/review"
)

// Una conversación larga llega a la página por tramos (conv.LoadPage). La dirección dice cuál: `?tras=` sigue la línea de
// tiempo, `?hilo=&desde=` las respuestas de un hilo y `?comentario=` trae el de un enlace `#c-…` que no salió (shell.js).

// convRequest es el tramo que pide la dirección de r; lo que no se entiende se pasa por alto.
func convRequest(r *http.Request) conv.PageRequest {
	q := r.URL.Query()
	var out conv.PageRequest
	out.After, _ = strconv.ParseInt(q.Get("tras"), 10, 64)
	out.Replies, _ = strconv.ParseInt(q.Get("desde"), 10, 64)
	if id, err := uuid.Parse(q.Get("comentario")); err == nil {
		out.Comment = &id
	}
	if id, err := uuid.Parse(q.Get("hilo")); err == nil {
		out.Thread = &id
	}
	return out
}

// reviewRequest es el tramo de revisiones que pide la dirección de r: `?rtras=` sigue la lista y `?revision=` trae la de un
// enlace `#rev-…` (shell.js).
func reviewRequest(r *http.Request) review.PageRequest {
	q := r.URL.Query()
	var out review.PageRequest
	out.After, _ = strconv.ParseInt(q.Get("rtras"), 10, 64)
	if id, err := uuid.Parse(q.Get("revision")); err == nil {
		out.Review = &id
	}
	return out
}

// reviewsHref sigue las revisiones tras el puesto after, en la pestaña de revisión del cambio base.
func reviewsHref(base string, after int64) string {
	return base + "/revision?rtras=" + strconv.FormatInt(after, 10) + "#revision"
}

// reviewGap es el tramo sin cargar que va antes de la revisión i.
func reviewGap(gaps []review.Gap, i int) (review.Gap, bool) {
	for _, g := range gaps {
		if g.Before == i {
			return g, true
		}
	}
	return review.Gap{}, false
}

// entriesHref es la dirección que sigue la línea de tiempo tras el puesto after, en la página base.
func entriesHref(base string, after int64) string {
	return base + "?tras=" + strconv.FormatInt(after, 10) + "#conversacion"
}

// moreRepliesHref sigue las respuestas del hilo root tras el puesto after.
func moreRepliesHref(base string, root uuid.UUID, after int64) string {
	return base + "?hilo=" + root.String() + "&desde=" + strconv.FormatInt(after, 10) + "#c-" + root.String()
}

// replyGap es el tramo sin cargar que va antes de la respuesta i del hilo.
func replyGap(t conv.Thread, i int) (conv.ReplyGap, bool) {
	for _, g := range t.Gaps {
		if g.Before == i {
			return g, true
		}
	}
	return conv.ReplyGap{}, false
}
