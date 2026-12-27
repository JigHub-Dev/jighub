package api

import (
	"context"
	"encoding/json"
	"errors"
	"jighub/internal/idioma"
	"jighub/internal/textos"
	"log/slog"
	"math"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"

	"jighub/internal/approvals"
	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/campoerr"
	"jighub/internal/conv"
	"jighub/internal/db"
	"jighub/internal/esperapormi"
	"jighub/internal/jigd"
	"jighub/internal/labels"
	"jighub/internal/mensaje"
	"jighub/internal/notify"
	"jighub/internal/review"
	"jighub/internal/store"
	"jighub/internal/tapado"
	"jighub/internal/webhooks"
)

// ---- etiquetas del proyecto ----

type labelFullJSON struct {
	Name        string `json:"name"`
	Color       string `json:"color"`
	Description string `json:"description"`
	Inherited   bool   `json:"inherited"` // viene del juego de la organización
	Uses        int    `json:"uses"`
	HiddenText  bool   `json:"hidden_text,omitempty"` // lleva algo que la web no enseña
	// ExclusiveGroup: de las «grupo::valor», solo una a la vez (ponerla quita las otras del grupo).
	ExclusiveGroup string `json:"exclusive_group,omitempty"`
	// URL es la página de etiquetas del proyecto; va al crearla.
	URL string `json:"url,omitempty"`
}

// labelChangedJSON es la respuesta a cambiar una etiqueta. Los tres campos del grupo solo van cuando el nombre nuevo la metió en
// un grupo exclusivo: a lo ya puesto no se le quita nada.
type labelChangedJSON struct {
	labelFullJSON
	GroupDoubled      *int   `json:"group_doubled,omitempty"`       // issues que quedan con dos etiquetas del grupo
	GroupQuery        string `json:"group_query,omitempty"`         // búsqueda que los lista (q de la lista de issues)
	GroupQueryPartial bool   `json:"group_query_partial,omitempty"` // el grupo tiene más valores de los que caben en la búsqueda
}

func labelFull(l labels.Label) labelFullJSON {
	return labelFullJSON{Name: l.Name, Color: l.Color, Description: l.Description, Inherited: l.Inherited, Uses: l.Uses,
		HiddenText: hiddenLines(l.Name, l.Description), ExclusiveGroup: l.ExclusiveGroup()}
}

func (a *API) failLabel(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, labels.ErrNotFound):
		fail(w, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, labels.ErrTaken):
		failConflict(w, "conflict", err)
	case errors.Is(err, labels.ErrName), errors.Is(err, labels.ErrColor), errors.Is(err, labels.ErrDesc):
		failField(w, http.StatusUnprocessableEntity, "invalid", err.Error(), err)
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

type labelsCtx struct {
	cp conv.Project
	// keeper es quien además mantiene: renombra, tapa las heredadas y borra como siempre. Quien solo colabora crea, cambia
	// color y descripción y manda a la papelera.
	keeper bool
}

// labelGate deja pasar a quien colabora (`project.land`) o mantiene (`project.settings`).
func (a *API) labelGate(w http.ResponseWriter, r *http.Request, c caller) (store.Project, labelsCtx, bool) {
	_, p, cp, good := a.projectFor(w, r, c)
	if !good {
		return p, labelsCtx{}, false
	}
	keeper := a.can(r.Context(), c, authz.ProjectSettings, p)
	if !keeper && !a.can(r.Context(), c, authz.ProjectLand, p) {
		a.deny(w, r, c, authz.ProjectLand, "project", p.ID.String())
		return p, labelsCtx{}, false
	}
	return p, labelsCtx{cp: cp, keeper: keeper}, true
}

func (a *API) labelCreate(w http.ResponseWriter, r *http.Request, c caller) {
	p, lc, good := a.labelGate(w, r, c)
	if !good {
		return
	}
	var in labelIn
	if !readJSON(w, r, &in) {
		return
	}
	if !lc.keeper {
		list, err := a.t.Labels.Effective(r.Context(), lc.cp)
		if err != nil {
			a.failLabel(w, err)
			return
		}
		if labels.Shadows(list, deref(in.Name)) {
			fail(w, http.StatusForbidden, "forbidden", labels.ErrShadow.Error())
			return
		}
	}
	l, err := a.t.Labels.Create(r.Context(), lc.cp, false, labels.Input{Name: deref(in.Name), Color: deref(in.Color), Description: deref(in.Description)})
	if err != nil {
		a.failLabel(w, err)
		return
	}
	a.auditProject(r, c, p, audit.LabelCreated, "label", l.Name)
	out := labelFull(l)
	// La ruta ya la resolvió labelGate: organización y proyecto son los de la petición.
	out.URL = a.projectBase(r.PathValue("org"), p.Slug) + "/etiquetas"
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(out)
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
	p, lc, good := a.labelGate(w, r, c)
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
		if !lc.keeper && strings.TrimSpace(*in.Name) != cur.Name {
			fail(w, http.StatusForbidden, "forbidden", labels.ErrRename.Error())
			return
		}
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
	a.auditProject(r, c, p, audit.LabelChanged, "label", l.Name)
	out := labelChangedJSON{labelFullJSON: labelFull(l)}
	if l.Regrouped {
		// El cambio ya está hecho: si no se puede contar, se responde sin el recuento.
		if d, err := a.t.Labels.Doubled(r.Context(), lc.cp, l.ID, false); err != nil {
			slog.ErrorContext(r.Context(), "etiquetas: no se pudo contar los issues con dos del grupo", "error", err)
		} else {
			out.GroupDoubled, out.GroupQuery, out.GroupQueryPartial = &d.Issues, d.Query, d.Partial
		}
	}
	ok(w, out)
}

func (a *API) labelDelete(w http.ResponseWriter, r *http.Request, c caller) {
	p, lc, good := a.labelGate(w, r, c)
	if !good {
		return
	}
	cur, good := a.ownLabel(w, r, c, lc)
	if !good {
		return
	}
	remove := a.t.Labels.Trash
	if lc.keeper {
		remove = a.t.Labels.Delete
	}
	if err := remove(r.Context(), lc.cp, c.actor, cur.ID); err != nil {
		a.failLabel(w, err)
		return
	}
	a.auditProject(r, c, p, audit.LabelDeleted, "label", cur.Name)
	w.WriteHeader(http.StatusNoContent)
}

// ---- revisión ----

type reviewJSON struct {
	ID       string `json:"id"`
	State    string `json:"state"` // ok | concern
	Reviewer string `json:"reviewer"`
	// Kind dice si revisó una persona (user) o un agente (agent); el visto bueno de un agente no cuenta como el de una persona.
	Kind        string     `json:"kind"`
	Responsible string     `json:"responsible,omitempty"` // quién responde por el agente
	Body        string     `json:"body"`
	HiddenText  bool       `json:"hidden_text,omitempty"` // lleva algo que la web no enseña
	CreatedAt   time.Time  `json:"created_at"`
	Open        bool       `json:"open"`
	ResolvedBy  string     `json:"resolved_by,omitempty"`
	ResolvedAt  *time.Time `json:"resolved_at,omitempty"`
	Resolution  string     `json:"resolution,omitempty"`
	// WithdrawnAt: visto bueno que retiró quien lo dio. Sigue en la lista, pero no cuenta.
	WithdrawnAt *time.Time `json:"withdrawn_at,omitempty"`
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
	case errors.Is(err, review.ErrNotOpen), errors.Is(err, review.ErrNothingToWithdraw):
		failConflict(w, "conflict", err)
	case errors.Is(err, review.ErrState), errors.Is(err, review.ErrNeedBody):
		failField(w, http.StatusUnprocessableEntity, "invalid", err.Error(), err)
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
		kind := "user"
		if it.AgentKind {
			kind = "agent"
		}
		out = append(out, reviewJSON{ID: it.ID.String(), State: it.State, Reviewer: it.Reviewer, Kind: kind, Responsible: it.Responsible, Body: it.Raw, HiddenText: hiddenMarkdown(it.Raw, it.HTML) || hiddenLines(it.Resolution), CreatedAt: it.At, Open: it.Open,
			ResolvedBy: it.ResolvedBy, ResolvedAt: it.ResolvedAt, Resolution: it.Resolution, WithdrawnAt: it.WithdrawnAt})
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

// reviewWithdraw retira el visto bueno de quien llama en @tx (review.WithdrawOK).
func (a *API) reviewWithdraw(w http.ResponseWriter, r *http.Request, c caller) {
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
	if !a.landExists(r.Context(), p, tx) {
		fail(w, http.StatusNotFound, "not_found", "No existe ese cambio.")
		return
	}
	if err := a.t.Reviews.WithdrawOK(a.triageCtx(r, c, p), cp, p.JigdProject, tx, c.convActor()); err != nil {
		a.failReview(w, err)
		return
	}
	a.au.Log(context.WithoutCancel(r.Context()), audit.Event{OrgID: &p.OrgID, Action: audit.ReviewWithdrawn, ResourceKind: "project", ResourceID: p.Slug, IP: c.ip,
		Detail: map[string]any{"proyecto": p.Slug, "tx": tx}}.By(c.actor))
	w.WriteHeader(http.StatusNoContent)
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
	// Recover es la orden de jig con la que se recupera lo revertido; falta si jig no la da.
	Recover string `json:"recover,omitempty"`
	// RecoverAPI es cómo reponerlo por la API o con jh (verificacion_reponer.go).
	RecoverAPI *recoverAPIJSON `json:"recover_api,omitempty"`
}

func revertJSONOf(rv jigd.Revert) revertJSON {
	return revertJSON{Tx: rv.Tx, RevertTx: rv.RevertTx, Agent: rv.Agent, Motive: mensaje.Titulo(rv.Motive), Summary: rv.Summary,
		Tests: append([]string{}, rv.Tests...), At: time.UnixMilli(rv.TimeMs).UTC(), Recover: rv.Recover}
}

// heldRevertJSON es un cambio del que el verificador sospecha sin que un segundo ejecutor lo confirme: no lo revierte solo y lo
// decide quien puede entrar cambios.
type heldRevertJSON struct {
	Tx    uint64   `json:"tx"`
	Agent string   `json:"agent"`
	Tests []string `json:"tests"`
	// Said es lo que dijo jig.
	Said []string `json:"said"`
	// StillRed: ningún verde llega todavía al cambio.
	StillRed bool `json:"still_red"`
	// Solo si se revirtió y un cambio posterior volvió a traer parte: quién lo revirtió, quién lo trajo y qué rutas.
	RevertedBy uint64    `json:"reverted_by,omitempty"`
	BackBy     uint64    `json:"back_by,omitempty"`
	BackPaths  []string  `json:"back_paths,omitempty"`
	At         time.Time `json:"at"`
}

func heldRevertsOf(list []jigd.Held) []heldRevertJSON {
	out := make([]heldRevertJSON, 0, len(list))
	for _, h := range list {
		out = append(out, heldRevertJSON{Tx: h.Tx, Agent: h.Agent, Tests: append([]string{}, h.Tests...), Said: append([]string{}, h.Said...),
			StillRed: h.StillRed, RevertedBy: h.RevertedBy, BackBy: h.BackBy, BackPaths: h.BackPaths, At: time.UnixMilli(h.TimeMs).UTC()})
	}
	return out
}

// untestedJSON es por qué hay cambios que nadie está probando.
type untestedJSON struct {
	Reason string     `json:"reason"` // no_runner | no_matching_runner | server_exec_off
	Since  *time.Time `json:"since"`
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
	// RunningSince y RunningTip: desde cuándo y sobre qué punta es la corrida en marcha; faltan si jig no lo dice.
	RunningSince *time.Time `json:"running_since,omitempty"`
	RunningTip   uint64     `json:"running_tip,omitempty"`
	// Untested es null si alguien está probando lo que entra.
	Untested *untestedJSON `json:"untested"`
	// Held son las sospechas que el verificador no revierte solo: esperan a quien puede entrar cambios.
	Held []heldRevertJSON `json:"held"`
	// NoGreenYet solo viene cuando las pruebas fallan y nunca hubo verde: lo dice en el idioma de Accept-Language.
	NoGreenYet string `json:"no_green_yet,omitempty"`
}

type runJSON struct {
	// RunID es el número de la corrida en jig, con el que se pide su registro (…/verification/why?run=N): solo en la lista y
	// mientras jig la guarde.
	RunID      uint64    `json:"run_id,omitempty"`
	OK         bool      `json:"ok"`
	Scope      string    `json:"scope"`
	Tip        uint64    `json:"tip"`
	DurationMs int64     `json:"duration_ms"`
	At         time.Time `json:"at"`
	// Covers, Failed y Flaky los da jig, solo en la lista de corridas: faltan si ya no guarda esa corrida (no se sabe).
	Covers *runCoversJSON `json:"covers,omitempty"`
	Failed *int           `json:"failed,omitempty"`
	Flaky  *int           `json:"flaky,omitempty"`
}

// runCoversJSON son los @N que cubrió una corrida: los posteriores a la punta de la última que pasó, hasta la suya.
type runCoversJSON struct {
	From uint64 `json:"from"`
	To   uint64 `json:"to"`
}

// jigRunsAsked son las corridas que se le piden a jig (su máximo por llamada).
const jigRunsAsked = 200

func (a *API) verification(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	r = readTrunk(r) // cada tronco tiene su verificador: ?trunk= dice si una versión está en verde
	v, err := a.t.JD.VerifyFull(r.Context(), p.JigdProject)
	if err != nil {
		a.failJD(w, err)
		return
	}
	v.Incident = jigd.ParseIncident(v.IncidentRaw)
	on, since, runTip := v.Running()
	out := verifyJSON{Enabled: v.Enabled, Mode: v.Mode, Tip: v.Tip, Green: markOf(v.Green), GreenFull: markOf(v.GreenFull), Running: on,
		Unverified: v.Unverified, Unfull: v.Unfull, Reverts: []revertJSON{}, Status: "unverified", Held: heldRevertsOf(v.Held)}
	if on {
		out.RunningTip = runTip
		if since > 0 {
			out.RunningSince = optionalTime(time.UnixMilli(since))
		}
	}
	if u := v.Untested; u != nil {
		out.Untested = &untestedJSON{Reason: u.Reason}
		if u.SinceMs > 0 {
			out.Untested.Since = optionalTime(time.UnixMilli(u.SinceMs))
		}
	}
	switch {
	case v.Incident != nil:
		out.Status = "red"
	case v.Green != nil && v.Unverified == 0:
		out.Status = "green"
	}
	if v.NeverGreen() {
		out.NoGreenYet = a.noGreenYet(r, c)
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
		out.Reverts = append(out.Reverts, revertJSONOf(rv).recoverableIn(org.Slug, p.Slug, jigd.TrunkOf(r.Context())))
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
	// Como la web: las corridas de jig, con lo que cubrió cada una y sus fallos. De lo que jighub vio quedan las anteriores a la
	// más vieja que jig da (o todas, si jig no contesta).
	out := make([]runJSON, 0, len(rows))
	before := int64(math.MaxInt64)
	rs, err := a.t.JD.Runs(r.Context(), p.JigdProject, jigRunsAsked, 0)
	if err != nil && len(rows) == 0 && !jigd.IsNotFound(err) { // sin nada propio, una lista vacía diría que no se probó
		a.failJD(w, err)
		return
	}
	if err == nil {
		for _, x := range rs.Runs {
			before = min(before, x.StartedMs)
			fail, flaky := x.Counts.Fail, x.Counts.Flaky
			run := runJSON{RunID: x.RunID, OK: x.OK, Scope: x.Scope, Tip: x.Tip, DurationMs: x.FinishedMs - x.StartedMs, At: time.UnixMilli(x.FinishedMs).UTC(), Failed: &fail, Flaky: &flaky}
			if x.Covers.From != 0 && x.Covers.To != 0 {
				run.Covers = &runCoversJSON{From: x.Covers.From, To: x.Covers.To}
			}
			out = append(out, run)
		}
	}
	for _, x := range rows {
		if x.RunMs < before {
			out = append(out, runJSON{OK: x.Ok, Scope: x.Scope, Tip: uint64(x.Tip), DurationMs: x.DurationMs, At: time.UnixMilli(x.RunMs).UTC()})
		}
	}
	slices.SortStableFunc(out, func(x, y runJSON) int { return y.At.Compare(x.At) })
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
	if !good || !a.zoneMember(w, r, c, p) {
		return
	}
	held, err := a.heldApprovals(r.Context(), p, strings.TrimSpace(r.URL.Query().Get("trunk")))
	if err != nil {
		a.failJD(w, err)
		return
	}
	state := r.URL.Query().Get("state")
	if !knownChoice(w, http.StatusUnprocessableEntity, "invalid", "state", state, []string{"pending", "approved", "landed", "rejected", "blocked"}) {
		return
	}
	out := make([]approvalJSON, 0, len(held))
	for _, h := range held {
		x := h.Approval
		if state != "" && x.State != state {
			continue
		}
		j := approvalJSON{Trunk: h.Trunk, ID: x.ID, State: x.State, Agent: x.Agent, Task: tapado.Texto(x.Task), Motive: tapado.Texto(x.Motive), Zones: append([]string{}, x.Zones()...), Why: append([]string{}, x.Why()...),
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
// recibe 404 con cualquier cursor. Los eventos no vencen por edad, así que un cursor viejo sigue valiendo. Con «?wait=» y la
// página vacía, aguarda (eventos_espera.go).
func (a *API) events(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	limit, cursor, good := params(w, r)
	if !good {
		return
	}
	wait, good := waitOf(w, r)
	if !good {
		return
	}
	out := Page[eventJSON]{Data: []eventJSON{}}
	patterns, err := webhooks.CleanPaths(r.URL.Query()["path"])
	if err != nil {
		failDetails(w, http.StatusBadRequest, "invalid_request", "path: "+err.Error()+".",
			campoerr.Dato{Field: "path", Expected: "un archivo, una carpeta/ o un patrón", Max: webhooks.MaxPathFilters})
		return
	}
	filter, batch := eventFilterOf(patterns), limit
	if filter != nil {
		batch = maxEventScan
		if _, good := a.pathIndexReady(w, r.Context(), p); !good {
			return
		}
	}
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
		failChoice(w, http.StatusBadRequest, "invalid_request", "start", []string{"now"})
		return
	}
	waiting, leave := a.startWait(c, wait)
	defer leave()
	handles := map[string]string{}
	last, scans := after, 0
	for {
		kinds := webhooks.FeedKinds(a.member(r.Context(), c, p))
		rows, err := a.d.Q.ListFeedEvents(r.Context(), store.ListFeedEventsParams{ProjectID: p.ID, AfterID: last, Kinds: kinds, MaxRows: int32(batch)})
		if err != nil {
			fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer los eventos.")
			return
		}
		base := strings.TrimRight(a.d.BaseURL, "/") + "/" + org.Slug + "/" + p.Slug
		for _, e := range rows {
			if len(out.Data) == limit {
				break
			}
			last = e.ID
			typ, public := webhooks.TypeOfEventKind(e.Kind)
			if !public {
				continue
			}
			keep, err := a.keepEvent(r.Context(), p, filter, typ, e.Tx, e.Data)
			if err != nil {
				fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer los eventos.")
				return
			}
			if !keep {
				continue
			}
			var data map[string]any
			_ = json.Unmarshal(e.Data, &data)
			if data == nil {
				data = map[string]any{}
			}
			actor := e.Actor
			if !webhooks.OnlyInFeed(e.Kind) {
				if !webhooks.CompleteHubData(e.Kind, e.Subject, e.Tx, data, base) {
					continue
				}
			} else { // guardan la cuenta y la ruta: el nombre y la dirección son los de ahora
				if id, has := data["actor_id"].(string); has {
					actor = a.handleOf(r.Context(), handles, id)
					delete(data, "actor_id")
				}
				if id, has := data["responsible_id"].(string); has { // quién responde por el agente
					data["responsible"] = a.handleOf(r.Context(), handles, id)
					delete(data, "responsible_id")
				}
				if id, has := data["who_id"].(string); has { // a quién se le pidió o asignó
					data["who"] = a.handleOf(r.Context(), handles, id)
					delete(data, "who_id")
				}
				for _, k := range []string{"agent", "answered_by"} { // del enjambre
					if id, has := data[k+"_id"].(string); has {
						data[k] = a.handleOf(r.Context(), handles, id)
						delete(data, k+"_id")
					}
				}
				if path, has := data["path"].(string); has {
					data["url"] = base + path
					delete(data, "path")
				}
			}
			out.Data = append(out.Data, eventJSON{ID: e.ID, Type: typ, Actor: actor, Tx: e.Tx, Title: e.Title, Body: e.Body, Data: data, CreatedAt: e.CreatedAt.Time,
				HiddenText: hiddenLines(e.Title, e.Body) || typ == webhooks.ReviewConcern && hiddenMarkdownText(r.Context(), e.Body)})
		}
		if filter != nil && len(out.Data) == 0 && len(rows) == batch {
			if scans++; scans < maxEventScans {
				continue
			}
			break
		}
		scans = 0
		pending := func() (bool, error) {
			more, err := a.d.Q.ListFeedEvents(r.Context(), store.ListFeedEventsParams{ProjectID: p.ID, AfterID: last, Kinds: kinds, MaxRows: 1})
			return len(more) > 0, err
		}
		if len(out.Data) > 0 || !waiting.nap(r.Context(), pending) {
			break
		}
		if c, good = a.awake(w, r, c, true); !good {
			return
		}
		before := p.ID
		if org, p, _, good = a.projectFor(w, r, c); !good {
			return
		}
		if p.ID != before { // la dirección es hoy de otro proyecto
			fail(w, http.StatusNotFound, "not_found", "No existe ese proyecto o no tienes acceso.")
			return
		}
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
	// Posponer y guardar (Avisos): un aviso pospuesto no es «abierto» hasta que vence `snoozed_until`.
	SnoozedUntil *time.Time `json:"snoozed_until,omitempty"`
	Saved        bool       `json:"saved"`
	HiddenText   bool       `json:"hidden_text,omitempty"` // el título o el texto llevan algo que la web no enseña
}

func (a *API) notifications(w http.ResponseWriter, r *http.Request, c caller) {
	if !a.d.Authz.Can(r.Context(), c.actor, authz.UserRead, authz.UserRes(c.actor.ID)) {
		a.deny(w, r, c, authz.UserRead, "user", c.actor.Handle)
		return
	}
	filter := noticeFilter{Type: r.URL.Query().Get("type"), Project: r.URL.Query().Get("project")}
	if !filter.ok(w) {
		return
	}
	// «Guardados» tiene su consulta, como en la web: la lista principal está recortada y uno guardado hace tiempo caería fuera.
	saved := r.URL.Query().Get("saved") == "true"
	var rows []store.ListInboxRow
	var mentioned []store.ListNoticesForUserRow
	var lang idioma.Lengua
	err := db.Juntas(r.Context(), // avisos y menciones, en la misma ida
		func(ctx context.Context) (err error) {
			if !saved {
				rows, err = a.d.Q.ListInbox(ctx, store.ListInboxParams{UserID: c.actor.ID, IncluirHechas: r.URL.Query().Get("done") == "true", MaxFilas: 500})
				return err
			}
			kept, err := a.d.Q.ListSavedInbox(ctx, c.actor.ID)
			for _, row := range kept {
				rows = append(rows, store.ListInboxRow(row))
			}
			return err
		},
		func(ctx context.Context) (err error) {
			mentioned, err = a.mentionRows(ctx, c.actor.ID, saved)
			return err
		},
		func(ctx context.Context) error { // el idioma en que se escriben, en la misma ida
			lang = a.LanguageOf(ctx, c.actor.ID, r.Header.Get("Accept-Language"))
			return nil
		})
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer las notificaciones.")
		return
	}
	base := strings.TrimRight(a.d.BaseURL, "/")
	snoozed := saved || r.URL.Query().Get("snoozed") == "true" // lo guardado sale entero, también lo pospuesto
	now := time.Now()
	unread := r.URL.Query().Get("unread") == "true"
	out := make([]notificationJSON, 0, len(rows))
	readers := notify.NewReader(a.d.Q)
	covered := a.alreadyWaiting(r.Context(), c)
	named := make([]uuid.UUID, 0, len(rows))
	for _, n := range rows {
		named = append(named, notify.Named(n.Kind, n.ProjectID, n.Detail)...)
	}
	for _, m := range mentioned {
		named = append(named, m.ProjectID)
	}
	readers.Load(r.Context(), c.actor, named)
	in := idioma.Con(r.Context(), string(lang))
	for _, n := range rows {
		// El filtro va antes de paginar: lo que el token no alcanza no sale ni cuenta en la página ni en el cursor.
		if !readers.ShowsToToken(r.Context(), c.actor, n.Kind, n.ProjectID, n.Detail) {
			continue
		}
		// Lo pospuesto sale de la lista (como en «Avisos») hasta que vence, salvo que se pida con ?snoozed=true.
		isSnoozed := n.State != "hecha" && n.SnoozedUntil.Valid && n.SnoozedUntil.Time.After(now)
		if isSnoozed && !snoozed {
			continue
		}
		// Lo que te pide algo sale en «lo que espera por mí» y no se repite aquí; lo hecho y lo guardado salen igual.
		if n.State != "hecha" && !n.SavedAt.Valid {
			of := uuid.Nil
			if n.ProjectID != nil {
				of = *n.ProjectID
			}
			if covered(esperapormi.Notice{Kind: n.Kind, Project: of, Subject: n.Subject, Href: n.Href}) {
				continue
			}
		}
		j := notificationJSON{HiddenText: hiddenLines(n.Title, n.Body), Saved: n.SavedAt.Valid, ID: strconv.FormatInt(n.ID, 10), Kind: n.Kind, Urgency: n.Urgency, State: n.State, Title: textos.AvisoGuardado(in, n.Kind, n.Title), Body: textos.AvisoGuardado(in, n.Kind, n.Body), Tx: n.Tx, Count: int(n.Count), UpdatedAt: n.UpdatedAt.Time}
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
	// Un guardado leído sigue guardado.
	mentions := a.mentions(in, c, readers, covered, mentioned, saved || r.URL.Query().Get("done") == "true", snoozed)
	out = append(out, mentions...)
	if readers.Unchecked() {
		failUnchecked(w)
		return
	}
	out = slices.DeleteFunc(out, func(n notificationJSON) bool { return unread && n.State != "nueva" || !filter.match(n.Kind, n.Project) })
	if r.URL.Query().Get("summary") == "true" { // cuánto te espera, sin la lista (avisos_cuantos.go)
		ok(w, summarizeNotices(out, len(rows) >= 500 || len(mentions) >= 500))
		return
	}
	sortNotifications(out)
	if pg, good := paginate(w, r, out, func(n notificationJSON) string { return n.ID }, seqKey); good {
		ok(w, pg)
	}
}

// member es la regla única de lo que es de los miembros (authz.Member): carpetas y tareas del enjambre y aprobaciones de zona.
func (a *API) member(ctx context.Context, c caller, p store.Project) bool {
	return a.d.Authz.Member(ctx, c.actor, authz.ProjectRes(p))
}
