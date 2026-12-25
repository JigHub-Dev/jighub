package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"time"

	"jighub/internal/authz"
	"jighub/internal/automations"
	"jighub/internal/campoerr"
	"jighub/internal/conv"
	"jighub/internal/issues"
)

// Issues que se repiten (docs/diseno/issues-repetidos.md), y el trabajo que el enjambre repite solo: una repetición que entra en
// la cola de agentes o que crea un plan. Quién puede cada cosa lo decide internal/automations.

func (b *automationAPI) recurringRoutes() {
	base := projectGroup + "/recurring-issues"
	b.handle("GET "+base, b.need(b.recurringList))
	b.handle("POST "+base, b.need(b.recurringCreate))
	b.handle("PATCH "+base+"/{id}", b.need(b.recurringPatch))
	b.handle("DELETE "+base+"/{id}", b.need(b.recurringDelete))
	b.handle("POST "+base+"/{id}/launch", b.need(b.recurringLaunch))
}

// recurringGate deja pasar a quien manda en las automatizaciones o puede comentar; lo demás lo decide el servicio, que sabe qué
// hace cada repetición.
func (b *automationAPI) recurringGate(w http.ResponseWriter, r *http.Request, c caller) (conv.Project, bool) {
	_, p, cp, good := b.projectFor(w, r, c)
	if !good {
		return cp, false
	}
	if !b.can(r.Context(), c, authz.ProjectSettings, p) && !b.can(r.Context(), c, authz.ProjectComment, p) {
		b.deny(w, r, c, authz.ProjectSettings, "project", p.ID.String())
		return cp, false
	}
	return cp, true
}

type recurringIn struct {
	Title     string   `json:"title"`
	Body      string   `json:"body,omitempty"`
	Template  string   `json:"template,omitempty"` // nombre de archivo de una plantilla de issue, sin extensión
	Labels    []string `json:"labels,omitempty"`
	Assignees []string `json:"assignees,omitempty"`
	Type      string   `json:"type,omitempty"`
	Every     string   `json:"every"`              // day | week | month
	Weekdays  []int    `json:"weekdays,omitempty"` // con week: uno o varios, 0 domingo … 6 sábado
	// Con week: 2 es cada dos semanas; sin decirlo, cada semana.
	EveryWeeks int `json:"every_weeks,omitempty"`
	Day        int `json:"day,omitempty"` // con month: 1 a 31
	Hour       int `json:"hour"`          // UTC
	// No abrir otro mientras el anterior siga abierto; sin decirlo, true.
	SkipIfOpen *bool `json:"skip_if_open,omitempty"`
	MaxOpen    int   `json:"max_open,omitempty"` // con skip_if_open en false: abiertas a la vez, de 2 a 10 (por defecto 5)
	// Queue mete el issue en la cola de agentes; solo lo pide una persona con project.land.
	Queue    bool     `json:"queue,omitempty"`
	Priority string   `json:"priority,omitempty"` // alta | normal (por defecto) | baja; solo con queue
	Needs    []string `json:"needs,omitempty"`    // lo que pide saber; solo con queue
	Folders  []string `json:"folders,omitempty"`  // carpetas que toca, hasta 10; solo con queue
	Size     string   `json:"size,omitempty"`     // talla: pequeña | mediana | grande; solo con queue
	Level    string   `json:"level,omitempty"`    // nivel mínimo: bajo | medio | alto; solo con queue
	// Plan son las tareas de un plan (como en POST /issues/plan): title y body son los del issue padre. Lo pide una persona.
	Plan []planTaskIn `json:"plan,omitempty"`
}

func (in recurringIn) input() automations.RecurringInput {
	out := automations.RecurringInput{Title: in.Title, Body: in.Body, Template: in.Template, Labels: in.Labels, Assignees: in.Assignees,
		Type: in.Type, Every: in.Every, Weekdays: in.Weekdays, EveryWeeks: in.EveryWeeks, Day: in.Day, Hour: in.Hour, SkipIfOpen: in.SkipIfOpen,
		MaxOpen: in.MaxOpen, Queue: in.Queue, Priority: in.Priority, Needs: in.Needs, Folders: in.Folders, Size: in.Size, Level: in.Level}
	out.Plan = planTasks(in.Plan)
	return out
}

func planTasks(in []planTaskIn) (out []issues.PlanTask) {
	for _, t := range in {
		out = append(out, issues.PlanTask{ID: t.ID, Title: t.Title, Body: t.Body, Labels: t.Labels, BlockedBy: t.BlockedBy,
			Queue: t.Queue, Priority: t.Priority, Needs: t.Needs,
			Folders: t.Folders, Size: t.Size, Level: t.Level})
	}
	return out
}

type recurringLaunchJSON struct {
	Number int    `json:"number"` // el issue creado, o el padre del plan
	URL    string `json:"url"`
}

type recurringJSON struct {
	ID             string   `json:"id"`
	Title          string   `json:"title"`
	Body           string   `json:"body,omitempty"`
	Template       string   `json:"template,omitempty"`
	Labels         []string `json:"labels"`
	Assignees      []string `json:"assignees"`
	Type           string   `json:"type,omitempty"`
	Every          string   `json:"every"`
	Weekdays       []int    `json:"weekdays,omitempty"`    // con week, de lunes a domingo
	EveryWeeks     int      `json:"every_weeks,omitempty"` // con week: 1 o 2
	Day            int      `json:"day,omitempty"`
	Hour           int      `json:"hour"`
	Description    string   `json:"description"` // cuándo se crea, en llano
	Enabled        bool     `json:"enabled"`
	DisabledReason string   `json:"disabled_reason,omitempty"` // permiso | token | plantilla | contenido
	Owner          string   `json:"owner,omitempty"`
	// DisabledReasonText explica disabled_reason.
	DisabledReasonText string       `json:"disabled_reason_text,omitempty"`
	TokenLimited       bool         `json:"token_limited"`
	NextAt             *time.Time   `json:"next_at,omitempty"` // solo encendida
	LastAt             *time.Time   `json:"last_at,omitempty"`
	LastIssue          int          `json:"last_issue,omitempty"`
	CreatedAt          time.Time    `json:"created_at"`
	SkipIfOpen         bool         `json:"skip_if_open"`
	SkippedAt          *time.Time   `json:"skipped_at,omitempty"`    // última fecha saltada porque el anterior seguía abierto
	SkippedIssue       int          `json:"skipped_issue,omitempty"` // el issue que seguía abierto entonces
	URL                string       `json:"url,omitempty"`           // la página web; va al crearla
	MaxOpen            int          `json:"max_open"`                // abiertas a la vez antes de saltarse la fecha (1 con skip_if_open)
	Queue              bool         `json:"queue,omitempty"`
	Priority           string       `json:"priority,omitempty"`
	Needs              []string     `json:"needs,omitempty"`
	Folders            []string     `json:"folders,omitempty"`
	Size               string       `json:"size,omitempty"`
	Level              string       `json:"level,omitempty"`
	Plan               []planTaskIn `json:"plan,omitempty"`
	// Waiting: por qué no crea ahora sin estar apagada (archivado | issues_apagados | sin_enlace | parado | congelado |
	// cola_llena), y en llano.
	Waiting       string `json:"waiting,omitempty"`
	WaitingReason string `json:"waiting_reason,omitempty"`
}

// recurringPatchIn: enabled pausa o enciende; lo demás cambia la definición y solo toca lo que venga.
type recurringPatchIn struct {
	Enabled    *bool         `json:"enabled,omitempty"`
	SkipIfOpen *bool         `json:"skip_if_open,omitempty"`
	Title      *string       `json:"title,omitempty"`
	Body       *string       `json:"body,omitempty"`
	Template   *string       `json:"template,omitempty"`
	Labels     *[]string     `json:"labels,omitempty"`
	Assignees  *[]string     `json:"assignees,omitempty"`
	Type       *string       `json:"type,omitempty"`
	Every      *string       `json:"every,omitempty"`
	Weekdays   *[]int        `json:"weekdays,omitempty"`
	EveryWeeks *int          `json:"every_weeks,omitempty"`
	Day        *int          `json:"day,omitempty"`
	Hour       *int          `json:"hour,omitempty"`
	MaxOpen    *int          `json:"max_open,omitempty"`
	Queue      *bool         `json:"queue,omitempty"`
	Priority   *string       `json:"priority,omitempty"`
	Needs      *[]string     `json:"needs,omitempty"`
	Folders    *[]string     `json:"folders,omitempty"`
	Size       *string       `json:"size,omitempty"`
	Level      *string       `json:"level,omitempty"`
	Plan       *[]planTaskIn `json:"plan,omitempty"`
}

// edits dice si cambia la definición, no solo si está encendida o salta las fechas.
func (in recurringPatchIn) edits() bool {
	in.Enabled, in.SkipIfOpen = nil, nil
	return in != recurringPatchIn{}
}

func patched[T any](dst *T, v *T) {
	if v != nil {
		*dst = *v
	}
}

func (in recurringPatchIn) apply(out *automations.RecurringInput) {
	patched(&out.Title, in.Title)
	patched(&out.Body, in.Body)
	patched(&out.Template, in.Template)
	patched(&out.Labels, in.Labels)
	patched(&out.Assignees, in.Assignees)
	patched(&out.Type, in.Type)
	patched(&out.Every, in.Every)
	patched(&out.Weekdays, in.Weekdays)
	patched(&out.EveryWeeks, in.EveryWeeks)
	patched(&out.Day, in.Day)
	patched(&out.Hour, in.Hour)
	patched(&out.MaxOpen, in.MaxOpen)
	patched(&out.Queue, in.Queue)
	patched(&out.Priority, in.Priority)
	patched(&out.Needs, in.Needs)
	patched(&out.Folders, in.Folders)
	patched(&out.Size, in.Size)
	patched(&out.Level, in.Level)
	if in.SkipIfOpen != nil {
		out.SkipIfOpen = in.SkipIfOpen
	}
	if in.Plan != nil {
		out.Plan = planTasks(*in.Plan)
	}
}

func recurringView(r automations.Recurring) recurringJSON {
	out := recurringJSON{ID: r.ID.String(), Title: r.Title, Body: r.Body, Template: r.Template, Labels: append([]string{}, r.Labels...),
		Assignees: append([]string{}, r.Assignees...), Type: r.Type, Every: r.Every, Hour: r.Hour, Description: r.Schedule(),
		Enabled: r.Enabled, DisabledReason: r.Reason, DisabledReasonText: automations.ReasonText(r.Reason), Owner: r.Owner, TokenLimited: r.TokenLimited(), LastAt: r.LastAt,
		LastIssue: r.LastNumber, CreatedAt: r.CreatedAt, SkipIfOpen: r.SkipIfOpen, SkippedAt: r.SkippedAt, SkippedIssue: r.SkippedNumber,
		MaxOpen: r.OpenCap(), Queue: r.Queue, Needs: r.Needs, Folders: r.Folders, Size: issues.SizeLabel(r.Size), Level: issues.LevelLabel(r.Level),
		Waiting: r.Hold, WaitingReason: automations.HoldText(r.Hold)}
	if r.Queue {
		out.Priority = issues.PriorityLabel(r.Priority)
	}
	for _, t := range r.Plan {
		out.Plan = append(out.Plan, planTaskIn{ID: t.ID, Title: t.Title, Body: t.Body, Labels: t.Labels, BlockedBy: t.BlockedBy,
			Queue: t.Queue, Priority: t.Priority, Needs: t.Needs,
			Folders: t.Folders, Size: t.Size, Level: t.Level})
	}
	switch r.Every {
	case automations.EveryWeek:
		out.Weekdays, out.EveryWeeks = r.Weekdays, r.EveryWeeks
	case automations.EveryMonth:
		out.Day = r.Day
	}
	if r.Enabled {
		out.NextAt = &r.NextAt
	}
	return out
}

func (b *automationAPI) failRecurring(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, automations.ErrRecurringNotFound):
		fail(w, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, automations.ErrTooManyRecurring), errors.Is(err, automations.ErrNotNow):
		failConflict(w, "conflict", err)
	case errors.Is(err, automations.ErrPersonQueue), errors.Is(err, automations.ErrLaunchHuman):
		fail(w, http.StatusForbidden, "forbidden", err.Error())
	case errors.Is(err, automations.ErrForbidden), automations.UserError(err):
		b.failAutomation(w, err)
	default:
		b.failPlan(w, err) // la cola llena, los topes de escritura y lo demás de crear issues
	}
}

func (b *automationAPI) recurringList(w http.ResponseWriter, r *http.Request, c caller) {
	cp, good := b.recurringGate(w, r, c)
	if !good {
		return
	}
	list, err := b.Automations.ListRecurring(r.Context(), c.actor, cp)
	if err != nil {
		b.failRecurring(w, err)
		return
	}
	out := make([]recurringJSON, 0, len(list))
	for _, x := range list {
		out = append(out, recurringView(x))
	}
	if pg, good := paginate(w, r, out, func(x recurringJSON) string { return x.ID }, seqKey); good {
		ok(w, pg)
	}
}

func (b *automationAPI) recurringCreate(w http.ResponseWriter, r *http.Request, c caller) {
	cp, good := b.recurringGate(w, r, c)
	if !good {
		return
	}
	var in recurringIn
	if !readJSON(w, r, &in) {
		return
	}
	x, err := b.Automations.CreateRecurring(automations.WithIP(r.Context(), c.ip), c.actor, cp, in.input())
	if err != nil {
		b.failRecurring(w, err)
		return
	}
	view := recurringView(x)
	view.URL = b.projectBase(r.PathValue("org"), r.PathValue("project")) + "/ajustes/issues-repetidos"
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(view)
}

func (b *automationAPI) recurringPatch(w http.ResponseWriter, r *http.Request, c caller) {
	cp, good := b.recurringGate(w, r, c)
	if !good {
		return
	}
	id, good := b.ruleID(w, r)
	if !good {
		return
	}
	var in recurringPatchIn
	if !readJSON(w, r, &in) {
		return
	}
	if in.Enabled == nil && in.SkipIfOpen == nil && !in.edits() {
		failDetails(w, http.StatusUnprocessableEntity, "invalid", "Falta `enabled`, `skip_if_open` o algo que cambiar de la repetición.",
			campoerr.Dato{Field: "enabled", Expected: "enabled, skip_if_open o campos como title, every, weekdays u hour"})
		return
	}
	ctx := automations.WithIP(r.Context(), c.ip)
	if in.edits() { // todo en una escritura, encender o pausar incluido
		var on []bool
		if in.Enabled != nil {
			on = []bool{*in.Enabled}
		}
		if _, err := b.Automations.EditRecurring(ctx, c.actor, cp, id, in.apply, on...); err != nil {
			b.failRecurring(w, err)
			return
		}
	} else {
		var steps []func() error
		if in.SkipIfOpen != nil {
			steps = append(steps, func() error {
				_, err := b.Automations.SetRecurringSkipIfOpen(ctx, c.actor, cp, id, *in.SkipIfOpen)
				return err
			})
		}
		if in.Enabled != nil {
			steps = append(steps, func() error {
				_, err := b.Automations.SetRecurringEnabled(ctx, c.actor, cp, id, *in.Enabled)
				return err
			})
			if *in.Enabled { // encender es lo que más puede negarse: va primero
				slices.Reverse(steps)
			}
		}
		for _, step := range steps {
			if err := step(); err != nil {
				b.failRecurring(w, err)
				return
			}
		}
	}
	list, err := b.Automations.ListRecurring(r.Context(), c.actor, cp)
	if err != nil {
		b.failRecurring(w, err)
		return
	}
	for _, x := range list {
		if x.ID == id {
			ok(w, recurringView(x))
			return
		}
	}
	b.failRecurring(w, automations.ErrRecurringNotFound)
}

func (b *automationAPI) recurringDelete(w http.ResponseWriter, r *http.Request, c caller) {
	cp, good := b.recurringGate(w, r, c)
	if !good {
		return
	}
	id, good := b.ruleID(w, r)
	if !good {
		return
	}
	if err := b.Automations.DeleteRecurring(automations.WithIP(r.Context(), c.ip), c.actor, cp, id); err != nil {
		b.failRecurring(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// recurringLaunch: POST /recurring-issues/{id}/launch. Crea ya lo de la repetición, sin mover su horario. Solo personas.
func (b *automationAPI) recurringLaunch(w http.ResponseWriter, r *http.Request, c caller) {
	cp, good := b.recurringGate(w, r, c)
	if !good {
		return
	}
	id, good := b.ruleID(w, r)
	if !good {
		return
	}
	n, err := b.Automations.LaunchRecurring(automations.WithIP(r.Context(), c.ip), c.actor, cp, id)
	if err != nil {
		b.failRecurring(w, err)
		return
	}
	created(w, recurringLaunchJSON{Number: n, URL: b.projectBase(r.PathValue("org"), r.PathValue("project")) + "/issues/" + strconv.Itoa(n)})
}
