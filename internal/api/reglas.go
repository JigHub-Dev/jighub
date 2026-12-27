package api

// Reglas de organización, solo lectura (docs/diseno/reglas-de-organizacion.md): cambiarlas pide una persona con su sesión en
// la web y la identidad recién confirmada, así que no existe en la API.

import (
	"net/http"
	"time"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/store"
)

type orgRulesJSON struct {
	MaxVisibility     string `json:"max_visibility"`
	RequireReview     bool   `json:"require_review"`
	MaxTokenDays      *int32 `json:"max_token_days"`
	RequireStrongAuth bool   `json:"require_strong_auth"`
	// RequireVerifiedDomain: solo entran como miembro cuentas con correo de un dominio verificado de la organización.
	RequireVerifiedDomain bool `json:"require_verified_domain"`
	// MinApprovals son los vistos buenos que la organización pide para unir en todos sus proyectos; 0, no los pide.
	MinApprovals int `json:"min_approvals"`
	// DismissOnPush: el visto bueno cae al entrar una versión nueva.
	DismissOnPush bool `json:"dismiss_on_push"`
	// RequireResolved: no se une con conversaciones por línea sin resolver.
	RequireResolved bool `json:"require_resolved"`
	// SessionMaxHours: horas que vale una sesión web para lo de la organización; 0 es sin límite. No afecta a los tokens.
	SessionMaxHours int32 `json:"session_max_hours"`
	// VerifiedDomainEmailOnly: los avisos por correo de la organización solo salen a sus dominios verificados.
	VerifiedDomainEmailOnly bool `json:"verified_domain_email_only"`
}

type projectRuleJSON struct {
	RequireReview bool   `json:"require_review"`
	MaxTokenDays  *int32 `json:"max_token_days"`
}

type projectRulesJSON struct {
	Organization orgRulesJSON    `json:"organization"`
	Project      projectRuleJSON `json:"project"`
	// Effective es lo que rige: lo más estricto de las dos.
	Effective projectRuleJSON `json:"effective"`
}

type ruleViolationJSON struct {
	// Rule es visibility, review, token_days o strong_auth.
	Rule string `json:"rule"`
	// Kind es project, mirror, token, app_grant, scim_token o members.
	Kind      string     `json:"kind"`
	Project   string     `json:"project,omitempty"`
	Handle    string     `json:"handle,omitempty"`
	Name      string     `json:"name,omitempty"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
	// Blocked dice si ya no sirve en la organización.
	Blocked bool   `json:"blocked,omitempty"`
	Count   int    `json:"count,omitempty"`
	Fix     string `json:"fix"`
}

func (a *API) registerRules() {
	a.handle("GET /api/v1/orgs/{org}/rules", a.need(a.orgRules))
	a.handle("GET /api/v1/orgs/{org}/rules/violations", a.need(a.orgRuleViolations))
	a.handle("GET /api/v1/projects/{org}/{project}/rules", a.need(a.projectRules))
	a.handle("GET /api/v1/projects/{org}/{project}/rules/history", a.need(a.ruleHistory))  // historial_reglas.go
	a.handle("GET /api/v1/projects/{org}/{project}/rules/simulate", a.any(a.zoneSimulate)) // simular_zona.go
}

func orgRulesOut(org store.Organization, r store.OrgRule) orgRulesJSON {
	return orgRulesJSON{MaxVisibility: r.MaxVisibility, RequireReview: r.RequireReview, MaxTokenDays: r.MaxTokenDays, RequireStrongAuth: org.RequireStrongAuth,
		RequireVerifiedDomain: r.MemberDomainOnly, SessionMaxHours: org.SessionMaxHours, VerifiedDomainEmailOnly: org.MailVerifiedDomainsOnly}
}

func (a *API) orgRules(w http.ResponseWriter, r *http.Request, c caller) {
	org, good := a.readableOrg(w, r, c)
	if !good {
		return
	}
	rules, err := accounts.RulesOfOrg(r.Context(), a.d.Q, org.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer las reglas.")
		return
	}
	out := orgRulesOut(org, rules)
	if !a.withReviewFloor(w, r, org.ID, &out) {
		return
	}
	ok(w, out)
}

// withReviewFloor añade a las reglas de la organización los vistos buenos que pide.
func (a *API) withReviewFloor(w http.ResponseWriter, r *http.Request, org uuid.UUID, out *orgRulesJSON) bool {
	if a.d.Accounts == nil {
		return true
	}
	floor, err := a.d.Accounts.ReviewFloor(r.Context(), org)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer las reglas.")
		return false
	}
	out.MinApprovals, out.DismissOnPush, out.RequireResolved = floor.MinApprovals, floor.DismissOnPush, floor.RequireResolved
	return true
}

func (a *API) projectRules(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	ctx := r.Context()
	rules, err := accounts.RulesOfOrg(ctx, a.d.Q, p.OrgID)
	var own store.ProjectRule
	if err == nil {
		own, err = accounts.RulesOfProject(ctx, a.d.Q, p.ID)
	}
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer las reglas.")
		return
	}
	eff := projectRuleJSON{RequireReview: rules.RequireReview || own.RequireReview, MaxTokenDays: rules.MaxTokenDays}
	if own.MaxTokenDays != nil && (eff.MaxTokenDays == nil || *own.MaxTokenDays < *eff.MaxTokenDays) {
		eff.MaxTokenDays = own.MaxTokenDays
	}
	orgOut := orgRulesOut(org, rules)
	if !a.withReviewFloor(w, r, p.OrgID, &orgOut) {
		return
	}
	ok(w, projectRulesJSON{Organization: orgOut, Project: projectRuleJSON{RequireReview: own.RequireReview, MaxTokenDays: own.MaxTokenDays}, Effective: eff})
}

func (a *API) orgRuleViolations(w http.ResponseWriter, r *http.Request, c caller) {
	org, good := a.readableOrg(w, r, c)
	if !good {
		return
	}
	if !a.accountsReady(w) {
		return
	}
	who := accounts.Caller{Actor: c.actor, IP: c.ip}
	if !a.d.Accounts.OwnsOrg(r.Context(), who, org) {
		a.deny(w, r, c, authz.OrgSettings, "org", org.Slug)
		return
	}
	rep, err := a.d.Accounts.OrgRuleReport(r.Context(), who, org)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer lo que no cumple.")
		return
	}
	out := violationsOut(rep)
	if pg, good := paginate(w, r, out, func(v ruleViolationJSON) string { return v.key() }, ascKey); good {
		ok(w, pg)
	}
}

func (v ruleViolationJSON) key() string {
	at := ""
	if v.ExpiresAt != nil {
		at = v.ExpiresAt.UTC().Format(time.RFC3339Nano)
	}
	return v.Kind + "|" + v.Project + "|" + v.Handle + "|" + v.Name + "|" + at
}

func violationsOut(rep accounts.RuleReport) []ruleViolationJSON {
	out := []ruleViolationJSON{}
	for _, p := range rep.Projects {
		out = append(out, ruleViolationJSON{Rule: "visibility", Kind: "project", Project: p.Slug, Name: p.Visibility, Fix: "Un dueño lo cierra en los ajustes del proyecto, en la web."})
	}
	for _, p := range rep.Stopped(true) {
		out = append(out, ruleViolationJSON{Rule: "review", Kind: "upstream_pull", Project: p.Slug, Blocked: true, Fix: "Trae lo del original con una propuesta o quita la revisión exigida."})
	}
	for _, t := range rep.Tokens {
		end := t.ExpiresAt.Time
		out = append(out, ruleViolationJSON{Rule: "token_days", Kind: "token", Handle: t.Handle, Name: t.Prefix, ExpiresAt: &end, Blocked: t.Blocked, Fix: "Revócalo y crea otro más corto."})
	}
	for _, g := range rep.Grants {
		end := g.EndsAt.Time
		out = append(out, ruleViolationJSON{Rule: "token_days", Kind: "app_grant", Handle: g.Handle, Name: g.App, ExpiresAt: &end, Blocked: !end.After(time.Now()), Fix: "Vuelve a iniciar la sesión de la aplicación: el plazo empieza de nuevo."})
	}
	for _, t := range rep.Scim {
		end := t.ExpiresAt.Time
		out = append(out, ruleViolationJSON{Rule: "token_days", Kind: "scim_token", Name: t.Name, ExpiresAt: &end, Fix: "Revócalo y crea otro más corto en Organización → Entrar y seguridad → Seguridad → Aprovisionamiento SCIM."})
	}
	if rep.NoStrongAuth > 0 {
		out = append(out, ruleViolationJSON{Rule: "strong_auth", Kind: "members", Count: rep.NoStrongAuth, Blocked: true, Fix: "Cada persona activa una passkey o la verificación en dos pasos."})
	}
	return out
}
