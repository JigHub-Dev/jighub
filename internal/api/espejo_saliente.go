package api

import (
	"net/http"
	"time"

	"jighub/internal/accounts"
	"jighub/internal/authz"
	"jighub/internal/motivo"
	"jighub/internal/onboarding"
	"jighub/internal/store"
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
			Desc: "Nunca devuelve el token ni la llave. Se configura en la web (Ajustes del proyecto → Publicar → Avanzado → Envío a git)."},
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
	no, err := a.onb.PushMirrorForbidden(r.Context(), p.OrgID)
	if err != nil {
		a.failAccounts(w, err)
		return
	}
	out := pushMirrorJSON{Available: !no && a.onb.PushMirrorsHere(r.Context()) == nil}
	m, found, err := a.onb.PushMirrorOf(r.Context(), p.ID)
	if err != nil {
		a.failAccounts(w, err)
		return
	}
	if found {
		out.Configured, out.URL, out.Branch = true, m.Url, m.Branch
		out.Status = "active"
		if m.Status == onboarding.MirrorPaused {
			out.Status, out.Reason = "paused", m.PauseReason
		}
		out.LastChange, out.LastError = m.LastTx, motivo.Limpio(m.Error)
		if m.LastSentAt.Valid {
			out.LastSentAt = &m.LastSentAt.Time
		}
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
