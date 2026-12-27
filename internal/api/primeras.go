package api

// La cola de primera contribución retenida (conv/retencion.go; /ayuda/comunidad). Ver la cola: quien escribió ve lo
// suyo y quien puede cambiar los ajustes del proyecto, también con un token de agente, la ve entera. Aprobar, rechazar y poner
// o quitar la opción es solo de personas. Las escrituras de quien nunca ha participado contestan 409 `held_for_review`
// (failHeld).

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/accounts"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/conv"
	"jighub/internal/idioma"
	"jighub/internal/primeras"
	"jighub/internal/proposals"
	"jighub/internal/store"
)

type heldItemJSON struct {
	ID        string       `json:"id"`
	Author    assigneeJSON `json:"author"`
	Kind      string       `json:"kind"`  // issue | comment | discussion | proposal
	Where     string       `json:"where"` // «issue nuevo», «comentario en #7»
	Title     string       `json:"title,omitempty"`
	Body      string       `json:"body,omitempty"` // vacío una vez publicado
	State     string       `json:"state"`          // pending | approved | rejected
	Note      string       `json:"note,omitempty"`
	URL       string       `json:"url,omitempty"` // lo que comenta
	CreatedAt time.Time    `json:"created_at"`
	DecidedBy string       `json:"decided_by,omitempty"`
	// Changes son los archivos de una propuesta en espera, con su diff.
	Changes []heldChangeJSON `json:"changes,omitempty"`
}

type heldChangeJSON struct {
	Path    string `json:"path"`
	OldPath string `json:"old_path,omitempty"`
	Op      string `json:"op"`
	Diff    string `json:"diff,omitempty"`
	Binary  bool   `json:"binary,omitempty"`
}

type heldListJSON struct {
	Enabled   bool           `json:"enabled"`   // se retiene: por el proyecto o por su organización
	FromOrg   bool           `json:"from_org"`  // puesto en la organización: el proyecto no lo puede quitar
	Moderator bool           `json:"moderator"` // true: la lista es la cola entera; false: solo lo tuyo
	Items     []heldItemJSON `json:"items"`
}

type heldSettingIn struct {
	Enabled *bool `json:"enabled"`
}

type orgHeldJSON struct {
	Enabled bool `json:"enabled"`
}

type heldRejectIn struct {
	Note string `json:"note,omitempty"`
}

type heldApprovedJSON struct {
	URL string `json:"url"`
}

const (
	heldPath    = "/api/v1/projects/{org}/{project}/held"
	orgHeldPath = "/api/v1/orgs/{org}/first-contributions"
)

func (a *API) registerHeld() {
	a.handle("GET "+heldPath, a.need(a.heldList))
	a.handle("PUT "+heldPath+"/settings", a.need(a.heldSettings))
	a.handle("POST "+heldPath+"/{id}/approve", a.need(a.heldApprove))
	a.handle("POST "+heldPath+"/{id}/reject", a.need(a.heldReject))
	a.handle("GET "+orgHeldPath, a.need(a.orgHeldGet))
	a.handle("PUT "+orgHeldPath, a.need(a.orgHeldSet))
}

func (a *API) orgHeldGet(w http.ResponseWriter, r *http.Request, c caller) {
	org, good := a.readableOrg(w, r, c)
	if !good {
		return
	}
	on, err := a.iss.Conv.OrgHoldEnabled(r.Context(), org.ID)
	if err != nil {
		a.failConv(w, err)
		return
	}
	ok(w, orgHeldJSON{Enabled: on})
}

// orgHeldSet es de personas, con org.defaults marcado: un agente no modera aunque su token lo lleve.
func (a *API) orgHeldSet(w http.ResponseWriter, r *http.Request, c caller) {
	org, good := a.orgForDefaults(w, r, c)
	if !good {
		return
	}
	if c.actor.Kind == "agent" {
		fail(w, http.StatusForbidden, "person_only", "Retener o no las primeras contribuciones lo decide una persona: un agente no modera.")
		return
	}
	var in heldSettingIn
	if !readJSON(w, r, &in) {
		return
	}
	if in.Enabled == nil {
		fail(w, http.StatusBadRequest, "invalid_request", "Falta `enabled`.")
		return
	}
	if err := a.iss.Conv.SetOrgHold(r.Context(), org.ID, c.actor.ID, *in.Enabled); err != nil {
		a.failConv(w, err)
		return
	}
	a.au.Log(r.Context(), audit.Event{OrgID: &org.ID, Action: "moderation.org.held.setting", ResourceKind: "organization", ResourceID: org.ID.String(),
		Detail: map[string]any{"puesto": *in.Enabled, "origen": "api"}, IP: c.ip}.By(c.actor))
	ok(w, orgHeldJSON{Enabled: *in.Enabled})
}

// failHeld contesta a lo que la cola dejó en espera o no admitió. El código de «en espera» dice que no hay que reintentar.
func failHeld(w http.ResponseWriter, err error) bool {
	var held *conv.HeldError
	switch {
	case errors.As(err, &held):
		failDetails(w, http.StatusConflict, "held_for_review", err.Error(), map[string]any{"held_id": held.ID.String()})
	case errors.Is(err, conv.ErrHeldFull):
		failCapped(w, http.StatusTooManyRequests, "held_queue_full", err)
	case errors.Is(err, conv.ErrHeldDecided):
		failConflict(w, "conflict", err)
	case conv.IsHeld(err):
		fail(w, http.StatusUnprocessableEntity, "held_not_accepted", err.Error())
	default:
		return false
	}
	return true
}

func (a *API) heldQueue() primeras.Queue {
	return primeras.Queue{Conv: a.iss.Conv, Issues: a.iss.Issues, Props: a.prop.Props, Com: a.com.Com, Q: a.d.Q}
}

// heldModerates dice si quien llama ve la cola entera: puede cambiar los ajustes del proyecto, sea persona o agente.
func (a *API) heldModerates(ctx context.Context, c caller, p store.Project) bool {
	return a.can(ctx, c, authz.ProjectSettings, p)
}

func (a *API) heldList(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	ctx := r.Context()
	state := r.URL.Query().Get("state")
	switch state {
	case "", conv.HeldPending, conv.HeldApproved, conv.HeldRejected:
	default:
		failChoice(w, http.StatusBadRequest, "invalid_request", "state", []string{conv.HeldPending, conv.HeldApproved, conv.HeldRejected})
		return
	}
	out := heldListJSON{Moderator: a.heldModerates(ctx, c, p), Items: []heldItemJSON{}}
	var err error
	own, fromOrg, err := a.iss.Conv.HoldEnabled(ctx, p.ID)
	if err != nil {
		a.failConv(w, err)
		return
	}
	out.Enabled, out.FromOrg = own || fromOrg, fromOrg
	var authors []uuid.UUID // nil: todos
	if !out.Moderator {
		_, family, _, err := a.iss.Conv.HeldFamily(ctx, c.actor.ID)
		if err != nil || len(family) == 0 {
			fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la cuenta.")
			return
		}
		authors = family
	}
	items, err := a.iss.Conv.HeldList(ctx, p.ID, authors, state)
	if err != nil {
		a.failConv(w, err)
		return
	}
	q := a.heldQueue()
	base := a.base(org, p)
	for _, h := range items {
		j := heldItemJSON{ID: h.ID.String(), Author: assigneeJSON{Handle: h.Author, Kind: h.AuthorKind}, Kind: h.Kind, Where: q.Where(idioma.Con(r.Context(), string(idioma.ES)), h),
			Title: h.Title, Body: h.Body, State: h.State, Note: h.Note, CreatedAt: h.CreatedAt, DecidedBy: h.DecidedBy}
		if path := q.Path(h); path != "" {
			j.URL = base + path
		}
		if hp := h.Extra.Proposal; hp != nil {
			for _, c := range hp.Changes {
				j.Changes = append(j.Changes, heldChangeJSON(c))
			}
		}
		out.Items = append(out.Items, j)
	}
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(out)
}

// heldDecider lee el proyecto de una decisión: una persona (nunca un agente) cuyo token puede cambiar los ajustes.
func (a *API) heldDecider(w http.ResponseWriter, r *http.Request, c caller) (store.Organization, store.Project, bool) {
	org, p, _, good := a.projectFor(w, r, c)
	if !good {
		return org, p, false
	}
	if c.actor.Kind == "agent" {
		fail(w, http.StatusForbidden, "person_only", "Aprobar o rechazar lo que está en espera lo hace una persona: un agente no modera.")
		return org, p, false
	}
	if !a.can(r.Context(), c, authz.ProjectSettings, p) {
		a.deny(w, r, c, authz.ProjectSettings, "project", p.ID.String())
		return org, p, false
	}
	return org, p, true
}

func (a *API) heldAudit(r *http.Request, c caller, p store.Project, action string, detail map[string]any) {
	a.au.Log(r.Context(), audit.Event{OrgID: &p.OrgID, Action: action, ResourceKind: "project", ResourceID: p.ID.String(),
		Detail: detail, IP: c.ip}.By(c.actor))
}

func (a *API) heldSettings(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, ok := a.heldDecider(w, r, c)
	if !ok {
		return
	}
	var in heldSettingIn
	if !readJSON(w, r, &in) {
		return
	}
	if in.Enabled == nil {
		fail(w, http.StatusBadRequest, "invalid_request", "Falta `enabled`.")
		return
	}
	if err := a.iss.Conv.SetHold(r.Context(), p.ID, c.actor.ID, *in.Enabled); err != nil {
		a.failConv(w, err)
		return
	}
	a.heldAudit(r, c, p, "moderation.held.setting", map[string]any{"puesto": *in.Enabled, "origen": "api"})
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) heldApprove(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, ok := a.heldDecider(w, r, c)
	if !ok {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		fail(w, http.StatusNotFound, "not_found", "No hay ese texto en la cola.")
		return
	}
	path, err := a.heldQueue().Approve(r.Context(), p, org.Slug, id, c.actor.ID)
	switch {
	case errors.Is(err, conv.ErrNotFound):
		fail(w, http.StatusNotFound, "not_found", "No hay ese texto en la cola, o ya no existe aquello que comentaba.")
		return
	case errors.Is(err, conv.ErrBadThread), errors.Is(err, conv.ErrBadAnchor):
		a.failConv(w, err)
		return
	case errors.Is(err, community.ErrBlocked):
		fail(w, http.StatusForbidden, community.CodeBlockedInProject, "Quien lo escribió está bloqueado en este proyecto: solo puedes rechazarlo.")
		return
	case proposals.IsUserError(err): // abrirla se comprueba otra vez: cupos, límites, rutas
		a.failProp(w, err)
		return
	case community.IsUser(err) && accounts.KindOf(err) == 0: // la categoría ya no sirve o las discusiones se apagaron
		fail(w, http.StatusUnprocessableEntity, "invalid", err.Error()+".")
		return
	case err != nil:
		a.failIssue(w, err)
		return
	}
	a.heldAudit(r, c, p, "moderation.held.approve", map[string]any{"id": id.String(), "origen": "api"})
	_ = json.NewEncoder(w).Encode(heldApprovedJSON{URL: strings.TrimRight(a.base(org, p), "/") + path})
}

func (a *API) heldReject(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, ok := a.heldDecider(w, r, c)
	if !ok {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		fail(w, http.StatusNotFound, "not_found", "No hay ese texto en la cola.")
		return
	}
	var in heldRejectIn
	if r.ContentLength != 0 && !readJSON(w, r, &in) { // el motivo es opcional
		return
	}
	if err := a.iss.Conv.RejectHeld(r.Context(), p.ID, id, c.actor.ID, strings.TrimSpace(in.Note)); err != nil {
		a.failConv(w, err)
		return
	}
	a.heldAudit(r, c, p, "moderation.held.reject", map[string]any{"id": id.String(), "origen": "api"})
	w.WriteHeader(http.StatusNoContent)
}

func init() {
	g := projectGroup + "/held"
	docs["GET "+g] = opDoc{Tag: tCommunity, Summary: "Primeras contribuciones en espera", Perm: authz.ProjectRead, Resp: heldListJSON{},
		Query: []Param{{Name: "state", In: "query", Type: "string", Enum: []string{"pending", "approved", "rejected"}, Desc: "Por defecto, todos."}},
		Desc:  "Con la opción puesta, el issue, la discusión, la propuesta o el comentario de quien nunca ha participado en el proyecto espera aquí y nadie más lo ve; la escritura contesta 409 `held_for_review` y no hay que repetirla. Quien puede cambiar los ajustes del proyecto ve la cola entera (`moderator`); los demás, lo suyo."}
	docs["PUT "+g+"/settings"] = opDoc{Tag: tCommunity, Summary: "Retener o no las primeras contribuciones", Perm: authz.ProjectSettings, Body: heldSettingIn{}, NoContent: true,
		Desc: "Apagado por omisión. Solo personas. Apagarlo no toca lo que ya espera. Si la organización lo tiene puesto (`from_org`), se sigue reteniendo."}
	docs["GET "+orgHeldPath] = opDoc{Tag: tCommunity, Summary: "Si la organización retiene las primeras contribuciones", Perm: authz.OrgRead, Resp: orgHeldJSON{}}
	docs["PUT "+orgHeldPath] = opDoc{Tag: tCommunity, Summary: "Retener o no las primeras contribuciones en toda la organización", Perm: authz.OrgDefaults, Body: heldSettingIn{}, Resp: orgHeldJSON{},
		Desc: "Apagado por omisión. Vale para todos sus proyectos; uno puede ponerlo por su cuenta, pero no quitar este. Solo personas, con `org.defaults` marcado en el token."}
	docs["POST "+g+"/{id}/approve"] = opDoc{Tag: tCommunity, Summary: "Publicar lo que esperaba", Perm: authz.ProjectSettings, Resp: heldApprovedJSON{},
		Desc: "Se crea el issue, la discusión, la propuesta o el comentario firmado por quien lo escribió, y entonces avisa y cuenta. Vale también para uno rechazado. Solo personas."}
	docs["POST "+g+"/{id}/reject"] = opDoc{Tag: tCommunity, Summary: "Rechazar lo que esperaba", Perm: authz.ProjectSettings, Body: heldRejectIn{}, NoContent: true,
		Desc: "No se publica ni se borra: queda rechazado, con `note` para su autor. Solo personas."}
}
