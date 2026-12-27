package api

import (
	"net/http"
	"time"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/idioma"
	"jighub/internal/onboarding"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// Espejo saliente (docs/diseno/ESPEJO-SALIENTE.md): la API lo lee, pide un envío y lo apaga. Encenderlo y reanudar uno parado es de la
// web, donde la persona confirma su identidad.

type pushMirrorJSON struct {
	Configured bool       `json:"configured"`
	Available  bool       `json:"available"` // si en esta instalación y en esta organización se puede enviar
	URL        string     `json:"url,omitempty"`
	Branch     string     `json:"branch,omitempty"`
	Status     string     `json:"status,omitempty"`      // active | paused
	Reason     string     `json:"reason,omitempty"`      // por qué está parado
	LastChange int64      `json:"last_change,omitempty"` // el último @N enviado
	LastSentAt *time.Time `json:"last_sent_at,omitempty"`
	LastError  string     `json:"last_error,omitempty"`
	// Lo demás que dice la pantalla, con sus mismas condiciones.
	UnavailableReason string               `json:"unavailable_reason,omitempty"`
	Sending           bool                 `json:"sending,omitempty"`
	Notice            string               `json:"notice,omitempty"`        // qué hacer con uno parado que no dejó un error
	NextRetryAt       *time.Time           `json:"next_retry_at,omitempty"` // cuándo se vuelve a probar solo
	LastCommit        string               `json:"last_commit,omitempty"`   // si el destino divergió: a qué confirmación devolver la rama
	SkippedTags       []pushSkippedTagJSON `json:"skipped_tags,omitempty"`
	SkippedTagsMore   int                  `json:"skipped_tags_more,omitempty"`
}

// pushSkippedTagJSON es una versión publicada sin su etiqueta en el destino.
type pushSkippedTagJSON struct {
	Tag     string `json:"tag"`
	Why     string `json:"why"`     // ya_existe | rechazada | otro_tronco | sin_confirmacion | nombre_git | nombre_clave | rama_cambiada
	Message string `json:"message"` // el porqué, escrito
}

const pushMirrorPath = "/push-mirror"

func (a *API) registerPushMirror() {
	a.handle("GET "+projectGroup+pushMirrorPath, a.need(a.pushMirrorGet))
	a.handle("POST "+projectGroup+pushMirrorPath+"/retry", a.need(a.pushMirrorRetry))
	a.handle("DELETE "+projectGroup+pushMirrorPath, a.need(a.pushMirrorDelete))
}

func init() {
	for k, v := range map[string]opDoc{
		"GET " + projectGroup + pushMirrorPath: {Tag: tProys, Summary: "Estado del envío del proyecto a un repositorio git externo", Perm: authz.ProjectSettings, Resp: pushMirrorJSON{},
			Desc: "Último envío, fallo, próximo reintento y las etiquetas de versión sin poner con su porqué, como la pantalla. Los textos, en el idioma de quien llama. Nunca devuelve el token ni la llave. Se configura en la web (Ajustes del proyecto → Publicar → Avanzado → Envío a git)."},
		"POST " + projectGroup + pushMirrorPath + "/retry": {Tag: tProys, Summary: "Enviar ya al repositorio externo", Perm: authz.ProjectSettings, NoContent: true,
			Desc: "Solo si el envío está activo. Uno parado se reanuda en la web, confirmando la identidad."},
		"DELETE " + projectGroup + pushMirrorPath: {Tag: tProys, Summary: "Apagar el envío y borrar su credencial", Perm: authz.ProjectSettings, NoContent: true,
			Desc: "Lo ya enviado sigue en el destino."},
	} {
		docs[k] = v
	}
}

// pushMirrorFor resuelve el proyecto, exige project.settings y que el servicio esté conectado. Si no, ya respondió.
func (a *API) pushMirrorFor(w http.ResponseWriter, r *http.Request, c caller) (p store.Project, good bool) {
	_, p, _, good = a.projectFor(w, r, c)
	if !good {
		return p, false
	}
	if !a.can(r.Context(), c, authz.ProjectSettings, p) {
		a.deny(w, r, c, authz.ProjectSettings, "project", p.ID.String())
		return p, false
	}
	if a.onb == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "El envío a repositorios externos no está disponible en esta instalación.")
		return p, false
	}
	return p, true
}

func (a *API) pushMirrorGet(w http.ResponseWriter, r *http.Request, c caller) {
	p, good := a.pushMirrorFor(w, r, c)
	if !good {
		return
	}
	// Los motivos, en el idioma de quien llama, como los errores.
	ctx := idioma.Con(r.Context(), string(a.LanguageOf(r.Context(), c.actor.ID, r.Header.Get("Accept-Language"))))
	blocked, err := a.onb.PushBlocked(ctx, p.OrgID)
	if err != nil {
		a.failAccounts(w, err)
		return
	}
	out := pushMirrorJSON{Available: blocked == "", UnavailableReason: blocked}
	m, found, err := a.onb.PushMirrorOf(ctx, p.ID)
	if err != nil {
		a.failAccounts(w, err)
		return
	}
	if !found {
		ok(w, out)
		return
	}
	out.Configured, out.URL, out.Branch = true, m.Url, m.Branch
	out.Status = "active"
	if m.Status == onboarding.MirrorPaused {
		out.Status, out.Reason = "paused", m.PauseReason
		switch {
		case m.PauseReason == onboarding.PauseKey:
			out.Notice = textos.EntregaBFaltaUnPaso.T(ctx)
		case m.Error == "":
			out.Notice = textos.EntregaBEnvioRevisa.T(ctx)
		}
		if m.PauseReason == onboarding.PushDiverged {
			out.LastCommit = m.LastHead
		}
	}
	out.Sending = onboarding.PushRunning(m)
	out.LastChange, out.LastError = m.LastTx, onboarding.PushError(ctx, m)
	if m.LastSentAt.Valid {
		out.LastSentAt = &m.LastSentAt.Time
	}
	if at := onboarding.PushRetryAt(m, blocked); !at.IsZero() {
		out.NextRetryAt = &at
	}
	skipped := onboarding.SkippedTags(m)
	for i, t := range skipped {
		if i == onboarding.ShownSkippedTags {
			out.SkippedTagsMore = len(skipped) - i
			break
		}
		out.SkippedTags = append(out.SkippedTags, pushSkippedTagJSON{Tag: t.Tag, Why: t.Why, Message: t.Reason(ctx)})
	}
	ok(w, out)
}

func (a *API) pushMirrorRetry(w http.ResponseWriter, r *http.Request, c caller) {
	p, good := a.pushMirrorFor(w, r, c)
	if !good {
		return
	}
	if err := a.onb.PushNowMirror(r.Context(), accounts.Caller{Actor: c.actor, IP: c.ip}, p); err != nil {
		a.failTemplate(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) pushMirrorDelete(w http.ResponseWriter, r *http.Request, c caller) {
	p, good := a.pushMirrorFor(w, r, c)
	if !good {
		return
	}
	if err := a.onb.DisablePushMirror(r.Context(), accounts.Caller{Actor: c.actor, IP: c.ip}, p); err != nil {
		a.failTemplate(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
