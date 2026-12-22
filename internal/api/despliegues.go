package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/deployments"
	"jighub/internal/releases"
	"jighub/internal/store"
)

// API de entornos y despliegues: /api/v1/projects/{org}/{project}/{environments,deployments} (docs/diseno/despliegues.md).
// Todo pide token y pertenecer al proyecto o a su organización, aunque el proyecto sea público. Apuntar y mover un despliegue
// pide `project.deploy`; el visto bueno, una persona con `project.approve`. Las reglas están en internal/deployments.

// DeploymentTools son los servicios de la API de despliegues; se conectan con SetDeployments porque nacen después que la API.
type DeploymentTools struct {
	Deployments *deployments.Service
	// Tip da la punta del tronco principal; Refresh pone al día su índice hasta ella.
	Tip     func(ctx context.Context, p store.Project) (uint64, error)
	Refresh func(ctx context.Context, p store.Project, tip uint64) bool
}

// SetDeployments registra las rutas de entornos y despliegues.
func (a *API) SetDeployments(t DeploymentTools) {
	a.dep = t
	b := "/api/v1/projects/{org}/{project}"
	a.handle("GET "+b+"/environments", a.need(a.envList))
	a.handle("GET "+b+"/environments/{name}/pending", a.need(a.envPending))
	a.handle("GET "+b+"/deployments", a.need(a.depList))
	a.handle("POST "+b+"/deployments", a.need(a.depCreate))
	a.handle("GET "+b+"/deployments/{id}", a.need(a.depGet))
	a.handle("POST "+b+"/deployments/{id}/status", a.need(a.depStatus))
	a.handle("POST "+b+"/deployments/{id}/approve", a.need(a.depApprove))
	a.handle("POST "+b+"/deployments/{id}/reject", a.need(a.depReject))
}

type deploymentEventJSON struct {
	State string    `json:"state"`
	By    string    `json:"by"`
	Token string    `json:"token,omitempty"`
	Note  string    `json:"note,omitempty"`
	At    time.Time `json:"at"`
}

type deploymentJSON struct {
	ID          string                `json:"id"`
	Environment string                `json:"environment"`
	Tx          uint64                `json:"tx"`
	State       string                `json:"state"` // pedido | autorizado | en_curso | correcto | fallido | rechazado | cancelado
	Rollback    bool                  `json:"rollback,omitempty"`
	LogURL      string                `json:"log_url,omitempty"`
	Note        string                `json:"note,omitempty"`
	OutcomeNote string                `json:"outcome_note,omitempty"`
	RequestedBy string                `json:"requested_by"`
	Agent       bool                  `json:"agent"`
	Token       string                `json:"token,omitempty"`
	DecidedBy   string                `json:"decided_by,omitempty"`
	CreatedAt   time.Time             `json:"created_at"`
	DecidedAt   time.Time             `json:"decided_at,omitzero"`
	StartedAt   time.Time             `json:"started_at,omitzero"`
	FinishedAt  time.Time             `json:"finished_at,omitzero"`
	URL         string                `json:"url"`
	Events      []deploymentEventJSON `json:"events,omitempty"`
}

type environmentJSON struct {
	Name          string           `json:"name"`
	URL           string           `json:"url,omitempty"`
	Order         int              `json:"order"`
	Protected     bool             `json:"protected"`
	NeedsApproval bool             `json:"needs_approval"`
	PeopleOnly    bool             `json:"people_only"`
	VerifiedOnly  bool             `json:"verified_only"`
	Deployers     []string         `json:"deployers,omitempty"`
	Current       *deploymentJSON  `json:"current,omitempty"`
	BehindTip     int64            `json:"behind_tip"`
	Previous      string           `json:"previous,omitempty"`
	BehindPrev    int64            `json:"behind_previous"`
	AheadPrev     int64            `json:"ahead_of_previous"`
	Open          []deploymentJSON `json:"open,omitempty"`
}

func depView(base string, d deployments.Deployment) deploymentJSON {
	return deploymentJSON{ID: d.ID.String(), Environment: d.Environment, Tx: d.Tx, State: d.State, Rollback: d.Rollback, LogURL: d.LogURL,
		Note: d.Note, OutcomeNote: d.OutcomeNote, RequestedBy: d.RequestedBy, Agent: d.Agent, Token: d.Token, DecidedBy: d.DecidedBy,
		CreatedAt: d.CreatedAt, DecidedAt: d.DecidedAt, StartedAt: d.StartedAt, FinishedAt: d.FinishedAt, URL: base + "/entornos/" + d.Environment}
}

// depProject resuelve el proyecto y exige pertenecer a él.
func (a *API) depProject(w http.ResponseWriter, r *http.Request, c caller) (store.Organization, store.Project, bool) {
	org, p, _, good := a.projectFor(w, r, c)
	if !good {
		return org, p, false
	}
	if !a.dep.Deployments.CanView(r.Context(), c.actor, p) {
		fail(w, http.StatusForbidden, "forbidden", "Los despliegues los ven quienes pertenecen al proyecto o a su organización.")
		return org, p, false
	}
	return org, p, true
}

func (a *API) depWho(c caller) deployments.Who {
	who := deployments.Who{Actor: c.actor, IP: c.ip}
	if c.token != nil {
		who.TokenName = c.token.Token.Name
	}
	return who
}

// act es lo que se intentaba hacer: es la que se anota si se niega.
func (a *API) failDep(w http.ResponseWriter, r *http.Request, c caller, p store.Project, act authz.Action, err error) {
	var e *deployments.Error
	if !errors.As(err, &e) {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo completar la operación.")
		return
	}
	status := http.StatusUnprocessableEntity
	switch e.Kind {
	case deployments.KindForbidden:
		status = http.StatusForbidden
		a.au.Log(r.Context(), audit.Event{OrgID: &p.OrgID, Action: audit.AccessDenied, ResourceKind: "project", ResourceID: p.ID.String(), Result: audit.Denied, IP: c.ip,
			Detail: map[string]any{"acción": string(act), "motivo": e.Code, "origen": "api"}}.By(c.actor))
	case deployments.KindConflict:
		status = http.StatusConflict
	case deployments.KindNotFound:
		status = http.StatusNotFound
	case deployments.KindRate:
		status = http.StatusTooManyRequests
		w.Header().Set("Retry-After", "3600")
	}
	fail(w, status, e.Code, e.Msg)
}

// depID es el identificador de la ruta.
func depID(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		fail(w, http.StatusNotFound, "not_found", "No hay ningún despliegue con ese identificador.")
		return uuid.Nil, false
	}
	return id, true
}

func (a *API) envList(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, good := a.depProject(w, r, c)
	if !good {
		return
	}
	tip, err := a.dep.Tip(r.Context(), p)
	if err != nil {
		fail(w, http.StatusBadGateway, "server_error", "El servidor de jig no responde: no se sabe por dónde va el tronco.")
		return
	}
	a.dep.Refresh(r.Context(), p, tip)
	envs, err := a.dep.Deployments.Overview(r.Context(), p, tip)
	if err != nil {
		a.failDep(w, r, c, p, authz.ProjectRead, err)
		return
	}
	base := a.base(org, p)
	out := make([]environmentJSON, 0, len(envs))
	for _, e := range envs {
		j := environmentJSON{Name: e.Name, URL: e.URL, Order: e.Position, Protected: e.Protected(), NeedsApproval: e.NeedsApproval, PeopleOnly: e.PeopleOnly, VerifiedOnly: e.VerifiedOnly,
			BehindTip: e.Behind, Previous: e.Previous, BehindPrev: e.BehindPrev, AheadPrev: e.AheadPrev}
		for _, d := range e.Deployers {
			j.Deployers = append(j.Deployers, d.Handle)
		}
		if e.Current != nil {
			cur := depView(base, *e.Current)
			j.Current = &cur
		} else {
			j.BehindTip = int64(tip)
		}
		for _, d := range e.Open {
			j.Open = append(j.Open, depView(base, d))
		}
		out = append(out, j)
	}
	if pg, good := paginate(w, r, out, func(j environmentJSON) string { return j.Name }, seqKey); good {
		ok(w, pg)
	}
}

type shipIssueJSON struct {
	Number int    `json:"number"`
	Title  string `json:"title"`
	Tx     uint64 `json:"tx"`
	Closed bool   `json:"closed"`
}

type shipChangeJSON struct {
	Tx         uint64 `json:"tx"`
	Motive     string `json:"motive"`
	Agent      string `json:"agent"`
	RevertedBy uint64 `json:"reverted_by,omitempty"`
}

type shipmentJSON struct {
	Environment string           `json:"environment"`
	FromTx      uint64           `json:"from_tx"`
	ToTx        uint64           `json:"to_tx"`
	Changes     releases.Summary `json:"changes"`
	Issues      []shipIssueJSON  `json:"issues"`
	Dropped     []shipChangeJSON `json:"dropped"`
	Removed     []shipChangeJSON `json:"removed"`
	Restored    []shipChangeJSON `json:"restored"`
	Text        string           `json:"text"`
}

func shipChanges(list []deployments.Change) []shipChangeJSON {
	out := make([]shipChangeJSON, 0, len(list))
	for _, c := range list {
		out = append(out, shipChangeJSON{Tx: c.Tx, Motive: c.Motive, Agent: c.Agent, RevertedBy: c.RevertedBy})
	}
	return out
}

// envPending es lo que sale al subir un entorno: por omisión, de lo que tiene a la punta.
func (a *API) envPending(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, good := a.depProject(w, r, c)
	if !good {
		return
	}
	_, _, cp, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	if a.rel.Rels == nil {
		fail(w, http.StatusServiceUnavailable, "server_error", "Esta instalación no tiene Versiones conectado.")
		return
	}
	ctx := r.Context()
	tip, err := a.dep.Tip(ctx, p)
	if err != nil {
		fail(w, http.StatusBadGateway, "server_error", "El servidor de jig no responde: no se sabe por dónde va el tronco.")
		return
	}
	a.dep.Refresh(ctx, p, tip)
	envs, err := a.dep.Deployments.Overview(ctx, p, tip)
	if err != nil {
		a.failDep(w, r, c, p, authz.ProjectRead, err)
		return
	}
	name := r.PathValue("name")
	i := slices.IndexFunc(envs, func(e deployments.EnvStatus) bool { return e.Name == name })
	if i < 0 {
		fail(w, http.StatusNotFound, "not_found", "No hay ningún entorno con ese nombre.")
		return
	}
	var from uint64
	if envs[i].Current != nil {
		from = envs[i].Current.Tx
	}
	to := tip
	for key, dst := range map[string]*uint64{"from": &from, "to": &to} {
		if raw := r.URL.Query().Get(key); raw != "" {
			n, err := strconv.ParseUint(strings.TrimPrefix(raw, "@"), 10, 63)
			if err != nil || n > tip {
				fail(w, http.StatusUnprocessableEntity, "invalid_request", "`from` y `to` son @N del tronco principal, hasta la punta.")
				return
			}
			*dst = n
		}
	}
	if from > to {
		fail(w, http.StatusUnprocessableEntity, "invalid_request", "`from` no puede ser posterior a `to`.")
		return
	}
	sum, err := a.rel.Rels.Summarize(ctx, p, cp, from, to)
	if err != nil {
		a.failDep(w, r, c, p, authz.ProjectRead, err)
		return
	}
	sh, err := a.dep.Deployments.Shipment(ctx, p, sum)
	if err != nil {
		a.failDep(w, r, c, p, authz.ProjectRead, err)
		return
	}
	out := shipmentJSON{Environment: name, FromTx: sh.From, ToTx: sh.To, Changes: sh.Summary, Issues: []shipIssueJSON{},
		Dropped: shipChanges(sh.Dropped), Removed: shipChanges(sh.Removed), Restored: shipChanges(sh.Restored),
		Text: sh.Text("Qué sale en " + name + " (" + org.Slug + "/" + p.Slug + ")")}
	for _, is := range sh.Issues {
		out.Issues = append(out.Issues, shipIssueJSON{Number: is.Number, Title: is.Title, Tx: is.Tx, Closed: is.Closed})
	}
	ok(w, out)
}

func (a *API) depList(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, good := a.depProject(w, r, c)
	if !good {
		return
	}
	limit, cursor, good := params(w, r)
	if !good {
		return
	}
	var env, before *uuid.UUID
	if name := r.URL.Query().Get("environment"); name != "" {
		e, err := a.dep.Deployments.Environment(r.Context(), p, name)
		if err != nil {
			a.failDep(w, r, c, p, authz.ProjectRead, err)
			return
		}
		env = &e.ID
	}
	if cursor != "" {
		id, err := uuid.Parse(cursor)
		if err != nil {
			fail(w, http.StatusBadRequest, "invalid_cursor", "El cursor no es válido: pide la lista desde el principio.")
			return
		}
		before = &id
	}
	list, next, err := a.dep.Deployments.History(r.Context(), p, env, before, min(limit, deployments.PageSize))
	if err != nil {
		a.failDep(w, r, c, p, authz.ProjectRead, err)
		return
	}
	base := a.base(org, p)
	pg := Page[deploymentJSON]{Data: []deploymentJSON{}}
	for _, d := range list {
		pg.Data = append(pg.Data, depView(base, d))
	}
	if next != nil {
		cur := encodeCursor(next.String())
		pg.NextCursor = &cur
		setNextLink(w, r, cur)
	}
	ok(w, pg)
}

// depDetail añade los eventos.
func (a *API) depDetail(ctx context.Context, base string, p store.Project, d deployments.Deployment) deploymentJSON {
	j := depView(base, d)
	events, err := a.dep.Deployments.Events(ctx, p, d.ID)
	if err != nil {
		return j
	}
	for _, e := range events {
		j.Events = append(j.Events, deploymentEventJSON{State: e.State, By: e.Actor, Token: e.Token, Note: e.Note, At: e.At})
	}
	return j
}

func (a *API) depGet(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, good := a.depProject(w, r, c)
	if !good {
		return
	}
	id, good := depID(w, r)
	if !good {
		return
	}
	d, err := a.dep.Deployments.Get(r.Context(), p, id)
	if err != nil {
		a.failDep(w, r, c, p, authz.ProjectRead, err)
		return
	}
	ok(w, a.depDetail(r.Context(), a.base(org, p), p, d))
}

type deploymentIn struct {
	Environment string `json:"environment"`
	Tx          uint64 `json:"tx"`
	LogURL      string `json:"log_url,omitempty"`
	Note        string `json:"note,omitempty"`
}

func (a *API) depCreate(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, good := a.depProject(w, r, c)
	if !good {
		return
	}
	var in deploymentIn
	if !decodeBody(w, r, &in) {
		return
	}
	// El índice del tronco puede ir detrás de la punta, y la punta que se guarda unos segundos también: se mira el @N pedido, para
	// que uno recién entrado (un despliegue justo tras el land) valga.
	a.landExists(r.Context(), p, in.Tx)
	d, err := a.dep.Deployments.Request(r.Context(), p, a.depWho(c), deployments.Request{Environment: in.Environment, Tx: in.Tx, LogURL: in.LogURL, Note: in.Note})
	if err != nil {
		a.failDep(w, r, c, p, authz.ProjectDeploy, err)
		return
	}
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(depView(a.base(org, p), d))
}

type deploymentStatusIn struct {
	State  string `json:"state"` // en_curso | correcto | fallido | cancelado
	LogURL string `json:"log_url,omitempty"`
	Note   string `json:"note,omitempty"`
}

func (a *API) depStatus(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, good := a.depProject(w, r, c)
	if !good {
		return
	}
	id, good := depID(w, r)
	if !good {
		return
	}
	var in deploymentStatusIn
	if !decodeBody(w, r, &in) {
		return
	}
	d, err := a.dep.Deployments.SetState(r.Context(), p, a.depWho(c), id, in.State, in.Note, in.LogURL)
	if err != nil {
		a.failDep(w, r, c, p, authz.ProjectDeploy, err)
		return
	}
	ok(w, depView(a.base(org, p), d))
}

type deploymentDecisionIn struct {
	Note string `json:"note,omitempty"`
}

func (a *API) depDecide(w http.ResponseWriter, r *http.Request, c caller, approve bool) {
	org, p, good := a.depProject(w, r, c)
	if !good {
		return
	}
	id, good := depID(w, r)
	if !good {
		return
	}
	var in deploymentDecisionIn
	if r.ContentLength != 0 && !decodeBody(w, r, &in) {
		return
	}
	d, err := a.dep.Deployments.Decide(r.Context(), p, a.depWho(c), id, approve, in.Note)
	if err != nil {
		a.failDep(w, r, c, p, authz.ProjectApprove, err)
		return
	}
	ok(w, depView(a.base(org, p), d))
}

func (a *API) depApprove(w http.ResponseWriter, r *http.Request, c caller) {
	a.depDecide(w, r, c, true)
}

func (a *API) depReject(w http.ResponseWriter, r *http.Request, c caller) {
	a.depDecide(w, r, c, false)
}
