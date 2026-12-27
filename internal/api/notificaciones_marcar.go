package api

// Lo que se hace con un aviso o una mención propios: visto, hecho, no leído, pospuesto y guardado (internal/notify/acciones.go,
// lo mismo que «Avisos»). Cada cuenta toca solo los suyos (un agente, los de su bandeja, no los de su responsable) y un token
// solo los que ese mismo token puede leer.

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/authz"
	"jighub/internal/campoerr"
	"jighub/internal/conv"
	"jighub/internal/notify"
	"jighub/internal/store"
)

type notificationMark struct {
	State string `json:"state,omitempty"` // nueva (no leído), vista o hecha
	Saved *bool  `json:"saved,omitempty"` // true guarda, false quita
	// Snooze pospone («1h», «manana», «semana» o una fecha RFC 3339) o, vacío, despierta.
	Snooze *string `json:"snooze,omitempty"`
	// Mute silencia la conversación del aviso (issue, propuesta o discusión) y lo cierra; false quita el silencio.
	Mute *bool `json:"mute,omitempty"`
}

type notificationMarked struct {
	ID           string     `json:"id"`
	State        string     `json:"state"`
	Saved        bool       `json:"saved"`
	SnoozedUntil *time.Time `json:"snoozed_until,omitempty"` // solo si sigue pospuesto
	Muted        *bool      `json:"muted,omitempty"`         // solo si se mandó mute
}

// markStates son los estados en que se deja un aviso.
var markStates = []string{"nueva", "vista", "hecha"}

const badMarkState = "state es «nueva», «vista» o «hecha»; para guardar o quitar, manda saved; para posponer, snooze; para silenciar la conversación, mute."

// failMark es el «no» de marcar un aviso.
func failMark(w http.ResponseWriter, problem string) {
	if problem == badMarkState {
		failDetails(w, http.StatusUnprocessableEntity, "invalid", problem, campoerr.Dato{Field: "state", Allowed: markStates})
		return
	}
	fail(w, http.StatusUnprocessableEntity, "invalid", problem)
}

// maxSnooze es lo más lejos que se pospone un aviso.
const maxSnooze = 366 * 24 * time.Hour

// valid dice qué tiene de malo lo pedido, o «»; until es la hora de posponer, cero para despertar.
func (m notificationMark) valid(now time.Time) (until time.Time, problem string) {
	n := 0
	for _, set := range []bool{m.State != "", m.Saved != nil, m.Snooze != nil, m.Mute != nil} {
		if set {
			n++
		}
	}
	if n > 1 {
		return until, "state, saved, snooze y mute van por separado."
	}
	if m.Snooze == nil {
		if m.Saved == nil && m.Mute == nil && !slices.Contains(markStates, m.State) {
			return until, badMarkState
		}
		return until, ""
	}
	if *m.Snooze == "" {
		return until, ""
	}
	at, good := snoozeUntil(*m.Snooze, now)
	if !good {
		return until, "snooze es «1h», «manana», «semana», una fecha RFC 3339 de aquí a un año, o vacío para despertar."
	}
	return at, ""
}

// snoozeUntil entiende hasta cuándo se pospone algo: «1h», «manana», «semana» o una fecha RFC 3339 de aquí a un año.
func snoozeUntil(text string, now time.Time) (time.Time, bool) {
	if at, known := notify.SnoozeAt(text, now); known {
		return at, true
	}
	at, err := time.Parse(time.RFC3339, text)
	if err != nil || !at.After(now) || at.After(now.Add(maxSnooze)) {
		return time.Time{}, false
	}
	return at, true
}

// apply hace lo pedido sobre un aviso que ya se comprobó que es de quien llama. «vista» solo vale para un aviso numerado: el de
// una mención lo resuelve markMention.
func (a *API) applyMark(ctx context.Context, user uuid.UUID, k notify.Key, in notificationMark, until time.Time) error {
	switch {
	case in.Mute != nil && a.iss.Conv == nil:
		return conv.ErrNoThread
	case in.Mute != nil:
		return a.iss.Conv.MuteNotice(ctx, user, k, *in.Mute)
	case in.Saved != nil:
		return notify.Save(ctx, a.d.Q, user, k, *in.Saved)
	case in.Snooze != nil && until.IsZero():
		return notify.Wake(ctx, a.d.Q, user, k)
	case in.Snooze != nil:
		return notify.Snooze(ctx, a.d.Q, user, k, until)
	case in.State == "nueva":
		return notify.Unread(ctx, a.d.Q, user, k)
	case in.State == "hecha":
		return notify.Done(ctx, a.d.Q, user, k)
	case k.Mention != uuid.Nil: // vista: no quita lo guardado ni lo pospuesto
		return notify.DoneAll(ctx, a.d.Q, user, []notify.Key{k})
	}
	return a.d.Q.MarkNotificationSeen(ctx, store.MarkNotificationSeenParams{ID: k.ID, UserID: user})
}

func failNoThread(w http.ResponseWriter) {
	fail(w, http.StatusUnprocessableEntity, "no_thread", "Ese aviso no es de un issue, una propuesta o una discusión: no hay conversación que silenciar.")
}

// snoozedUntil es la hora a la que vuelve, si todavía está pospuesto.
func snoozedUntil(at pgtype.Timestamptz, done bool) *time.Time {
	if done || !at.Valid || !at.Time.After(time.Now()) {
		return nil
	}
	return &at.Time
}

func (a *API) markNotification(w http.ResponseWriter, r *http.Request, c caller) {
	ctx := r.Context()
	if !a.d.Authz.Can(ctx, c.actor, authz.UserNotifications, authz.UserRes(c.actor.ID)) {
		a.deny(w, r, c, authz.UserNotifications, "user", c.actor.Handle)
		return
	}
	var in notificationMark
	if !readJSON(w, r, &in) {
		return
	}
	until, problem := in.valid(time.Now())
	if problem != "" {
		failMark(w, problem)
		return
	}
	a.markOne(w, r, c, r.PathValue("id"), in, until)
}

// markOne marca un aviso o una mención de quien llama con un cambio ya comprobado y contesta cómo quedó. Lo comparten la ruta
// de uno y la de varios (notificaciones_lote.go).
func (a *API) markOne(w http.ResponseWriter, r *http.Request, c caller, raw string, in notificationMark, until time.Time) {
	ctx := r.Context()
	missing := func() { fail(w, http.StatusNotFound, "not_found", "No tienes ese aviso.") }
	id, err := strconv.ParseInt(raw, 10, 64)
	mention, errMention := uuid.Parse(raw)
	if err != nil && errMention != nil {
		missing()
		return
	}
	if errMention == nil {
		a.markMention(w, r, c, mention, in, until)
		return
	}
	n, err := a.d.Q.GetNotification(ctx, store.GetNotificationParams{ID: id, UserID: c.actor.ID})
	readers := notify.NewReader(a.d.Q)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && !readers.ShowsToToken(ctx, c.actor, n.Kind, n.ProjectID, n.Detail) {
		if readers.Unchecked() {
			failUnchecked(w)
			return
		}
		missing()
		return
	}
	if err == nil {
		err = a.applyMark(ctx, c.actor.ID, notify.Key{ID: id}, in, until)
	}
	if errors.Is(err, conv.ErrNoThread) {
		failNoThread(w)
		return
	}
	if err == nil { // «vista» sobre una ya hecha no la reabre y una hecha no se guarda: se contesta cómo quedó
		n, err = a.d.Q.GetNotification(ctx, store.GetNotificationParams{ID: id, UserID: c.actor.ID})
	}
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo marcar el aviso.")
		return
	}
	ok(w, notificationMarked{ID: strconv.FormatInt(n.ID, 10), State: n.State, Saved: n.SavedAt.Valid, SnoozedUntil: snoozedUntil(n.SnoozedUntil, n.State == "hecha"), Muted: in.Mute})
}
