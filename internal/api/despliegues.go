package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/antesdesubir"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/campoerr"
	"jighub/internal/deployments"
	"jighub/internal/releases"
	"jighub/internal/store"
	"jighub/internal/tope"
)

// API de entornos y despliegues: /api/v1/projects/{org}/{project}/{environments,deployments} (docs/diseno/despliegues.md).
// Todo pide token y pertenecer al proyecto o a su organización, aunque el proyecto sea público. Apuntar y mover un despliegue
// pide `project.deploy`; el visto bueno no se da por aquí, solo en la web. Las reglas están en internal/deployments.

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
	a.handle("GET /api/v1/orgs/{org}/environments", a.need(a.orgEnvironments)) // despliegues_org.go
	a.handle("GET "+b+"/environments", a.need(a.envList))
	a.handle("GET "+b+"/environments/{name}/check", a.need(a.envCheck)) // despliegues_comprobar.go
	a.handle("GET "+b+"/environments/{name}/pending", a.need(a.envPending))
	a.registerDeploymentStats() // despliegues_metricas.go
	a.handle("POST "+b+"/environments/{name}/lock", a.need(a.envLock))
	a.handle("POST "+b+"/environments/{name}/rollback", a.need(a.envRollback))
	a.handle("POST "+b+"/environments/{name}/unlock", a.need(a.envUnlock))
	a.handle("GET "+b+"/deployments", a.need(a.depList))
	a.handle("GET "+b+"/deployments/approvals", a.need(a.depDecisions))
	a.handle("POST "+b+"/deployments", a.need(a.depCreate))
	a.handle("GET "+b+"/deployments/{id}", a.need(a.depGet))
	a.handle("POST "+b+"/deployments/{id}/status", a.need(a.depStatus))
	a.handle("POST "+b+"/deployments/{id}/approve", a.need(a.depDecide))
	a.handle("POST "+b+"/deployments/{id}/reject", a.need(a.depDecide))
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
	// Incomplete: lo que no se pudo leer ahora (los eventos), para no tomarlo por vacío.
	Incomplete []string `json:"incomplete,omitempty"`
	// Automatic: lo pidió jighub solo; no lo aprueba quien escribió lo que entra. NoApprover: por qué no queda quien lo apruebe.
	Automatic  bool   `json:"automatic,omitempty"`
	NoApprover string `json:"no_approver,omitempty"`
	// Retires: es anterior a lo puesto, así que lo decide una persona y retiraría esto.
	Retires *retiresJSON `json:"retires,omitempty"`
	// NotBefore es el final de la espera programada; Waiting dice por qué todavía no puede empezar (espera, ventana o
	// congelación) y ReadyAt cuándo se espera que pueda.
	NotBefore time.Time `json:"not_before,omitzero"`
	Waiting   string    `json:"waiting,omitempty"`
	ReadyAt   time.Time `json:"ready_at,omitzero"`
	SkippedBy string    `json:"skipped_by,omitempty"`
	// Approvals y ApprovalsRequired: los vistos buenos dados y los que hacen falta.
	Approvals         int `json:"approvals,omitempty"`
	ApprovalsRequired int `json:"approvals_required,omitempty"`
	// Approvers y ExpiresAt solo van en un pedido sin decidir: quiénes pueden dar el visto bueno, si el entorno los elige, y
	// cuándo caduca, si caduca.
	Approvers []string  `json:"approvers,omitempty"`
	ExpiresAt time.Time `json:"expires_at,omitzero"`
}

type retiresJSON struct {
	CurrentTx uint64   `json:"current_tx"` // lo puesto hoy en el entorno
	Total     int64    `json:"total"`
	Changes   []string `json:"changes"` // «@N motivo», los primeros
}

// withHold añade por qué todavía no puede empezar. Si no se puede saber, va sin ello: al empezar se vuelve a mirar.
func (a *API) withHold(ctx context.Context, p store.Project, d deployments.Deployment, j deploymentJSON) deploymentJSON {
	h, err := a.dep.Deployments.HoldOf(ctx, p, d)
	if err != nil || h == nil {
		return j
	}
	j.Waiting, j.ReadyAt = h.Reason, h.Until
	return j
}

// withNoApprover dice si no queda nadie que pueda dar el visto bueno. Si no se puede saber, va sin ello.
func (a *API) withNoApprover(ctx context.Context, p store.Project, d deployments.Deployment, j deploymentJSON) deploymentJSON {
	if why, err := a.dep.Deployments.NoApprover(ctx, p, d); err == nil {
		j.NoApprover = why
	}
	return j
}

// withDecision añade a un pedido sin decidir quién puede decidirlo y hasta cuándo. Si no se puede saber, va sin ello.
func (a *API) withDecision(ctx context.Context, p store.Project, d deployments.Deployment, j deploymentJSON) deploymentJSON {
	if d.State != deployments.StateRequested {
		return j
	}
	env, err := a.dep.Deployments.Environment(ctx, p, d.Environment)
	if err != nil || env.ID != d.EnvironmentID() {
		return j
	}
	j.Approvers = env.Approvers
	if env.ExpireHours > 0 {
		j.ExpiresAt = d.CreatedAt.Add(time.Duration(env.ExpireHours) * time.Hour).UTC()
	}
	return j
}

// withRetires añade lo que el despliegue pendiente retiraría. Si no se puede saber, va sin ello.
func (a *API) withRetires(ctx context.Context, p store.Project, d deployments.Deployment, j deploymentJSON) deploymentJSON {
	r, err := a.dep.Deployments.Retreat(ctx, p, d)
	if err != nil || r == nil {
		return j
	}
	j.Retires = &retiresJSON{CurrentTx: r.CurrentTx, Total: r.Total, Changes: []string{}}
	for _, c := range r.Changes[:min(len(r.Changes), 20)] {
		j.Retires.Changes = append(j.Retires.Changes, fmt.Sprintf("@%d %s", c.Tx, c.Motive))
	}
	return j
}

type environmentJSON struct {
	Name          string            `json:"name"`
	URL           string            `json:"url,omitempty"`
	Order         int               `json:"order"`
	Protected     bool              `json:"protected"`
	NeedsApproval bool              `json:"needs_approval"`
	NoAuthors     bool              `json:"authors_cannot_approve"` // quien escribió lo que entra no da el visto bueno
	PeopleOnly    bool              `json:"people_only"`
	VerifiedOnly  bool              `json:"verified_only"`
	WaitMinutes   int               `json:"wait_minutes,omitempty"`
	PreviousMin   int               `json:"previous_minutes,omitempty"` // lo mínimo en el entorno anterior antes de empezar
	AutoRollback  bool              `json:"auto_rollback,omitempty"`    // pide solo volver atrás si el despliegue o sus checks fallan
	Window        string            `json:"window,omitempty"`           // «lunes, martes de 09:00 a 17:00 (America/Bogota)»
	RespectFreeze bool              `json:"respects_freeze"`
	Approvals     int               `json:"approvals_required"`
	ExpireHours   int               `json:"expire_hours,omitempty"`
	OneAtATime    bool              `json:"one_at_a_time"`
	NeedsPrevious bool              `json:"requires_previous"`
	ReleasedOnly  bool              `json:"released_only"`
	AutoRequest   string            `json:"auto_request,omitempty"` // verde | version | anterior
	Approvers     []string          `json:"approvers,omitempty"`    // personas y equipos elegidos para el visto bueno
	Deployers     []string          `json:"deployers,omitempty"`
	Variables     map[string]string `json:"variables,omitempty"` // sin secretos
	PublicBadge   bool              `json:"public_badge"`
	RunTimeout    int               `json:"run_timeout_minutes,omitempty"`
	Locked        bool              `json:"locked"`
	LockedBy      string            `json:"locked_by,omitempty"`
	LockReason    string            `json:"lock_reason,omitempty"`
	Current       *deploymentJSON   `json:"current,omitempty"`
	BehindTip     int64             `json:"behind_tip"`
	Previous      string            `json:"previous,omitempty"`
	BehindPrev    int64             `json:"behind_previous"`
	AheadPrev     int64             `json:"ahead_of_previous"`
	Open          []deploymentJSON  `json:"open,omitempty"`
	// LastFailed: el último intento falló (no cambia Current). RollbackTx: el @N al que pediría volver «rollback».
	LastFailed *deploymentJSON `json:"last_failed,omitempty"`
	RollbackTx uint64          `json:"rollback_tx,omitempty"`
}

func depView(base string, d deployments.Deployment) deploymentJSON {
	return deploymentJSON{ID: d.ID.String(), Environment: d.Environment, Tx: d.Tx, State: d.State, Rollback: d.Rollback, LogURL: d.LogURL,
		Note: d.Note, OutcomeNote: d.OutcomeNote, RequestedBy: d.RequestedBy, Agent: d.Agent, Token: d.Token, DecidedBy: d.DecidedBy,
		CreatedAt: d.CreatedAt, DecidedAt: d.DecidedAt, StartedAt: d.StartedAt, FinishedAt: d.FinishedAt, URL: base + "/entornos/" + d.Environment,
		NotBefore: d.NotBefore, SkippedBy: d.SkippedBy, Approvals: d.Approvals, ApprovalsRequired: d.Required,
		Automatic: d.Automatic()}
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
		tope.SetRetryAfter(w.Header(), e.Retry)
	}
	failField(w, status, e.Code, e.Msg, err)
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
		j := environmentJSON{Name: e.Name, URL: e.URL, Order: e.Position, Protected: e.Protected(), NeedsApproval: e.NeedsApproval, NoAuthors: e.AuthorsExcluded, PeopleOnly: e.PeopleOnly, VerifiedOnly: e.VerifiedOnly,
			BehindTip: e.Behind, Previous: e.Previous, BehindPrev: e.BehindPrev, AheadPrev: e.AheadPrev,
			WaitMinutes: e.WaitMinutes, PreviousMin: e.PreviousMinutes, AutoRollback: e.AutoRollback, RespectFreeze: e.RespectsFreeze, ExpireHours: e.ExpireHours, OneAtATime: e.OneAtATime,
			NeedsPrevious: e.RequiresPrevious, ReleasedOnly: e.ReleasedOnly, Approvers: e.Approvers, AutoRequest: e.AutoRequest,
			Variables: e.Variables, PublicBadge: e.PublicBadge, RunTimeout: e.RunTimeoutMinutes,
			Locked: e.Locked(), LockedBy: e.LockedBy, LockReason: e.LockReason}
		if e.NeedsApproval {
			j.Approvals = e.Required()
		}
		if e.Window != nil {
			j.Window = e.Window.String()
		}
		j.Deployers = e.DeployerNames()
		j.RollbackTx = e.RevertTx
		if e.Failed != nil {
			last := depView(base, *e.Failed)
			j.LastFailed = &last
		}
		if e.Current != nil {
			cur := depView(base, *e.Current)
			j.Current = &cur
		} else {
			j.BehindTip = int64(tip)
		}
		for _, d := range e.Open {
			j.Open = append(j.Open, a.withHold(r.Context(), p, d, depView(base, d)))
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
	// Before es lo que conviene mirar antes de subir; también va al final de `text`.
	Before antesdesubir.Notes `json:"before"`
}

func shipChanges(list []deployments.Change) []shipChangeJSON {
	out := make([]shipChangeJSON, 0, len(list))
	for _, c := range list {
		out = append(out, shipChangeJSON{Tx: c.Tx, Motive: c.Motive, Agent: c.Agent, RevertedBy: c.RevertedBy})
	}
	return out
}

// shipHeading encabeza el texto para pegar. done: se cuenta un despliegue que terminó bien.
func shipHeading(done, back bool) string {
	switch {
	case back && done:
		return "Qué se retiró al volver atrás en"
	case back:
		return "Qué se retiraría al volver atrás en"
	case done:
		return "Qué subió a"
	}
	return "Qué sale en"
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
	// Lo que subió con un despliegue ya apuntado: de lo que había antes a su @N.
	past := r.URL.Query().Get("deployment")
	back, done := false, false
	if past != "" {
		id, err := uuid.Parse(past)
		if err != nil {
			fail(w, http.StatusNotFound, "not_found", "No hay ningún despliegue con ese identificador.")
			return
		}
		d, err := a.dep.Deployments.Get(ctx, p, id)
		if err != nil {
			a.failDep(w, r, c, p, authz.ProjectRead, err)
			return
		}
		if d.EnvironmentID() != envs[i].ID {
			fail(w, http.StatusNotFound, "not_found", "Ese despliegue no es de este entorno.")
			return
		}
		if from, err = a.dep.Deployments.Before(ctx, p, d); err != nil {
			a.failDep(w, r, c, p, authz.ProjectRead, err)
			return
		}
		to, done = d.Tx, d.State == deployments.StateOK
		if from > to { // una vuelta atrás: se cuenta lo que retiró
			from, to, back = to, from, true
		}
	}
	for key, dst := range map[string]*uint64{"from": &from, "to": &to} {
		if past != "" {
			break
		}
		if raw := r.URL.Query().Get(key); raw != "" {
			n, err := strconv.ParseUint(strings.TrimPrefix(raw, "@"), 10, 63)
			if err != nil || n > tip && !a.landExists(ctx, p, n) { // la punta guardada va unos segundos detrás
				failDetails(w, http.StatusUnprocessableEntity, "invalid_request", "`from` y `to` son @N del tronco principal, hasta la punta.",
					campoerr.Dato{Field: key, Expected: "un @N del tronco principal, hasta la punta"})
				return
			}
			*dst = n
		}
	}
	if from > to {
		failDetails(w, http.StatusUnprocessableEntity, "invalid_request", "`from` no puede ser posterior a `to`.", campoerr.Dato{Field: "from", Expected: "no posterior a to"})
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
		Text: sh.Text(shipHeading(done, back) + " " + name + " (" + org.Slug + "/" + p.Slug + ")")}
	out.Before = a.beforeUpgrade(ctx, p, "", sh.From, sh.To, sh.Summary.Tasks)
	out.Text += out.Before.Markdown(back)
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
	j := a.withNoApprover(ctx, p, d, a.withHold(ctx, p, d, a.withRetires(ctx, p, d, depView(base, d))))
	j = a.withDecision(ctx, p, d, j)
	events, err := a.dep.Deployments.Events(ctx, p, d.ID)
	if err != nil {
		slog.WarnContext(ctx, "api: eventos de un despliegue", "despliegue", d.ID, "error", err)
		j.Incomplete = []string{"los eventos"}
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
	Tx          uint64 `json:"tx,omitempty"`
	// Release es la etiqueta de una versión (o «latest»), en vez de tx.
	Release string `json:"release,omitempty"`
	LogURL  string `json:"log_url,omitempty"`
	Note    string `json:"note,omitempty"`
}

// releaseTx pone en in.Tx el @N de la versión pedida por su nombre.
func (a *API) releaseTx(w http.ResponseWriter, r *http.Request, c caller, p store.Project, in *deploymentIn) bool {
	if in.Release == "" {
		return true
	}
	if in.Tx != 0 {
		failDetails(w, http.StatusUnprocessableEntity, "invalid", "Di tx o release, no los dos.", campoerr.Dato{Field: "release", Expected: "vacío cuando va tx"})
		return false
	}
	if a.rel.Rels == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "Las versiones no están disponibles.")
		return false
	}
	rel, good := a.relNamed(w, r, c, p, in.Release)
	if !good {
		return false
	}
	tx, err := rel.DeployTx()
	if err != nil {
		failDetails(w, http.StatusUnprocessableEntity, "invalid", err.Error(), campoerr.Dato{Field: "release", Expected: "una versión publicada que se pueda desplegar, o latest"})
		return false
	}
	in.Tx = tx
	return true
}

func (a *API) depCreate(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, good := a.depProject(w, r, c)
	if !good {
		return
	}
	var in deploymentIn
	if !decodeBody(w, r, &in) || a.halted(w, r, c, p) || !a.releaseTx(w, r, c, p, &in) {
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
	a.depAudit(r.Context(), c, p, audit.DeploymentRequested, d)
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(a.withDecision(r.Context(), p, d, a.withHold(r.Context(), p, d, a.withRetires(r.Context(), p, d, depView(a.base(org, p), d)))))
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
	a.depAudit(r.Context(), c, p, audit.DeploymentStatus, d)
	ok(w, depView(a.base(org, p), d))
}

// depDecide contesta a quien intente dar o negar el visto bueno por la API: se hace en la web. El intento queda en la
// auditoría como cualquier otro que se niega.
func (a *API) depDecide(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, good := a.depProject(w, r, c)
	if !good {
		return
	}
	a.failDep(w, r, c, p, authz.ProjectApprove, deployments.ErrApproveOnWeb)
}
