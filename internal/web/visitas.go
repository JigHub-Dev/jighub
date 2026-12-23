package web

// «N comentarios nuevos desde tu última visita» en issues, propuestas y discusiones (internal/visitas).

import (
	"context"
	"log/slog"
	"net/http"

	"jighub/internal/conv"
	"jighub/internal/store"
	"jighub/internal/visitas"
)

// UnseenVM es el aviso sobre la línea de tiempo.
type UnseenVM struct {
	Count int
	First string // id del primer comentario nuevo
}

// visit apunta la visita, marca en c los comentarios nuevos y devuelve el aviso; nil si no hay nada nuevo. Un fallo no tumba
// la página.
func (s *Server) visit(ctx context.Context, u *store.User, sub conv.Subject, c *conv.Conversation) *UnseenVM {
	if u == nil {
		return nil
	}
	got, err := visitas.New(s.q).Visit(ctx, sub, u.ID)
	if err != nil {
		slog.WarnContext(ctx, "no se pudo apuntar la visita a la conversación", "error", err)
		return nil
	}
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
	return &UnseenVM{Count: got.Total, First: got.Comments[0].ID.String()}
}

// unseenIn son los comentarios nuevos por número en las conversaciones de un tipo. Sin cuenta o si falla, ninguno.
func (s *Server) unseenIn(ctx context.Context, ref ProjectRef, u *store.User, kind string) map[int]int {
	if u == nil {
		return nil
	}
	got, err := visitas.New(s.q).Unread(ctx, ref.Project.ID, u.ID)
	if err != nil {
		slog.WarnContext(ctx, "no se pudo leer lo nuevo de la lista", "error", err)
		return nil
	}
	return visitas.ByNumber(got, kind)
}

// discussionsMarkRead da por vistas todas las discusiones del proyecto de quien lo pide.
func (s *Server) discussionsMarkRead(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	err := visitas.New(s.q).MarkAll(r.Context(), ref.Project.ID, u.ID, "discussion")
	s.finish(w, r, ref.Base()+"/discusiones", err, "Discusiones marcadas como leídas.")
}
