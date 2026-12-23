package web

// /{org}/{proyecto}/comunidad/periodo: lo de un periodo (community.PeriodSummary).

import (
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"jighub/internal/community"
	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
)

func (s *Server) periodPage(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	ctx, q := r.Context(), r.URL.Query()
	vm := vbase.PeriodVM{Ref: ref, Since: q.Get("desde"), Until: q.Get("hasta")}
	from, to, err := community.PeriodWindow(q.Get("dias"), vm.Since, vm.Until, time.Now())
	switch {
	case errors.Is(err, community.ErrPeriod):
		vm.Problem = "Elige entre 1 y 366 días, o dos fechas con como mucho 366 días entre ellas."
	case vm.Since == "" && vm.Until == "":
		vm.Days = 7
		if n, err := strconv.Atoi(q.Get("dias")); err == nil {
			vm.Days = n
		}
	}
	vm.Page = s.lite(w, r, ref, u, "comunidad", "Resumen del periodo", vbase.Crumb{Label: "Comunidad", Href: ref.Base() + "/comunidad"}, vbase.Crumb{Label: "Resumen del periodo"})
	if vm.Problem != "" {
		s.render(w, r, http.StatusBadRequest, vbase.PeriodPageView(vm))
		return
	}
	if vm.Data, err = s.com.PeriodSummary(ctx, actorOf(u), ref.Project, from, to); err != nil {
		slog.ErrorContext(ctx, "resumen del periodo", "proyecto", ref.Project.ID, "error", err)
		s.fail(w, r, http.StatusServiceUnavailable, "No pudimos armar el resumen", "Falló la lectura de la base de datos. Vuelve a cargar en unos segundos.")
		return
	}
	if serveResponseDownload(w, r, q.Get("formato"), ref.Org.Slug+"/"+ref.Project.Slug, vm.Data.Responses) {
		return
	}
	s.render(w, r, http.StatusOK, vbase.PeriodPageView(vm))
}
