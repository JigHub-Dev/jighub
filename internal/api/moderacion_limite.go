package api

// Límite temporal de interacción del proyecto (community/limits.go). Leerlo: `GET …/contributing` (participation.limits).
// Ponerlo y quitarlo es de una persona que mantiene, como en la web; un agente nunca.
//
//	PUT    /api/v1/projects/{org}/{project}/moderation/limit  {"kind": "miembros", "duration": "24h", "new_days": 0, "reason": ""}
//	DELETE /api/v1/projects/{org}/{project}/moderation/limit

import (
	"errors"
	"net/http"
	"time"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/store"
)

const limitPath = "/moderation/limit"

type limitIn struct {
	Kind     string `json:"kind"`               // sin-lands | recien-llegados | miembros
	Duration string `json:"duration"`           // 24h | 3d | 7d | 1m | 3m | 6m
	NewDays  int    `json:"new_days,omitempty"` // solo recien-llegados; 0: 14
	Reason   string `json:"reason,omitempty"`   // lo ven quienes moderan
}

type limitOutJSON struct {
	Kind    string    `json:"kind"`
	Until   time.Time `json:"until"`
	NewDays int       `json:"new_days"`
}

type limitLiftedJSON struct {
	Lifted bool `json:"lifted"`
}

func (a *API) registerInteractionLimit() {
	a.handle("PUT "+projectGroup+limitPath, a.need(a.limitPut))
	a.handle("DELETE "+projectGroup+limitPath, a.need(a.limitDelete))
}

func init() {
	docs["PUT "+projectGroup+limitPath] = opDoc{Tag: tCommunity, Summary: "Poner un límite temporal de interacción", Perm: authz.ProjectSettings, Body: limitIn{}, Resp: limitOutJSON{},
		Desc: "Durante el plazo solo participan quienes dice `kind`: `miembros`, `sin-lands` (quien tiene rol o ya entró un cambio) o `recien-llegados` (frena cuentas de menos de `new_days` días o sin reputación). Sustituye al que hubiera. Solo una persona que mantiene el proyecto: a un agente se le contesta 403. Los vigentes se leen en `participation.limits` de `GET …/contributing`."}
	docs["DELETE "+projectGroup+limitPath] = opDoc{Tag: tCommunity, Summary: "Quitar el límite de interacción", Perm: authz.ProjectSettings, Resp: limitLiftedJSON{},
		Desc: "Quita antes de que venza el límite del proyecto (no el de la organización). `lifted` es falso si no había ninguno. Solo una persona que mantiene el proyecto."}
}

// limitActor resuelve el proyecto y la persona que puede moderarlo. false: ya contestó.
func (a *API) limitActor(w http.ResponseWriter, r *http.Request, c caller) (store.Organization, store.Project, store.User, bool) {
	var none store.User
	if a.com.Com == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "La capa de comunidad no está disponible.")
		return store.Organization{}, store.Project{}, none, false
	}
	org, p, _, good := a.projectFor(w, r, c)
	if !good {
		return org, p, none, false
	}
	if !a.personModerates(w, r, c) {
		return org, p, none, false
	}
	if !a.can(r.Context(), c, authz.ProjectSettings, p) {
		a.deny(w, r, c, authz.ProjectSettings, "project", p.ID.String())
		return org, p, none, false
	}
	u, err := a.d.Q.GetUser(r.Context(), c.actor.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la cuenta.")
		return org, p, none, false
	}
	return org, p, u, true
}

func (a *API) limitPut(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, u, good := a.limitActor(w, r, c)
	if !good {
		return
	}
	var in limitIn
	if !readJSON(w, r, &in) {
		return
	}
	ctx := r.Context()
	l, err := a.com.Com.SetLimit(ctx, p, u, in.Kind, in.Duration, in.NewDays, in.Reason)
	if err != nil {
		if community.IsUser(err) {
			msg := err.Error()
			if errors.Is(err, community.ErrBadInput) {
				msg = "kind es sin-lands, recien-llegados o miembros; duration es 24h, 3d, 7d, 1m, 3m o 6m."
			}
			failField(w, http.StatusUnprocessableEntity, "invalid", msg, err)
			return
		}
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo poner el límite.")
		return
	}
	a.au.Log(ctx, audit.Event{OrgID: &org.ID, Action: "moderation.limit.set", ResourceKind: "project", ResourceID: p.ID.String(), IP: c.ip,
		Detail: map[string]any{"tipo": l.Kind, "hasta": l.ExpiresAt.UTC().Format(time.RFC3339), "dias_cuenta_nueva": l.NewDays, "motivo": l.Reason, "origen": "api"}}.By(c.actor))
	ok(w, limitOutJSON{Kind: l.Kind, Until: l.ExpiresAt.UTC(), NewDays: l.NewDays})
}

func (a *API) limitDelete(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, u, good := a.limitActor(w, r, c)
	if !good {
		return
	}
	ctx := r.Context()
	had, err := a.com.Com.LiftLimit(ctx, p, u)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo quitar el límite.")
		return
	}
	if had {
		a.au.Log(ctx, audit.Event{OrgID: &org.ID, Action: "moderation.limit.lift", ResourceKind: "project", ResourceID: p.ID.String(), IP: c.ip,
			Detail: map[string]any{"origen": "api"}}.By(c.actor))
	}
	ok(w, limitLiftedJSON{Lifted: had})
}
