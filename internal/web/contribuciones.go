package web

// /orgs/{org}/contribuciones: cuánto hizo cada miembro y cada agente dentro de la organización en un periodo
// (internal/accounts/contribuciones.go). Quien no lee la auditoría no la ve.

import (
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"jighub/internal/accounts"
	"jighub/internal/community"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, p *http.ServeMux) {
		g.HandleFunc("GET /orgs/{org}/contribuciones", s.acct(s.orgContributionsPage))
	})
}

func (s *Server) orgContributionsPage(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, role, ok := s.loadOrg(w, r, c)
	if !ok {
		return
	}
	q := r.URL.Query()
	vm := vbase.OrgContributionsVM{Since: q.Get("desde"), Until: q.Get("hasta"), Project: q.Get("proyecto")}
	from, to, err := community.PeriodWindow(q.Get("dias"), vm.Since, vm.Until, time.Now())
	switch {
	case errors.Is(err, community.ErrPeriod):
		vm.Problem = textos.ComunidadGenteContribucionesPeriodo.T(r.Context())
		from, to, _ = community.PeriodWindow("", "", "", time.Now())
	case vm.Since == "" && vm.Until == "":
		vm.Days = 7
		if n, err := strconv.Atoi(q.Get("dias")); err == nil {
			vm.Days = n
		}
	}
	vm.Report, err = s.accounts.OrgContributions(r.Context(), c, org, vm.Project, from, to)
	switch accounts.KindOf(err) {
	case accounts.KindForbidden:
		s.fail(w, r, http.StatusForbidden, textos.ComunidadGenteSoloDuenos.T(r.Context()), textos.ComunidadGenteContribucionesSoloDuenos.T(r.Context()))
		return
	case accounts.KindNotFound:
		s.notFound(w, r)
		return
	}
	if err != nil {
		slog.ErrorContext(r.Context(), "contribuciones de la organización", "organizacion", org.ID, "error", err)
		s.fail(w, r, http.StatusInternalServerError, textos.ComunidadGenteContribucionesFallo.T(r.Context()), textos.ComunidadGenteFalloBase.T(r.Context()))
		return
	}
	noStore(w)
	if q.Get("formato") == "csv" && vm.Problem == "" {
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="`+textos.ComunidadGenteContribucionesArchivo.T(r.Context())+`-`+org.Slug+`.csv"`)
		if err := vm.Report.WriteCSV(w); err != nil {
			slog.WarnContext(r.Context(), "contribuciones en CSV", "error", err)
		}
		return
	}
	vm.OrgVM = s.orgBase(w, r, u, c, org, role, "auditoria", textos.ComunidadGenteContribuciones.T(r.Context()))
	status := http.StatusOK
	if vm.Problem != "" {
		status = http.StatusBadRequest
	}
	s.render(w, r, status, vbase.OrgContributionsView(vm))
}
