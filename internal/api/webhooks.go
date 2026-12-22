package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/store"
	"jighub/internal/webhooks"
)

// Webhooks de un proyecto. Pedir cualquiera de estas rutas exige project.settings (mantenedor y un token que lo lleve): los
// webhooks de una organización entera dependen de org.settings, que solo tiene una persona con sesión (se manejan en la web).
func (a *API) webhookRoutes() {
	b := "/api/v1/projects/{org}/{project}/webhooks"
	a.handle("GET /api/v1/webhook-event-types", a.any(a.webhookTypes))
	a.handle("GET "+b, a.need(a.webhookList))
	a.handle("POST "+b, a.need(a.webhookCreate))
	a.handle("GET "+b+"/{id}", a.need(a.webhookGet))
	a.handle("PATCH "+b+"/{id}", a.need(a.webhookPatch))
	a.handle("DELETE "+b+"/{id}", a.need(a.webhookDelete))
	a.handle("POST "+b+"/{id}/rotate-secret", a.need(a.webhookRotate))
	a.handle("POST "+b+"/{id}/ping", a.need(a.webhookPing))
	a.handle("GET "+b+"/{id}/deliveries", a.need(a.deliveryList))
	a.handle("GET "+b+"/{id}/deliveries/{delivery}", a.need(a.deliveryGet))
	a.handle("POST "+b+"/{id}/deliveries/{delivery}/redeliver", a.need(a.deliveryRedeliver))
}

type webhookJSON struct {
	ID           string     `json:"id"`
	Name         string     `json:"name"`
	URL          string     `json:"url"`
	Format       string     `json:"format"` // json | slack | discord
	Events       []string   `json:"events"`
	Labels       []string   `json:"labels"` // filtro por etiqueta; vacío: sin filtro
	Active       bool       `json:"active"`
	Paused       bool       `json:"paused"`
	PausedAt     *time.Time `json:"paused_at,omitempty"`
	PausedReason string     `json:"paused_reason,omitempty"`
	Failures     int        `json:"failures"`
	SecretHint   string     `json:"secret_hint"` // últimos 4 caracteres del secreto
	CreatedAt    time.Time  `json:"created_at"`
	// Secret solo viene al crearlo o rotarlo.
	Secret string `json:"secret,omitempty"`
}

func webhookView(h webhooks.Hook) webhookJSON {
	return webhookJSON{ID: h.ID.String(), Name: h.Name, URL: h.URL, Format: h.Format, Events: h.Events, Labels: h.Labels, Active: h.Active, Paused: h.Paused(), PausedAt: h.PausedAt,
		PausedReason: h.PausedReason, Failures: h.Failures, SecretHint: h.SecretHint, CreatedAt: h.CreatedAt}
}

type webhookTypeJSON struct {
	Name      string `json:"name"`
	Label     string `json:"label"`
	Exception bool   `json:"default_for_chat"`
	Data      string `json:"data"`
}

func (a *API) webhookTypes(w http.ResponseWriter, r *http.Request, c caller) {
	out := make([]webhookTypeJSON, 0, len(webhooks.Types))
	for _, t := range webhooks.Types {
		out = append(out, webhookTypeJSON{Name: t.Name, Label: t.Label, Exception: t.Exception, Data: t.Data})
	}
	ok(w, webhookTypesOut{Data: out})
}

// hookGate resuelve el proyecto, exige project.settings y, si la ruta trae {id}, que el webhook sea de ese proyecto.
func (a *API) hookGate(w http.ResponseWriter, r *http.Request, c caller, withID bool) (store.Organization, store.Project, webhooks.Hook, bool) {
	org, p, _, good := a.projectFor(w, r, c)
	if !good {
		return org, p, webhooks.Hook{}, false
	}
	if !a.can(r.Context(), c, authz.ProjectSettings, p) {
		a.deny(w, r, c, authz.ProjectSettings, "project", p.ID.String())
		return org, p, webhooks.Hook{}, false
	}
	if !withID {
		return org, p, webhooks.Hook{}, true
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err == nil {
		var h webhooks.Hook
		if h, err = a.t.Webhooks.Get(r.Context(), id); err == nil && h.ProjectID != nil && *h.ProjectID == p.ID {
			return org, p, h, true
		}
	}
	fail(w, http.StatusNotFound, "not_found", "No existe ese webhook en este proyecto.")
	return org, p, webhooks.Hook{}, false
}

func (a *API) failHook(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, webhooks.ErrNotFound):
		fail(w, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, webhooks.ErrLimit):
		fail(w, http.StatusConflict, "conflict", err.Error())
	case errors.Is(err, webhooks.ErrTooMany), errors.Is(err, webhooks.ErrQueueFull):
		w.Header().Set("Retry-After", "60")
		fail(w, http.StatusTooManyRequests, "rate_limited", err.Error())
	case errors.Is(err, webhooks.ErrName), errors.Is(err, webhooks.ErrURL), errors.Is(err, webhooks.ErrFormat), errors.Is(err, webhooks.ErrEvents), errors.Is(err, webhooks.ErrLabels):
		fail(w, http.StatusUnprocessableEntity, "invalid", err.Error())
	default:
		var ue *webhooks.UnknownEventError
		if errors.As(err, &ue) {
			fail(w, http.StatusUnprocessableEntity, "invalid", err.Error())
			return
		}
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo completar la operación.")
	}
}

func (a *API) auditHook(r *http.Request, c caller, org store.Organization, p store.Project, action, id string) {
	oid := org.ID
	a.au.Log(r.Context(), audit.Event{OrgID: &oid, Action: action, ResourceKind: "webhook", ResourceID: id, IP: c.ip, Detail: map[string]any{"proyecto": p.Slug}}.By(c.actor))
}

func (a *API) webhookList(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, _, good := a.hookGate(w, r, c, false)
	if !good {
		return
	}
	list, err := a.t.Webhooks.List(r.Context(), webhooks.Scope{OrgID: org.ID, ProjectID: &p.ID})
	if err != nil {
		a.failHook(w, err)
		return
	}
	out := make([]webhookJSON, 0, len(list))
	for _, h := range list {
		out = append(out, webhookView(h))
	}
	if pg, good := paginate(w, r, out, func(h webhookJSON) string { return h.ID }, seqKey); good {
		ok(w, pg)
	}
}

type webhookIn struct {
	Name   *string   `json:"name,omitempty"`
	URL    *string   `json:"url,omitempty"`
	Format *string   `json:"format,omitempty"`
	Events *[]string `json:"events,omitempty"`
	Labels *[]string `json:"labels,omitempty"`
	Active *bool     `json:"active,omitempty"`
}

func (a *API) webhookCreate(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, _, good := a.hookGate(w, r, c, false)
	if !good {
		return
	}
	var in webhookIn
	if !readJSON(w, r, &in) {
		return
	}
	input := webhooks.Input{Name: deref(in.Name), URL: deref(in.URL), Format: deref(in.Format)}
	if in.Events != nil {
		input.Events = *in.Events
	} else if input.Format == "slack" || input.Format == "discord" {
		input.Events = webhooks.ExceptionTypes() // el chat recibe solo excepciones si no se dice otra cosa
	} else {
		input.Events = []string{webhooks.Wildcard}
	}
	if in.Labels != nil {
		input.Labels = *in.Labels
	}
	by := c.actor.ID
	h, secret, err := a.t.Webhooks.Create(r.Context(), webhooks.Scope{OrgID: org.ID, ProjectID: &p.ID}, &by, input)
	if err != nil {
		a.failHook(w, err)
		return
	}
	a.auditHook(r, c, org, p, audit.WebhookCreated, h.ID.String())
	j := webhookView(h)
	j.Secret = secret
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(j)
}

func (a *API) webhookGet(w http.ResponseWriter, r *http.Request, c caller) {
	_, _, h, good := a.hookGate(w, r, c, true)
	if !good {
		return
	}
	ok(w, webhookView(h))
}

func (a *API) webhookPatch(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, h, good := a.hookGate(w, r, c, true)
	if !good {
		return
	}
	var in webhookIn
	if !readJSON(w, r, &in) {
		return
	}
	next := webhooks.Input{Name: h.Name, URL: h.URL, Format: h.Format, Events: h.Events, Labels: h.Labels}
	if in.Name != nil {
		next.Name = *in.Name
	}
	if in.URL != nil {
		next.URL = *in.URL
	}
	if in.Format != nil {
		next.Format = *in.Format
	}
	if in.Events != nil {
		next.Events = *in.Events
	}
	if in.Labels != nil {
		next.Labels = *in.Labels
	}
	cur, err := a.t.Webhooks.Update(r.Context(), h.ID, next)
	if err != nil {
		a.failHook(w, err)
		return
	}
	if in.Active != nil {
		// Encender también quita una pausa por fallos; apagar solo apaga.
		if cur, err = a.t.Webhooks.SetActive(r.Context(), h.ID, *in.Active); err != nil {
			a.failHook(w, err)
			return
		}
	}
	a.auditHook(r, c, org, p, audit.WebhookUpdated, h.ID.String())
	ok(w, webhookView(cur))
}

func (a *API) webhookDelete(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, h, good := a.hookGate(w, r, c, true)
	if !good {
		return
	}
	if err := a.t.Webhooks.Delete(r.Context(), h.ID); err != nil {
		a.failHook(w, err)
		return
	}
	a.auditHook(r, c, org, p, audit.WebhookDeleted, h.ID.String())
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) webhookRotate(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, h, good := a.hookGate(w, r, c, true)
	if !good {
		return
	}
	sec, err := a.t.Webhooks.RotateSecret(r.Context(), h.ID)
	if err != nil {
		a.failHook(w, err)
		return
	}
	a.auditHook(r, c, org, p, audit.WebhookSecret, h.ID.String())
	cur, _ := a.t.Webhooks.Get(r.Context(), h.ID)
	j := webhookView(cur)
	j.Secret = sec
	ok(w, j)
}

type deliveryJSON struct {
	ID              string             `json:"id"`
	EventID         string             `json:"event_id"`
	Event           string             `json:"event"`
	State           string             `json:"state"` // pending | delivered | failed
	Attempts        int                `json:"attempts"`
	StatusCode      int                `json:"status_code,omitempty"`
	Error           string             `json:"error,omitempty"`
	DurationMs      int                `json:"duration_ms,omitempty"`
	RedeliveryOf    string             `json:"redelivery_of,omitempty"`
	CreatedAt       time.Time          `json:"created_at"`
	DeliveredAt     *time.Time         `json:"delivered_at,omitempty"`
	Payload         json.RawMessage    `json:"payload,omitempty"`
	ResponseExcerpt string             `json:"response_excerpt,omitempty"`
	AttemptLog      []webhooks.Attempt `json:"attempt_log,omitempty"`
}

func deliveryView(d webhooks.Delivery, full bool) deliveryJSON {
	j := deliveryJSON{ID: d.ID.String(), EventID: d.EventID.String(), Event: d.EventType, State: d.State, Attempts: d.Attempts, StatusCode: d.StatusCode, Error: d.Error,
		DurationMs: d.DurationMs, CreatedAt: d.CreatedAt, DeliveredAt: d.DeliveredAt}
	if d.RedeliveryOf != nil {
		j.RedeliveryOf = d.RedeliveryOf.String()
	}
	if full {
		j.Payload, j.ResponseExcerpt, j.AttemptLog = d.Payload, d.ResponseExcerpt, d.Log
	}
	return j
}

func (a *API) deliveryList(w http.ResponseWriter, r *http.Request, c caller) {
	_, _, h, good := a.hookGate(w, r, c, true)
	if !good {
		return
	}
	limit, cursor, good := params(w, r)
	if !good {
		return
	}
	var cur webhooks.Cursor
	if cursor != "" {
		at, id, err := parseDeliveryCursor(cursor)
		if err != nil {
			fail(w, http.StatusBadRequest, "invalid_cursor", "El cursor no es válido: pide el historial desde el principio.")
			return
		}
		cur = webhooks.Cursor{At: at, ID: id}
	}
	list, next, err := a.t.Webhooks.Deliveries(r.Context(), h.ID, cur, limit)
	if err != nil {
		a.failHook(w, err)
		return
	}
	pg := Page[deliveryJSON]{Data: make([]deliveryJSON, 0, len(list))}
	for _, d := range list {
		pg.Data = append(pg.Data, deliveryView(d, false))
	}
	if next != nil {
		enc := encodeCursor(next.At.UTC().Format(time.RFC3339Nano) + "|" + next.ID.String())
		pg.NextCursor = &enc
		setNextLink(w, r, enc)
	}
	ok(w, pg)
}

func parseDeliveryCursor(c string) (time.Time, uuid.UUID, error) {
	var at, id string
	for i := 0; i < len(c); i++ {
		if c[i] == '|' {
			at, id = c[:i], c[i+1:]
			break
		}
	}
	t, err := time.Parse(time.RFC3339Nano, at)
	if err != nil {
		return time.Time{}, uuid.Nil, errCursor
	}
	u, err := uuid.Parse(id)
	if err != nil {
		return time.Time{}, uuid.Nil, errCursor
	}
	return t, u, nil
}

func (a *API) deliveryOf(w http.ResponseWriter, r *http.Request, h webhooks.Hook) (webhooks.Delivery, bool) {
	id, err := uuid.Parse(r.PathValue("delivery"))
	if err == nil {
		var d webhooks.Delivery
		if d, err = a.t.Webhooks.GetDelivery(r.Context(), id); err == nil && d.WebhookID == h.ID {
			return d, true
		}
	}
	fail(w, http.StatusNotFound, "not_found", "No existe esa entrega.")
	return webhooks.Delivery{}, false
}

func (a *API) deliveryGet(w http.ResponseWriter, r *http.Request, c caller) {
	_, _, h, good := a.hookGate(w, r, c, true)
	if !good {
		return
	}
	d, good := a.deliveryOf(w, r, h)
	if !good {
		return
	}
	ok(w, deliveryView(d, true))
}

func (a *API) deliveryRedeliver(w http.ResponseWriter, r *http.Request, c caller) {
	_, _, h, good := a.hookGate(w, r, c, true)
	if !good {
		return
	}
	d, good := a.deliveryOf(w, r, h)
	if !good {
		return
	}
	nd, err := a.t.Webhooks.Redeliver(r.Context(), d.ID)
	if err != nil {
		a.failHook(w, err)
		return
	}
	fresh, _ := a.t.Webhooks.GetDelivery(r.Context(), nd.ID)
	w.WriteHeader(http.StatusAccepted)
	_ = json.NewEncoder(w).Encode(deliveryView(fresh, false))
}

func (a *API) webhookPing(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, h, good := a.hookGate(w, r, c, true)
	if !good {
		return
	}
	d, err := a.t.Webhooks.SendPing(r.Context(), h.ID, org, &p, c.actor.Handle)
	if err != nil {
		a.failHook(w, err)
		return
	}
	fresh, _ := a.t.Webhooks.GetDelivery(r.Context(), d.ID)
	w.WriteHeader(http.StatusAccepted)
	_ = json.NewEncoder(w).Encode(deliveryView(fresh, false))
}
