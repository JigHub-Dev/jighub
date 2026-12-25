package api

// Ajustes de avisos de la cuenta del token: lo mismo que Ajustes → Avisos sin la dirección de correo, que es de la identidad de
// la persona y solo cambia en la web. Leer pide `user.read`; cambiar, `user.notification_settings` marcado y ser una persona.
// Los avisos de seguridad no salen aquí porque no se apagan.

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/notify"
	"jighub/internal/store"
)

const (
	notifySettingsPath = "/api/v1/user/notification-settings"
	maxMutedAgentName  = 80 // como el formulario
	maxMutePerRequest  = 50
)

type notifySettingsJSON struct {
	Immediate   bool            `json:"immediate"` // avisos de operación por correo enseguida
	Digest      string          `json:"digest"`    // nunca, hora o dia
	Emails      map[string]bool `json:"emails"`    // por tipo de aviso: si llega por correo
	MutedAgents []string        `json:"muted_agents"`
	QueueNew    bool            `json:"queue_new"` // avisar de trabajo nuevo en la cola de agentes
	// Affects es avisar de propuestas de otros proyectos que cambian algo que usa uno que mantiene.
	Affects bool `json:"affects_outside"`
}

type notifySettingsIn struct {
	Immediate    *bool           `json:"immediate,omitempty"`
	Digest       *string         `json:"digest,omitempty"`
	Emails       map[string]bool `json:"emails,omitempty"`
	MuteAgents   []string        `json:"mute_agents,omitempty"`
	UnmuteAgents []string        `json:"unmute_agents,omitempty"`
	QueueNew     *bool           `json:"queue_new,omitempty"`
	Affects      *bool           `json:"affects_outside,omitempty"`
}

// emailToggles son las claves de `emails`: lo dirigido a la persona y los tipos de operación, como en la pantalla.
func emailToggles() []string {
	out := slices.Clone(notify.PersonalCategories)
	for _, k := range notify.MailKinds {
		out = append(out, string(k))
	}
	return out
}

func (a *API) registerNotifySettings() {
	a.handle("GET "+notifySettingsPath, a.need(a.notifySettingsGet))
	a.handle("PATCH "+notifySettingsPath, a.need(a.notifySettingsPatch))
}

// notifyPrefs es lo guardado. Sin fila, el correo de actividad nace apagado, como lo enseña la web.
func (a *API) notifyPrefs(ctx context.Context, user uuid.UUID) (immediate bool, digest string, off []string, queueNew bool, err error) {
	pr, err := a.d.Q.GetPrefs(ctx, user)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, "nunca", nil, false, nil
	}
	if err != nil {
		return false, "", nil, false, err
	}
	return pr.EmailImmediate, pr.Digest, pr.EmailOffKinds, pr.QueueNew, nil
}

func (a *API) notifySettings(ctx context.Context, user uuid.UUID) (notifySettingsJSON, error) {
	immediate, digest, off, queueNew, err := a.notifyPrefs(ctx, user)
	if err != nil {
		return notifySettingsJSON{}, err
	}
	muted, err := a.d.Q.ListMutedAgents(ctx, user)
	if err != nil {
		return notifySettingsJSON{}, err
	}
	out := notifySettingsJSON{Immediate: immediate, Digest: digest, Emails: map[string]bool{}, MutedAgents: append([]string{}, muted...), QueueNew: queueNew, Affects: true}
	switch pr, err := a.d.Q.GetPrefs(ctx, user); {
	case err == nil:
		out.Affects = pr.AffectsOutside
	case !errors.Is(err, pgx.ErrNoRows):
		return notifySettingsJSON{}, err
	}
	for _, k := range emailToggles() {
		out.Emails[k] = !slices.Contains(off, k)
	}
	return out, nil
}

func (a *API) replyNotifySettings(w http.ResponseWriter, r *http.Request, user uuid.UUID) {
	out, err := a.notifySettings(r.Context(), user)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer los ajustes.")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	ok(w, out)
}

func (a *API) notifySettingsGet(w http.ResponseWriter, r *http.Request, c caller) {
	u, good := a.self(w, r, c, authz.UserRead)
	if !good {
		return
	}
	a.replyNotifySettings(w, r, u.ID)
}

func (a *API) notifySettingsPatch(w http.ResponseWriter, r *http.Request, c caller) {
	ctx := r.Context()
	if !c.actor.IsHuman() {
		fail(w, http.StatusForbidden, "forbidden", "Los ajustes de avisos los cambia una persona.")
		return
	}
	u, good := a.self(w, r, c, authz.UserNotifySettings)
	if !good {
		return
	}
	var in notifySettingsIn
	if !strictJSON(w, r, &in) {
		return
	}
	immediate, digest, off, _, err := a.notifyPrefs(ctx, u.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer los ajustes.")
		return
	}
	invalid := func(msg string) { fail(w, http.StatusUnprocessableEntity, "invalid", msg) }
	if in.Immediate != nil {
		immediate = *in.Immediate
	}
	if in.Digest != nil {
		every := []string{"nunca", "hora", "dia"}
		if digest = *in.Digest; !slices.Contains(every, digest) {
			failChoice(w, http.StatusUnprocessableEntity, "invalid", "digest", every)
			return
		}
	}
	known := emailToggles()
	off = slices.Clone(off)
	for k, on := range in.Emails {
		if !slices.Contains(known, k) {
			failChoice(w, http.StatusUnprocessableEntity, "invalid", "emails", known)
			return
		}
		off = slices.DeleteFunc(off, func(x string) bool { return x == k })
		if !on {
			off = append(off, k)
		}
	}
	if len(in.MuteAgents)+len(in.UnmuteAgents) > maxMutePerRequest {
		invalid("Son demasiados agentes en una sola petición.")
		return
	}
	for _, name := range in.MuteAgents {
		if n := strings.TrimSpace(name); n == "" || len(n) > maxMutedAgentName {
			invalid("Cada agente de `mute_agents` es un nombre de hasta 80 caracteres.")
			return
		}
	}
	err = a.allOrNothing(ctx, func(q store.Querier) error {
		if in.Immediate != nil || in.Digest != nil || len(in.Emails) > 0 || in.Affects != nil {
			if err := q.SaveNotifySettings(ctx, store.SaveNotifySettingsParams{UserID: u.ID, EmailImmediate: immediate, Digest: digest, EmailOffKinds: off}); err != nil {
				return err
			}
		}
		if in.QueueNew != nil {
			if err := q.SetQueueNewNotice(ctx, store.SetQueueNewNoticeParams{UserID: u.ID, Enabled: *in.QueueNew}); err != nil {
				return err
			}
		}
		if in.Affects != nil {
			if err := q.SetAffectedNotice(ctx, store.SetAffectedNoticeParams{UserID: u.ID, Enabled: *in.Affects}); err != nil {
				return err
			}
		}
		for _, name := range in.MuteAgents {
			if err := q.MuteAgent(ctx, store.MuteAgentParams{UserID: u.ID, Agent: strings.TrimSpace(name)}); err != nil {
				return err
			}
		}
		for _, name := range in.UnmuteAgents {
			if err := q.UnmuteAgent(ctx, store.UnmuteAgentParams{UserID: u.ID, Agent: strings.TrimSpace(name)}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo guardar.")
		return
	}
	a.replyNotifySettings(w, r, u.ID)
}

func init() {
	crossOrg["GET "+notifySettingsPath] = "ajustes de avisos de la cuenta, sin organización"
	crossOrg["PATCH "+notifySettingsPath] = "ajustes de avisos de la cuenta, sin organización"
	docs["GET "+notifySettingsPath] = opDoc{Tag: tCuenta, Summary: "Tus ajustes de avisos", Perm: authz.UserRead, Resp: notifySettingsJSON{},
		Desc: "Los de la cuenta del token. No incluye la dirección de correo. Los avisos de seguridad no se apagan y no salen aquí."}
	docs["PATCH "+notifySettingsPath] = opDoc{Tag: tCuenta, Summary: "Cambiar tus ajustes de avisos", Perm: authz.UserNotifySettings, Body: notifySettingsIn{}, Resp: notifySettingsJSON{},
		Desc: "Solo una persona, con `user.notification_settings`. Lo que no mandes se queda. La dirección de correo solo se cambia en la web."}
}
