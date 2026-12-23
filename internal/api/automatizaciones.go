package api

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/automations"
	"jighub/internal/campoerr"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/store"
)

// Automatizaciones de issues y tableros (docs/diseno/AUTOMATIZACIONES.md). Todas las rutas piden `project.settings`; mover y
// archivar en un tablero, además `org.project.create`.

// AutomationTools es el servicio que necesita la API de automatizaciones. Se conecta con SetAutomations porque nace después
// que la API.
type AutomationTools struct {
	Automations *automations.Service
}

type automationAPI struct {
	*API
	AutomationTools
}

// SetAutomations registra las rutas de automatizaciones.
func (a *API) SetAutomations(t AutomationTools) {
	a.auto = t // copiar ajustes las copia
	b := &automationAPI{API: a, AutomationTools: t}
	base := projectGroup + "/automations"
	a.handle("GET "+base, a.need(b.automationList))
	a.handle("POST "+base, a.need(b.automationCreate))
	a.handle("GET "+base+"/preview", a.need(b.automationPreview))
	a.handle("GET "+base+"/runs", a.need(b.automationRuns))
	a.handle("PATCH "+base+"/{id}", a.need(b.automationPatch))
	a.handle("DELETE "+base+"/{id}", a.need(b.automationDelete))
	b.recurringRoutes()
}

type automationJSON struct {
	ID             string     `json:"id"`
	Trigger        string     `json:"trigger"` // labeled | opened | fixed | closed | stale
	Action         string     `json:"action"`  // assign | move | label | archive | notify | queue | due | unassign
	Label          string     `json:"label,omitempty"`
	Days           int        `json:"days,omitempty"`
	Assignee       string     `json:"assignee,omitempty"`
	Board          int        `json:"board,omitempty"`
	Field          string     `json:"field,omitempty"`
	Option         string     `json:"option,omitempty"`
	Description    string     `json:"description"`
	Enabled        bool       `json:"enabled"`
	DisabledReason string     `json:"disabled_reason,omitempty"` // permiso | etiqueta | tablero | asignado | token
	Owner          string     `json:"owner,omitempty"`
	TokenLimited   bool       `json:"token_limited"` // actúa con los límites del token con el que se creó o encendió
	CreatedAt      time.Time  `json:"created_at"`
	ThrottledAt    *time.Time `json:"throttled_at,omitempty"` // el tope por hora la frenó; lo que falta espera
	// DisabledReasonText explica disabled_reason. Waiting: por qué está encendida y no actúa (archivado | issues_apagados |
	// sin_enlace), y en llano.
	DisabledReasonText string `json:"disabled_reason_text,omitempty"`
	Waiting            string `json:"waiting,omitempty"`
	WaitingReason      string `json:"waiting_reason,omitempty"`
	AddLabel           string `json:"add_label,omitempty"` // action = label: la etiqueta que pone
	URL                string `json:"url,omitempty"`       // la página web; va al crearla
	Priority           string `json:"priority,omitempty"`  // action = queue: alta, normal o baja
}

type automationIn struct {
	Trigger  string `json:"trigger"`
	Action   string `json:"action"`
	Label    string `json:"label,omitempty"`
	Days     int    `json:"days,omitempty"`
	Assignee string `json:"assignee,omitempty"`
	Board    int    `json:"board,omitempty"`
	Field    string `json:"field,omitempty"`
	Option   string `json:"option,omitempty"`
	AddLabel string `json:"add_label,omitempty"`
	Priority string `json:"priority,omitempty"` // queue: alta, normal o baja
}

type automationPatchIn struct {
	Enabled *bool `json:"enabled"`
}

type automationMatchJSON struct {
	Number     int    `json:"number"`
	Title      string `json:"title"`
	HiddenText bool   `json:"hidden_text,omitempty"` // el título lleva algo que la web no enseña
}

type automationPreviewJSON struct {
	Total  int                   `json:"total"`
	Capped bool                  `json:"capped"`
	Issues []automationMatchJSON `json:"issues"`
}

type automationRunJSON struct {
	RuleID string    `json:"rule_id,omitempty"` // vacío: la regla se borró
	Issue  int       `json:"issue"`
	Result string    `json:"result"` // pending | done | failed
	Code   string    `json:"code,omitempty"`
	At     time.Time `json:"at"`
	// CodeText explica `code`.
	CodeText string `json:"code_text,omitempty"`
}

func runCodeText(code string) string {
	if code == "issue" {
		return "El issue ya no está."
	}
	return automations.ReasonText(code)
}

func automationView(r automations.Rule) automationJSON {
	priority := ""
	if r.Action == automations.ActionQueue {
		priority = issues.PriorityLabel(r.Priority)
	}
	return automationJSON{Priority: priority, ID: r.ID.String(), Trigger: r.Trigger, Action: r.Action, Label: r.Label, Days: r.Days, Assignee: r.Assignee,
		Board: r.Board, Field: r.Field, Option: r.Option, Description: "Cuando " + r.When() + ", " + r.Then() + ".", Enabled: r.Enabled,
		DisabledReason: r.Reason, Owner: r.Owner, TokenLimited: r.TokenLimited(), CreatedAt: r.CreatedAt, ThrottledAt: r.ThrottledAt, AddLabel: r.AddLabel,
		DisabledReasonText: automations.ReasonText(r.Reason), Waiting: r.Hold, WaitingReason: automations.HoldText(r.Hold)}
}

func (a *automationAPI) gate(w http.ResponseWriter, r *http.Request, c caller) (store.Project, conv.Project, bool) {
	_, p, cp, good := a.projectFor(w, r, c)
	if !good {
		return p, cp, false
	}
	if !a.can(r.Context(), c, authz.ProjectSettings, p) {
		a.deny(w, r, c, authz.ProjectSettings, "project", p.ID.String())
		return p, cp, false
	}
	return p, cp, true
}

func (a *automationAPI) failAutomation(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, automations.ErrPersonQueue): // antes que ErrForbidden, que la envuelve
		fail(w, http.StatusForbidden, "forbidden", err.Error())
	case errors.Is(err, automations.ErrNotFound):
		fail(w, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, automations.ErrForbidden):
		fail(w, http.StatusForbidden, "forbidden", "Las automatizaciones piden «"+authz.ActionLabel(authz.ProjectSettings)+"» (project.settings) en el token y rol de mantenedor o más en el proyecto.")
	case errors.Is(err, automations.ErrTooMany):
		failConflict(w, "conflict", err)
	case automations.UserError(err):
		failField(w, http.StatusUnprocessableEntity, "invalid", err.Error(), err)
	default:
		slog.Error("api: automatizaciones", "error", err)
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo completar la operación.")
	}
}

func (a *automationAPI) automationList(w http.ResponseWriter, r *http.Request, c caller) {
	_, cp, good := a.gate(w, r, c)
	if !good {
		return
	}
	list, err := a.Automations.List(r.Context(), c.actor, cp)
	if err != nil {
		a.failAutomation(w, err)
		return
	}
	out := make([]automationJSON, 0, len(list))
	for _, x := range list {
		out = append(out, automationView(x))
	}
	if pg, good := paginate(w, r, out, func(x automationJSON) string { return x.ID }, seqKey); good {
		ok(w, pg)
	}
}

func (a *automationAPI) automationCreate(w http.ResponseWriter, r *http.Request, c caller) {
	_, cp, good := a.gate(w, r, c)
	if !good {
		return
	}
	var in automationIn
	if !readJSON(w, r, &in) {
		return
	}
	rule, err := a.Automations.Create(automations.WithIP(r.Context(), c.ip), c.actor, cp, automations.Input(in))
	if err != nil {
		a.failAutomation(w, err)
		return
	}
	view := automationView(rule)
	view.URL = a.projectBase(r.PathValue("org"), cp.Slug) + "/ajustes/automatizaciones"
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(view)
}

func (a *automationAPI) automationPreview(w http.ResponseWriter, r *http.Request, c caller) {
	_, cp, good := a.gate(w, r, c)
	if !good {
		return
	}
	v := r.URL.Query()
	days, _ := strconv.Atoi(v.Get("days"))
	board, _ := strconv.Atoi(v.Get("board"))
	p, err := a.Automations.Preview(r.Context(), c.actor, cp, automations.Input{Trigger: v.Get("trigger"), Action: v.Get("action"),
		Label: v.Get("label"), Days: days, Assignee: v.Get("assignee"), Board: board, Field: v.Get("field"), Option: v.Get("option"),
		AddLabel: v.Get("add_label"), Priority: v.Get("priority")})
	if err != nil {
		a.failAutomation(w, err)
		return
	}
	out := automationPreviewJSON{Total: p.Total, Capped: p.Capped, Issues: []automationMatchJSON{}}
	for _, m := range p.Issues {
		out.Issues = append(out.Issues, automationMatchJSON{Number: m.Number, Title: m.Title, HiddenText: hiddenLines(m.Title)})
	}
	ok(w, out)
}

func (a *automationAPI) automationRuns(w http.ResponseWriter, r *http.Request, c caller) {
	_, cp, good := a.gate(w, r, c)
	if !good {
		return
	}
	list, err := a.Automations.Runs(r.Context(), c.actor, cp, 200)
	if err != nil {
		a.failAutomation(w, err)
		return
	}
	out := make([]automationRunJSON, 0, len(list))
	for _, x := range list {
		rule := ""
		if x.Rule != uuid.Nil {
			rule = x.Rule.String()
		}
		out = append(out, automationRunJSON{RuleID: rule, Issue: x.Issue, Result: x.Result, Code: x.Code, At: x.At, CodeText: runCodeText(x.Code)})
	}
	key := func(x automationRunJSON) string {
		return x.RuleID + "/" + strconv.Itoa(x.Issue) + "/" + x.At.Format(time.RFC3339Nano)
	}
	if pg, good := paginate(w, r, out, key, seqKey); good {
		ok(w, pg)
	}
}

func (a *automationAPI) ruleID(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		a.failAutomation(w, automations.ErrNotFound)
		return id, false
	}
	return id, true
}

func (a *automationAPI) automationPatch(w http.ResponseWriter, r *http.Request, c caller) {
	_, cp, good := a.gate(w, r, c)
	if !good {
		return
	}
	id, good := a.ruleID(w, r)
	if !good {
		return
	}
	var in automationPatchIn
	if !readJSON(w, r, &in) {
		return
	}
	if in.Enabled == nil {
		failDetails(w, http.StatusUnprocessableEntity, "invalid", "Falta `enabled`.", campoerr.Dato{Field: "enabled", Expected: "true o false"})
		return
	}
	if _, err := a.Automations.SetEnabled(automations.WithIP(r.Context(), c.ip), c.actor, cp, id, *in.Enabled); err != nil {
		a.failAutomation(w, err)
		return
	}
	list, err := a.Automations.List(r.Context(), c.actor, cp)
	if err != nil {
		a.failAutomation(w, err)
		return
	}
	for _, x := range list {
		if x.ID == id {
			ok(w, automationView(x))
			return
		}
	}
	a.failAutomation(w, automations.ErrNotFound)
}

func (a *automationAPI) automationDelete(w http.ResponseWriter, r *http.Request, c caller) {
	_, cp, good := a.gate(w, r, c)
	if !good {
		return
	}
	id, good := a.ruleID(w, r)
	if !good {
		return
	}
	if err := a.Automations.Delete(automations.WithIP(r.Context(), c.ip), c.actor, cp, id); err != nil {
		a.failAutomation(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
