package web

// Qué pruebas se rompieron al tocar un archivo o carpeta (internal/historiaprueba). Mismos permisos que Verificación.

import (
	"log/slog"
	"net/http"
	"net/url"

	"jighub/internal/historiaprueba"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// PathFailuresVM es el dato de la pantalla de roturas por ruta.
type PathFailuresVM struct {
	Page
	Ruta string
	// Ready: el índice de rutas llega hasta los cambios que hay que mirar.
	Ready      bool
	Attributed int
	Pruebas    []historiaprueba.PruebaRota
	Cambios    []historiaprueba.Atribucion
}

// pathFailuresHref es la pantalla de un archivo o carpeta.
func pathFailuresHref(base, ruta string) string {
	return base + "/verificacion/ruta?ruta=" + url.QueryEscape(ruta)
}

func (s *Server) pathFailuresPage(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	raw := r.URL.Query().Get("ruta")
	ruta, err := cleanPath(raw)
	if err != nil {
		s.notFound(w, r)
		return
	}
	ctx := r.Context()
	p := ref.Project
	pg, err := s.projectPage(ctx, ref, u, "verificacion", "Pruebas rotas por archivo",
		Crumb{Label: "Verificación", Href: ref.Base() + "/verificacion"}, Crumb{Label: "Por archivo"})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	vm := PathFailuresVM{Page: pg, Ruta: ruta, Ready: true}
	if ruta == "" {
		s.render(w, r, http.StatusOK, pathFailuresView(vm))
		return
	}
	v, err := s.verifyFor(ctx, p)
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	all := historiaprueba.Atribuciones(v)
	vm.Attributed = len(all)
	var newest uint64
	for _, a := range all {
		newest = max(newest, a.Tx)
	}
	var touched []uint64
	if vm.Ready = s.ensurePaths(ctx, p, newest); vm.Ready {
		if touched, err = historiaprueba.Tocan(rls.WithOrg(ctx, p.OrgID), s.pool, p.ID, ruta, all); err != nil {
			slog.ErrorContext(ctx, "no se pudo ver qué tocaba la ruta", "proyecto", p.Slug, "error", err)
			s.fail(w, r, http.StatusInternalServerError, "No pudimos mirar la historia", "Vuelve a cargar en unos segundos.")
			return
		}
	}
	vm.Cambios, vm.Pruebas = historiaprueba.Rotas(all, touched)
	s.titleMotives(ctx, p.ID, motiveFields(vm.Cambios, func(a *historiaprueba.Atribucion) *string { return &a.Motive })...)
	s.render(w, r, http.StatusOK, pathFailuresView(vm))
}
