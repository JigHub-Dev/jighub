package api

// Reenviar de una vez las entregas fallidas de un webhook (webhooks/reenviar_fallidas.go). Las rutas se registran con las
// demás de webhooks.go y piden lo mismo que reenviar una. Su entrada de OpenAPI está en openapi.go, porque la de
// organización se copia de ella (openapi_webhooks_org.go).

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"jighub/internal/audit"
	"jighub/internal/webhooks"
)

type redeliverFailedIn struct {
	// Since: desde cuándo, AAAA-MM-DD o RFC 3339. Sin él, las últimas 24 horas.
	Since string `json:"since,omitempty"`
	// DryRun dice cuáles irían, sin mandar nada.
	DryRun bool `json:"dry_run,omitempty"`
}

type redeliverFailedJSON struct {
	Since  time.Time `json:"since"`
	DryRun bool      `json:"dry_run,omitempty"`
	// Data son las entregas nuevas; con dry_run, las fallidas que irían.
	Data []deliveryJSON `json:"data"`
	// Remaining son las fallidas que quedan sin reenviar; con dry_run, todas las que hay.
	Remaining int `json:"remaining"`
	// More: hay más de 100, así que remaining es un mínimo.
	More bool `json:"more,omitempty"`
	// Stopped: por qué se cortó la tanda antes de acabar: rate_limit, queue_full o webhook_off.
	Stopped string `json:"stopped,omitempty"`
	// RetryAfterSeconds va cuando quedan: cuánto esperar antes de repetir la llamada.
	RetryAfterSeconds int `json:"retry_after_seconds,omitempty"`
}

const redeliverFailedDesc = "Para cuando el receptor estuvo caído: vuelve a enviar, de la más vieja a la más nueva, las entregas `failed` desde `since` (por defecto, las últimas 24 horas) cuyo evento no llegó ni está en camino; las pruebas (`ping`) no. Cada una pasa las mismas comprobaciones que al reenviarla suelta, y las de proyectos que el agente que creó o redirigió el webhook no ve no se mandan. Pide el webhook encendido (409 si está apagado o en pausa). Cada una gasta el cupo de reenvíos, así que van 10 por llamada como mucho: si `remaining` no es 0, repite pasados `retry_after_seconds`. Con `dry_run` dice cuáles irían."

// sinceOf es el `since` del cuerpo; vacío, hace un día.
func sinceOf(v string, now time.Time) (time.Time, bool) {
	if v == "" {
		return now.Add(-24 * time.Hour).UTC().Truncate(time.Second), true
	}
	for _, layout := range []string{time.RFC3339, time.DateOnly} {
		if t, err := time.Parse(layout, v); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

func (a *API) deliveryRedeliverFailed(w http.ResponseWriter, r *http.Request, c caller) {
	at, good := a.hookGate(w, r, c, true)
	if !good {
		return
	}
	var in redeliverFailedIn
	if !readBody(w, r, &in, bodyRules{max: 4 << 10, strict: true, optional: true}) {
		return
	}
	since, good := sinceOf(in.Since, time.Now())
	if !good {
		fail(w, http.StatusUnprocessableEntity, "invalid", "`since` es una fecha AAAA-MM-DD o una hora RFC 3339.")
		return
	}
	batch, err := a.t.Webhooks.RedeliverFailed(r.Context(), at.hook.ID, since, in.DryRun)
	if len(batch.Sent) > 0 && !in.DryRun && at.proj == nil && c.actor.Kind == "agent" {
		a.hookChanged(r, c, at, audit.WebhookRedelivered, at.hook)
	}
	if errors.Is(err, webhooks.ErrOff) {
		fail(w, http.StatusConflict, "conflict", err.Error())
		return
	}
	if err != nil {
		a.failHook(w, err)
		return
	}
	out := redeliverFailedJSON{Since: since, DryRun: in.DryRun, Data: make([]deliveryJSON, 0, len(batch.Sent)), Remaining: batch.Remaining, More: batch.More}
	for _, d := range batch.Sent {
		out.Data = append(out.Data, deliveryView(r.Context(), at.hook, d, false))
	}
	switch {
	case errors.Is(batch.Stopped, webhooks.ErrTooMany):
		out.Stopped = "rate_limit"
	case errors.Is(batch.Stopped, webhooks.ErrQueueFull):
		out.Stopped = "queue_full"
	case errors.Is(batch.Stopped, webhooks.ErrOff):
		out.Stopped = "webhook_off"
	}
	if !in.DryRun && (batch.Remaining > 0 || batch.More) {
		out.RetryAfterSeconds = 60
	}
	if in.DryRun {
		ok(w, out)
		return
	}
	w.WriteHeader(http.StatusAccepted)
	_ = json.NewEncoder(w).Encode(out)
}
