package api

// Directorio de aplicaciones (docs/API.md, «Aplicaciones»). Solo lectura: presentar, aprobar, instalar, quitar y retirar son
// decisiones de acceso y se hacen con la sesión de una persona, en la web.

import (
	"net/http"
	"time"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/oauthsrv"
)

func (a *API) registerApps() {
	a.handle("GET /api/v1/apps", a.any(a.apps))
	a.handle("GET /api/v1/apps/{client}", a.any(a.appCard))
	a.handle("GET /api/v1/user/apps", a.need(a.userApps))
	a.handle("GET /api/v1/orgs/{org}/apps", a.need(a.orgApps))
}

type appScopeJSON struct {
	Scope  string `json:"scope"`
	Label  string `json:"label"`
	Reason string `json:"reason"` // lo escribe quien hizo la aplicación
}

type appJSON struct {
	ClientID    string         `json:"client_id"`
	Name        string         `json:"name"`
	Summary     string         `json:"summary"`
	Description string         `json:"description"`
	Category    string         `json:"category"`
	HomepageURL string         `json:"homepage_url"`
	HelpURL     string         `json:"help_url"`
	PrivacyURL  string         `json:"privacy_url"`
	Scopes      []appScopeJSON `json:"scopes"`
}

type installedAppJSON struct {
	ClientID    string     `json:"client_id"`
	Name        string     `json:"name"`
	Scopes      []string   `json:"scopes"`
	Installed   bool       `json:"installed"`
	Removed     bool       `json:"removed"`
	Withdrawn   bool       `json:"withdrawn"`
	AllProjects bool       `json:"all_projects"`
	Projects    int        `json:"projects"` // cuántos, si no son todos
	LastUsedAt  *time.Time `json:"last_used_at"`
}

func appView(c oauthsrv.Card) appJSON {
	j := appJSON{ClientID: c.ClientID, Name: c.Name, Summary: c.Summary, Description: c.Details, Category: c.Category,
		HomepageURL: c.HomepageURL, HelpURL: c.HelpURL, PrivacyURL: c.PrivacyURL, Scopes: []appScopeJSON{}}
	for _, i := range oauthsrv.Describe(c.Scopes) {
		j.Scopes = append(j.Scopes, appScopeJSON{Scope: i.Scope, Label: i.Label, Reason: c.Reasons[i.Scope]})
	}
	return j
}

func installedView(x oauthsrv.Installed) installedAppJSON {
	j := installedAppJSON{ClientID: x.ClientID, Name: x.Name, Scopes: x.Scopes, Installed: x.Active, Removed: x.Removed,
		Withdrawn: x.Withdrawn, AllProjects: x.All, Projects: len(x.Projects), LastUsedAt: x.LastUsed}
	if j.Scopes == nil {
		j.Scopes = []string{}
	}
	return j
}

func (a *API) appsReady(w http.ResponseWriter) bool {
	if a.d.Apps == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "El directorio de aplicaciones no está disponible.")
		return false
	}
	return true
}

func failApps(w http.ResponseWriter, err error) {
	switch accounts.KindOf(err) {
	case accounts.KindNotFound:
		fail(w, http.StatusNotFound, "not_found", "No existe esa aplicación en el directorio.")
	case accounts.KindForbidden:
		fail(w, http.StatusForbidden, "forbidden", err.Error())
	default:
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo completar la operación.")
	}
}

// apps lista el directorio por nombre. Se leen como mucho diez páginas del directorio.
func (a *API) apps(w http.ResponseWriter, r *http.Request, _ caller) {
	if !a.appsReady(w) {
		return
	}
	if category := r.URL.Query().Get("category"); category != "" && oauthsrv.CategoryLabel(category) == "" {
		failChoice(w, http.StatusUnprocessableEntity, "invalid", "category", appCategoryKeys())
		return
	}
	out := []appJSON{}
	for page := 0; page < 10; page++ {
		cards, more, err := a.d.Apps.Search(r.Context(), r.URL.Query().Get("q"), r.URL.Query().Get("category"), page*oauthsrv.DirectoryPage)
		if err != nil {
			failApps(w, err)
			return
		}
		for _, c := range cards {
			out = append(out, appView(c))
		}
		if !more {
			break
		}
	}
	if pg, good := paginate(w, r, out, func(j appJSON) string { return j.ClientID }, seqKey); good {
		ok(w, pg)
	}
}

func (a *API) appCard(w http.ResponseWriter, r *http.Request, _ caller) {
	if !a.appsReady(w) {
		return
	}
	c, err := a.d.Apps.Card(r.Context(), r.PathValue("client"))
	if err != nil {
		failApps(w, err)
		return
	}
	ok(w, appView(c))
}

func (a *API) userApps(w http.ResponseWriter, r *http.Request, c caller) {
	if !a.appsReady(w) {
		return
	}
	if !a.d.Authz.Can(r.Context(), c.actor, authz.UserRead, authz.UserRes(c.actor.ID)) {
		a.deny(w, r, c, authz.UserRead, "user", c.actor.Handle)
		return
	}
	list, err := a.d.Apps.MyInstalls(r.Context(), accounts.Caller{Actor: c.actor, IP: c.ip})
	if err != nil {
		failApps(w, err)
		return
	}
	out := []installedAppJSON{}
	for _, x := range list {
		out = append(out, installedView(x))
	}
	if pg, good := paginate(w, r, out, func(j installedAppJSON) string { return j.ClientID }, seqKey); good {
		ok(w, pg)
	}
}

// orgApps es la lista de una organización: solo una dueña, con un token sin límite de proyectos.
func (a *API) orgApps(w http.ResponseWriter, r *http.Request, c caller) {
	org, good := a.readableOrg(w, r, c)
	if !good || !a.appsReady(w) {
		return
	}
	role, _ := a.d.Authz.OrgRole(r.Context(), c.actor, org.ID)
	if role != authz.RoleOwner || !c.actor.IsHuman() || c.actor.Token.ProjectBounded(org.ID) {
		a.deny(w, r, c, authz.OrgSettings, "org", org.Slug)
		return
	}
	list, err := a.d.Apps.OrgInstallList(r.Context(), org.ID)
	if err != nil {
		failApps(w, err)
		return
	}
	out := []installedAppJSON{}
	for _, x := range list {
		out = append(out, installedView(x))
	}
	if pg, good := paginate(w, r, out, func(j installedAppJSON) string { return j.ClientID }, seqKey); good {
		ok(w, pg)
	}
}
