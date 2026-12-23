package api

// Uso de la API por token y por aplicación (docs/diseno/uso-de-la-api.md): contar cada petición y enseñar las cifras a su
// dueño. Las cifras son de una cuenta y no de un proyecto, así que solo se piden con un token personal o de agente sin recortar;
// lo de un agente y el total de una aplicación siguen además la regla de quien puede administrarlos.

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"

	"jighub/internal/apiusage"
	"jighub/internal/authz"
	"jighub/internal/store"
)

// SetUsage enciende la cuenta de peticiones; sin él no se cuenta nada y las cifras salen con lo ya guardado.
func (a *API) SetUsage(u *apiusage.Recorder) { a.usage = u }

// counted atiende la petición y la cuenta por el patrón de la ruta. Lo que llega desde /mcp no: ya lo cuenta /mcp.
func (a *API) counted(bw *bufWriter, r *http.Request) {
	if _, internal := r.Context().Value(internalKey{}).(internalCaller); internal || a.usage == nil {
		a.mux.ServeHTTP(bw, r)
		return
	}
	ctx, mark := apiusage.Marked(r.Context())
	r = r.WithContext(ctx) // el mux deja el patrón en esta misma petición
	finished := false
	defer func() {
		status := bw.status
		if status == 0 {
			status = http.StatusOK
		}
		if !finished { // un pánico que contesta quien va por fuera
			status = http.StatusInternalServerError
		}
		route := r.Pattern
		if route == "" || route == "/api/v1/" {
			route = apiusage.RouteOther
		}
		a.usage.Done(mark, route, status)
		a.usage.SeeClient(mark, r.UserAgent())
	}()
	a.mux.ServeHTTP(bw, r)
	finished = true
}

func (a *API) registerUsage() {
	a.handle("GET /api/v1/user/usage", a.need(a.userUsage))
	a.handle("GET /api/v1/agents/{handle}/usage", a.need(a.agentUsage))
	a.handle("GET /api/v1/apps/{client}/usage", a.need(a.appUsage))
}

type usageRouteJSON struct {
	Route       string `json:"route"` // el patrón registrado, nunca la dirección con sus valores
	Requests    int64  `json:"requests"`
	Errors      int64  `json:"errors"`       // 4xx y 5xx, sin contar 429
	RateLimited int64  `json:"rate_limited"` // 429
}

type usageSubjectJSON struct {
	Kind        string           `json:"kind"` // token | app
	ID          string           `json:"id"`
	Name        string           `json:"name"`
	ClientID    string           `json:"client_id,omitempty"`
	Ended       bool             `json:"ended"` // un token revocado o vencido
	Requests    int64            `json:"requests"`
	Errors      int64            `json:"errors"`
	RateLimited int64            `json:"rate_limited"`
	Routes      []usageRouteJSON `json:"routes"` // las 10 más usadas
}

type accountUsageJSON struct {
	Days  int                `json:"days"`
	Since string             `json:"since"` // primer día de la ventana, UTC
	Data  []usageSubjectJSON `json:"data"`
}

type appUsageJSON struct {
	Days        int              `json:"days"`
	Since       string           `json:"since"`
	Users       int64            `json:"users"` // cuántas personas la usaron, no quiénes
	Requests    int64            `json:"requests"`
	Errors      int64            `json:"errors"`
	RateLimited int64            `json:"rate_limited"`
	Routes      []usageRouteJSON `json:"routes"`
}

func usageRoutes(rows []apiusage.Route) []usageRouteJSON {
	out := []usageRouteJSON{}
	for _, x := range rows {
		out = append(out, usageRouteJSON{Route: x.Route, Requests: x.Requests, Errors: x.Errors, RateLimited: x.Limited})
	}
	return out
}

// usageCaller exige el token con el que se pueden pedir cifras de una cuenta.
func (a *API) usageCaller(w http.ResponseWriter, r *http.Request, c caller) bool {
	t := c.actor.Token
	bounded := t == nil || len(t.ProjectIDs) > 0 || len(t.OrgIDs) > 0 || t.Only != nil || t.PerProject != nil
	// La sesión de `jh` es de la propia persona; las demás aplicaciones no ven las cifras de su cuenta.
	if c.token == nil || c.token.App != uuid.Nil && !a.ownToken(r, c) || bounded || !a.d.Authz.Can(r.Context(), c.actor, authz.UserRead, authz.UserRes(c.actor.ID)) {
		a.deny(w, r, c, authz.UserRead, "api_usage", c.actor.Handle)
		return false
	}
	return true
}

func usageWindow(w http.ResponseWriter, r *http.Request) (days int, since time.Time, ok bool) {
	if raw := r.URL.Query().Get("days"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > apiusage.MaxDays {
			fail(w, http.StatusBadRequest, "invalid_request", "days va de 1 a "+strconv.Itoa(apiusage.MaxDays)+".")
			return 0, since, false
		}
		days = n
	}
	days = apiusage.Days(days)
	return days, apiusage.Since(time.Now(), days), true
}

func (a *API) accountUsage(w http.ResponseWriter, r *http.Request, user uuid.UUID) {
	days, since, good := usageWindow(w, r)
	if !good {
		return
	}
	subjects, err := apiusage.ByUser(r.Context(), a.d.Q, user, since, time.Now())
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer las cifras de uso.")
		return
	}
	out := accountUsageJSON{Days: days, Since: since.Format(time.DateOnly), Data: []usageSubjectJSON{}}
	for _, s := range subjects {
		out.Data = append(out.Data, usageSubjectJSON{Kind: s.Kind, ID: s.ID.String(), Name: s.Name, ClientID: s.ClientID, Ended: s.Ended,
			Requests: s.Requests, Errors: s.Errors, RateLimited: s.Limited, Routes: usageRoutes(s.Routes)})
	}
	ok(w, out)
}

func (a *API) userUsage(w http.ResponseWriter, r *http.Request, c caller) {
	if a.usageCaller(w, r, c) {
		a.accountUsage(w, r, c.actor.ID)
	}
}

// managesAgent es la regla de authz.AgentManage para la persona de un token, que no puede llevar ese permiso: responsable,
// mantenedor de la organización responsable (con org.read) o administrador.
func (a *API) managesAgent(ctx context.Context, c caller, agent store.User) bool {
	if !c.actor.IsHuman() {
		return false
	}
	if c.actor.Admin || agent.ResponsibleUserID != nil && *agent.ResponsibleUserID == c.actor.ID {
		return true
	}
	return agent.ResponsibleOrgID != nil && a.orgAtLeast(ctx, c, *agent.ResponsibleOrgID, authz.RoleMaintainer)
}

func (a *API) orgAtLeast(ctx context.Context, c caller, org uuid.UUID, min authz.Role) bool {
	if !a.d.Authz.Can(ctx, c.actor, authz.OrgRead, authz.OrgRes(org)) {
		return false
	}
	role, err := a.d.Authz.OrgRole(ctx, c.actor, org)
	return err == nil && role.AtLeast(min)
}

func (a *API) agentUsage(w http.ResponseWriter, r *http.Request, c caller) {
	if !a.usageCaller(w, r, c) {
		return
	}
	agent, err := a.d.Q.GetUserByHandle(r.Context(), r.PathValue("handle"))
	if err != nil || agent.Kind != "agent" || agent.DeletedAt.Valid || !a.managesAgent(r.Context(), c, agent) {
		fail(w, http.StatusNotFound, "not_found", "No existe ese agente o no lo administras.")
		return
	}
	a.accountUsage(w, r, agent.ID)
}

func (a *API) appUsage(w http.ResponseWriter, r *http.Request, c caller) {
	if !a.usageCaller(w, r, c) {
		return
	}
	app, err := a.d.Q.GetOAuthAppAunqueRetirada(r.Context(), r.PathValue("client"))
	owns := err == nil && !app.Dynamic && c.actor.IsHuman() &&
		(app.OwnerUserID != nil && *app.OwnerUserID == c.actor.ID ||
			app.OwnerOrgID != nil && a.orgAtLeast(r.Context(), c, *app.OwnerOrgID, authz.RoleOwner))
	if !owns {
		fail(w, http.StatusNotFound, "not_found", "No existe esa aplicación o no es tuya.")
		return
	}
	days, since, good := usageWindow(w, r)
	if !good {
		return
	}
	u, err := apiusage.ByApp(r.Context(), a.d.Q, app.ID, since)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer las cifras de uso.")
		return
	}
	ok(w, appUsageJSON{Days: days, Since: since.Format(time.DateOnly), Users: u.Users, Requests: u.Requests, Errors: u.Errors,
		RateLimited: u.Limited, Routes: usageRoutes(u.Routes)})
}
