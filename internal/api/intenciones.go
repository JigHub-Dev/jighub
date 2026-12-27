package api

// POST y DELETE …/path-intents: «voy a tocar X», con caducidad corta (internal/autoria, docs/diseno/QUIEN-ESTA-EN-UNA-RUTA.md).
// Avisa quien puede entrar cambios; lo leen los miembros en …/path-authors. No bloquea nada.

import (
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"jighub/internal/authz"
	"jighub/internal/autoria"
	"jighub/internal/claves"
	"jighub/internal/conv"
	"jighub/internal/issues"
	"jighub/internal/store"
)

const (
	maxIntentPath = 400 // bytes
	maxIntentNote = 200 // caracteres
)

type pathIntentIn struct {
	Path    string `json:"path"`
	Agent   string `json:"agent,omitempty"`
	Minutes int    `json:"minutes,omitempty"`
	Note    string `json:"note,omitempty"`
}

type pathIntentJSON struct {
	Agent string `json:"agent"`
	// Account: la cuenta que avisó, si no es la del nombre del agente.
	Account   string    `json:"account,omitempty"`
	Path      string    `json:"path"`
	Note      string    `json:"note,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	ExpiresAt time.Time `json:"expires_at"`
}

type pathIntentOut struct {
	Intent pathIntentJSON   `json:"intent"`
	Others []pathIntentJSON `json:"others"`
	// Notes: lo que dejaron para quien trabaje en esa ruta (solo miembros).
	Notes     []swarmNoteJSON `json:"notes,omitempty"`
	MoreNotes int             `json:"more_notes,omitempty"`
	// Incomplete: lo que no se pudo leer; que others o notes vengan vacíos no dice que no haya.
	Incomplete []string `json:"incomplete,omitempty"`
}

func intentView(i autoria.Intent) pathIntentJSON {
	j := pathIntentJSON{Agent: i.Agent, Path: i.Path, Note: claves.Redact(i.Note), CreatedAt: i.CreatedAt.UTC(), ExpiresAt: i.ExpiresAt.UTC()}
	if !strings.EqualFold(i.Account, i.Agent) {
		j.Account = i.Account
	}
	return j
}

// intentPath admite un archivo o una carpeta del proyecto: sin comodines ni caracteres que no se vean.
func intentPath(raw string) (string, bool) {
	rel, valid := cleanPath(strings.TrimSpace(raw))
	hidden := func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }
	return rel, valid && rel != "" && len(rel) <= maxIntentPath && !strings.Contains(rel, "*") && !strings.ContainsFunc(rel, hidden)
}

// intentTarget es el proyecto donde avisar: hace falta poder entrar cambios.
func (a *API) intentTarget(w http.ResponseWriter, r *http.Request, c caller) (conv.Project, store.Project, bool) {
	_, p, cp, good := a.projectFor(w, r, c)
	if !good {
		return cp, p, false
	}
	if !a.can(r.Context(), c, authz.ProjectLand, p) {
		a.deny(w, r, c, authz.ProjectLand, "project", p.ID.String())
		return cp, p, false
	}
	if a.t.SearchDB == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "Esta función no está disponible.")
		return cp, p, false
	}
	return cp, p, true
}

// intentAgent es con qué nombre avisa quien llama. Vale la regla de la cola de agentes; sin nombre, el de la cuenta.
func (a *API) intentAgent(w http.ResponseWriter, r *http.Request, c caller, asked string) (string, bool) {
	asked = strings.TrimPrefix(strings.TrimSpace(asked), "@")
	if asked == "" || strings.EqualFold(asked, c.actor.Handle) {
		return c.actor.Handle, true
	}
	if a.iss.Issues == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "Esta función no está disponible.")
		return "", false
	}
	t, err := a.iss.Issues.QueueTaker(r.Context(), c.convActor(), c.payer, asked)
	switch {
	case errors.Is(err, issues.ErrQueueAgent):
		fail(w, http.StatusUnprocessableEntity, "invalid", err.Error())
		return "", false
	case err != nil:
		slog.ErrorContext(r.Context(), "api: nombre del agente de un aviso", "error", err)
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo comprobar el nombre del agente.")
		return "", false
	}
	return t.Agent, true
}

func (a *API) declareIntent(w http.ResponseWriter, r *http.Request, c caller) {
	cp, p, good := a.intentTarget(w, r, c)
	if !good {
		return
	}
	var in pathIntentIn
	if !readJSON(w, r, &in) {
		return
	}
	rel, valid := intentPath(in.Path)
	if !valid {
		fail(w, http.StatusUnprocessableEntity, "invalid", "path es un archivo o una carpeta del proyecto, sin comodines y de 400 bytes como mucho.")
		return
	}
	ttl := autoria.IntentDefault
	if in.Minutes != 0 {
		if in.Minutes < int(autoria.IntentMin/time.Minute) || in.Minutes > int(autoria.IntentMax/time.Minute) {
			fail(w, http.StatusUnprocessableEntity, "invalid", "minutes va de 5 a 240.")
			return
		}
		ttl = time.Duration(in.Minutes) * time.Minute
	}
	note, _ := issues.VisibleLine(in.Note)
	note = claves.Redact(note)
	if utf8.RuneCountInString(note) > maxIntentNote {
		fail(w, http.StatusUnprocessableEntity, "invalid", "note es una línea de 200 caracteres como mucho.")
		return
	}
	agent, good := a.intentAgent(w, r, c, in.Agent)
	if !good {
		return
	}
	now := time.Now()
	got, err := autoria.DeclareIntent(r.Context(), a.t.SearchDB, p.ID, c.actor.ID, autoria.Intent{Agent: agent, Account: c.actor.Handle, Path: rel, Note: note}, ttl, now)
	if errors.Is(err, autoria.ErrIntentLimit) {
		failCapped(w, http.StatusTooManyRequests, "intent_limit", err)
		return
	}
	if err != nil {
		slog.ErrorContext(r.Context(), "api: aviso de intención", "proyecto", p.Slug, "error", err)
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo guardar el aviso.")
		return
	}
	out := pathIntentOut{Intent: intentView(got), Others: []pathIntentJSON{}}
	// El aviso ya está puesto: si no se pueden leer los demás, se entrega sin ellos y se dice.
	all, err := autoria.IntentsOn(r.Context(), a.t.SearchDB, p.ID, now, rel)
	falta(r.Context(), &out.Incomplete, "los avisos de otros", err)
	for _, i := range all {
		if !strings.EqualFold(i.Agent, agent) || !strings.EqualFold(i.Account, c.actor.Handle) {
			out.Others = append(out.Others, intentView(i))
		}
	}
	if a.member(r.Context(), c, p) && a.can(r.Context(), c, authz.ProjectRead, p) {
		out.Notes, out.MoreNotes, err = a.pathNotes(r.Context(), cp, rel)
		falta(r.Context(), &out.Incomplete, "las notas de la ruta", err)
	}
	ok(w, out)
}

func (a *API) withdrawIntent(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, good := a.intentTarget(w, r, c)
	if !good {
		return
	}
	rel, valid := intentPath(r.URL.Query().Get("path"))
	if !valid {
		fail(w, http.StatusBadRequest, "invalid_request", "Falta path: la ruta del aviso.")
		return
	}
	agent, good := a.intentAgent(w, r, c, r.URL.Query().Get("agent"))
	if !good {
		return
	}
	if err := autoria.WithdrawIntent(r.Context(), a.t.SearchDB, p.ID, c.actor.ID, agent, rel); err != nil {
		slog.ErrorContext(r.Context(), "api: retirar un aviso", "proyecto", p.Slug, "error", err)
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo retirar el aviso.")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
