package api

// Reglas de organización, solo lectura (docs/diseno/reglas-de-organizacion.md): cambiarlas pide una persona con su sesión en
// la web y la identidad recién confirmada, así que no existe en la API.

import (
	"net/http"
	"time"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/store"
)

type orgRulesJSON struct {
	MaxVisibility     string `json:"max_visibility"`
	RequireReview     bool   `json:"require_review"`
	MaxTokenDays      *int32 `json:"max_token_days"`
	RequireStrongAuth bool   `json:"require_strong_auth"`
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
}

func orgRulesOut(org store.Organization, r store.OrgRule) orgRulesJSON {
	return orgRulesJSON{MaxVisibility: r.MaxVisibility, RequireReview: r.RequireReview, MaxTokenDays: r.MaxTokenDays, RequireStrongAuth: org.RequireStrongAuth}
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
	ok(w, orgRulesOut(org, rules))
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
	ok(w, projectRulesJSON{Organization: orgRulesOut(org, rules), Project: projectRuleJSON{RequireReview: own.RequireReview, MaxTokenDays: own.MaxTokenDays}, Effective: eff})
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
		if p.Mirror {
			out = append(out, ruleViolationJSON{Rule: "review", Kind: "mirror", Project: p.Slug, Blocked: true, Fix: "Quita el espejo entrante del proyecto o la revisión exigida."})
		}
		if p.Derived {
			out = append(out, ruleViolationJSON{Rule: "review", Kind: "upstream_pull", Project: p.Slug, Blocked: true, Fix: "Trae lo del original con una propuesta o quita la revisión exigida."})
		}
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
		out = append(out, ruleViolationJSON{Rule: "token_days", Kind: "scim_token", Name: t.Name, ExpiresAt: &end, Fix: "Revócalo y crea otro más corto en Seguridad, SCIM."})
	}
	if rep.NoStrongAuth > 0 {
		out = append(out, ruleViolationJSON{Rule: "strong_auth", Kind: "members", Count: rep.NoStrongAuth, Blocked: true, Fix: "Cada persona activa una passkey o la verificación en dos pasos."})
	}
	return out
}
