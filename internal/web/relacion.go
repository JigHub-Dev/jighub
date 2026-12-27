package web

import (
	"context"
	"log/slog"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/conv"
	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
)

// La relación con el proyecto de quien firma, junto a su nombre (internal/community/relacion.go).

// plazoRelaciones es lo más que una ficha espera por estas palabras.
const plazoRelaciones = 800 * time.Millisecond

// relacionesDe calcula las de las cuentas ids en la página del sujeto. Es un añadido: si falla o tarda, la página sale sin ellas.
func (s *Server) relacionesDe(ctx context.Context, ref vbase.ProjectRef, u *store.User, sub conv.Subject, ids []uuid.UUID) *community.Relations {
	if len(ids) == 0 {
		return nil
	}
	viewer := authz.Anonymous()
	if u != nil {
		var ok bool
		if viewer, ok = ctxActor(ctx); !ok {
			viewer = actorOf(u)
		}
	}
	ctx, cancel := context.WithTimeout(ctx, plazoRelaciones)
	defer cancel()
	out, err := s.com.RelationsOf(ctx, viewer, ref.Project, sub.Kind, sub.Key, ids)
	if err != nil {
		slog.WarnContext(ctx, "no se pudo leer la relación de los autores con el proyecto", "error", err)
		return nil
	}
	return out
}

// relaciones son las de quienes firman en la conversación cv y, si la página los nombra, en su cabecera (openers).
func (s *Server) relaciones(ctx context.Context, ref vbase.ProjectRef, u *store.User, sub conv.Subject, cv conv.Conversation, openers ...*uuid.UUID) *community.Relations {
	var ids []uuid.UUID
	add := func(id *uuid.UUID) {
		if id != nil {
			ids = append(ids, *id)
		}
	}
	thread := func(t conv.Thread) {
		add(t.Root.Author.ID)
		for _, c := range t.Replies {
			add(c.Author.ID)
		}
	}
	for _, id := range openers {
		add(id)
	}
	for _, e := range cv.Entries {
		if e.Thread != nil {
			thread(*e.Thread)
		}
	}
	for _, t := range cv.Lines {
		thread(t)
	}
	return s.relacionesDe(ctx, ref, u, sub, ids)
}

// conRelacionesJSON pone a los comentarios de los hilos por línea la relación de su autor, con una sola vuelta para todos.
func (s *Server) conRelacionesJSON(ctx context.Context, ref vbase.ProjectRef, u *store.User, sub conv.Subject, threads []jsonThread) {
	var ids []uuid.UUID
	for _, t := range threads {
		for _, c := range t.Comments {
			if c.AuthorID != nil {
				ids = append(ids, *c.AuthorID)
			}
		}
	}
	rel := s.relacionesDe(ctx, ref, u, sub, ids)
	for _, t := range threads {
		for i := range t.Comments {
			c := &t.Comments[i]
			r := rel.Comment(c.AuthorID, c.Creado)
			c.Rel, c.RelWhy = r.LabelIn(ctx), r.ExplainIn(ctx)
		}
	}
}
