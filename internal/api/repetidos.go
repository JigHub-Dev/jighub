package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"jighub/internal/automations"
)

// Issues que se repiten (docs/diseno/issues-repetidos.md). Comparte servicio y permisos con las automatizaciones.

func (b *automationAPI) recurringRoutes() {
	base := projectGroup + "/recurring-issues"
	b.handle("GET "+base, b.need(b.recurringList))
	b.handle("POST "+base, b.need(b.recurringCreate))
	b.handle("PATCH "+base+"/{id}", b.need(b.recurringPatch))
	b.handle("DELETE "+base+"/{id}", b.need(b.recurringDelete))
}

type recurringIn struct {
	Title     string   `json:"title"`
	Body      string   `json:"body,omitempty"`
	Template  string   `json:"template,omitempty"` // nombre de archivo de una plantilla de issue, sin extensión
	Labels    []string `json:"labels,omitempty"`
	Assignees []string `json:"assignees,omitempty"`
	Type      string   `json:"type,omitempty"`
	Every     string   `json:"every"`             // week | month
	Weekday   int      `json:"weekday,omitempty"` // con week: 0 domingo … 6 sábado
	Day       int      `json:"day,omitempty"`     // con month: 1 a 31
	Hour      int      `json:"hour"`              // UTC
}

type recurringJSON struct {
	ID             string     `json:"id"`
	Title          string     `json:"title"`
	Body           string     `json:"body,omitempty"`
	Template       string     `json:"template,omitempty"`
	Labels         []string   `json:"labels"`
	Assignees      []string   `json:"assignees"`
	Type           string     `json:"type,omitempty"`
	Every          string     `json:"every"`
	Weekday        *int       `json:"weekday,omitempty"`
	Day            int        `json:"day,omitempty"`
	Hour           int        `json:"hour"`
	Description    string     `json:"description"` // cuándo se crea, en llano
	Enabled        bool       `json:"enabled"`
	DisabledReason string     `json:"disabled_reason,omitempty"` // permiso | token | plantilla | contenido
	Owner          string     `json:"owner,omitempty"`
	TokenLimited   bool       `json:"token_limited"`
	NextAt         *time.Time `json:"next_at,omitempty"` // solo encendida
	LastAt         *time.Time `json:"last_at,omitempty"`
	LastIssue      int        `json:"last_issue,omitempty"`
	CreatedAt      time.Time  `json:"created_at"`
}

func recurringView(r automations.Recurring) recurringJSON {
	out := recurringJSON{ID: r.ID.String(), Title: r.Title, Body: r.Body, Template: r.Template, Labels: append([]string{}, r.Labels...),
		Assignees: append([]string{}, r.Assignees...), Type: r.Type, Every: r.Every, Hour: r.Hour, Description: r.Schedule(),
		Enabled: r.Enabled, DisabledReason: r.Reason, Owner: r.Owner, TokenLimited: r.TokenLimited(), LastAt: r.LastAt,
		LastIssue: r.LastNumber, CreatedAt: r.CreatedAt}
	if r.Every == automations.EveryWeek {
		out.Weekday = &r.Weekday
	} else {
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
	case errors.Is(err, automations.ErrTooManyRecurring):
		fail(w, http.StatusConflict, "conflict", err.Error())
	default:
		b.failAutomation(w, err)
	}
}

func (b *automationAPI) recurringList(w http.ResponseWriter, r *http.Request, c caller) {
	_, cp, good := b.gate(w, r, c)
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
	_, cp, good := b.gate(w, r, c)
	if !good {
		return
	}
	var in recurringIn
	if !readJSON(w, r, &in) {
		return
	}
	x, err := b.Automations.CreateRecurring(automations.WithIP(r.Context(), c.ip), c.actor, cp, automations.RecurringInput(in))
	if err != nil {
		b.failRecurring(w, err)
		return
	}
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(recurringView(x))
}

func (b *automationAPI) recurringPatch(w http.ResponseWriter, r *http.Request, c caller) {
	_, cp, good := b.gate(w, r, c)
	if !good {
		return
	}
	id, good := b.ruleID(w, r)
	if !good {
		return
	}
	var in automationPatchIn
	if !readJSON(w, r, &in) {
		return
	}
	if in.Enabled == nil {
		fail(w, http.StatusUnprocessableEntity, "invalid", "Falta `enabled`.")
		return
	}
	if _, err := b.Automations.SetRecurringEnabled(automations.WithIP(r.Context(), c.ip), c.actor, cp, id, *in.Enabled); err != nil {
		b.failRecurring(w, err)
		return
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
	_, cp, good := b.gate(w, r, c)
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
