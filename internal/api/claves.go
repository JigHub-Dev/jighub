package api

import (
	"errors"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/google/uuid"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/claves"
	"jighub/internal/store"
)

// API de claves filtradas: /api/v1/projects/{org}/{project}/secrets. Leer pide `project.land` (no basta con que el proyecto sea
// público). Encender y apagar la revisión (`detect`) pide `project.settings`, sea persona o agente. Marcar un hallazgo y cambiar
// la retención (`hold`) piden además ser una persona: un agente no descarta lo que otro agente filtró. Ninguna respuesta lleva
// el valor de una clave.

type secretJSON struct {
	ID       string     `json:"id"`
	Type     string     `json:"type"` // identificador de la regla
	Label    string     `json:"label"`
	Path     string     `json:"path"`
	Line     int        `json:"line"`
	Tx       uint64     `json:"tx,omitempty"`    // sin él: el proyecto retuvo el cambio y no entró
	Trunk    string     `json:"trunk,omitempty"` // el tronco de ese tx; sin él, `principal`
	Hint     string     `json:"hint,omitempty"`
	Agent    string     `json:"agent,omitempty"`
	Human    string     `json:"human,omitempty"`
	State    string     `json:"state"` // open | false_positive | rotated
	Held     bool       `json:"held"`
	Advice   string     `json:"advice"`
	MarkedBy string     `json:"marked_by,omitempty"`
	MarkedAt *time.Time `json:"marked_at,omitempty"`
	FoundAt  time.Time  `json:"found_at"`
	URL      string     `json:"url"`
}

type secretListJSON struct {
	Data       []secretJSON `json:"data"`
	NextCursor *string      `json:"next_cursor"`
	// Truncated: hay más de las que se pueden listar; `state`, `path` o `tx` acotan la lista.
	Truncated bool `json:"truncated,omitempty"`
}

type secretStateIn struct {
	State string `json:"state"` // open | false_positive | rotated
}

type secretSettingsIn struct {
	Detect *bool `json:"detect,omitempty"` // sin mandarlo, se queda como está
	Hold   *bool `json:"hold,omitempty"`
}

type secretSettingsJSON struct {
	Detect bool `json:"detect"`
	Hold   bool `json:"hold"`
}

// SetSecrets registra las rutas de claves filtradas. s puede ser nil al solo documentar.
func (a *API) SetSecrets(s *claves.Service) {
	a.leaks = s
	b := "/api/v1/projects/{org}/{project}/secrets"
	a.handle("GET "+b, a.need(a.secretList))
	a.handle("GET "+b+"/settings", a.need(a.secretSettingsGet))
	a.handle("PUT "+b+"/settings", a.need(a.secretSettingsPut))
	a.handle("PUT "+b+"/{id}/state", a.need(a.secretMark))
}

// secretProject resuelve el proyecto y exige `act`.
func (a *API) secretProject(w http.ResponseWriter, r *http.Request, c caller, act authz.Action) (store.Organization, store.Project, bool) {
	org, p, _, good := a.projectFor(w, r, c)
	if !good {
		return org, p, false
	}
	if !a.can(r.Context(), c, act, p) {
		a.deny(w, r, c, act, "project", p.ID.String())
		return org, p, false
	}
	w.Header().Set("Cache-Control", "no-store") // dice dónde hay claves
	return org, p, true
}

// secretWriter es secretProject para marcar: además de poder ajustar el proyecto, ha de ser una persona.
func (a *API) secretWriter(w http.ResponseWriter, r *http.Request, c caller) (store.Organization, store.Project, bool) {
	org, p, good := a.secretProject(w, r, c, authz.ProjectSettings)
	if good && c.actor.Kind == "agent" {
		fail(w, http.StatusForbidden, "forbidden", "Marcar claves lo hace una persona, no un agente.")
		return org, p, false
	}
	return org, p, good
}

func secretView(base string, f store.LeakedSecret, markedBy string) secretJSON {
	j := secretJSON{ID: f.ID.String(), Type: f.Rule, Label: claves.Label(f.Rule), Path: f.Path, Line: int(f.Line), Tx: uint64(max(f.Tx, 0)),
		Trunk: f.Trunk, Hint: f.Hint, Agent: f.Agent, Human: f.Human, State: f.State, Held: f.Tx == 0, Advice: claves.Advice(f.Rule), MarkedBy: markedBy,
		FoundAt: f.FoundAt.Time, URL: base + "/claves#c-" + f.ID.String()}
	if f.StateAt.Valid {
		t := f.StateAt.Time
		j.MarkedAt = &t
	}
	return j
}

// secretStateKeys son los estados de un hallazgo.
var secretStateKeys = []string{claves.StateOpen, claves.StateFalse, claves.StateRotated}

func (a *API) secretList(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, good := a.secretProject(w, r, c, authz.ProjectLand)
	if !good {
		return
	}
	state := r.URL.Query().Get("state")
	if state != "" && !slices.Contains(secretStateKeys, state) {
		failChoice(w, http.StatusUnprocessableEntity, "invalid", "state", secretStateKeys)
		return
	}
	path := r.URL.Query().Get("path")
	tx, good := txQuery(w, r)
	if !good {
		return
	}
	rows, err := a.d.Q.ListLeakedSecrets(r.Context(), store.ListLeakedSecretsParams{ProjectID: p.ID, State: state, Path: path, Tx: int64(tx), MaxRows: claves.MaxList + 1}) // una de más dice si se recorta
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer los hallazgos.")
		return
	}
	base := a.d.BaseURL + "/" + org.Slug + "/" + p.Slug
	truncated := len(rows) > claves.MaxList
	rows = rows[:min(len(rows), claves.MaxList)]
	out := make([]secretJSON, 0, len(rows))
	for _, f := range rows {
		out = append(out, secretView(base, store.LeakedSecret{ID: f.ID, Rule: f.Rule, Path: f.Path, Line: f.Line, Tx: f.Tx, Trunk: f.Trunk, Agent: f.Agent,
			Human: f.Human, Hint: f.Hint, State: f.State, StateAt: f.StateAt, FoundAt: f.FoundAt}, f.StateByHandle))
	}
	if pg, good := paginate(w, r, out, func(s secretJSON) string { return s.ID }, seqKey); good {
		ok(w, secretListJSON{Data: pg.Data, NextCursor: pg.NextCursor, Truncated: truncated})
	}
}

func (a *API) secretMark(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, good := a.secretWriter(w, r, c)
	if !good {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		fail(w, http.StatusNotFound, "not_found", "No existe ese hallazgo.")
		return
	}
	var in secretStateIn
	if !decodeBody(w, r, &in) {
		return
	}
	f, err := a.leaks.Mark(r.Context(), p, id, in.State, c.actor.ID)
	switch {
	case errors.Is(err, claves.ErrOwn):
		fail(w, http.StatusForbidden, "forbidden", "Esta clave la escribiste tú: la marca otra persona que mantenga el proyecto.")
		return
	case errors.Is(err, claves.ErrNotFound):
		fail(w, http.StatusNotFound, "not_found", "No existe ese hallazgo.")
		return
	case errors.Is(err, claves.ErrState):
		failChoice(w, http.StatusUnprocessableEntity, "invalid", "state", secretStateKeys)
		return
	case err != nil:
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo marcar el hallazgo.")
		return
	}
	a.au.Log(r.Context(), audit.Event{OrgID: &org.ID, Action: audit.SecretMarked, ResourceKind: "project", ResourceID: p.ID.String(), IP: c.ip,
		Detail: map[string]any{"proyecto": p.Slug, "estado": f.State, "tipo": f.Rule, "archivo": f.Path, "origen": "api"}}.By(c.actor))
	ok(w, secretView(a.d.BaseURL+"/"+org.Slug+"/"+p.Slug, f, c.actor.Handle))
}

func (a *API) secretSettingsGet(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, good := a.secretProject(w, r, c, authz.ProjectLand)
	if !good {
		return
	}
	detect, hold, err := a.leaks.Settings(r.Context(), p.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer los ajustes.")
		return
	}
	ok(w, secretSettingsJSON{Detect: detect, Hold: hold})
}

func (a *API) secretSettingsPut(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, good := a.secretProject(w, r, c, authz.ProjectSettings)
	if !good {
		return
	}
	var in secretSettingsIn
	if !decodeBody(w, r, &in) {
		return
	}
	agent := c.actor.Kind == "agent"
	if agent && in.Hold != nil {
		fail(w, http.StatusForbidden, "forbidden", "Retener lo que trae claves (`hold`) lo cambia una persona, no un agente. Encender y apagar la revisión (`detect`) sí lo hace un agente.")
		return
	}
	detect, hold, err := a.leaks.Settings(r.Context(), p.ID)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer los ajustes.")
		return
	}
	if agent && hold && in.Detect != nil && !*in.Detect {
		fail(w, http.StatusForbidden, "forbidden", "El proyecto retiene lo que trae claves y para eso las busca: la retención la apaga una persona.")
		return
	}
	if in.Detect != nil {
		detect = *in.Detect
	}
	if in.Hold != nil {
		hold = *in.Hold
	}
	detect = detect || hold // retener necesita buscar
	if err := a.leaks.SetSettings(r.Context(), p.ID, detect, hold); err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron guardar los ajustes.")
		return
	}
	a.au.Log(r.Context(), audit.Event{OrgID: &org.ID, Action: audit.SecretSettings, ResourceKind: "project", ResourceID: p.ID.String(), IP: c.ip,
		Detail: map[string]any{"proyecto": p.Slug, "buscar": strconv.FormatBool(detect), "retener": strconv.FormatBool(hold), "origen": "api"}}.By(c.actor))
	ok(w, secretSettingsJSON{Detect: detect, Hold: hold})
}
