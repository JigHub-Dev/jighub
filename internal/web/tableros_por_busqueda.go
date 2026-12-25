package web

import (
	"jighub/internal/web/vistas/vbase"
	"net/http"
	"strings"
)

// boardAddMatching añade al tablero los issues de un proyecto que cumplen una búsqueda (boards.Service.AddMatching).
func (s *Server) boardAddMatching(w http.ResponseWriter, r *http.Request, c *boardCtx) {
	slug := strings.TrimSpace(r.PostFormValue("proyecto"))
	projects, err := s.boardProjects(r.Context(), c)
	if err != nil {
		s.boardFail(w, r, c, err, http.StatusInternalServerError)
		return
	}
	for _, p := range projects {
		if p.Slug != slug || p.IssuesOff {
			continue
		}
		me := ""
		if c.User != nil {
			me = c.User.Handle
		}
		m, err := s.boards.svc.AddMatching(r.Context(), c.Board, convProject(vbase.ProjectRef{Org: c.Org, Project: p}), r.PostFormValue("buscar"), me, c.conv())
		if err != nil {
			s.boardDone(w, r, c, err, "")
			return
		}
		msg := "Añadí " + vbase.Plural(m.Added, "issue", "issues") + "."
		if m.Already > 0 {
			msg += " Ya estaban " + vbase.Plural(m.Already, "issue", "issues") + "."
		}
		if m.Remaining > 0 {
			msg += " Quedan " + vbase.Plural(m.Remaining, "issue", "issues") + ": repítelo para añadirlos."
		}
		s.boardDone(w, r, c, nil, msg)
		return
	}
	s.boardFail(w, r, c, errString("Elige un proyecto de la lista."), http.StatusUnprocessableEntity)
}
