package web

// «Quién puede qué» (internal/accounts/quien_puede.go): el informe de una organización, de un proyecto y el propio.

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/auth"
	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcuentas"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, p *http.ServeMux) {
		g.HandleFunc("GET /orgs/{org}/accesos", s.acct(s.orgAccessPage))
		g.HandleFunc("GET /orgs/{org}/accesos/{formato}", s.acct(s.orgAccessFile))
		p.HandleFunc("GET /{org}/{proj}/ajustes/quien-puede", s.project(s.projectAccessReportPage))
		p.HandleFunc("GET /{org}/{proj}/ajustes/quien-puede/{formato}", s.project(s.projectAccessReportPage))
		g.HandleFunc("GET /ajustes/accesos", s.acct(s.ownAccessPage))
		g.HandleFunc("GET /ajustes/accesos/{formato}", s.acct(s.ownAccessPage))
	})
	vbase.AuditLabels[audit.AccessReportExported] = textos.CuentasEmpresaAuditInforme.En(idioma.ES)
}

func accessFilter(r *http.Request) accounts.ReportFilter {
	q := r.URL.Query()
	return accounts.ReportFilter{Project: strings.TrimSpace(q.Get("proyecto")), Account: strings.TrimSpace(q.Get("cuenta"))}
}

// accessPageError contesta el fallo; el de un filtro mal escrito se enseña en la página (devuelve su texto).
func (s *Server) accessPageError(w http.ResponseWriter, r *http.Request, err error) (string, bool) {
	switch accounts.KindOf(err) {
	case accounts.KindNotFound, accounts.KindInvalid:
		return auth.Mensaje(r.Context(), err), true
	case accounts.KindForbidden:
		s.fail(w, r, http.StatusForbidden, textos.CuentasEmpresaQuienSoloDuenos.T(r.Context()), textos.CuentasEmpresaQuienSoloDuenosNota.T(r.Context()))
	default:
		slog.ErrorContext(r.Context(), "no se pudo armar el informe de accesos", "error", err)
		s.fail(w, r, http.StatusInternalServerError, textos.CuentasEmpresaQuienNoArmado.T(r.Context()), textos.CuentasEmpresaQuienFalloNuestro.T(r.Context()))
	}
	return "", false
}

// accessFormat dice si el informe se entrega en ese formato. Se mira antes de anotar la descarga.
func accessFormat(f string) bool { return f == "csv" || f == "json" }

// accessFile baja el informe en CSV o JSON (accessFormat).
func (s *Server) accessFile(w http.ResponseWriter, r *http.Request, rep accounts.AccessReport, name string) {
	format := r.PathValue("formato")
	if !accessFormat(format) {
		s.notFound(w, r)
		return
	}
	h := w.Header()
	h.Set("Content-Disposition", `attachment; filename="`+name+`.`+format+`"`)
	h.Set("Cache-Control", "no-store")
	var err error
	if format == "csv" {
		h.Set("Content-Type", "text/csv; charset=utf-8")
		_, _ = w.Write([]byte("\xEF\xBB\xBF")) // para que Excel lea bien las tildes
		err = rep.WriteCSV(w)
	} else {
		h.Set("Content-Type", "application/json; charset=utf-8")
		err = json.NewEncoder(w).Encode(rep)
	}
	if err != nil {
		slog.ErrorContext(r.Context(), "descarga del informe de accesos interrumpida", "error", err)
	}
}

func (s *Server) orgAccessReport(w http.ResponseWriter, r *http.Request, c accounts.Caller) (store.Organization, authz.Role, accounts.AccessReport, string, bool) {
	var none accounts.AccessReport
	org, role, ok := s.loadOrg(w, r, c)
	if !ok {
		return org, role, none, "", false
	}
	rep, err := s.accounts.OrgAccessReport(r.Context(), c, org, accessFilter(r))
	if err != nil {
		msg, shown := s.accessPageError(w, r, err)
		return org, role, rep, msg, shown
	}
	return org, role, rep, "", true
}

func (s *Server) orgAccessPage(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, role, rep, msg, ok := s.orgAccessReport(w, r, c)
	if !ok {
		return
	}
	vm := vcuentas.OrgAccessVM{OrgVM: s.orgBase(w, r, u, c, org, role, "accesos", textos.CuentasEmpresaQuienTitulo.T(r.Context())),
		AccessReportVM: vcuentas.AccessReportVM{Report: rep, Base: "/orgs/" + org.Slug + "/accesos", Query: r.URL.RawQuery, Error: msg}}
	noStore(w)
	s.render(w, r, http.StatusOK, vcuentas.OrgAccessPageView(vm))
}

func (s *Server) orgAccessFile(w http.ResponseWriter, r *http.Request, _ store.User, c accounts.Caller) {
	org, _, rep, msg, ok := s.orgAccessReport(w, r, c)
	if !ok {
		return
	}
	if msg != "" || !accessFormat(r.PathValue("formato")) {
		s.notFound(w, r)
		return
	}
	if err := s.accounts.LogAccessExport(r.Context(), c, org.ID, "org", org.Slug, r.PathValue("formato"), len(rep.Rows)); err != nil {
		s.accessPageError(w, r, err)
		return
	}
	s.accessFile(w, r, rep, "accesos-"+org.Slug)
}

func (s *Server) projectAccessReportPage(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	base, c, ok := s.settingsBase(w, r, ref, u, "quien-puede", textos.CuentasEmpresaQuienTitulo.T(r.Context()))
	if !ok {
		return
	}
	rep, err := s.accounts.ProjectAccessReport(r.Context(), c, ref.Org, ref.Project)
	if err != nil {
		if msg, shown := s.accessPageError(w, r, err); shown {
			s.fail(w, r, http.StatusBadRequest, textos.CuentasEmpresaQuienNoArmado.T(r.Context()), msg)
		}
		return
	}
	noStore(w)
	if f := r.PathValue("formato"); f != "" {
		if !accessFormat(f) {
			s.notFound(w, r)
			return
		}
		if err := s.accounts.LogAccessExport(r.Context(), c, ref.Org.ID, "project", ref.Project.Slug, r.PathValue("formato"), len(rep.Rows)); err != nil {
			s.accessPageError(w, r, err)
			return
		}
		s.accessFile(w, r, rep, "accesos-"+ref.Org.Slug+"-"+ref.Project.Slug)
		return
	}
	s.render(w, r, http.StatusOK, vcuentas.ProjectAccessReportView(vcuentas.ProjectAccessReportVM{ProjectSettingsVM: base,
		AccessReportVM: vcuentas.AccessReportVM{Report: rep, Base: ref.Base() + "/ajustes/quien-puede"}}))
}

func (s *Server) ownAccessPage(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	ctx := r.Context()
	target, handle := u, strings.TrimPrefix(r.URL.Query().Get("agente"), "@")
	if handle != "" {
		agent, err := s.q.GetUserByHandle(ctx, handle)
		if err != nil || agent.Kind != "agent" || agent.DeletedAt.Valid {
			s.notFound(w, r)
			return
		}
		target = agent
	}
	rep, err := s.accounts.MyAccess(ctx, c, target)
	if err != nil {
		if _, shown := s.accessPageError(w, r, err); shown {
			s.notFound(w, r)
		}
		return
	}
	if r.PathValue("formato") != "" {
		s.accessFile(w, r, rep, "accesos-"+target.Handle)
		return
	}
	vm := vcuentas.OwnAccessVM{Page: s.pageFor(w, r, u, textos.CuentasEmpresaQuienMisAccesos.T(ctx), "ajustes", vbase.Crumb{Label: textos.ComunAjustes.T(ctx)}, vbase.Crumb{Label: textos.CuentasEmpresaQuienMisAccesos.T(ctx)}),
		AccessReportVM: vcuentas.AccessReportVM{Report: rep, Base: "/ajustes/accesos", Query: r.URL.RawQuery}, Agent: handle}
	agents, err := s.q.ListAgentsOfUser(ctx, &u.ID)
	if err != nil {
		slog.WarnContext(ctx, "no se pudieron leer los agentes propios", "error", err)
	}
	for _, a := range agents {
		vm.Agents = append(vm.Agents, a.Handle)
	}
	noStore(w)
	s.render(w, r, http.StatusOK, vcuentas.OwnAccessPageView(vm))
}

func init() {
	machinePermLabel[string(authz.OrgAccessReport)] = textos.CuentasEmpresaPermisoVerOrg.En(idioma.ES)
	machinePermLabel[string(authz.ProjectAccessReport)] = textos.CuentasEmpresaPermisoVerProyecto.En(idioma.ES)
}
