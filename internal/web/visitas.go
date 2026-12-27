package web

// «N comentarios nuevos desde tu última visita» en issues, propuestas y discusiones (internal/visitas).

import (
	"context"
	"log/slog"
	"net/http"

	"jighub/internal/conv"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/visitas"
	"jighub/internal/web/vistas/vbase"
)

// visit apunta la visita, marca en c los comentarios nuevos y devuelve el aviso; nil si no hay nada nuevo. Un fallo no tumba
// la página.
func (s *Server) visit(ctx context.Context, u *store.User, sub conv.Subject, c *conv.Conversation) *vbase.UnseenVM {
	return markUnseen(s.visitNow(ctx, u, sub), c)
}

// visitNow apunta la visita y trae lo nuevo desde la anterior; vacío sin sesión o si falla.
func (s *Server) visitNow(ctx context.Context, u *store.User, sub conv.Subject) (got visitas.Unseen) {
	if u == nil {
		return got
	}
	got, err := visitas.New(s.q).Visit(ctx, sub, u.ID)
	if err != nil {
		slog.WarnContext(ctx, "no se pudo apuntar la visita a la conversación", "error", err)
		return visitas.Unseen{}
	}
	return got
}

// markUnseen marca en la conversación lo que visitNow dice que es nuevo.
func markUnseen(got visitas.Unseen, c *conv.Conversation) *vbase.UnseenVM {
	if got.Total == 0 || len(got.Comments) == 0 {
		return nil
	}
	mark := func(x *conv.Comment) { x.Unseen = !x.Mine && !x.Deleted && x.CreatedAt.After(got.Since) }
	thread := func(t *conv.Thread) {
		mark(&t.Root)
		for i := range t.Replies {
			mark(&t.Replies[i])
		}
	}
	for _, e := range c.Entries {
		if e.Thread != nil {
			thread(e.Thread)
		}
	}
	for i := range c.Lines {
		thread(&c.Lines[i])
	}
	return &vbase.UnseenVM{Count: got.Total, First: got.Comments[0].ID.String()}
}

// unseenIn son los comentarios nuevos por número en las conversaciones de un tipo. Sin cuenta o si falla, ninguno.
func (s *Server) unseenIn(ctx context.Context, ref vbase.ProjectRef, u *store.User, kind string) map[int]int {
	if u == nil {
		return nil
	}
	got, err := visitas.New(s.q).Unread(ctx, ref.Project.ID, u.ID, kind == "discussion" && s.canModerate(ctx, u, ref))
	if err != nil {
		slog.WarnContext(ctx, "no se pudo leer lo nuevo de la lista", "error", err)
		return nil
	}
	return visitas.ByNumber(got, kind)
}

// discussionsMarkRead da por vistas todas las discusiones del proyecto de quien lo pide.
func (s *Server) discussionsMarkRead(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	err := visitas.New(s.q).MarkAll(r.Context(), ref.Project.ID, u.ID, "discussion")
	s.finish(w, r, ref.Base()+"/discusiones", err, textos.EnjambreAccesoDiscusionesLeidas.T(r.Context()))
}
