package api

// Apartar una tarea para empezar (community/apartar.go). Personas y agentes apartan y sueltan lo
// suyo; encenderlo y quitar la de otra cuenta es de una persona que mantiene el proyecto.

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/rls"
	"jighub/internal/store"
)

type claimJSON struct {
	Org          string    `json:"org"`
	Project      string    `json:"project"`
	Number       int       `json:"number"`
	Title        string    `json:"title"`
	By           string    `json:"by,omitempty"`          // falta si hay un bloqueo personal con quien la lleva
	Kind         string    `json:"kind,omitempty"`        // person o agent
	Responsible  string    `json:"responsible,omitempty"` // quien responde por el agente
	Since        time.Time `json:"since"`
	LastProgress time.Time `json:"last_progress"`
	ExpiresAt    time.Time `json:"expires_at"`
	InProposal   bool      `json:"in_proposal"` // tiene una propuesta abierta: no caduca mientras siga
	URL          string    `json:"url"`
}

type claimStateJSON struct {
	Enabled   bool       `json:"enabled"`
	Claim     *claimJSON `json:"claim,omitempty"`
	Claimable bool       `json:"claimable"`     // quien llama puede apartarla ahora
	Why       string     `json:"why,omitempty"` // por qué no
}

type claimSettingsJSON struct {
	Enabled      bool `json:"enabled"`
	Days         int  `json:"days"`
	MaxPerPerson int  `json:"max_per_person"`
}

// claimSettingsIn cambia solo lo que se manda.
type claimSettingsIn struct {
	Enabled      *bool `json:"enabled,omitempty"`
	Days         *int  `json:"days,omitempty"`
	MaxPerPerson *int  `json:"max_per_person,omitempty"`
}

type projectClaimsJSON struct {
	Settings claimSettingsJSON `json:"settings"`
	Claims   []claimJSON       `json:"claims"`
}

const (
	claimPath         = "/issues/{number}/claim"
	projectClaimsPath = "/claims"
	claimSettingsPath = "/claims/settings"
)

func (a *API) registerClaims() {
	a.handle("GET "+projectGroup+claimPath, a.any(a.claimState))
	a.handle("PUT "+projectGroup+claimPath, a.need(a.claimTake))
	a.handle("DELETE "+projectGroup+claimPath, a.need(a.claimDrop))
	a.handle("GET "+projectGroup+projectClaimsPath, a.any(a.claimList))
	a.handle("PATCH "+projectGroup+claimSettingsPath, a.need(a.claimSettingsChange))
	a.handle("GET /api/v1/user/claims", a.need(a.claimsMine))
}

func init() {
	docs["GET "+projectGroup+claimPath] = opDoc{Tag: tCommunity, Summary: "Quién tiene apartada una tarea", Public: true, Perm: authz.ProjectRead, Resp: claimStateJSON{},
		Desc: "`claim` dice quién la lleva, quién responde por su agente y cuándo se libera. Con cuenta, `claimable` dice si puedes apartarla y `why` por qué no."}
	docs["PUT "+projectGroup+claimPath] = opDoc{Tag: tCommunity, Summary: "Apartar una tarea para empezar (me encargo)", Perm: authz.ProjectComment, Resp: claimJSON{},
		Desc: "Sirve en proyectos públicos que lo encendieron, en issues abiertos, sin responsable y marcados «buen primer cambio» o «apto para agentes» (un agente, solo los segundos). No asigna ni da permisos. Caduca si pasan los días del proyecto sin un comentario tuyo o de tus agentes y sin una propuesta abierta que diga cerrarlo. Repetirlo no cambia nada. 409 `already_claimed`, `claim_limit`, `claim_expired`, `claim_removed`, `claims_off` o `not_claimable`; 403 si el proyecto te bloqueó o limitó la participación."}
	docs["DELETE "+projectGroup+claimPath] = opDoc{Tag: tCommunity, Summary: "Soltar una tarea apartada o quitársela a quien la tiene", Perm: authz.ProjectComment, NoContent: true,
		Desc: "Suelta la tuya (la persona suelta también las de sus agentes). Quitar la de otra cuenta es de una persona que mantiene el proyecto, con un token que pueda cambiar sus ajustes; quien la tenía no la vuelve a apartar mientras nadie más lo haga."}
	docs["GET "+projectGroup+projectClaimsPath] = opDoc{Tag: tCommunity, Summary: "Tareas apartadas de un proyecto", Public: true, Perm: authz.ProjectRead, Resp: projectClaimsJSON{},
		Desc: "Los ajustes del proyecto y lo que está apartado ahora."}
	docs["PATCH "+projectGroup+claimSettingsPath] = opDoc{Tag: tCommunity, Summary: "Encender o apagar el apartar tareas", Perm: authz.ProjectSettings, Body: claimSettingsIn{}, Resp: claimSettingsJSON{},
		Desc: "Apagado de origen. `days` (1 a 60, de fábrica 7) son los días sin avance antes de caducar; `max_per_person` (1 a 20, de fábrica 2), las que puede tener a la vez una persona con sus agentes. Lo que no se manda no cambia. Solo una persona que mantiene el proyecto: a un agente se le contesta 403."}
	docs["GET /api/v1/user/claims"] = opDoc{Tag: tCommunity, Summary: "Tus tareas apartadas", Perm: authz.UserRead, Resp: []claimJSON{},
		Desc: "Las tuyas y las de tus agentes en los proyectos que el token puede leer. A un agente le salen las de quien responde por él."}
}

func (a *API) claimOut(c community.TaskClaim) claimJSON {
	return claimJSON{Org: c.OrgSlug, Project: c.ProjectSlug, Number: c.Number, Title: c.Title, By: c.Handle, Kind: kindIfNamed(c),
		Responsible: c.Responsible, Since: c.Since, LastProgress: c.Seen, ExpiresAt: c.Until, InProposal: c.InProposal,
		URL: a.webURL("/" + c.OrgSlug + "/" + c.ProjectSlug + "/issues/" + itoa(c.Number))}
}

// claimUser es la cuenta de quien llama, o nil sin ella. Si no se pudo leer, ya contestó.
func (a *API) claimUser(ctx context.Context, w http.ResponseWriter, c caller) (*store.User, bool) {
	if c.actor.IsAnonymous() {
		return nil, true
	}
	u, err := a.d.Q.GetUser(ctx, c.actor.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la cuenta.")
		return nil, false
	}
	return &u, true
}

func (a *API) failClaim(w http.ResponseWriter, err error) {
	switch code := community.GateCode(err); code {
	case community.CodeClaimsOff, community.CodeNotClaimable, community.CodeClaimed, community.CodeClaimLimit, community.CodeClaimExpired, community.CodeClaimRemoved:
		fail(w, http.StatusConflict, code, err.Error())
	default:
		if errors.Is(err, community.ErrNoClaim) {
			fail(w, http.StatusNotFound, "not_found", err.Error())
			return
		}
		if errors.Is(err, community.ErrNotFound) {
			fail(w, http.StatusNotFound, "not_found", "No existe ese issue.")
			return
		}
		a.failCommunity(w, err)
	}
}

func (a *API) claimState(w http.ResponseWriter, r *http.Request, c caller) {
	com, good := a.community(w)
	if !good {
		return
	}
	org, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	n, good := a.issueNumber(w, r)
	if !good {
		return
	}
	ctx := r.Context()
	u, good := a.claimUser(ctx, w, c)
	if !good {
		return
	}
	cfg, err := com.ClaimSettingsOf(ctx, p.ID)
	if err != nil {
		a.failClaim(w, err)
		return
	}
	out := claimStateJSON{Enabled: cfg.Enabled}
	cur, err := com.ClaimOf(ctx, p, n)
	if err != nil {
		a.failClaim(w, err)
		return
	}
	if cur != nil {
		list := []community.TaskClaim{*cur}
		if err := com.VeilClaims(ctx, c.actor, u, list); err != nil {
			a.failClaim(w, err)
			return
		}
		j := a.claimOut(list[0])
		out.Claim = &j
	} else if u != nil && a.can(ctx, c, authz.ProjectComment, p) {
		switch err := com.CanClaim(ctx, p, org.Slug, *u, a.d.Authz.Member(ctx, c.actor, authz.ProjectRes(p)), n); {
		case err == nil:
			out.Claimable = true
		case community.IsUser(err):
			out.Why = err.Error()
		default:
			a.failClaim(w, err)
			return
		}
	}
	ok(w, out)
}

func (a *API) claimTake(w http.ResponseWriter, r *http.Request, c caller) {
	com, good := a.community(w)
	if !good {
		return
	}
	org, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	n, good := a.issueNumber(w, r)
	if !good {
		return
	}
	ctx := r.Context()
	if !a.can(ctx, c, authz.ProjectComment, p) {
		a.deny(w, r, c, authz.ProjectComment, "project", p.ID.String())
		return
	}
	u, good := a.claimUser(ctx, w, c)
	if !good || u == nil {
		return
	}
	claim, created, err := com.ClaimTask(ctx, p, org.Slug, *u, a.d.Authz.Member(ctx, c.actor, authz.ProjectRes(p)), n)
	if err != nil {
		a.failClaim(w, err)
		return
	}
	if created {
		a.au.Log(ctx, audit.Event{OrgID: &org.ID, Action: "issue.claim.take", ResourceKind: "project", ResourceID: p.ID.String(), IP: c.ip,
			Detail: map[string]any{"issue": n, "origen": "api"}}.By(c.actor))
	}
	ok(w, a.claimOut(claim))
}

func (a *API) claimDrop(w http.ResponseWriter, r *http.Request, c caller) {
	com, good := a.community(w)
	if !good {
		return
	}
	org, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	n, good := a.issueNumber(w, r)
	if !good {
		return
	}
	ctx := r.Context()
	if !a.can(ctx, c, authz.ProjectComment, p) {
		a.deny(w, r, c, authz.ProjectComment, "project", p.ID.String())
		return
	}
	u, good := a.claimUser(ctx, w, c)
	if !good || u == nil {
		return
	}
	action := "issue.claim.release"
	err := com.ReleaseClaim(ctx, p, *u, n)
	// No era suya: una persona que mantiene puede quitarla.
	if errors.Is(err, community.ErrNoClaim) && c.actor.IsHuman() && a.can(ctx, c, authz.ProjectSettings, p) {
		action = "issue.claim.remove"
		err = com.RemoveClaim(ctx, p, *u, n)
	}
	if err != nil {
		a.failClaim(w, err)
		return
	}
	a.au.Log(ctx, audit.Event{OrgID: &org.ID, Action: action, ResourceKind: "project", ResourceID: p.ID.String(), IP: c.ip,
		Detail: map[string]any{"issue": n, "origen": "api"}}.By(c.actor))
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) claimList(w http.ResponseWriter, r *http.Request, c caller) {
	com, good := a.community(w)
	if !good {
		return
	}
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	ctx := r.Context()
	u, good := a.claimUser(ctx, w, c)
	if !good {
		return
	}
	cfg, err := com.ClaimSettingsOf(ctx, p.ID)
	if err != nil {
		a.failClaim(w, err)
		return
	}
	list, err := com.ProjectClaims(ctx, p)
	if err != nil {
		a.failClaim(w, err)
		return
	}
	if err := com.VeilClaims(ctx, c.actor, u, list); err != nil {
		a.failClaim(w, err)
		return
	}
	out := projectClaimsJSON{Settings: claimSettingsJSON{Enabled: cfg.Enabled, Days: cfg.Days, MaxPerPerson: cfg.PerPerson}, Claims: []claimJSON{}}
	for _, x := range list {
		out.Claims = append(out.Claims, a.claimOut(x))
	}
	ok(w, out)
}

func (a *API) claimSettingsChange(w http.ResponseWriter, r *http.Request, c caller) {
	com, good := a.community(w)
	if !good {
		return
	}
	org, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	ctx := r.Context()
	if !a.personModerates(w, r, c) {
		return
	}
	if !a.can(ctx, c, authz.ProjectSettings, p) {
		a.deny(w, r, c, authz.ProjectSettings, "project", p.ID.String())
		return
	}
	var in claimSettingsIn
	if !readJSON(w, r, &in) {
		return
	}
	u, good := a.claimUser(ctx, w, c)
	if !good || u == nil {
		return
	}
	cfg, err := com.ClaimSettingsOf(ctx, p.ID)
	if err != nil {
		a.failClaim(w, err)
		return
	}
	if in.Enabled != nil {
		cfg.Enabled = *in.Enabled
	}
	if in.Days != nil {
		cfg.Days = *in.Days
	}
	if in.MaxPerPerson != nil {
		cfg.PerPerson = *in.MaxPerPerson
	}
	if err := com.SetClaimSettings(ctx, p, *u, cfg); err != nil {
		if community.IsUser(err) {
			fail(w, http.StatusUnprocessableEntity, "invalid", err.Error())
			return
		}
		a.failClaim(w, err)
		return
	}
	a.au.Log(ctx, audit.Event{OrgID: &org.ID, Action: "issue.claim.settings", ResourceKind: "project", ResourceID: p.ID.String(), IP: c.ip,
		Detail: map[string]any{"activo": cfg.Enabled, "dias": cfg.Days, "tope": cfg.PerPerson, "origen": "api"}}.By(c.actor))
	ok(w, claimSettingsJSON{Enabled: cfg.Enabled, Days: cfg.Days, MaxPerPerson: cfg.PerPerson})
}

func (a *API) claimsMine(w http.ResponseWriter, r *http.Request, c caller) {
	com, good := a.community(w)
	if !good {
		return
	}
	ctx := r.Context()
	if !a.d.Authz.Can(ctx, c.actor, authz.UserRead, authz.UserRes(c.actor.ID)) {
		a.deny(w, r, c, authz.UserRead, "user", c.actor.ID.String())
		return
	}
	u, good := a.claimUser(ctx, w, c)
	if !good || u == nil {
		return
	}
	list, err := com.ClaimsBy(ctx, *u)
	if err != nil {
		a.failClaim(w, err)
		return
	}
	// Solo lo de proyectos que esta credencial lee.
	readable := list[:0]
	reads := map[uuid.UUID]bool{} // cada proyecto se decide una vez
	for _, x := range list {
		may, known := reads[x.ProjectID]
		if !known {
			in := rls.WithOrg(ctx, x.OrgID)
			p, err := a.d.Q.GetProjectByID(in, x.ProjectID)
			if err != nil {
				a.failClaim(w, err)
				return
			}
			may = a.can(in, c, authz.ProjectRead, p)
			reads[x.ProjectID] = may
		}
		if may {
			readable = append(readable, x)
		}
	}
	if err := com.VeilClaims(ctx, c.actor, u, readable); err != nil {
		a.failClaim(w, err)
		return
	}
	out := make([]claimJSON, 0, len(readable))
	for _, x := range readable {
		out = append(out, a.claimOut(x))
	}
	ok(w, out)
}

func kindIfNamed(c community.TaskClaim) string {
	if c.Handle == "" {
		return ""
	}
	return c.Kind
}
