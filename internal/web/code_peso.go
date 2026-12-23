package web

// `/{org}/{proj}/peso[/{carpeta}]`: cuánto pesa el código de la punta, por carpetas, y sus archivos más grandes
// (internal/index, docs/diseno/HISTORIA-Y-ARBOL.md). Solo principal.

import (
	"net/http"

	"jighub/internal/index"
	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
)

// weightLargestShown son los archivos grandes de la página.
const weightLargestShown = 20

func (s *Server) codeWeight(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	rel, err := cleanPath(r.PathValue("path"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	ctx := r.Context()
	pg, err := s.projectPage(ctx, ref, u, "codigo", "Peso del código")
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	upTo := pg.Status.Tip
	p := ref.Project
	vm := vcodigo.WeightVM{Page: pg, L: vbase.CodeLinks{Base: ref.Base(), Tx: upTo, AtTip: true}, Path: rel}
	vm.Title = "Peso del código · " + p.Name
	if rel != "" {
		vm.Title = "Peso de " + rel + " · " + p.Name
		vm.Crumbs = append(vm.Crumbs, s.pathCrumbs(vm.L, rel, true)...)
	}
	vm.Crumbs = append(vm.Crumbs, vbase.Crumb{Label: "peso"})
	if !s.ensurePaths(ctx, p, upTo) {
		vm.Pending = true
		s.render(w, r, http.StatusOK, vcodigo.WeightPageView(vm))
		return
	}
	if vm.W, err = index.TreeWeight(ctx, s.pool, p.ID, rel, weightLargestShown); err != nil {
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, "No pudimos medir el código", "Vuelve a intentarlo en unos segundos.")
		return
	}
	s.render(w, r, http.StatusOK, vcodigo.WeightPageView(vm))
}
