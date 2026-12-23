package web

// Informes de estado de un tablero en la web (docs/diseno/INFORMES-DE-TABLERO.md): la lista, publicar y borrar.

import (
	"net/http"
	"strings"
	"time"

	"jighub/internal/boards"
)

// BoardStatusVM es el dato de la página de informes.
type BoardStatusVM struct {
	Page
	Base, Title string
	Updates     []boards.StatusUpdate
	// Write: quien mira puede publicar (mantiene y el tablero está abierto). Borrar, además, es de una persona.
	Write  bool
	Delete bool
}

func statusTone(s string) string {
	switch s {
	case boards.StatusOffTrack:
		return "peligro"
	case boards.StatusAtRisk:
		return "aviso"
	}
	return ""
}

func statusIcon(s string) string {
	switch s {
	case boards.StatusOffTrack, boards.StatusAtRisk:
		return "triangle-alert"
	case boards.StatusInactive:
		return "clock"
	}
	return "circle-check"
}

// statusLines son los párrafos de un informe: texto tal cual, sin marcado.
func statusLines(body string) []string {
	var out []string
	for _, l := range strings.Split(body, "\n") {
		if strings.TrimSpace(l) != "" {
			out = append(out, l)
		}
	}
	return out
}

// statusDates es «del 1 ene 2027 al 3 feb 2027», o la que haya.
func statusDates(u boards.StatusUpdate, fecha func(time.Time) string) string {
	switch {
	case u.StartsOn != nil && u.TargetOn != nil:
		return "Del " + fecha(*u.StartsOn) + " al " + fecha(*u.TargetOn)
	case u.StartsOn != nil:
		return "Empezó el " + fecha(*u.StartsOn)
	case u.TargetOn != nil:
		return "Para el " + fecha(*u.TargetOn)
	}
	return ""
}

func (s *Server) boardStatusPage(w http.ResponseWriter, r *http.Request, c *boardCtx) {
	list, err := s.boards.svc.StatusUpdates(r.Context(), c.Board, boards.MaxStatusList)
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer los informes", "Es un fallo nuestro; inténtalo de nuevo.")
		return
	}
	write := c.Edit && !c.Board.Closed()
	vm := BoardStatusVM{Base: c.base(), Title: c.Board.Title, Updates: list, Write: write, Delete: write && c.Actor.IsHuman()}
	vm.Page = s.liteUser(w, r, c.User, "", "Informes de "+c.Board.Title, Crumb{Label: c.Org.Name, Href: "/" + c.Org.Slug},
		Crumb{Label: "Tableros", Href: "/" + c.Org.Slug + "/tableros"}, Crumb{Label: c.Board.Title, Href: c.base()}, Crumb{Label: "Informes"})
	s.render(w, r, http.StatusOK, boardStatusView(vm))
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
