package api

// GET …/rules/history: quién cambió las reglas de un proyecto, qué frenaron y quién se las saltó (internal/accounts).

import (
	"fmt"
	"net/http"
	"time"

	"jighub/internal/authz"
)

type ruleEventJSON struct {
	At     time.Time `json:"at"`
	Action string    `json:"action"` // la acción de la auditoría, como `project.freeze.created`
	Result string    `json:"result"` // ok | denied
	Actor  string    `json:"actor,omitempty"`
	// FromOrg: lo puso la organización para todos sus proyectos.
	FromOrg bool           `json:"from_org,omitempty"`
	Detail  map[string]any `json:"detail,omitempty"`
	id      int64
}

func init() {
	docs["GET "+projectGroup+"/rules/history"] = opDoc{Tag: tTronco, Summary: "Historial de las reglas del proyecto", Perm: authz.ProjectSettings, Resp: Page[ruleEventJSON]{}, Query: paged(),
		Desc: "Cambios de las reglas (congelaciones, revisión, vistos buenos, marcadores protegidos y lo que pone la organización), lo que frenaron y quién se las saltó, el más reciente primero (hasta 500). Sale de la auditoría. Las zonas protegidas están en `jig.toml`: su historial es el del archivo."}
}

func (a *API) ruleHistory(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	if !a.can(r.Context(), c, authz.ProjectSettings, p) {
		a.deny(w, r, c, authz.ProjectSettings, "project", p.ID.String())
		return
	}
	if !a.accountsReady(w) {
		return
	}
	events, err := a.d.Accounts.RuleHistory(r.Context(), org, p)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer el historial.")
		return
	}
	out := []ruleEventJSON{}
	for _, e := range events {
		out = append(out, ruleEventJSON{At: e.At.UTC(), Action: e.Action, Result: e.Result, Actor: e.Actor, FromOrg: e.FromOrg, Detail: e.Detail, id: e.ID})
	}
	// La lista viene de la más reciente a la más antigua; la clave ordena igual.
	key := func(v ruleEventJSON) string { return fmt.Sprintf("%020d|%020d", v.At.UnixNano(), v.id) }
	if pg, good := paginate(w, r, out, key, descKey); good {
		ok(w, pg)
	}
}
