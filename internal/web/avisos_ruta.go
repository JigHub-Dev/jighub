package web

// «Avisarme cuando cambie» un archivo o una carpeta (internal/pathwatch, docs/diseno/AVISOS-DE-RUTA.md): el botón de la historia
// de la ruta y la lista de lo que se sigue en el proyecto.

import (
	"errors"
	"net/http"

	"jighub/internal/pathwatch"
	"jighub/internal/store"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, _, p *http.ServeMux) {
		p.HandleFunc("GET /{org}/{proj}/avisos-de-ruta", s.project(s.pathWatchPage))
		p.HandleFunc("POST /{org}/{proj}/avisos-de-ruta", s.project(s.pathWatchSave))
	})
}

func (s *Server) pathWatches() *pathwatch.Service { return pathwatch.New(s.pool, s.q) }

type pathWatchVM struct {
	Page
	Base  string // la dirección de esta página
	Paths []pathWatchRow
	// Lo seguido dentro de los archivos (avisos_codigo.go), lo que viene escrito en la dirección y a dónde va el formulario.
	Code                                     []codeWatchRow
	CodeAction, PrePath, PreSymbol, PreLines string
}

type pathWatchRow struct{ Path, History string }

func (s *Server) pathWatchPage(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	if !s.relWatchGate(w, r, u) {
		return
	}
	paths, err := s.pathWatches().List(r.Context(), ref.Project.ID, u.ID)
	if err != nil {
		s.logErr(r, err)
		s.fail(w, r, http.StatusServiceUnavailable, "No pudimos leer tus avisos", "Vuelve a cargar en unos segundos.")
		return
	}
	vm := pathWatchVM{Base: ref.Base() + "/avisos-de-ruta",
		Page: s.lite(w, r, ref, u, "codigo", "Rutas que sigues", Crumb{Label: "Rutas que sigues"})}
	for _, p := range paths {
		vm.Paths = append(vm.Paths, pathWatchRow{Path: p, History: codeLinks{Base: ref.Base(), AtTip: true}.History(p)})
	}
	code, err := s.codeWatches().List(r.Context(), ref.Project.ID, u.ID)
	if err != nil {
		s.logErr(r, err)
		s.fail(w, r, http.StatusServiceUnavailable, "No pudimos leer tus avisos", "Vuelve a cargar en unos segundos.")
		return
	}
	for _, c := range code {
		vm.Code = append(vm.Code, codeWatchRow{ID: c.ID.String(), Path: c.Path, What: codeWhat(c), Lost: c.Lost, Users: c.Users,
			History: codeLinks{Base: ref.Base(), AtTip: true}.History(c.Path)})
	}
	q := r.URL.Query()
	vm.CodeAction = ref.Base() + "/avisos-de-codigo"
	vm.PrePath, vm.PreSymbol, vm.PreLines = q.Get("ruta"), q.Get("funcion"), q.Get("lineas")
	s.render(w, r, http.StatusOK, pathWatchView(vm))
}

func (s *Server) pathWatchSave(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	if !s.relWatchGate(w, r, u) {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	if err := r.ParseForm(); err != nil {
		s.fail(w, r, http.StatusBadRequest, "No entendimos ese formulario", "Recarga la página e inténtalo otra vez.")
		return
	}
	ctx := r.Context()
	svc := s.pathWatches()
	raw := r.PostForm.Get("ruta")
	// A dónde volver lo decide el servidor: la historia de la ruta o la lista.
	back := ref.Base() + "/avisos-de-ruta"
	if rel, err := pathwatch.Clean(raw); err == nil && r.PostForm.Get("volver") == "historia" {
		back = codeLinks{Base: ref.Base(), AtTip: true}.History(rel)
	}
	var err error
	if r.PostForm.Get("accion") == "dejar" {
		err = svc.Remove(ctx, ref.Project.ID, u.ID, raw)
	} else {
		st, serr := s.loadStatus(ctx, ref.Project)
		if serr != nil {
			s.jigdFail(w, r, serr)
			return
		}
		err = svc.Add(ctx, ref.Project.ID, u.ID, raw, st.Tip)
	}
	switch {
	case errors.Is(err, pathwatch.ErrPath):
		s.fail(w, r, http.StatusUnprocessableEntity, "Esa ruta no vale", err.Error())
		return
	case errors.Is(err, pathwatch.ErrLimit):
		s.fail(w, r, http.StatusTooManyRequests, "No se puede", err.Error())
		return
	case err != nil:
		s.logErr(r, err)
		s.fail(w, r, http.StatusServiceUnavailable, "No se pudo guardar", "Vuelve a intentarlo en unos segundos.")
		return
	}
	s.avisoSet(w, "ok", "Guardado.")
	http.Redirect(w, r, back, http.StatusSeeOther)
}
