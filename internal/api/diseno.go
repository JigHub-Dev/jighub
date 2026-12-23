package api

// El diseño propio de un perfil o de la página de una organización (web/diseno.go). El HTML y el CSS se escriben como
// `perfil.html` y `perfil.css` en el proyecto «perfil», con el flujo normal de cambios; aquí se traen y se publican.

import (
	"context"
	"errors"
	"net/http"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/store"
)

// DesignState dice cómo está el diseño propio.
type DesignState struct {
	Draft     bool     `json:"draft"`     // hay borrador
	Published bool     `json:"published"` // se ve el diseño propio
	CanUndo   bool     `json:"can_undo"`
	Withdrawn bool     `json:"withdrawn"` // la instalación lo retiró por moderación
	Warnings  []string `json:"warnings,omitempty"`
}

// DesignError es un motivo que se le puede contar a quien llama.
type DesignError struct{ Msg string }

func (e *DesignError) Error() string { return e.Msg }

// DesignTools son los botones del editor de diseño, que vive en la web. org nil es el perfil de u.
type DesignTools interface {
	Design(ctx context.Context, u store.User, org *store.Organization) (DesignState, error)
	ChangeDesign(ctx context.Context, u store.User, org *store.Organization, action string) (DesignState, error)
}

const (
	userDesignPath = "/api/v1/user/design"
	orgDesignPath  = "/api/v1/orgs/{org}/design"
)

type designIn struct {
	Action string `json:"action"` // import, publish, unpublish o undo
}

// SetDesign conecta el editor y registra sus rutas.
func (a *API) SetDesign(t DesignTools) {
	a.design = t
	a.handle("GET "+userDesignPath, a.need(a.userDesignGet))
	a.handle("POST "+userDesignPath, a.need(a.userDesignPost))
	a.handle("GET "+orgDesignPath, a.need(a.orgDesignGet))
	a.handle("POST "+orgDesignPath, a.need(a.orgDesignPost))
}

func init() {
	const how = "`action` es `import` (trae `perfil.html` y `perfil.css` del proyecto «perfil» al borrador), `publish`, `unpublish` (vuelve al diseño normal) o `undo`."
	docs["GET "+userDesignPath] = opDoc{Tag: tCuenta, Summary: "Cómo está el diseño de tu perfil", Perm: authz.UserProfile, Resp: DesignState{}}
	docs["POST "+userDesignPath] = opDoc{Tag: tCuenta, Summary: "Traer o publicar el diseño de tu perfil", Perm: authz.UserProfile, Body: designIn{}, Resp: DesignState{}, Desc: how}
	docs["GET "+orgDesignPath] = opDoc{Tag: tOrgs, Summary: "Cómo está el diseño de la página de una organización", Perm: authz.OrgProfile, Resp: DesignState{}}
	docs["POST "+orgDesignPath] = opDoc{Tag: tOrgs, Summary: "Traer o publicar el diseño de la página de una organización", Perm: authz.OrgProfile, Body: designIn{}, Resp: DesignState{},
		Desc: how + " Pide `org.profile` marcado y ser dueño (o que lo sea quien responde por el agente)."}
}

// userDesignFor es la cuenta propia, con un token que no esté recortado a proyectos: el diseño trae archivos a lo público.
func (a *API) userDesignFor(w http.ResponseWriter, r *http.Request, c caller) (store.User, bool) {
	u, good := a.self(w, r, c, authz.UserProfile)
	if !good {
		return u, false
	}
	if c.actor.Token != nil && c.actor.Token.ProjectBounded(uuid.Nil) {
		a.deny(w, r, c, authz.UserProfile, "user", u.Handle)
		return u, false
	}
	return u, true
}

func (a *API) orgDesignFor(w http.ResponseWriter, r *http.Request, c caller) (store.User, store.Organization, bool) {
	ctx := r.Context()
	org, err := a.d.Q.GetOrgBySlug(ctx, r.PathValue("org"))
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la organización.")
		return store.User{}, org, false
	}
	found := err == nil
	if found && (c.actor.Token == nil || c.actor.Token.ProjectBounded(org.ID) || !a.d.Authz.Can(ctx, c.actor, authz.OrgProfile, authz.OrgRes(org.ID))) {
		if role, rerr := a.d.Authz.OrgRole(ctx, c.actor, org.ID); rerr == nil && role != authz.RoleNone {
			a.deny(w, r, c, authz.OrgProfile, "org", org.Slug)
			return store.User{}, org, false
		}
		found = false
	}
	if !found {
		fail(w, http.StatusNotFound, "not_found", "No existe esa organización o no tienes acceso.")
		return store.User{}, org, false
	}
	u, err := a.d.Q.GetUser(ctx, c.actor.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la cuenta.")
		return u, org, false
	}
	return u, org, true
}

// designSourceReadable dice si el token puede leer el proyecto «perfil» del que se importaría; sin proyecto, lo dirá el editor.
func (a *API) designSourceReadable(w http.ResponseWriter, r *http.Request, c caller, org store.Organization) bool {
	p, err := a.d.Q.GetProject(r.Context(), store.GetProjectParams{OrgID: org.ID, Slug: "perfil"})
	if err != nil || a.d.Authz.Can(r.Context(), c.actor, authz.ProjectRead, authz.ProjectRes(p)) {
		return true
	}
	fail(w, http.StatusForbidden, "forbidden", "El token no puede leer el proyecto «perfil».")
	return false
}

func (a *API) replyDesign(w http.ResponseWriter, state DesignState, err error) {
	var said *DesignError
	switch {
	case errors.As(err, &said):
		fail(w, http.StatusUnprocessableEntity, "invalid", said.Msg)
	case err != nil:
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo completar la operación.")
	default:
		ok(w, state)
	}
}

func (a *API) userDesignGet(w http.ResponseWriter, r *http.Request, c caller) {
	u, good := a.userDesignFor(w, r, c)
	if !good {
		return
	}
	state, err := a.design.Design(r.Context(), u, nil)
	a.replyDesign(w, state, err)
}

func (a *API) userDesignPost(w http.ResponseWriter, r *http.Request, c caller) {
	u, good := a.userDesignFor(w, r, c)
	var in designIn
	if !good || !readStrict(w, r, &in) {
		return
	}
	if in.Action == "import" {
		if own, err := a.d.Q.GetOrgBySlug(r.Context(), u.Handle); err == nil && !a.designSourceReadable(w, r, c, own) {
			return
		}
	}
	state, err := a.design.ChangeDesign(r.Context(), u, nil, in.Action)
	if err == nil {
		a.au.Log(r.Context(), audit.Event{Action: audit.ProfileUpdated, ResourceKind: "user", ResourceID: u.Handle, IP: c.ip,
			Detail: map[string]any{"diseño": in.Action, "origen": "api"}}.By(c.actor))
	}
	a.replyDesign(w, state, err)
}

func (a *API) orgDesignGet(w http.ResponseWriter, r *http.Request, c caller) {
	u, org, good := a.orgDesignFor(w, r, c)
	if !good {
		return
	}
	state, err := a.design.Design(r.Context(), u, &org)
	a.replyDesign(w, state, err)
}

func (a *API) orgDesignPost(w http.ResponseWriter, r *http.Request, c caller) {
	u, org, good := a.orgDesignFor(w, r, c)
	var in designIn
	if !good || !readStrict(w, r, &in) {
		return
	}
	if in.Action == "import" && !a.designSourceReadable(w, r, c, org) {
		return
	}
	state, err := a.design.ChangeDesign(r.Context(), u, &org, in.Action)
	if err == nil {
		a.au.Log(r.Context(), audit.Event{OrgID: &org.ID, Action: audit.OrgPageUpdated, ResourceKind: "org", ResourceID: org.Slug, IP: c.ip,
			Detail: map[string]any{"diseño": in.Action, "origen": "api"}}.By(c.actor))
	}
	a.replyDesign(w, state, err)
}
