package api

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/google/uuid"

	"jighub/internal/conv"
)

// Las conversaciones se leen por páginas en la base (conv.Plan…): primero se elige qué va, sin leer los textos, se aparta
// memoria por lo que pesa y solo entonces se lee.

// threadPage contesta los hilos de sub desde `cursor`, o con `thread_id` ese hilo con las respuestas que siguen.
func (a *API) threadPage(w http.ResponseWriter, r *http.Request, cs *conv.Service, sub conv.Subject) {
	limit, cursor, good := params(w, r)
	if !good {
		return
	}
	var plan conv.Plan
	var err error
	if raw := r.URL.Query().Get("thread_id"); raw != "" {
		root, perr := uuid.Parse(raw)
		if perr != nil {
			a.failConv(w, conv.ErrBadThread)
			return
		}
		var skip int64
		if cursor != "" {
			if skip, err = strconv.ParseInt(cursor, 10, 64); err != nil {
				failPage(w, conv.ErrBadCursor)
				return
			}
		}
		plan, err = cs.PlanReplies(r.Context(), sub, root, skip, limit)
	} else {
		var after *uuid.UUID
		if after, err = commentCursor(cursor); err == nil {
			plan, err = cs.PlanThreads(r.Context(), sub, after, limit)
		}
	}
	if err != nil {
		failPage(w, err)
		return
	}
	if r, good = a.talkSized(w, r, plan.Bytes, plan.Rows); !good {
		return
	}
	threads, err := cs.ReadThreads(r.Context(), sub, conv.Viewer{}, plan)
	if err != nil {
		failPage(w, err)
		return
	}
	page := Page[threadJSON]{Data: []threadJSON{}}
	for _, t := range threads {
		page.Data = append(page.Data, threadOf(t))
	}
	if plan.Next != "" {
		c := encodeCursor(plan.Next)
		page.NextCursor = &c
		setNextLink(w, r, c)
	}
	ok(w, page)
}

// commentCursor es el cursor de una lista de comentarios: el id del último que se entregó.
func commentCursor(cursor string) (*uuid.UUID, error) {
	if cursor == "" {
		return nil, nil
	}
	id, err := uuid.Parse(cursor)
	if err != nil {
		return nil, conv.ErrBadCursor
	}
	return &id, nil
}

func failPage(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, conv.ErrBadCursor):
		fail(w, http.StatusBadRequest, "invalid_cursor", "La lista cambió desde que empezaste a leerla: pídela desde el principio.")
	case errors.Is(err, conv.ErrNotFound), errors.Is(err, conv.ErrBadSubject):
		fail(w, http.StatusNotFound, "not_found", "No existe eso.")
	default:
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la conversación.")
	}
}
