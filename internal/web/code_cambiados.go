package web

// `/{org}/{proj}/mas-cambiados[/{carpeta}]`: los archivos que más cambian (internal/autoria,
// docs/diseno/HISTORIA-Y-ARBOL.md). Solo principal.

import (
	"net/http"
	"strconv"
	"time"

	"jighub/internal/autoria"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
)

// hotPageSize son los archivos de la página.
const hotPageSize = 50

func (s *Server) codeHot(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	rel, err := cleanPath(r.PathValue("path"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	days := vcodigo.HotWindows[0]
	if v := r.URL.Query().Get("dias"); v != "" {
		if days, err = strconv.Atoi(v); err != nil || days < 1 || days > autoria.MaxHotDays {
			s.fail(w, r, http.StatusBadRequest, textos.CodigoVerVentanaMala.T(r.Context()), textos.CodigoVerEntre1y365.T(r.Context()))
			return
		}
	}
	ctx := r.Context()
	pg, err := s.projectPage(ctx, ref, u, "codigo", textos.CodigoVerMasCambiado.T(ctx))
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	upTo := pg.Status.Tip
	p := ref.Project
	vm := vcodigo.HotVM{Page: pg, L: vbase.CodeLinks{Base: ref.Base(), Tx: upTo, AtTip: true}, Path: rel, Days: days}
	vm.Title = textos.CodigoVerMasCambiado.T(ctx) + " · " + p.Name
	if rel != "" {
		vm.Title = textos.CodigoVerMasCambiadoEn.T(ctx, rel) + " · " + p.Name
		vm.Crumbs = append(vm.Crumbs, s.pathCrumbs(vm.L, rel, true)...)
	}
	vm.Crumbs = append(vm.Crumbs, vbase.Crumb{Label: textos.CodigoVerCrumbCambiados.T(ctx)})
	if !s.ensurePaths(ctx, p, upTo) {
		vm.Pending = true
		s.render(w, r, http.StatusOK, vcodigo.HotPageView(vm))
		return
	}
	since := time.Now().Add(-time.Duration(days) * 24 * time.Hour)
	if vm.Rows, err = autoria.HotFiles(ctx, s.pool, p.ID, rel, since, upTo, hotPageSize); err != nil {
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, textos.CodigoVerNoHistoria.T(ctx), textos.CodigoVerReintenta.T(ctx))
		return
	}
	s.render(w, r, http.StatusOK, vcodigo.HotPageView(vm))
}
