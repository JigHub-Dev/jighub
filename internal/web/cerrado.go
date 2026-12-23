package web

import (
	"net/http"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
)

// Con JIGHUB_PROJECT_CREATION=admin (internal/authz/codigo.go) crear proyectos y escribir en ellos está cerrado a todos menos a la
// administración de la instalación. Quien rechaza es el servicio; aquí solo se dice con una frase donde iría cada botón.

// refuseClosed responde la página con la frase y dice si lo hizo: 200 al mirar, 403 al enviar.
func (s *Server) refuseClosed(w http.ResponseWriter, r *http.Request, up *store.User) bool {
	if !vbase.CodeClosed(r.Context()) {
		return false
	}
	pg := vbase.Page{Title: "Pronto"}
	if up != nil {
		pg = s.pageFor(w, r, *up, "Pronto", "proyectos")
	}
	status := http.StatusOK
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		status = http.StatusForbidden
	}
	s.render(w, r, status, vbase.ClosedPage(pg))
	return true
}

// refuseFull responde, con el disco del servidor casi lleno, en lugar de lo que iba a ocuparlo: 200 al mirar, 503 al enviar.
func (s *Server) refuseFull(w http.ResponseWriter, r *http.Request, up *store.User) bool {
	if !authz.DiskFull() {
		return false
	}
	pg := vbase.Page{Title: "Disco casi lleno"}
	if up != nil {
		pg = s.pageFor(w, r, *up, pg.Title, "proyectos")
	}
	status := http.StatusOK
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		status = http.StatusServiceUnavailable
	}
	s.render(w, r, status, vbase.FullPage(pg))
	return true
}

// growing envuelve las pantallas de un proyecto que ocupan disco (derivar).
func (s *Server) growing(h func(http.ResponseWriter, *http.Request, vbase.ProjectRef, *store.User)) func(http.ResponseWriter, *http.Request, vbase.ProjectRef, *store.User) {
	return func(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, up *store.User) {
		if !s.refuseFull(w, r, up) {
			h(w, r, ref, up)
		}
	}
}

// opening envuelve las pantallas de cuenta que crean o traen proyectos.
func (s *Server) opening(h acctFn) acctFn {
	return func(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
		if !s.refuseClosed(w, r, &u) && !s.refuseFull(w, r, &u) {
			h(w, r, u, c)
		}
	}
}

// openingProject es opening para las pantallas de un proyecto que derivan o editan.
func (s *Server) openingProject(h func(http.ResponseWriter, *http.Request, vbase.ProjectRef, *store.User)) func(http.ResponseWriter, *http.Request, vbase.ProjectRef, *store.User) {
	return func(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, up *store.User) {
		if !s.refuseClosed(w, r, up) {
			h(w, r, ref, up)
		}
	}
}
