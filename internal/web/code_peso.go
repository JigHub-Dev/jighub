package web

// `/{org}/{proj}/peso[/{carpeta}]`: cuánto pesa el código de la punta, por carpetas, y sus archivos más grandes
// (internal/index, docs/diseno/HISTORIA-Y-ARBOL.md). Solo principal.

import (
	"net/http"
	"strconv"

	"jighub/internal/index"
	"jighub/internal/store"
)

// weightLargestShown son los archivos grandes de la página.
const weightLargestShown = 20

// WeightVM es la página del peso de una carpeta.
type WeightVM struct {
	Page
	L       codeLinks
	Path    string
	W       index.Weight
	Pending bool
}

func weightHref(base, rel string) string {
	if rel == "" {
		return base + "/peso"
	}
	return base + "/peso/" + escPath(rel)
}

// entryPath es la ruta entera de una entrada de la carpeta que se mira.
func (vm WeightVM) entryPath(name string) string {
	if vm.Path == "" {
		return name
	}
	return vm.Path + "/" + name
}

// share es el tanto por ciento de la carpeta que ocupa n.
func (vm WeightVM) share(n int64) string {
	if vm.W.Bytes <= 0 {
		return ""
	}
	pct := n * 100 / vm.W.Bytes
	if pct == 0 {
		return "menos del 1 %"
	}
	return strconv.FormatInt(pct, 10) + " %"
}

func (s *Server) codeWeight(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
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
	vm := WeightVM{Page: pg, L: codeLinks{Base: ref.Base(), Tx: upTo, AtTip: true}, Path: rel}
	vm.Title = "Peso del código · " + p.Name
	if rel != "" {
		vm.Title = "Peso de " + rel + " · " + p.Name
		vm.Crumbs = append(vm.Crumbs, s.pathCrumbs(vm.L, rel, true)...)
	}
	vm.Crumbs = append(vm.Crumbs, Crumb{Label: "peso"})
	if !s.ensurePaths(ctx, p, upTo) {
		vm.Pending = true
		s.render(w, r, http.StatusOK, weightPageView(vm))
		return
	}
	if vm.W, err = index.TreeWeight(ctx, s.pool, p.ID, rel, weightLargestShown); err != nil {
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, "No pudimos medir el código", "Vuelve a intentarlo en unos segundos.")
		return
	}
	s.render(w, r, http.StatusOK, weightPageView(vm))
}
