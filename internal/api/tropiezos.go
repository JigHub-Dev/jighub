package api

// Tropiezos del enjambre: los errores que jig devolvió a los agentes, agrupados por jig (`cuts`). Lo mismo que la pantalla
// Tropiezos: enseñan rutas y mensajes, así que son de los miembros; marcar uno como resuelto pide project.settings en este
// proyecto y en todos los demás donde se da.

import (
	"context"
	"net/http"
	"strings"
	"time"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/jigd"
)

type cutExampleJSON struct {
	Agent   string    `json:"agent,omitempty"`
	Message string    `json:"message"`
	At      time.Time `json:"at"`
}

type cutResolvedJSON struct {
	Change uint64    `json:"change"`
	Agent  string    `json:"agent,omitempty"`
	Note   string    `json:"note,omitempty"`
	At     time.Time `json:"at"`
}

type cutJSON struct {
	ID         string           `json:"id"`
	Op         string           `json:"op"`
	Code       string           `json:"code"`
	Message    string           `json:"message"`
	State      string           `json:"state"` // open | resolved | reopened
	Here       int              `json:"here"`  // veces en este proyecto
	Total      int              `json:"total"` // y en todos
	LastAt     time.Time        `json:"last_at"`
	Resolved   *cutResolvedJSON `json:"resolved,omitempty"`
	Agents     []string         `json:"agents"`
	Examples   []cutExampleJSON `json:"examples"`
	CanResolve bool             `json:"can_resolve"`
}

type cutsJSON struct {
	Available bool      `json:"available"` // false: jig no los entrega en esta instalación
	Total     int       `json:"total"`     // grupos que tiene jig; la lista trae 50 como mucho
	Cuts      []cutJSON `json:"cuts"`
}

type cutResolveIn struct {
	Change uint64 `json:"change"`
	Note   string `json:"note,omitempty"`
}

type cutResolveOut struct {
	ID     string `json:"id"`
	Change uint64 `json:"change"`
}

const (
	cutListRoute    = "GET /api/v1/projects/{org}/{project}/cuts"
	cutResolveRoute = "POST /api/v1/projects/{org}/{project}/cuts/{id}/resolve"
)

func init() {
	docs[cutListRoute] = opDoc{Tag: tVivo, Summary: "Tropiezos del enjambre", Perm: authz.ProjectRead, Resp: cutsJSON{},
		Query: []Param{{Name: "state", In: "query", Type: "string", Enum: []string{"open", "resolved", "all"}, Desc: "`all` por defecto."}},
		Desc:  "Los errores que jig devolvió a los agentes, agrupados, el más repetido primero. Solo para miembros del proyecto."}
	docs[cutResolveRoute] = opDoc{Tag: tVivo, Summary: "Marcar un tropiezo como resuelto", Perm: authz.ProjectSettings, Body: cutResolveIn{}, Resp: cutResolveOut{},
		Desc: "`change` es el cambio del tronco que lo arregló; `note`, hasta 500 caracteres. Pide `project.settings` aquí y en todos los demás " +
			"proyectos donde se da. Por red, jig solo deja marcar el que se da entero en este. Queda en la auditoría con quien lo marcó."}
}

func (a *API) registerCuts() {
	a.handle(cutListRoute, a.need(a.cutList))
	a.handle(cutResolveRoute, a.need(a.cutResolve))
}

func (a *API) cutList(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	ctx := r.Context()
	if !a.member(ctx, c, p) {
		fail(w, http.StatusForbidden, "forbidden", "Los tropiezos enseñan rutas y mensajes de error: los ve quien es miembro del proyecto.")
		return
	}
	state := r.URL.Query().Get("state")
	switch state {
	case "":
		state = "all"
	case "open", "resolved", "all":
	default:
		failChoice(w, http.StatusBadRequest, "invalid_request", "state", []string{"open", "resolved", "all"})
		return
	}
	cuts, total, err := a.t.JD.Cuts(ctx, p.JigdProject, state, "")
	if jigd.CutsRefused(err) {
		ok(w, cutsJSON{Cuts: []cutJSON{}})
		return
	}
	if err != nil {
		a.failJD(w, err)
		return
	}
	out := cutsJSON{Available: true, Total: total, Cuts: make([]cutJSON, 0, len(cuts))}
	maintains := a.d.Authz.Maintains(c.actor)
	for _, x := range cuts {
		out.Cuts = append(out.Cuts, a.cutView(ctx, p.JigdProject, x, maintains))
	}
	ok(w, out)
}

// cutView enseña un tropiezo desde un proyecto: los ejemplos de otros no salen, y la cuenta por agente de jig, que suma todos,
// solo vale si no se dio en otro.
func (a *API) cutView(ctx context.Context, project string, x jigd.Cut, maintains func(context.Context, map[string]int) bool) cutJSON {
	out := cutJSON{ID: x.ID, Op: x.Op, Code: x.Code, Message: x.Message, State: "open", Here: x.Projects[project], Total: x.Count,
		LastAt: time.UnixMilli(x.LastMs).UTC(), Agents: []string{}, Examples: []cutExampleJSON{}}
	str := func(s *string) string {
		if s == nil {
			return ""
		}
		return *s
	}
	switch x.State {
	case "resuelto":
		out.State = "resolved"
		if v := x.Resolved; v != nil {
			out.Resolved = &cutResolvedJSON{Change: v.Tx, Agent: str(v.Agent), Note: str(v.Note), At: time.UnixMilli(v.Ms).UTC()}
		}
	case "reabierto":
		out.State = "reopened"
	}
	if out.State != "resolved" {
		out.CanResolve = maintains(ctx, x.Projects) && (!a.t.JD.ByNetwork() || x.OnlyIn(project))
	}
	seen := map[string]bool{}
	add := func(agent string) {
		if agent != "" && agent != "?" && !seen[agent] {
			seen[agent] = true
			out.Agents = append(out.Agents, agent)
		}
	}
	if out.Here == out.Total {
		for _, v := range x.Agents {
			add(v.Agent)
		}
	}
	for _, e := range x.Examples {
		if str(e.Project) != project {
			continue
		}
		add(str(e.Agent))
		out.Examples = append(out.Examples, cutExampleJSON{Agent: str(e.Agent), Message: e.Message, At: time.UnixMilli(e.Ms).UTC()})
	}
	return out
}

func (a *API) cutResolve(w http.ResponseWriter, r *http.Request, c caller) {
	org, p, _, good := a.projectFor(w, r, c)
	if !good {
		return
	}
	ctx := r.Context()
	id := r.PathValue("id")
	if !a.member(ctx, c, p) || !a.can(ctx, c, authz.ProjectSettings, p) {
		a.deny(w, r, c, authz.ProjectSettings, "tropiezo", p.Slug+"/"+id)
		return
	}
	var in cutResolveIn
	if !readStrict(w, r, &in) {
		return
	}
	note := strings.TrimSpace(in.Note)
	const badChange = "change es el número del cambio que lo arregló, entre 1 y la punta del tronco."
	if in.Change == 0 {
		fail(w, http.StatusUnprocessableEntity, "invalid", badChange)
		return
	}
	if len([]rune(note)) > 500 {
		fail(w, http.StatusUnprocessableEntity, "invalid", "note admite hasta 500 caracteres.")
		return
	}
	const refused = "No se pudo marcar: ese dato no está disponible ahora en esta instalación."
	// El tropiezo tiene que ser de este proyecto: el registro de jig es común a todos.
	cuts, _, err := a.t.JD.Cuts(ctx, p.JigdProject, "all", id)
	if jigd.CutsRefused(err) {
		fail(w, http.StatusConflict, "conflict", refused)
		return
	}
	if err != nil {
		a.failJD(w, err)
		return
	}
	if len(cuts) != 1 || cuts[0].Projects[p.JigdProject] == 0 {
		fail(w, http.StatusNotFound, "not_found", "No existe ese tropiezo. Puede que jig ya lo haya descartado por antiguo.")
		return
	}
	if !a.d.Authz.MaintainsAll(ctx, c.actor, cuts[0].Projects) {
		a.deny(w, r, c, authz.ProjectSettings, "tropiezo", p.Slug+"/"+id)
		return
	}
	if a.t.JD.ByNetwork() && !cuts[0].OnlyIn(p.JigdProject) {
		fail(w, http.StatusForbidden, "forbidden", "Se da también fuera de este proyecto: lo marca como resuelto quien administra el servidor de jig.")
		return
	}
	if a.t.JD.PastTip(ctx, p.JigdProject, in.Change) {
		fail(w, http.StatusUnprocessableEntity, "invalid", badChange)
		return
	}
	ctx = jigd.WithIdentity(ctx, jigd.Identity{Handle: c.actor.Handle})
	ctx, cancel := jigd.Uncut(ctx) // jig puede dar el corte por resuelto aunque se corte la petición, y tiene que constar
	defer cancel()
	err = a.t.JD.ResolveCut(ctx, p.JigdProject, cuts[0].ID, in.Change, note, c.actor.Handle, false)
	result := audit.OK
	if err != nil {
		result = audit.Failed
	}
	a.au.Log(ctx, audit.Event{OrgID: &org.ID, Action: "tropiezo.resolve", ResourceKind: "tropiezo", ResourceID: p.Slug + "/" + cuts[0].ID, Result: result, IP: c.ip,
		Detail: map[string]any{"proyecto": p.Slug, "cambio": in.Change, "operacion": cuts[0].Op, "origen": "api"}}.By(c.actor))
	switch {
	case jigd.CutsRefused(err):
		fail(w, http.StatusConflict, "conflict", refused)
	case jigd.IsNotFound(err):
		fail(w, http.StatusUnprocessableEntity, "invalid", badChange)
	case err != nil:
		a.failJD(w, err)
	default:
		ok(w, cutResolveOut{ID: cuts[0].ID, Change: in.Change})
	}
}
