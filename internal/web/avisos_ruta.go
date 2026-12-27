package web

// «Avisarme cuando cambie» un archivo o una carpeta (internal/pathwatch, docs/diseno/AVISOS-DE-RUTA.md): el botón de la historia
// de la ruta y la lista de lo que se sigue en el proyecto.

import (
	"errors"
	"net/http"

	"jighub/internal/idioma"
	"jighub/internal/pathwatch"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcuentas"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, _, p *http.ServeMux) {
		p.HandleFunc("GET /{org}/{proj}/avisos-de-ruta", s.project(s.pathWatchPage))
		p.HandleFunc("POST /{org}/{proj}/avisos-de-ruta", s.project(s.pathWatchSave))
	})
}

func (s *Server) pathWatches() *pathwatch.Service { return pathwatch.New(s.pool, s.q) }

func (s *Server) pathWatchPage(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	if !s.relWatchGate(w, r, u) {
		return
	}
	paths, err := s.pathWatches().List(r.Context(), ref.Project.ID, u.ID)
	if err != nil {
		s.logErr(r, err)
		s.fail(w, r, http.StatusServiceUnavailable, textos.EnjambreAgentesRutaSinLeer.T(r.Context()), textos.EnjambreAgentesRutaRecarga.T(r.Context()))
		return
	}
	vm := vcuentas.PathWatchVM{Base: ref.Base() + "/avisos-de-ruta",
		Page: s.lite(w, r, ref, u, "codigo", textos.EnjambreAgentesRutasQueSigues.T(r.Context()), vbase.Crumb{Label: textos.EnjambreAgentesRutasQueSigues.T(r.Context())})}
	for _, p := range paths {
		vm.Paths = append(vm.Paths, vcuentas.PathWatchRow{Path: p, History: vbase.CodeLinks{Base: ref.Base(), AtTip: true}.History(p)})
	}
	code, err := s.codeWatches().List(r.Context(), ref.Project.ID, u.ID)
	if err != nil {
		s.logErr(r, err)
		s.fail(w, r, http.StatusServiceUnavailable, textos.EnjambreAgentesRutaSinLeer.T(r.Context()), textos.EnjambreAgentesRutaRecarga.T(r.Context()))
		return
	}
	for _, c := range code {
		vm.Code = append(vm.Code, vcuentas.CodeWatchRow{ID: c.ID.String(), Path: c.Path, What: codeWhat(r.Context(), c), Lost: c.Lost, Users: c.Users,
			History: vbase.CodeLinks{Base: ref.Base(), AtTip: true}.History(c.Path)})
	}
	q := r.URL.Query()
	vm.CodeAction = ref.Base() + "/avisos-de-codigo"
	vm.PrePath, vm.PreSymbol, vm.PreLines = q.Get("ruta"), q.Get("funcion"), q.Get("lineas")
	s.render(w, r, http.StatusOK, vcuentas.PathWatchView(vm))
}

func (s *Server) pathWatchSave(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	if !s.relWatchGate(w, r, u) {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	if err := r.ParseForm(); err != nil {
		s.fail(w, r, http.StatusBadRequest, textos.EnjambreAgentesRutaFormulario.T(r.Context()), textos.EnjambreAgentesRutaOtraVez.T(r.Context()))
		return
	}
	ctx := r.Context()
	svc := s.pathWatches()
	raw := r.PostForm.Get("ruta")
	// A dónde volver lo decide el servidor: la historia de la ruta o la lista.
	back := ref.Base() + "/avisos-de-ruta"
	if rel, err := pathwatch.Clean(raw); err == nil && r.PostForm.Get("volver") == "historia" {
		back = vbase.CodeLinks{Base: ref.Base(), AtTip: true}.History(rel)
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
		s.fail(w, r, http.StatusUnprocessableEntity, textos.EnjambreAgentesRutaNoVale.T(r.Context()), idioma.Mensaje(ctx, err))
		return
	case errors.Is(err, pathwatch.ErrLimit):
		s.fail(w, r, http.StatusTooManyRequests, textos.EnjambreAgentesRutaNoSePuede.T(r.Context()), idioma.Mensaje(ctx, err))
		return
	case err != nil:
		s.logErr(r, err)
		s.fail(w, r, http.StatusServiceUnavailable, textos.EnjambreAgentesRutaNoGuardo.T(r.Context()), textos.EnjambreAgentesRutaReintenta.T(r.Context()))
		return
	}
	s.avisoSet(w, "ok", textos.EnjambreAgentesRutaGuardado.T(r.Context()))
	http.Redirect(w, r, back, http.StatusSeeOther)
}
