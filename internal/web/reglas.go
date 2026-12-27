package web

// Reglas de organización (docs/diseno/reglas-de-organizacion.md): la pestaña «Reglas» de una organización y la de los ajustes
// de un proyecto. Las reglas y lo que no cumple están en internal/accounts/reglas.go.

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, p *http.ServeMux) {
		g.HandleFunc("GET /orgs/{org}/reglas", s.acct(s.orgRules))
		g.HandleFunc("POST /orgs/{org}/reglas", s.acct(s.orgRulesSave))
		g.HandleFunc("POST /orgs/{org}/reglas/miembros", s.acct(s.memberPrivilegesSave))
		p.HandleFunc("GET /{org}/{proj}/ajustes/reglas", s.project(s.projRules))
		p.HandleFunc("POST /{org}/{proj}/ajustes/reglas", s.project(s.projRulesSave))
		g.HandleFunc("POST /orgs/{org}/reglas/revocar", s.acct(s.orgRulesRevoke))
		p.HandleFunc("POST /{org}/{proj}/ajustes/reglas/revocar", s.project(s.projRulesRevoke))
	})
	vbase.AuditLabels[audit.OrgRulesChanged] = textos.ProyectoAjustesAuditReglasOrg.En(idioma.ES)
	vbase.AuditLabels[audit.ProjectRulesChanged] = textos.ProyectoAjustesAuditReglasProyecto.En(idioma.ES)
	vbase.AuditLabels[audit.OrgTokensCut] = textos.ProyectoAjustesAuditCortadasOrg.En(idioma.ES)
	vbase.AuditLabels[audit.ProjectTokensCut] = textos.ProyectoAjustesAuditCortadasProyecto.En(idioma.ES)
}

// canDirect dice si u entra al tronco sin pasar por una propuesta: puede escribir y el proyecto no exige revisión.
func (s *Server) canDirect(ctx context.Context, u *store.User, ref vbase.ProjectRef) bool {
	if !s.can(ctx, u, authz.ProjectLand, ref) {
		return false
	}
	return !s.reviewHeld(ctx, ref) // ante la duda, se propone
}

// reviewHeld dice si el proyecto exige revisión, para decirlo antes de ofrecer lo que la regla niega. Ante la duda, sí.
func (s *Server) reviewHeld(ctx context.Context, ref vbase.ProjectRef) bool {
	need, err := accounts.ReviewRequired(ctx, s.q, ref.Project.JigdProject)
	if err != nil {
		slog.ErrorContext(ctx, "reglas: no se pudo saber si el proyecto exige revisión", "proyecto", ref.Project.ID, "error", err)
		return true
	}
	return need
}

// formDays lee el campo de días: vacío es sin tope (0).
func formDays(r *http.Request) (int, error) {
	raw := strings.TrimSpace(r.PostFormValue("dias"))
	if raw == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 || n > accounts.MaxRuleTokenDays {
		return 0, &accounts.Error{Kind: accounts.KindInvalid, Msg: textos.ProyectoAjustesRegDias.T(r.Context(), accounts.MaxRuleTokenDays)}
	}
	return n, nil
}

func (s *Server) loadOrgRules(w http.ResponseWriter, r *http.Request, c accounts.Caller) (store.Organization, bool) {
	org, err := s.q.GetOrgBySlug(r.Context(), r.PathValue("org"))
	if err != nil || !s.authz.Can(r.Context(), c.Actor, authz.OrgSettings, authz.OrgRes(org.ID)) {
		s.notFound(w, r)
		return org, false
	}
	return org, true
}

func (s *Server) orgRules(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, ok := s.loadOrgRules(w, r, c)
	if !ok {
		return
	}
	ctx := r.Context()
	rules, err := accounts.RulesOfOrg(ctx, s.q, org.ID)
	var rep accounts.RuleReport
	if err == nil {
		rep, err = s.accounts.OrgRuleReport(ctx, c, org)
	}
	var priv store.OrgMemberPrivilege
	if err == nil {
		priv, err = authz.PrivilegesOf(rls.WithOrg(ctx, org.ID), s.q, org.ID)
	}
	if err != nil {
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, textos.ProyectoAjustesRegNoLeidas.T(ctx), textos.ProyectoAjustesRegRecarga.T(ctx))
		return
	}
	role, _ := s.authz.OrgRole(ctx, c.Actor, org.ID)
	base := s.orgBase(w, r, u, c, org, role, "reglas", textos.ProyectoAjustesRegTitulo.T(ctx))
	floor, err := s.accounts.ReviewFloor(ctx, org.ID)
	if err != nil {
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, textos.ProyectoAjustesRegNoLeidas.T(ctx), textos.ProyectoAjustesRegRecarga.T(ctx))
		return
	}
	s.render(w, r, http.StatusOK, vbase.OrgRulesPage(vbase.OrgRulesVM{OrgVM: base, Rules: rules, Report: rep, StrongAuth: org.RequireStrongAuth, Privileges: priv, Floor: floor}))
}

func (s *Server) orgRulesSave(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, ok := s.loadOrgRules(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	days, err := formDays(r)
	var floor *accounts.ReviewFloor // sin el campo en el formulario, se queda como está
	if n, aerr := strconv.Atoi(formVal(r, "vistos_org")); aerr == nil {
		floor = &accounts.ReviewFloor{MinApprovals: n, DismissOnPush: formVal(r, "caducar_org") == "si", RequireResolved: formVal(r, "resueltas_org") == "si"}
	}
	if err == nil {
		err = s.accounts.SetOrgRules(r.Context(), c, org, accounts.OrgRulesInput{MaxVisibility: formVal(r, "visibilidad_maxima"), RequireReview: formVal(r, "revision") == "si", MaxTokenDays: days,
			ForbidPushMirror: formVal(r, "sin_envio") == "si", Review: floor})
	}
	s.finish(w, r, "/orgs/"+org.Slug+"/reglas", err, textos.ProyectoAjustesRegGuardadas.T(r.Context()))
}

func (s *Server) projRules(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	base, _, ok := s.settingsBase(w, r, ref, u, "reglas", textos.ProyectoAjustesRegTitulo.T(r.Context()))
	if !ok {
		return
	}
	ctx := r.Context()
	org, err := accounts.RulesOfOrg(ctx, s.q, ref.Project.OrgID)
	var own store.ProjectRule
	if err == nil {
		own, err = accounts.RulesOfProject(ctx, s.q, ref.Project.ID)
	}
	if err != nil {
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, textos.ProyectoAjustesRegNoLeidas.T(ctx), textos.ProyectoAjustesRegRecarga.T(ctx))
		return
	}
	vm := vbase.ProjectRulesVM{ProjectSettingsVM: base, OrgRules: org, Own: own}
	stopped, err := s.q.ListStoppedByReview(ctx, store.ListStoppedByReviewParams{OrgID: ref.Project.OrgID, ProjectID: &ref.Project.ID})
	if err == nil && own.MaxTokenDays != nil {
		var n int64
		if n, err = s.q.CountCredentialsOverProjectRule(ctx, ref.Project.ID); errors.Is(err, pgx.ErrNoRows) {
			err = nil
		}
		vm.Pending = int(n)
	}
	if err != nil {
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, textos.ProyectoAjustesRegNoLeidas.T(ctx), textos.ProyectoAjustesRegRecarga.T(ctx))
		return
	}
	vm.Derived = len(stopped) > 0
	s.render(w, r, http.StatusOK, vbase.ProjRulesPage(vm))
}

func (s *Server) projRulesSave(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	c, ok := s.projectCaller(w, r, u)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	days, err := formDays(r)
	if err == nil {
		err = s.accounts.SetProjectRules(r.Context(), c, ref.Project, accounts.ProjectRulesInput{RequireReview: formVal(r, "revision") == "si", MaxTokenDays: days})
	}
	s.finish(w, r, ref.Base()+"/ajustes/reglas", err, textos.ProyectoAjustesRegProyectoGuardadas.T(r.Context()))
}

func (s *Server) orgRulesRevoke(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, ok := s.loadOrgRules(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	res, err := s.accounts.CutOrgTokens(r.Context(), c, org)
	done := textos.ProyectoAjustesRegCortadoOrg.T(r.Context(), res.Tokens+res.Grants+res.Scim)
	s.finish(w, r, "/orgs/"+org.Slug+"/reglas", err, done)
}

func (s *Server) projRulesRevoke(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	c, ok := s.projectCaller(w, r, u)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	err := s.accounts.CutProjectTokens(r.Context(), c, ref.Project)
	s.finish(w, r, ref.Base()+"/ajustes/reglas", err, textos.ProyectoAjustesRegCortadoProyecto.T(r.Context()))
}
