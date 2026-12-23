package web

// `/{org}/{proj}/mas-cambiados[/{carpeta}]`: los archivos que más cambian (internal/autoria,
// docs/diseno/HISTORIA-Y-ARBOL.md). Solo principal.

import (
	"net/http"
	"strconv"
	"time"

	"jighub/internal/autoria"
	"jighub/internal/store"
)

// hotPageSize son los archivos de la página.
const hotPageSize = 50

// hotWindows son las ventanas que ofrece la página; la primera es la de entrada.
var hotWindows = []int{30, 7, 90, 365}

// HotVM es la página de lo que más cambia en una carpeta.
type HotVM struct {
	Page
	L       codeLinks
	Path    string
	Days    int
	Rows    []autoria.HotFile
	Pending bool
}

func hotHref(base, rel string) string {
	if rel == "" {
		return base + "/mas-cambiados"
	}
	return base + "/mas-cambiados/" + escPath(rel)
}

func (s *Server) codeHot(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	rel, err := cleanPath(r.PathValue("path"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	days := hotWindows[0]
	if v := r.URL.Query().Get("dias"); v != "" {
		if days, err = strconv.Atoi(v); err != nil || days < 1 || days > autoria.MaxHotDays {
			s.fail(w, r, http.StatusBadRequest, "Esa ventana no vale", "Elige entre 1 y 365 días.")
			return
		}
	}
	ctx := r.Context()
	pg, err := s.projectPage(ctx, ref, u, "codigo", "Lo que más cambia")
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	upTo := pg.Status.Tip
	p := ref.Project
	vm := HotVM{Page: pg, L: codeLinks{Base: ref.Base(), Tx: upTo, AtTip: true}, Path: rel, Days: days}
	vm.Title = "Lo que más cambia · " + p.Name
	if rel != "" {
		vm.Title = "Lo que más cambia en " + rel + " · " + p.Name
		vm.Crumbs = append(vm.Crumbs, s.pathCrumbs(vm.L, rel, true)...)
	}
	vm.Crumbs = append(vm.Crumbs, Crumb{Label: "más cambiados"})
	if !s.ensurePaths(ctx, p, upTo) {
		vm.Pending = true
		s.render(w, r, http.StatusOK, hotPageView(vm))
		return
	}
	since := time.Now().Add(-time.Duration(days) * 24 * time.Hour)
	if vm.Rows, err = autoria.HotFiles(ctx, s.pool, p.ID, rel, since, upTo, hotPageSize); err != nil {
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer la historia", "Vuelve a intentarlo en unos segundos.")
		return
	}
	s.render(w, r, http.StatusOK, hotPageView(vm))
}
