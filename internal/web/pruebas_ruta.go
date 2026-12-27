package web

// Qué pruebas se rompieron al tocar un archivo o carpeta (internal/historiaprueba). Mismos permisos que Verificación.

import (
	"log/slog"
	"net/http"

	"jighub/internal/historiaprueba"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
)

func (s *Server) pathFailuresPage(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	raw := r.URL.Query().Get("ruta")
	ruta, err := cleanPath(raw)
	if err != nil {
		s.notFound(w, r)
		return
	}
	ctx := r.Context()
	p := ref.Project
	pg, err := s.projectPage(ctx, ref, u, "verificacion", textos.EntregaFRutaTitulo.T(ctx),
		vbase.Crumb{Label: textos.EntregaDVerification.T(ctx), Href: ref.Base() + "/verificacion"}, vbase.Crumb{Label: textos.EntregaFRutaPorArchivo.T(ctx)})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	vm := vcodigo.PathFailuresVM{Page: pg, Ruta: ruta, Ready: true}
	if ruta == "" {
		s.render(w, r, http.StatusOK, vcodigo.PathFailuresView(vm))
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
			s.fail(w, r, http.StatusInternalServerError, textos.EntregaFRutaNoHistoria.T(ctx), textos.EntregaFRutaRecarga.T(ctx))
			return
		}
	}
	vm.Cambios, vm.Pruebas = historiaprueba.Rotas(all, touched)
	s.titleMotives(ctx, p.ID, motiveFields(vm.Cambios, func(a *historiaprueba.Atribucion) *string { return &a.Motive })...)
	s.render(w, r, http.StatusOK, vcodigo.PathFailuresView(vm))
}
