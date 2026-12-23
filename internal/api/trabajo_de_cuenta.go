package api

// Qué ha hecho una persona o un agente en los proyectos que quien llama puede leer: sus tareas recientes, como en el perfil de
// la web. Van por fecha, no por cuántos cambios tienen: el volumen no ordena nada.
//
//	GET /api/v1/users/{user}/work

import (
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/store"
)

// La misma ventana que el perfil de la web se queda corta para quien no vuelve a diario: aquí son 90 días y 100 tareas.
const (
	workDays  = 90
	workLimit = 100
)

type accountWorkJSON struct {
	Project  string    `json:"project"` // org/proyecto
	Task     string    `json:"task,omitempty"`
	Motive   string    `json:"motive"` // el del último cambio de la tarea
	LastTx   int64     `json:"last_tx"`
	LastAt   time.Time `json:"last_at"`
	Agents   []string  `json:"agents"`   // con qué nombres de jig entró
	Reverted bool      `json:"reverted"` // alguno de sus cambios se revirtió
	URL      string    `json:"url"`
}

func (a *API) userWork(w http.ResponseWriter, r *http.Request, c caller) {
	ctx := r.Context()
	com, good := a.community(w)
	if !good {
		return
	}
	actor := c.actor
	if a.viewer(ctx, c) == nil { // sin `user.read` se mira como sin cuenta
		actor = authz.Anonymous()
	}
	who, _, good := a.profileTarget(w, r, com, actor, community.TieNone)
	if !good {
		return
	}
	visible, err := a.d.Authz.VisibleProjects(ctx, c.actor)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer los proyectos.")
		return
	}
	ids := make([]uuid.UUID, len(visible))
	byID := map[uuid.UUID]store.Project{}
	for i, p := range visible {
		ids[i], byID[p.ID] = p.ID, p
	}
	// Los cambios de una persona suman los de sus agentes; los de un agente, solo los suyos (como en la web).
	fam := []store.User{who}
	if who.Kind != "agent" {
		if fam, err = com.Family(ctx, who.ID); err != nil {
			a.failCommunity(w, err)
			return
		}
	}
	work, err := com.Recent(ctx, com.JigNames(ctx, fam), ids, workDays, workLimit)
	if err != nil {
		a.failCommunity(w, err)
		return
	}
	orgs := map[uuid.UUID]string{}
	out := make([]accountWorkJSON, 0, len(work))
	for _, x := range work {
		p := byID[x.ProjectID]
		slug, known := orgs[p.OrgID]
		if !known {
			org, err := a.d.Q.GetOrg(ctx, p.OrgID)
			if err != nil {
				fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer la organización.")
				return
			}
			slug, orgs[p.OrgID] = org.Slug, org.Slug
		}
		name := slug + "/" + p.Slug
		out = append(out, accountWorkJSON{Project: name, Task: x.Task, Motive: x.Motive, LastTx: x.LastTx, LastAt: x.Last, Agents: x.Agents,
			Reverted: x.Reverted > 0, URL: a.webURL("/" + name + "/cambio/" + strconv.FormatInt(x.LastTx, 10))})
	}
	key := func(x accountWorkJSON) string { return x.Project + "@" + strconv.FormatInt(x.LastTx, 10) }
	if page, good := paginate(w, r, out, key, seqKey); good {
		ok(w, page)
	}
}
