package web

// Informes de estado de un tablero en la web (docs/diseno/INFORMES-DE-TABLERO.md): la lista, publicar y borrar.

import (
	"net/http"

	"jighub/internal/boards"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vtrabajo"
)

func (s *Server) boardStatusPage(w http.ResponseWriter, r *http.Request, c *boardCtx) {
	limit := pageLimit(r, boards.MaxStatusList)
	list, err := s.boards.svc.StatusUpdates(r.Context(), c.Board, limit+1) // uno de más dice si quedan
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer los informes", "Es un fallo nuestro; inténtalo de nuevo.")
		return
	}
	write := c.Edit && !c.Board.Closed()
	vm := vtrabajo.BoardStatusVM{Base: c.base(), Title: c.Board.Title, Updates: list, Write: write, Delete: write && c.Actor.IsHuman()}
	if len(list) > limit {
		vm.Updates, vm.More = list[:limit], moreHref(r, limit)
	}
	vm.Page = s.liteUser(w, r, c.User, "", "Informes de "+c.Board.Title, vbase.Crumb{Label: c.Org.Name, Href: "/" + c.Org.Slug},
		vbase.Crumb{Label: "Tableros", Href: "/" + c.Org.Slug + "/tableros"}, vbase.Crumb{Label: c.Board.Title, Href: c.base()}, vbase.Crumb{Label: "Informes"})
	s.render(w, r, http.StatusOK, vtrabajo.BoardStatusView(vm))
}

func (s *Server) boardStatusPost(w http.ResponseWriter, r *http.Request, c *boardCtx) {
	_, err := s.boards.svc.PostStatus(r.Context(), c.Board, c.conv(), boards.StatusInput{Status: r.FormValue("estado"), Body: r.FormValue("texto"),
		StartsOn: r.FormValue("inicio"), TargetOn: r.FormValue("fin")})
	s.boardDone(w, r, c, err, "Informe publicado.")
}

func (s *Server) boardStatusDelete(w http.ResponseWriter, r *http.Request, c *boardCtx) {
	id, ok := uuidParam(r, "id")
	if !ok || !c.Actor.IsHuman() {
		s.boardFail(w, r, c, boards.ErrUpdate, http.StatusNotFound)
		return
	}
	s.boardDone(w, r, c, s.boards.svc.DeleteStatus(r.Context(), c.Board, id), "Informe borrado.")
}
