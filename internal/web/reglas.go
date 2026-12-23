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
	"time"

	"github.com/jackc/pgx/v5"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/rls"
	"jighub/internal/store"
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
	auditLabels[audit.OrgRulesChanged] = "Cambió las reglas de la organización"
	auditLabels[audit.ProjectRulesChanged] = "Cambió las reglas del proyecto"
	auditLabels[audit.OrgTokensCut] = "Revocó las credenciales que no cumplían la caducidad"
	auditLabels[audit.ProjectTokensCut] = "Cortó en el proyecto las credenciales que no cumplían la caducidad"
}

// OrgRulesVM es la pestaña Reglas de la organización.
type OrgRulesVM struct {
	OrgVM
	Rules      store.OrgRule
	Report     accounts.RuleReport
	StrongAuth bool
	Privileges store.OrgMemberPrivilege
	Floor      accounts.ReviewFloor // vistos buenos que pide la organización
}

// ProjectRulesVM es la pestaña Reglas de los ajustes de un proyecto.
type ProjectRulesVM struct {
	ProjectSettingsVM
	OrgRules store.OrgRule
	Own      store.ProjectRule
	// Derived: es un derivado, y la revisión exigida detiene su «traer del original».
	Derived bool
	// Pending son las credenciales anteriores al tope del proyecto que siguen sirviendo en él.
	Pending int
}

// canDirect dice si u entra al tronco sin pasar por una propuesta: puede escribir y el proyecto no exige revisión.
func (s *Server) canDirect(ctx context.Context, u *store.User, ref ProjectRef) bool {
	if !s.can(ctx, u, authz.ProjectLand, ref) {
		return false
	}
	return !s.reviewHeld(ctx, ref) // ante la duda, se propone
}

// reviewHeld dice si el proyecto exige revisión, para decirlo antes de ofrecer lo que la regla niega. Ante la duda, sí.
func (s *Server) reviewHeld(ctx context.Context, ref ProjectRef) bool {
	need, err := accounts.ReviewRequired(ctx, s.q, ref.Project.JigdProject)
	if err != nil {
		slog.ErrorContext(ctx, "reglas: no se pudo saber si el proyecto exige revisión", "proyecto", ref.Project.ID, "error", err)
		return true
	}
	return need
}

func ruleDaysValue(days *int32) string {
	if days == nil {
		return ""
	}
	return strconv.Itoa(int(*days))
}

// formDays lee el campo de días: vacío es sin tope (0).
func formDays(r *http.Request) (int, error) {
	raw := strings.TrimSpace(r.PostFormValue("dias"))
	if raw == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 || n > accounts.MaxRuleTokenDays {
		return 0, &accounts.Error{Kind: accounts.KindInvalid, Msg: "La caducidad máxima va de 1 a " + strconv.Itoa(accounts.MaxRuleTokenDays) + " días, o vacía para no poner tope. No se guardó nada."}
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
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer las reglas", "No se cambió nada. Vuelve a cargar la página.")
		return
	}
	role, _ := s.authz.OrgRole(ctx, c.Actor, org.ID)
	base := s.orgBase(w, r, u, c, org, role, "reglas", "Reglas")
	floor, err := s.accounts.ReviewFloor(ctx, org.ID)
	if err != nil {
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer las reglas", "No se cambió nada. Vuelve a cargar la página.")
		return
	}
	s.render(w, r, http.StatusOK, orgRulesPage(OrgRulesVM{OrgVM: base, Rules: rules, Report: rep, StrongAuth: org.RequireStrongAuth, Privileges: priv, Floor: floor}))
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
	s.finish(w, r, "/orgs/"+org.Slug+"/reglas", err, "Reglas guardadas. Nada de lo que ya existía cambió: mira abajo lo que no cumple.")
}

func (s *Server) projRules(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	base, _, ok := s.settingsBase(w, r, ref, u, "reglas", "Reglas")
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
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer las reglas", "No se cambió nada. Vuelve a cargar la página.")
		return
	}
	vm := ProjectRulesVM{ProjectSettingsVM: base, OrgRules: org, Own: own}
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
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer las reglas", "No se cambió nada. Vuelve a cargar la página.")
		return
	}
	vm.Derived = len(stopped) > 0
	s.render(w, r, http.StatusOK, projRulesPage(vm))
}

func (s *Server) projRulesSave(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	c, ok := s.projectCaller(w, r, u)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	days, err := formDays(r)
	if err == nil {
		err = s.accounts.SetProjectRules(r.Context(), c, ref.Project, accounts.ProjectRulesInput{RequireReview: formVal(r, "revision") == "si", MaxTokenDays: days})
	}
	s.finish(w, r, ref.Base()+"/ajustes/reglas", err, "Reglas del proyecto guardadas.")
}

func (s *Server) orgRulesRevoke(w http.ResponseWriter, r *http.Request, u store.User, c accounts.Caller) {
	org, ok := s.loadOrgRules(w, r, c)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	res, err := s.accounts.CutOrgTokens(r.Context(), c, org)
	done := "Listo: lo que no cumplía ya no sirve en la organización. Revocadas del todo: " + strconv.Itoa(res.Tokens+res.Grants+res.Scim) + "."
	s.finish(w, r, "/orgs/"+org.Slug+"/reglas", err, done)
}

func (s *Server) projRulesRevoke(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	c, ok := s.projectCaller(w, r, u)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	err := s.accounts.CutProjectTokens(r.Context(), c, ref.Project)
	s.finish(w, r, ref.Base()+"/ajustes/reglas", err, "Listo: lo que no cumplía ya no sirve en este proyecto.")
}

func visibilityCapText(v string) string {
	switch v {
	case authz.VisInternal:
		return "Ningún proyecto puede ser público."
	case authz.VisPrivate:
		return "Todos los proyectos son privados."
	}
	return ""
}

func projectsHref(org, slug, rest string) string { return "/" + org + "/" + slug + rest }

// grantEnded dice si el permiso ya dejó de servir en la organización.
func grantEnded(at time.Time) bool { return !at.After(time.Now()) }
