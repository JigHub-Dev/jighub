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
