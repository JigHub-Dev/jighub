package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/campoerr"
	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/webhooks"
)

// Webhooks de un proyecto y de una organización: las mismas rutas y los mismos manejadores, cambia el alcance (hookGate).
// Los de proyecto exigen project.settings; los de organización, org.webhooks: una persona dueña (lo que la web pide con
// org.settings, que no va en ningún token) con un token personal que lo lleve y sin recorte a proyectos.
func (a *API) webhookRoutes() {
	a.handle("GET /api/v1/webhook-event-types", a.any(a.webhookTypes))
	for _, b := range []string{"/api/v1/projects/{org}/{project}/webhooks", "/api/v1/orgs/{org}/webhooks"} {
		a.handle("GET "+b, a.need(a.webhookList))
		a.handle("POST "+b, a.need(a.webhookCreate))
		a.handle("POST "+b+"/template-preview", a.need(a.webhookTemplatePreview))
		a.handle("GET "+b+"/{id}", a.need(a.webhookGet))
		a.handle("PATCH "+b+"/{id}", a.need(a.webhookPatch))
		a.handle("DELETE "+b+"/{id}", a.need(a.webhookDelete))
		a.handle("POST "+b+"/{id}/rotate-secret", a.need(a.webhookRotate))
		a.handle("POST "+b+"/{id}/ping", a.need(a.webhookPing))
		a.handle("GET "+b+"/{id}/deliveries", a.need(a.deliveryList))
		a.handle("GET "+b+"/{id}/deliveries/{delivery}", a.need(a.deliveryGet))
		a.handle("POST "+b+"/{id}/deliveries/{delivery}/redeliver", a.need(a.deliveryRedeliver))
		a.handle("POST "+b+"/{id}/redeliver-failed", a.need(a.deliveryRedeliverFailed)) // webhooks_fallidas.go
	}
}

type webhookJSON struct {
	ID           string     `json:"id"`
	Name         string     `json:"name"`
	URL          string     `json:"url"`               // tapada: solo esquema y máquina; la ruta es un secreto
	ChatID       string     `json:"chat_id,omitempty"` // solo Telegram; el token no se devuelve nunca
	Format       string     `json:"format"`            // json | slack | discord | teams | telegram
	Events       []string   `json:"events"`
	Labels       []string   `json:"labels"` // filtro por etiqueta; vacío: sin filtro
	Paths        []string   `json:"paths"`  // filtro por ruta de los avisos de cambios del tronco; vacío: sin filtro
	Trunks       []string   `json:"trunks"` // filtro por tronco de los eventos que son de uno; vacío: sin filtro
	Active       bool       `json:"active"`
	Paused       bool       `json:"paused"`
	PausedAt     *time.Time `json:"paused_at,omitempty"`
	PausedReason string     `json:"paused_reason,omitempty"`
	Failures     int        `json:"failures"`
	SecretHint   string     `json:"secret_hint"` // últimos 4 caracteres del secreto
	CreatedAt    time.Time  `json:"created_at"`
	// BodyTemplate es la plantilla del cuerpo (solo con json); vacía: se envía el evento completo.
	BodyTemplate string `json:"body_template"`
	// Secret solo viene al crearlo o rotarlo.
	Secret string `json:"secret,omitempty"`
	// WebURL es la página del webhook (url es el destino); va al crearlo.
	WebURL string `json:"web_url,omitempty"`
	// DailyReport es el parte diario al chat; falta si está apagado.
	DailyReport *webhookDailyJSON `json:"daily_report,omitempty"`
	// LastDelivery es cómo fue la última entrega; solo en la lista (webhooks_salud.go).
	LastDelivery *lastDeliveryJSON `json:"last_delivery,omitempty"`
}

type webhookDailyJSON struct {
	Hour     int    `json:"hour"`
	Timezone string `json:"timezone"`
}

// webhookDailyIn enciende el parte diario (hour) o lo apaga (off). Sin timezone se conserva la que había, o UTC. Encenderlo
// es de personas.
type webhookDailyIn struct {
	Off      bool   `json:"off,omitempty"`
	Hour     *int   `json:"hour,omitempty"`
	Timezone string `json:"timezone,omitempty"`
}

func webhookView(h webhooks.Hook) webhookJSON {
	var daily *webhookDailyJSON
	if h.Daily != nil {
		daily = &webhookDailyJSON{Hour: h.Daily.Hour, Timezone: h.Daily.Zone}
	}
	return webhookJSON{DailyReport: daily, ID: h.ID.String(), Name: h.Name, URL: h.URL, ChatID: h.Chat, Format: h.Format, Events: h.Events, Labels: h.Labels, Paths: h.Paths, Trunks: h.Trunks, Active: h.Active, Paused: h.Paused(), PausedAt: h.PausedAt,
		PausedReason: h.PausedReason, Failures: h.Failures, SecretHint: h.SecretHint, CreatedAt: h.CreatedAt, BodyTemplate: h.Template}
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
		out = append(out, webhookTypeJSON{Name: t.Name, Label: t.Label.En(idioma.ES), Exception: t.Exception, Data: t.Data})
	}
	ok(w, webhookTypesOut{Data: out})
}

// hookAt es el alcance que pide la ruta: un proyecto o, sin {project}, la organización entera.
type hookAt struct {
	org  store.Organization
	proj *store.Project // nil: webhooks de la organización
	hook webhooks.Hook  // solo en las rutas con {id}
}

func (at hookAt) scope() webhooks.Scope {
	sc := webhooks.Scope{OrgID: at.org.ID}
	if at.proj != nil {
		sc.ProjectID = &at.proj.ID
	}
	return sc
}

// mine dice si el webhook es de este alcance: uno de otro no se revela.
func (at hookAt) mine(h webhooks.Hook) bool {
	if at.proj != nil {
		return h.ProjectID != nil && *h.ProjectID == at.proj.ID
	}
	return h.ProjectID == nil && h.OrgID == at.org.ID
}

// hookGate resuelve el alcance, exige su permiso y, si la ruta trae {id}, que el webhook sea de ese alcance.
func (a *API) hookGate(w http.ResponseWriter, r *http.Request, c caller, withID bool) (hookAt, bool) {
	var at hookAt
	missing := "No existe ese webhook en este proyecto."
	if r.PathValue("project") == "" {
		org, good := a.orgForHooks(w, r, c)
		if !good {
			return at, false
		}
		at.org, missing = org, "No existe ese webhook en esta organización."
	} else {
		org, p, _, good := a.projectFor(w, r, c)
		if !good {
			return at, false
		}
		if !a.can(r.Context(), c, authz.ProjectSettings, p) {
			a.deny(w, r, c, authz.ProjectSettings, "project", p.ID.String())
			return at, false
		}
		at.org, at.proj = org, &p
	}
	if !withID {
		return at, true
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err == nil {
		var h webhooks.Hook
		h, err = a.t.Webhooks.Get(r.Context(), id)
		if err != nil && !errors.Is(err, webhooks.ErrNotFound) {
			a.failHook(w, err)
			return at, false
		}
		if err == nil && at.mine(h) {
			if !a.hookEvents(w, r, c, at, h.Events) {
				return at, false
			}
			at.hook = h
			return at, true
		}
	}
	fail(w, http.StatusNotFound, "not_found", missing)
	return at, false
}

// hookEvents exige project.land para un webhook que recibe algo que solo ve quien puede entrar cambios (webhooks.NeedsLand): un
// token con project.settings (u org.webhooks) no basta para ponerlo, cambiarlo ni leer sus entregas.
func (a *API) hookEvents(w http.ResponseWriter, r *http.Request, c caller, at hookAt, events []string) bool {
	if !slices.ContainsFunc(events, func(e string) bool { return webhooks.NeedsLand(strings.TrimSpace(e)) }) {
		return true
	}
	if at.proj != nil {
		if a.can(r.Context(), c, authz.ProjectLand, *at.proj) {
			return true
		}
		a.deny(w, r, c, authz.ProjectLand, "project", at.proj.ID.String())
		return false
	}
	// La organización: quien llega aquí es dueña (orgForHooks); su token, además, tiene que llevar project.land.
	if c.actor.Token.AllowsOrg(authz.ProjectLand, at.org.ID) {
		return true
	}
	a.deny(w, r, c, authz.ProjectLand, "org", at.org.Slug)
	return false
}

// orgForHooks exige org.webhooks marcado en un token personal, en el de un agente o en la sesión de `jh` (ownToken; ninguna
// otra aplicación), sin recorte a proyectos. Se mira en cada petición: al dejar de ser dueña (ella o quien responde por el
// agente), el token deja de servir en la siguiente. La sesión de `jh` se renueva sola, así que aquí caduca como un token: a
// los tokens.MaxTTL de aprobarla. Quien no es de la organización recibe 404.
func (a *API) orgForHooks(w http.ResponseWriter, r *http.Request, c caller) (store.Organization, bool) {
	org, err := a.d.Q.GetOrgBySlug(r.Context(), r.PathValue("org"))
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la organización.")
		return org, false
	}
	if err == nil {
		if a.ownToken(r, c) && !a.staleTerminal(c) && a.d.Authz.Can(r.Context(), c.actor, authz.OrgWebhooks, authz.OrgRes(org.ID)) && !c.actor.Token.ProjectBounded(org.ID) {
			return org, true
		}
		if role, rerr := a.d.Authz.OrgRole(r.Context(), c.actor, org.ID); rerr == nil && role != authz.RoleNone {
			a.deny(w, r, c, authz.OrgWebhooks, "org", org.Slug)
			return org, false
		}
	}
	fail(w, http.StatusNotFound, "not_found", "No existe esa organización o no tienes acceso.")
	return org, false
}

func (a *API) failHook(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, webhooks.ErrNotFound):
		fail(w, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, webhooks.ErrAgentSight), errors.Is(err, webhooks.ErrDailyDenied):
		fail(w, http.StatusForbidden, "forbidden", err.Error())
	case errors.Is(err, webhooks.ErrLimit):
		failConflict(w, "conflict", err)
	case errors.Is(err, webhooks.ErrTooMany):
		failCap(w, http.StatusTooManyRequests, "rate_limited", err.Error(),
			capDetails{Resource: "webhook_manual_deliveries", Limit: webhooks.MaxManualPerMinute, Window: 60, RetryAfter: 60})
	case errors.Is(err, webhooks.ErrQueueFull):
		failCap(w, http.StatusTooManyRequests, "rate_limited", err.Error(),
			capDetails{Resource: "webhook_pending_deliveries", Limit: webhooks.MaxPendingPerHook, RetryAfter: 60})
	case errors.Is(err, webhooks.ErrName), errors.Is(err, webhooks.ErrURL), errors.Is(err, webhooks.ErrFormat), errors.Is(err, webhooks.ErrEvents), errors.Is(err, webhooks.ErrLabels), errors.Is(err, webhooks.ErrPaths), errors.Is(err, webhooks.ErrTrunks),
		errors.Is(err, webhooks.ErrTelegramToken), errors.Is(err, webhooks.ErrTelegramChat), errors.Is(err, webhooks.ErrTelegramURL), errors.Is(err, webhooks.ErrURLIsTelegram),
		errors.Is(err, webhooks.ErrDailyScope), errors.Is(err, webhooks.ErrDailyHour), errors.Is(err, webhooks.ErrDailyZone):
		failField(w, http.StatusUnprocessableEntity, "invalid", err.Error(), err)
	default:
		var ue *webhooks.UnknownEventError
		var te *webhooks.TemplateError
		if errors.As(err, &ue) || errors.As(err, &te) || errors.Is(err, webhooks.ErrTemplateFormat) || errors.Is(err, webhooks.ErrTemplateBodySize) {
			if _, set := campoerr.De(err); !set {
				switch {
				case ue != nil:
					err = campoerr.Con(err, campoerr.Dato{Field: "events", Allowed: webhookEvents()})
				case te != nil:
					err = campoerr.Con(err, campoerr.Dato{Field: "body_template", Expected: "una plantilla que se entienda", Max: webhooks.MaxTemplateBytes})
				}
			}
			failField(w, http.StatusUnprocessableEntity, "invalid", err.Error(), err)
			return
		}
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo completar la operación.")
	}
}

func (a *API) auditHook(r *http.Request, c caller, at hookAt, action, id string) {
	oid := at.org.ID
	detail := map[string]any{}
	if at.proj != nil {
		detail["proyecto"] = at.proj.Slug
	}
	a.au.Log(r.Context(), audit.Event{OrgID: &oid, Action: action, ResourceKind: "webhook", ResourceID: id, IP: c.ip, Detail: detail}.By(c.actor))
}

func (a *API) webhookList(w http.ResponseWriter, r *http.Request, c caller) {
	at, good := a.hookGate(w, r, c, false)
	if !good {
		return
	}
	list, err := a.t.Webhooks.List(r.Context(), at.scope())
	if err != nil {
		a.failHook(w, err)
		return
	}
	out := make([]webhookJSON, 0, len(list))
	for _, h := range list {
		j := webhookView(h)
		if j.LastDelivery, err = a.lastDelivery(r.Context(), c, at, h); err != nil {
			a.failHook(w, err)
			return
		}
		out = append(out, j)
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
	// Paths: archivos, carpetas/ o patrones; [] quita el filtro.
	Paths *[]string `json:"paths,omitempty"`
	// Trunks: nombres de tronco (principal, v1) o patrones (v*); [] quita el filtro.
	Trunks *[]string `json:"trunks,omitempty"`
	Active *bool     `json:"active,omitempty"`
	// BodyTemplate: plantilla del cuerpo, solo con format json; "" la quita.
	BodyTemplate *string `json:"body_template,omitempty"`
	// ChatID y Token son de Telegram, que no lleva url. Token solo se escribe.
	ChatID *string `json:"chat_id,omitempty"`
	Token  *string `json:"token,omitempty"`
	// DailyReport: parte diario con cifras y enlaces; solo al cambiar un webhook de proyecto en formato de chat.
	DailyReport *webhookDailyIn `json:"daily_report,omitempty"`
}

func (a *API) webhookCreate(w http.ResponseWriter, r *http.Request, c caller) {
	at, good := a.hookGate(w, r, c, false)
	if !good {
		return
	}
	var in webhookIn
	if !readJSON(w, r, &in) {
		return
	}
	if in.DailyReport != nil {
		failField(w, http.StatusUnprocessableEntity, "invalid", "El parte diario se enciende después de crear el webhook, al cambiarlo.",
			campoerr.Con(webhooks.ErrDailyScope, campoerr.Dato{Field: "daily_report"}))
		return
	}
	input := webhooks.Input{Name: deref(in.Name), URL: deref(in.URL), Format: deref(in.Format), Chat: deref(in.ChatID), Token: deref(in.Token), Template: deref(in.BodyTemplate)}
	if in.Events != nil {
		input.Events = *in.Events
	} else if webhooks.IsChat(input.Format) {
		input.Events = webhooks.ExceptionTypes() // el chat recibe solo excepciones si no se dice otra cosa
	} else {
		input.Events = []string{webhooks.Wildcard}
	}
	if in.Labels != nil {
		input.Labels = *in.Labels
	}
	if in.Paths != nil {
		input.Paths = *in.Paths
	}
	if in.Trunks != nil {
		input.Trunks = *in.Trunks
	}
	if !a.hookEvents(w, r, c, at, input.Events) {
		return
	}
	by := c.actor.ID
	h, secret, err := a.t.Webhooks.Create(r.Context(), at.scope(), &by, input)
	if err != nil {
		a.failHook(w, err)
		return
	}
	a.hookChanged(r, c, at, audit.WebhookCreated, h)
	j := webhookView(h)
	j.Secret = secret
	if at.proj != nil {
		j.WebURL = a.base(at.org, *at.proj) + "/ajustes/webhooks/" + j.ID
	} else {
		j.WebURL = strings.TrimRight(a.d.BaseURL, "/") + "/orgs/" + at.org.Slug + "/webhooks/" + j.ID
	}
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(j)
}

type webhookPreviewIn struct {
	BodyTemplate string `json:"body_template"`
	// Event es el tipo del evento de muestra; vacío: land.created.
	Event string `json:"event,omitempty"`
}

type webhookPreviewOut struct {
	Event string `json:"event"`
	Body  string `json:"body"` // el cuerpo tal como saldría, con un evento inventado
	Bytes int    `json:"bytes"`
}

// webhookTemplatePreview rellena una plantilla con un evento de muestra. No envía ni guarda nada.
func (a *API) webhookTemplatePreview(w http.ResponseWriter, r *http.Request, c caller) {
	if _, good := a.hookGate(w, r, c, false); !good {
		return
	}
	var in webhookPreviewIn
	if !readJSON(w, r, &in) {
		return
	}
	if in.Event == "" {
		in.Event = webhooks.LandCreated
	}
	body, err := a.t.Webhooks.Preview(in.BodyTemplate, in.Event)
	if err != nil {
		var unknown *webhooks.UnknownEventError
		if errors.As(err, &unknown) { // aquí el evento va en event
			err = campoerr.Con(err, campoerr.Dato{Field: "event", Allowed: webhookEvents()[1:]})
		}
		a.failHook(w, err)
		return
	}
	ok(w, webhookPreviewOut{Event: in.Event, Body: string(body), Bytes: len(body)})
}

func (a *API) webhookGet(w http.ResponseWriter, r *http.Request, c caller) {
	at, good := a.hookGate(w, r, c, true)
	if !good {
		return
	}
	ok(w, webhookView(at.hook))
}

func (a *API) webhookPatch(w http.ResponseWriter, r *http.Request, c caller) {
	at, good := a.hookGate(w, r, c, true)
	if !good {
		return
	}
	h := at.hook
	var in webhookIn
	if !readJSON(w, r, &in) {
		return
	}
	if d := in.DailyReport; d != nil && !d.Off && !c.actor.IsHuman() { // antes de cambiar nada
		fail(w, http.StatusForbidden, "people_only", "El parte diario lleva cifras de los miembros a un chat: lo enciende una persona. Tú puedes apagarlo (`off: true`).")
		return
	}
	next := webhooks.Input{Name: h.Name, URL: h.URL, Format: h.Format, Events: h.Events, Labels: h.Labels, Paths: h.Paths, Trunks: h.Trunks, Chat: h.Chat, Token: deref(in.Token), Template: h.Template}
	if in.ChatID != nil {
		next.Chat = *in.ChatID
	}
	if in.BodyTemplate != nil {
		next.Template = *in.BodyTemplate
	}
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
		if !a.hookEvents(w, r, c, at, *in.Events) {
			return
		}
		next.Events = *in.Events
	}
	if in.Labels != nil {
		next.Labels = *in.Labels
	}
	if in.Paths != nil {
		next.Paths = *in.Paths
	}
	if in.Trunks != nil {
		next.Trunks = *in.Trunks
	}
	// El parte se valida antes de cambiar nada: con el formato con el que va a quedar.
	var daily *webhooks.Daily
	if d := in.DailyReport; d != nil && !d.Off {
		want := webhooks.Daily{Hour: -1, Zone: d.Timezone}
		if d.Hour != nil {
			want.Hour = *d.Hour
		}
		if want.Zone == "" && h.Daily != nil {
			want.Zone = h.Daily.Zone
		}
		if _, _, err := webhooks.CheckDaily(at.proj != nil, next.Format, want); err != nil {
			a.failHook(w, err)
			return
		}
		daily = &want
	}
	cur, err := a.t.Webhooks.Update(r.Context(), h.ID, next)
	if err != nil {
		a.failHook(w, err)
		return
	}
	if in.Active != nil {
		// Encender también quita una pausa por fallos; apagar solo apaga.
		on, err := a.t.Webhooks.SetActive(r.Context(), h.ID, *in.Active)
		if err != nil {
			a.hookChanged(r, c, at, audit.WebhookUpdated, cur) // lo demás ya cambió
			a.failHook(w, err)
			return
		}
		cur = on
	}
	if in.DailyReport != nil {
		set, err := a.t.Webhooks.SetDaily(r.Context(), h.ID, c.actor.ID, daily)
		if err != nil {
			a.hookChanged(r, c, at, audit.WebhookUpdated, cur) // lo demás ya cambió
			a.failHook(w, err)
			return
		}
		cur = set
	}
	a.hookChanged(r, c, at, audit.WebhookUpdated, cur)
	ok(w, webhookView(cur))
}

func (a *API) webhookDelete(w http.ResponseWriter, r *http.Request, c caller) {
	at, good := a.hookGate(w, r, c, true)
	if !good {
		return
	}
	if !c.actor.IsHuman() {
		fail(w, http.StatusForbidden, "people_only", "Borrar un webhook se lleva su historial de entregas y no se deshace: lo hace una persona. Tú puedes apagarlo (`active: false`).")
		return
	}
	h := at.hook
	if err := a.t.Webhooks.Delete(r.Context(), h.ID); err != nil {
		a.failHook(w, err)
		return
	}
	a.auditHook(r, c, at, audit.WebhookDeleted, h.ID.String())
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) webhookRotate(w http.ResponseWriter, r *http.Request, c caller) {
	at, good := a.hookGate(w, r, c, true)
	if !good {
		return
	}
	h := at.hook
	sec, err := a.t.Webhooks.RotateSecret(r.Context(), h.ID)
	if err != nil {
		a.failHook(w, err)
		return
	}
	a.hookChanged(r, c, at, audit.WebhookSecret, h)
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
	// Las del último intento; de la respuesta, las que pueden llevar credenciales van tapadas.
	RequestHeaders  map[string]string `json:"request_headers,omitempty"`
	ResponseHeaders map[string]string `json:"response_headers,omitempty"`
	// AttemptsLeft son los intentos automáticos que quedan de una pendiente; falta si no queda ninguno (terminó, o el
	// webhook está apagado o en pausa). NextAttemptAt es no antes de cuándo sale el siguiente; falta si aún no se intentó.
	AttemptsLeft  int        `json:"attempts_left,omitempty"`
	NextAttemptAt *time.Time `json:"next_attempt_at,omitempty"`
	// Hint es qué puede hacer quien recibe cuando no llegó.
	Hint string `json:"hint,omitempty"`
}

func deliveryView(ctx context.Context, h webhooks.Hook, d webhooks.Delivery, full bool) deliveryJSON {
	j := deliveryJSON{ID: d.ID.String(), EventID: d.EventID.String(), Event: d.EventType, State: d.State, Attempts: d.Attempts, StatusCode: d.StatusCode, Error: d.Error,
		DurationMs: d.DurationMs, CreatedAt: d.CreatedAt, DeliveredAt: d.DeliveredAt, Hint: h.Advice(ctx, d)}
	j.AttemptsLeft, j.NextAttemptAt = h.Retries(d)
	if d.RedeliveryOf != nil {
		j.RedeliveryOf = d.RedeliveryOf.String()
	}
	if full {
		j.Payload, j.ResponseExcerpt, j.AttemptLog = d.Payload, d.ResponseExcerpt, d.Log
		j.RequestHeaders, j.ResponseHeaders = d.Headers.Request, d.Headers.Response
	}
	return j
}

func (a *API) deliveryList(w http.ResponseWriter, r *http.Request, c caller) {
	at, good := a.hookGate(w, r, c, true)
	if !good {
		return
	}
	h := at.hook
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
	state := r.URL.Query().Get("state")
	if !knownChoice(w, http.StatusUnprocessableEntity, "invalid", "state", state, webhooks.DeliveryStates) {
		return
	}
	event := r.URL.Query().Get("event")
	if event != "" && event != webhooks.Ping && (event == webhooks.Wildcard || !webhooks.KnownType(event)) {
		knownChoice(w, http.StatusUnprocessableEntity, "invalid", "event", event, webhookEvents()[1:])
		return
	}
	list, next, err := a.t.Webhooks.DeliveriesWhere(r.Context(), h.ID, webhooks.DeliveryFilter{State: state, Event: event}, cur, limit)
	if err != nil {
		a.failHook(w, err)
		return
	}
	pg := Page[deliveryJSON]{Data: make([]deliveryJSON, 0, len(list))}
	for _, d := range list {
		pg.Data = append(pg.Data, deliveryView(r.Context(), h, d, false))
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
		d, err = a.t.Webhooks.GetDelivery(r.Context(), id)
		if err != nil && !errors.Is(err, webhooks.ErrNotFound) {
			a.failHook(w, err)
			return d, false
		}
		if err == nil && d.WebhookID == h.ID {
			return d, true
		}
	}
	fail(w, http.StatusNotFound, "not_found", "No existe esa entrega.")
	return webhooks.Delivery{}, false
}

func (a *API) deliveryGet(w http.ResponseWriter, r *http.Request, c caller) {
	at, good := a.hookGate(w, r, c, true)
	if !good {
		return
	}
	d, good := a.deliveryOf(w, r, at.hook)
	if !good {
		return
	}
	ok(w, deliveryView(r.Context(), at.hook, d, true))
}

func (a *API) deliveryRedeliver(w http.ResponseWriter, r *http.Request, c caller) {
	at, good := a.hookGate(w, r, c, true)
	if !good {
		return
	}
	d, good := a.deliveryOf(w, r, at.hook)
	if !good {
		return
	}
	nd, err := a.t.Webhooks.Redeliver(r.Context(), d.ID)
	if err != nil {
		a.failHook(w, err)
		return
	}
	if at.proj == nil && c.actor.Kind == "agent" {
		a.hookChanged(r, c, at, audit.WebhookRedelivered, at.hook)
	}
	fresh, _ := a.t.Webhooks.GetDelivery(r.Context(), nd.ID)
	w.WriteHeader(http.StatusAccepted)
	_ = json.NewEncoder(w).Encode(deliveryView(r.Context(), at.hook, fresh, false))
}

func (a *API) webhookPing(w http.ResponseWriter, r *http.Request, c caller) {
	at, good := a.hookGate(w, r, c, true)
	if !good {
		return
	}
	d, err := a.t.Webhooks.SendPing(r.Context(), at.hook.ID, at.org, at.proj, c.actor.Handle)
	if err != nil {
		a.failHook(w, err)
		return
	}
	fresh, _ := a.t.Webhooks.GetDelivery(r.Context(), d.ID)
	w.WriteHeader(http.StatusAccepted)
	_ = json.NewEncoder(w).Encode(deliveryView(r.Context(), at.hook, fresh, false))
}
