package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/approvals"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/jigd"
	"jighub/internal/labels"
	"jighub/internal/notify"
	"jighub/internal/review"
	"jighub/internal/store"
	"jighub/internal/webhooks"
)

// ---- etiquetas del proyecto ----

type labelFullJSON struct {
	Name        string `json:"name"`
	Color       string `json:"color"`
	Description string `json:"description"`
	Inherited   bool   `json:"inherited"` // viene del juego de la organización
	Uses        int    `json:"uses"`
}

func labelFull(l labels.Label) labelFullJSON {
	return labelFullJSON{Name: l.Name, Color: l.Color, Description: l.Description, Inherited: l.Inherited, Uses: l.Uses}
}

func (a *API) failLabel(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, labels.ErrNotFound):
		fail(w, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, labels.ErrTaken):
		fail(w, http.StatusConflict, "conflict", err.Error())
	case errors.Is(err, labels.ErrName), errors.Is(err, labels.ErrColor), errors.Is(err, labels.ErrDesc):
		fail(w, http.StatusUnprocessableEntity, "invalid", err.Error())
	default:
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo completar la operación.")
	}
}

func (a *API) labelList(w http.ResponseWriter, r *http.Request, c caller) {
	_, _, cp, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	list, err := a.t.Labels.Effective(r.Context(), cp)
	if err != nil {
		a.failLabel(w, err)
		return
	}
	out := make([]labelFullJSON, 0, len(list))
	for _, l := range list {
		out = append(out, labelFull(l))
	}
	if pg, good := paginate(w, r, out, func(l labelFullJSON) string { return strings.ToLower(l.Name) }, seqKey); good {
		ok(w, pg)
	}
}

type labelIn struct {
	Name        *string `json:"name,omitempty"`
	Color       *string `json:"color,omitempty"`
	Description *string `json:"description,omitempty"`
}

func (a *API) settingsGate(w http.ResponseWriter, r *http.Request, c caller) (store.Project, labelsCtx, bool) {
	_, p, cp, good := a.projectFor(w, r, c)
	if !good {
		return p, labelsCtx{}, false
	}
	if !a.can(r.Context(), c, authz.ProjectSettings, p) {
		a.deny(w, r, c, authz.ProjectSettings, "project", p.ID.String())
		return p, labelsCtx{}, false
	}
	return p, labelsCtx{cp: cp}, true
}

type labelsCtx struct{ cp conv.Project }

func (a *API) labelCreate(w http.ResponseWriter, r *http.Request, c caller) {
	_, lc, good := a.settingsGate(w, r, c)
	if !good {
		return
	}
	var in labelIn
	if !readJSON(w, r, &in) {
		return
	}
	l, err := a.t.Labels.Create(r.Context(), lc.cp, false, labels.Input{Name: deref(in.Name), Color: deref(in.Color), Description: deref(in.Description)})
	if err != nil {
		a.failLabel(w, err)
		return
	}
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(labelFull(l))
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func (a *API) ownLabel(w http.ResponseWriter, r *http.Request, c caller, lc labelsCtx) (labels.Label, bool) {
	list, err := a.t.Labels.Effective(r.Context(), lc.cp)
	if err != nil {
		a.failLabel(w, err)
		return labels.Label{}, false
	}
	for _, l := range list {
		if strings.EqualFold(l.Name, r.PathValue("label")) {
			if l.Inherited { // del juego de la organización: pide `org.settings`, que ningún token lleva (se cambia en la web)
				a.deny(w, r, c, authz.OrgSettings, "org", lc.cp.OrgID.String())
				return labels.Label{}, false
			}
			return l, true
		}
	}
	fail(w, http.StatusNotFound, "not_found", "No existe esa etiqueta en el proyecto.")
	return labels.Label{}, false
}

func (a *API) labelPatch(w http.ResponseWriter, r *http.Request, c caller) {
	_, lc, good := a.settingsGate(w, r, c)
	if !good {
		return
	}
	cur, good := a.ownLabel(w, r, c, lc)
	if !good {
		return
	}
	var in labelIn
	if !readJSON(w, r, &in) {
		return
	}
	next := labels.Input{Name: cur.Name, Color: cur.Color, Description: cur.Description}
	if in.Name != nil {
		next.Name = *in.Name
	}
	if in.Color != nil {
		next.Color = *in.Color
	}
	if in.Description != nil {
		next.Description = *in.Description
	}
	l, err := a.t.Labels.Update(r.Context(), lc.cp, cur.ID, next)
	if err != nil {
		a.failLabel(w, err)
		return
	}
	ok(w, labelFull(l))
}

func (a *API) labelDelete(w http.ResponseWriter, r *http.Request, c caller) {
	_, lc, good := a.settingsGate(w, r, c)
	if !good {
		return
	}
	cur, good := a.ownLabel(w, r, c, lc)
	if !good {
		return
	}
	if err := a.t.Labels.Delete(r.Context(), lc.cp, cur.ID); err != nil {
		a.failLabel(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ---- revisión ----

type reviewJSON struct {
	ID         string     `json:"id"`
	State      string     `json:"state"` // ok | concern
	Reviewer   string     `json:"reviewer"`
	Body       string     `json:"body"`
	HiddenText bool       `json:"hidden_text,omitempty"` // lleva algo que la web no enseña
	CreatedAt  time.Time  `json:"created_at"`
	Open       bool       `json:"open"`
	ResolvedBy string     `json:"resolved_by,omitempty"`
	ResolvedAt *time.Time `json:"resolved_at,omitempty"`
	Resolution string     `json:"resolution,omitempty"`
}

func (a *API) failReview(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, conv.ErrLocked):
		fail(w, http.StatusForbidden, "locked", err.Error())
	case errors.Is(err, review.ErrNoLand):
		fail(w, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, review.ErrOwnChange):
		fail(w, http.StatusForbidden, "own_change", err.Error())
	case errors.Is(err, review.ErrNotYourConcern):
		fail(w, http.StatusForbidden, "forbidden", err.Error())
	case errors.Is(err, review.ErrNotOpen):
		fail(w, http.StatusConflict, "conflict", err.Error())
	case errors.Is(err, review.ErrState), errors.Is(err, review.ErrNeedBody):
		fail(w, http.StatusUnprocessableEntity, "invalid", err.Error())
	default:
		a.failConv(w, err)
	}
}

func (a *API) reviewList(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, cp, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	tx, good := txParam(w, r)
	if !good {
		return
	}
	if !a.landExists(r.Context(), p, tx) {
		fail(w, http.StatusNotFound, "not_found", "No existe ese cambio.")
		return
	}
	limit, cursor, good := params(w, r)
	if !good {
		return
	}
	after, err := commentCursor(cursor)
	var plan review.Plan
	if err == nil {
		plan, err = a.t.Reviews.PlanList(r.Context(), cp, tx, after, limit)
	}
	if err != nil {
		failPage(w, err)
		return
	}
	if r, good = a.talkSized(w, r, plan.Bytes, int64(len(plan.IDs))); !good {
		return
	}
	items, err := a.t.Reviews.Read(r.Context(), cp, tx, plan.IDs)
	if err != nil {
		a.failReview(w, err)
		return
	}
	out := make([]reviewJSON, 0, len(items))
	for _, it := range items {
		out = append(out, reviewJSON{ID: it.ID.String(), State: it.State, Reviewer: it.Reviewer, Body: it.Raw, HiddenText: hiddenMarkdown(it.Raw, it.HTML) || hiddenLines(it.Resolution), CreatedAt: it.At, Open: it.Open,
			ResolvedBy: it.ResolvedBy, ResolvedAt: it.ResolvedAt, Resolution: it.Resolution})
	}
	pg := Page[reviewJSON]{Data: out}
	if plan.Next != "" {
		c := encodeCursor(plan.Next)
		pg.NextCursor = &c
		setNextLink(w, r, c)
	}
	ok(w, pg)
}

func (a *API) reviewAdd(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, cp, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	if !a.can(r.Context(), c, authz.ProjectLand, p) {
		a.deny(w, r, c, authz.ProjectLand, "project", p.ID.String())
		return
	}
	tx, good := txParam(w, r)
	if !good {
		return
	}
	var in struct {
		State string `json:"state"`
		Body  string `json:"body"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	if !a.landExists(r.Context(), p, tx) {
		fail(w, http.StatusNotFound, "not_found", "No existe ese cambio.")
		return
	}
	rv, err := a.t.Reviews.Add(a.triageCtx(r, c, p), cp, p.JigdProject, tx, c.convActor(), in.State, in.Body)
	if err != nil {
		a.failReview(w, err)
		return
	}
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(map[string]any{"id": rv.ID.String(), "state": rv.State})
}

func (a *API) reviewResolve(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, cp, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	if !a.can(r.Context(), c, authz.ProjectLand, p) {
		a.deny(w, r, c, authz.ProjectLand, "project", p.ID.String())
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		fail(w, http.StatusNotFound, "not_found", "No existe ese reparo.")
		return
	}
	var in struct {
		Resolution string `json:"resolution"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	if err := a.t.Reviews.Resolve(r.Context(), cp, p.JigdProject, id, c.convActor(), in.Resolution); err != nil {
		a.failReview(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ---- enjambre ----

type folderJSON struct {
	Folder    string     `json:"folder"`
	Agent     *string    `json:"agent"`
	Model     *string    `json:"model,omitempty"`
	State     string     `json:"state"` // busy | idle | …
	Task      *string    `json:"task"`
	BaseTx    uint64     `json:"base_tx"`
	Paths     []string   `json:"paths"`
	Draft     int        `json:"draft_files"`
	LastPhoto *time.Time `json:"last_photo_at,omitempty"`
}

type swarmJSON struct {
	Tip     uint64       `json:"tip"`
	Status  string       `json:"status"`
	Agents  int          `json:"agents_working"`
	Folders []folderJSON `json:"folders"`
}

func (a *API) swarm(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	f, err := a.t.JD.Folders(r.Context(), p.JigdProject)
	if err != nil {
		a.failJD(w, err)
		return
	}
	out := swarmJSON{Tip: f.Tip, Status: StatusOf(f), Agents: f.Busy(), Folders: make([]folderJSON, 0, len(f.Folders))}
	// Sin token solo se ve cuántos agentes trabajan y el verde (COMUNIDAD, decisión 7): las carpetas enseñan tareas y rutas sin
	// terminar. Es la misma regla que la pantalla Enjambre.
	folders := f.Folders
	if !a.member(r.Context(), c, p) {
		folders = nil
	}
	for _, x := range folders {
		j := folderJSON{Folder: x.Folder, Agent: x.Agent, Model: x.Model, State: x.State, Task: x.Task, BaseTx: x.BaseTx, Paths: append([]string{}, x.Paths...), Draft: x.DraftTotal}
		if x.LastPhotoMs > 0 {
			t := time.UnixMilli(x.LastPhotoMs).UTC()
			j.LastPhoto = &t
		}
		out.Folders = append(out.Folders, j)
	}
	ok(w, out)
}

// ---- verificación ----

type markJSON struct {
	Tx    uint64    `json:"tx"`
	Scope string    `json:"scope"`
	At    time.Time `json:"at"`
}

func markOf(m *jigd.GreenMark) *markJSON {
	if m == nil {
		return nil
	}
	return &markJSON{Tx: m.Tx, Scope: m.Scope, At: time.UnixMilli(m.TimeMs).UTC()}
}

type incidentJSON struct {
	ID       int64     `json:"id"`
	Summary  string    `json:"summary"`
	Reason   string    `json:"reason"`
	OpenedAt time.Time `json:"opened_at"`
	Green    uint64    `json:"last_green"`
	Tip      uint64    `json:"tip"`
	Suspects []uint64  `json:"suspects"`
	Tests    []string  `json:"tests"`
	Agent    string    `json:"responsible_agent,omitempty"`
}

type revertJSON struct {
	Tx       uint64    `json:"tx"`
	RevertTx uint64    `json:"revert_tx"`
	Agent    string    `json:"agent"`
	Motive   string    `json:"motive"`
	Summary  string    `json:"summary"`
	Tests    []string  `json:"tests"`
	At       time.Time `json:"at"`
}

type verifyJSON struct {
	Enabled    bool          `json:"enabled"`
	Mode       string        `json:"mode"`
	Status     string        `json:"status"` // green | red | unverified
	Tip        uint64        `json:"tip"`
	Green      *markJSON     `json:"green"`
	GreenFull  *markJSON     `json:"green_full"`
	Incident   *incidentJSON `json:"incident"`
	Running    bool          `json:"running"`
	Unverified int           `json:"unverified"`
	Unfull     int           `json:"unfull"`
	LastRun    *runJSON      `json:"last_run"`
	Reverts    []revertJSON  `json:"reverts"`
}

type runJSON struct {
	OK         bool      `json:"ok"`
	Scope      string    `json:"scope"`
	Tip        uint64    `json:"tip"`
	DurationMs int64     `json:"duration_ms"`
	At         time.Time `json:"at"`
}

func (a *API) verification(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	v, err := a.t.JD.VerifyFull(r.Context(), p.JigdProject)
	if err != nil {
		a.failJD(w, err)
		return
	}
	v.Incident = jigd.ParseIncident(v.IncidentRaw)
	on, _, _ := v.Running()
	out := verifyJSON{Enabled: v.Enabled, Mode: v.Mode, Tip: v.Tip, Green: markOf(v.Green), GreenFull: markOf(v.GreenFull), Running: on,
		Unverified: v.Unverified, Unfull: v.Unfull, Reverts: []revertJSON{}, Status: "unverified"}
	switch {
	case v.Incident != nil:
		out.Status = "red"
	case v.Green != nil && v.Unverified == 0:
		out.Status = "green"
	}
	if in := v.Incident; in != nil {
		ij := &incidentJSON{ID: in.ID, Summary: in.Summary, Reason: in.Reason, OpenedAt: time.UnixMilli(in.OpenedMs).UTC(), Green: in.Green, Tip: in.Tip,
			Suspects: append([]uint64{}, in.Suspects...), Tests: append([]string{}, in.Tests...)}
		if in.Responsible != nil {
			ij.Agent = in.Responsible.Agent
		}
		out.Incident = ij
	}
	if lr := v.LastRun; lr != nil {
		out.LastRun = &runJSON{OK: lr.OK, Scope: lr.Scope, Tip: lr.Tip, DurationMs: lr.DurationMs, At: time.UnixMilli(lr.TimeMs).UTC()}
	}
	for _, rv := range v.Reverts {
		out.Reverts = append(out.Reverts, revertJSON{Tx: rv.Tx, RevertTx: rv.RevertTx, Agent: rv.Agent, Motive: rv.Motive, Summary: rv.Summary, Tests: append([]string{}, rv.Tests...), At: time.UnixMilli(rv.TimeMs).UTC()})
	}
	ok(w, out)
}

func (a *API) verifyRuns(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	rows, err := a.d.Q.ListVerifyRuns(r.Context(), store.ListVerifyRunsParams{ProjectID: p.ID, Limit: 500})
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la historia de corridas.")
		return
	}
	out := make([]runJSON, 0, len(rows))
	for _, x := range rows {
		out = append(out, runJSON{OK: x.Ok, Scope: x.Scope, Tip: uint64(x.Tip), DurationMs: x.DurationMs, At: time.UnixMilli(x.RunMs).UTC()})
	}
	if pg, good := paginate(w, r, out, func(x runJSON) string { return numKey(x.At.UnixMilli()) }, descKey); good {
		ok(w, pg)
	}
}

type approvalPathJSON struct {
	Path       string `json:"path"`
	Op         string `json:"op"`
	SecretLike bool   `json:"secret_like"`
}

type approvalDecisionJSON struct {
	By     string    `json:"by"`
	Human  string    `json:"human,omitempty"`
	Reason string    `json:"reason,omitempty"`
	At     time.Time `json:"at"`
}

type approvalJSON struct {
	// Trunk es el tronco donde espera; falta si es principal. Cada tronco numera sus aprobaciones.
	Trunk      string                `json:"trunk,omitempty"`
	ID         string                `json:"id"`
	State      string                `json:"state"` // pending | approved | landed | rejected | blocked
	Agent      string                `json:"agent"`
	Task       string                `json:"task,omitempty"`
	Motive     string                `json:"motive"`
	Zones      []string              `json:"zones"`
	Why        []string              `json:"why"` // motivos que no son una zona
	BaseTx     uint64                `json:"base_tx"`
	FilesTotal int                   `json:"files_total"`
	Paths      []approvalPathJSON    `json:"paths"`
	Decision   *approvalDecisionJSON `json:"decision,omitempty"`
	Tx         *uint64               `json:"tx,omitempty"` // el @N si ya entró
	CreatedAt  time.Time             `json:"created_at"`
}

func (a *API) approvals(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	// Las aprobaciones de zona son de los miembros aunque el proyecto sea público (COMUNIDAD §7), como en la web.
	if !a.member(r.Context(), c, p) {
		if c.actor.IsAnonymous() {
			w.Header().Set("WWW-Authenticate", `Bearer realm="jighub"`)
			fail(w, http.StatusUnauthorized, "unauthorized", "Las aprobaciones de zona no son públicas: usa un token.")
			return
		}
		fail(w, http.StatusForbidden, "forbidden", "Las aprobaciones de zona son de los miembros del proyecto.")
		return
	}
	held, err := a.heldApprovals(r.Context(), p, strings.TrimSpace(r.URL.Query().Get("trunk")))
	if err != nil {
		a.failJD(w, err)
		return
	}
	state := r.URL.Query().Get("state")
	out := make([]approvalJSON, 0, len(held))
	for _, h := range held {
		x := h.Approval
		if state != "" && x.State != state {
			continue
		}
		j := approvalJSON{Trunk: h.Trunk, ID: x.ID, State: x.State, Agent: x.Agent, Task: x.Task, Motive: x.Motive, Zones: append([]string{}, x.Zones()...), Why: append([]string{}, x.Why()...),
			BaseTx: x.BaseTx, FilesTotal: x.FilesTotal, Paths: []approvalPathJSON{}, Tx: x.Tx, CreatedAt: time.UnixMilli(x.CreatedMs).UTC()}
		for _, pa := range x.Paths {
			j.Paths = append(j.Paths, approvalPathJSON{Path: pa.Path, Op: pa.Op, SecretLike: pa.SecretLike})
		}
		if d := x.Decision; d != nil {
			j.Decision = &approvalDecisionJSON{By: d.By, Human: d.Human, Reason: d.Reason, At: time.UnixMilli(d.Time).UTC()}
		}
		out = append(out, j)
	}
	if pg, good := paginate(w, r, out, func(x approvalJSON) string { return approvals.Subject(x.Trunk, x.ID) }, seqKey); good {
		ok(w, pg)
	}
}

// heldApprovals son las aprobaciones de un tronco o, sin trunk, las de principal y las de los demás troncos abiertos.
func (a *API) heldApprovals(ctx context.Context, p store.Project, trunk string) ([]approvals.Held, error) {
	if trunk == jigd.Principal {
		list, err := a.t.JD.Approvals(jigd.WithTrunk(ctx, ""), p.JigdProject)
		return onTrunk("", list), err
	}
	if trunk != "" {
		list, err := a.t.JD.Approvals(jigd.WithTrunk(ctx, trunk), p.JigdProject)
		return onTrunk(trunk, list), err
	}
	list, err := a.t.JD.Approvals(ctx, p.JigdProject)
	if err != nil {
		return nil, err
	}
	others, err := approvals.Others(ctx, a.t.JD, p.JigdProject)
	if err != nil { // lo de principal no se pierde porque otro tronco no conteste
		slog.WarnContext(ctx, "api: aprobaciones de otros troncos", "proyecto", p.Slug, "error", err)
	}
	return append(onTrunk("", list), others...), nil
}

func onTrunk(trunk string, list []jigd.Approval) []approvals.Held {
	out := make([]approvals.Held, 0, len(list))
	for _, x := range list {
		out = append(out, approvals.Held{Approval: x, Trunk: trunk})
	}
	return out
}

// ---- eventos del proyecto (para quien prefiere sondear a recibir webhooks) ----

type eventJSON struct {
	ID        int64          `json:"id"`
	Type      string         `json:"type"`
	Actor     string         `json:"actor,omitempty"`
	Tx        *int64         `json:"tx,omitempty"`
	Title     string         `json:"title"`
	Body      string         `json:"body,omitempty"`
	Data      map[string]any `json:"data"`
	CreatedAt time.Time      `json:"created_at"`
	// HiddenText: el título o el texto llevan algo que la web no enseña.
	HiddenText bool `json:"hidden_text,omitempty"`
}

// events es la fuente de eventos para quien no puede recibir un webhook (un bot en la máquina de una persona): del más viejo al
// más nuevo, con el cursor del último visto. A diferencia de las demás listas, `next_cursor` siempre viene (aunque la página
// esté vacía): es desde donde seguir sondeando. El permiso se comprueba en cada llamada: quien deja de poder leer el proyecto
// recibe 404 con cualquier cursor. Los eventos no vencen por edad, así que un cursor viejo sigue valiendo.
func (a *API) events(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	limit, cursor, good := params(w, r)
	if !good {
		return
	}
	out := Page[eventJSON]{Data: []eventJSON{}}
	after := int64(0)
	switch start := r.URL.Query().Get("start"); {
	case cursor != "":
		n, err := strconv.ParseInt(cursor, 10, 64)
		if err != nil || n < 0 {
			fail(w, http.StatusBadRequest, "invalid_cursor", "El cursor no es válido: pide los eventos desde el principio.")
			return
		}
		after = n
	case start == "now":
		n, err := a.d.Q.MaxEventID(r.Context(), &p.ID)
		if err != nil {
			fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer los eventos.")
			return
		}
		next := encodeCursor(strconv.FormatInt(n, 10))
		out.NextCursor = &next
		ok(w, out)
		return
	case start != "":
		fail(w, http.StatusBadRequest, "invalid_request", "start solo admite `now`.")
		return
	}
	rows, err := a.d.Q.ListFeedEvents(r.Context(), store.ListFeedEventsParams{ProjectID: p.ID, AfterID: after,
		Kinds: webhooks.FeedKinds(a.member(r.Context(), c, p)), MaxRows: int32(limit)})
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer los eventos.")
		return
	}
	base := strings.TrimRight(a.d.BaseURL, "/") + "/" + org.Slug + "/" + p.Slug
	handles := map[string]string{}
	last := after
	for _, e := range rows {
		last = e.ID
		typ, public := webhooks.TypeOfEventKind(e.Kind)
		if !public {
			continue
		}
		var data map[string]any
		_ = json.Unmarshal(e.Data, &data)
		if data == nil {
			data = map[string]any{}
		}
		actor := e.Actor
		if webhooks.OnlyInFeed(e.Kind) { // guardan la cuenta y la ruta: el nombre y la dirección son los de ahora
			if id, has := data["actor_id"].(string); has {
				actor = a.handleOf(r.Context(), handles, id)
				delete(data, "actor_id")
			}
			if path, has := data["path"].(string); has {
				data["url"] = base + path
				delete(data, "path")
			}
		}
		out.Data = append(out.Data, eventJSON{ID: e.ID, Type: typ, Actor: actor, Tx: e.Tx, Title: e.Title, Body: e.Body, Data: data, CreatedAt: e.CreatedAt.Time,
			HiddenText: hiddenLines(e.Title, e.Body) || typ == webhooks.ReviewConcern && hiddenMarkdownText(r.Context(), e.Body)})
	}
	next := encodeCursor(strconv.FormatInt(last, 10))
	out.NextCursor = &next
	ok(w, out)
}

// handleOf es el nombre actual de la cuenta `id`, o «» si ya no está; `seen` evita repetir la lectura dentro de una página.
func (a *API) handleOf(ctx context.Context, seen map[string]string, id string) string {
	if h, known := seen[id]; known {
		return h
	}
	h := ""
	if uid, err := uuid.Parse(id); err == nil {
		if u, err := a.d.Q.GetUser(ctx, uid); err == nil {
			h = u.Handle
		}
	}
	seen[id] = h
	return h
}

// ---- notificaciones de quien llama ----

type notificationJSON struct {
	ID        string    `json:"id"` // número de un aviso de jighub, o el uuid de una mención
	Kind      string    `json:"kind"`
	Urgency   string    `json:"urgency"`
	State     string    `json:"state"` // nueva | vista | hecha
	Title     string    `json:"title"`
	Body      string    `json:"body,omitempty"`
	URL       string    `json:"url,omitempty"`
	Project   string    `json:"project,omitempty"`
	Tx        *int64    `json:"tx,omitempty"`
	Count     int       `json:"count"`
	UpdatedAt time.Time `json:"updated_at"`
	// Posponer y guardar (Para mirar): un aviso pospuesto no es «abierto» hasta que vence `snoozed_until`.
	SnoozedUntil *time.Time `json:"snoozed_until,omitempty"`
	Saved        bool       `json:"saved"`
	HiddenText   bool       `json:"hidden_text,omitempty"` // el título o el texto llevan algo que la web no enseña
}

func (a *API) notifications(w http.ResponseWriter, r *http.Request, c caller) {
	if !a.d.Authz.Can(r.Context(), c.actor, authz.UserRead, authz.UserRes(c.actor.ID)) {
		a.deny(w, r, c, authz.UserRead, "user", c.actor.Handle)
		return
	}
	rows, err := a.d.Q.ListInbox(r.Context(), store.ListInboxParams{UserID: c.actor.ID, IncluirHechas: r.URL.Query().Get("done") == "true", MaxFilas: 500})
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer las notificaciones.")
		return
	}
	base := strings.TrimRight(a.d.BaseURL, "/")
	snoozed := r.URL.Query().Get("snoozed") == "true"
	now := time.Now()
	out := make([]notificationJSON, 0, len(rows))
	readers := notify.NewReader(a.d.Q)
	for _, n := range rows {
		// El filtro va antes de paginar: lo que el token no alcanza no sale ni cuenta en la página ni en el cursor.
		if !readers.ShowsToToken(r.Context(), c.actor, n.Kind, n.ProjectID, n.Detail) {
			continue
		}
		// Lo pospuesto sale de la lista (como en «Para mirar») hasta que vence, salvo que se pida con ?snoozed=true.
		isSnoozed := n.State != "hecha" && n.SnoozedUntil.Valid && n.SnoozedUntil.Time.After(now)
		if isSnoozed && !snoozed {
			continue
		}
		j := notificationJSON{HiddenText: hiddenLines(n.Title, n.Body), Saved: n.SavedAt.Valid, ID: strconv.FormatInt(n.ID, 10), Kind: n.Kind, Urgency: n.Urgency, State: n.State, Title: n.Title, Body: n.Body, Tx: n.Tx, Count: int(n.Count), UpdatedAt: n.UpdatedAt.Time}
		if n.Href != "" {
			j.URL = base + n.Href
		}
		if n.ProjectSlug != nil {
			j.Project = *n.OrgSlug + "/" + *n.ProjectSlug
		}
		if isSnoozed {
			t := n.SnoozedUntil.Time
			j.SnoozedUntil = &t
		}
		out = append(out, j)
	}
	mentions, err := a.mentions(r.Context(), c, readers, r.URL.Query().Get("done") == "true", snoozed)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer las notificaciones.")
		return
	}
	out = append(out, mentions...)
	sortNotifications(out)
	if pg, good := paginate(w, r, out, func(n notificationJSON) string { return n.ID }, seqKey); good {
		ok(w, pg)
	}
}

// member es la regla única de lo que es de los miembros (authz.Member): carpetas y tareas del enjambre y aprobaciones de zona.
func (a *API) member(ctx context.Context, c caller, p store.Project) bool {
	return a.d.Authz.Member(ctx, c.actor, authz.ProjectRes(p))
}
