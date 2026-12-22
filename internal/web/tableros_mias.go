package web

import (
	"context"
	"net/http"

	"github.com/google/uuid"

	"jighub/internal/boards"
)

// Las vistas de tablero de cada persona (docs/diseno/VISTAS-DE-TABLERO-POR-PERSONA.md). La puerta de la organización va
// delante del mux (serveBoards) y boardLoad ya comprobó que el tablero se lee: perder el acceso las deja invisibles.

// boardMine añade a d las vistas propias de quien mira y dice si puede guardarlas.
func (s *Server) boardMine(ctx context.Context, c *boardCtx, d *boards.Data) (bool, error) {
	if c.User == nil || !s.boardAccess().CanKeepViews(ctx, c.Actor, c.Board) {
		return false, nil
	}
	return true, s.boards.svc.WithMine(ctx, d, c.User.ID)
}

// boardKeeper envuelve las escrituras de vistas propias: piden sesión y leer el tablero, no poder cambiarlo.
func (s *Server) boardKeeper(h func(w http.ResponseWriter, r *http.Request, c *boardCtx)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c, ok := s.boardLoad(w, r)
		if !ok {
			return
		}
		if c.User == nil {
			s.toLogin(w, r)
			return
		}
		if !s.boardAccess().CanKeepViews(r.Context(), c.Actor, c.Board) {
			s.boardFail(w, r, c, errString("No puedes guardar vistas en este tablero."), http.StatusForbidden)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
		if err := r.ParseForm(); err != nil {
			s.boardFail(w, r, c, boards.ErrViewTooBig, http.StatusRequestEntityTooLarge)
			return
		}
		h(w, r, c)
	}
}

func (s *Server) myViewAdd(w http.ResponseWriter, r *http.Request, c *boardCtx) {
	v, err := s.boards.svc.AddMyView(r.Context(), c.Board, c.User.ID, r.PostFormValue("nombre"), r.PostFormValue("tipo"), cfgFromForm(r))
	if err != nil {
		s.boardFail(w, r, c, err, http.StatusUnprocessableEntity)
		return
	}
	s.avisoSet(w, "ok", "Vista guardada. Solo la ves tú.")
	http.Redirect(w, r, c.base()+"?v="+v.ID.String(), http.StatusSeeOther)
}

// myViewDone termina una escritura sobre la vista de la ruta y vuelve a ella.
func (s *Server) myViewDone(w http.ResponseWriter, r *http.Request, c *boardCtx, write func(id uuid.UUID) error, ok string) {
	id, valid := uuidParam(r, "id")
	if !valid {
		s.notFound(w, r)
		return
	}
	if err := write(id); err != nil {
		s.boardFail(w, r, c, err, http.StatusUnprocessableEntity)
		return
	}
	s.avisoSet(w, "ok", ok)
	http.Redirect(w, r, c.base()+"?v="+id.String(), http.StatusSeeOther)
}

func (s *Server) myViewSave(w http.ResponseWriter, r *http.Request, c *boardCtx) {
	s.myViewDone(w, r, c, func(id uuid.UUID) error {
		return s.boards.svc.SaveMyView(r.Context(), c.Board, c.User.ID, id, cfgFromForm(r))
	}, "Vista guardada.")
}

func (s *Server) myViewRename(w http.ResponseWriter, r *http.Request, c *boardCtx) {
	s.myViewDone(w, r, c, func(id uuid.UUID) error {
		return s.boards.svc.RenameMyView(r.Context(), c.Board, c.User.ID, id, r.PostFormValue("nombre"))
	}, "Vista renombrada.")
}

func (s *Server) myViewDelete(w http.ResponseWriter, r *http.Request, c *boardCtx) {
	id, ok := uuidParam(r, "id")
	if !ok {
		s.notFound(w, r)
		return
	}
	if err := s.boards.svc.DeleteMyView(r.Context(), c.Board, c.User.ID, id); err != nil {
		s.boardFail(w, r, c, err, http.StatusUnprocessableEntity)
		return
	}
	s.avisoSet(w, "ok", "Vista borrada.")
	http.Redirect(w, r, c.base(), http.StatusSeeOther)
}

// myViewDefault elige en qué vista se abre el tablero; «vista» vacía vuelve a la primera.
func (s *Server) myViewDefault(w http.ResponseWriter, r *http.Request, c *boardCtx) {
	var id uuid.UUID
	msg := "El tablero vuelve a abrirse en su primera vista."
	if raw := r.PostFormValue("vista"); raw != "" {
		parsed, err := uuid.Parse(raw)
		if err != nil {
			s.boardFail(w, r, c, boards.ErrView, http.StatusUnprocessableEntity)
			return
		}
		id, msg = parsed, "El tablero se abrirá en esta vista."
	}
	s.boardDone(w, r, c, s.boards.svc.SetDefaultView(r.Context(), c.Board, c.User.ID, id), msg)
}
