package api

// GET /api/v1/orgs/{org}/awaiting-reply: lo que espera respuesta en los proyectos de la organización que quien llama
// mantiene. Cada proyecto se mira con las mismas reglas que el suyo (esperan.go).

import (
	"net/http"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/community"
)

func (a *API) registerOrgAwaiting() {
	a.handle("GET /api/v1/orgs/{org}/awaiting-reply", a.need(a.orgAwaitingReply))
}

func init() {
	docs["GET /api/v1/orgs/{org}/awaiting-reply"] = opDoc{Tag: tCommunity, Summary: "Lo que espera respuesta en los proyectos de una organización", Perm: authz.ProjectSettings, Resp: awaitingJSON{},
		Query: []Param{{Name: "days", In: "query", Type: "integer", Desc: "Desde hace más de cuántos días, de 1 a 365. Sin él, 7."}},
		Desc:  "Lo mismo que `…/awaiting-reply` de cada proyecto, junto, para los proyectos sin archivar en los que tienes `project.settings`; cada cosa lleva su `project` y lo que más lleva va primero. De los demás proyectos no se lee nada. Hasta 100 cosas de hasta 100 proyectos; `more` dice que hay más."}
}

func (a *API) orgAwaitingReply(w http.ResponseWriter, r *http.Request, c caller) {
	com, good := a.community(w)
	if !good {
		return
	}
	org, refs, good := a.orgOpenProjects(w, r, c)
	if !good {
		return
	}
	days, good := intParam(w, r, "days", community.DefaultAwaitingDays, community.MaxAwaitingDays)
	if !good {
		return
	}
	if r, good = a.heavy(w, r, readMemory); !good {
		return
	}
	ctx := r.Context()
	ids := make([]uuid.UUID, len(refs))
	for i, ref := range refs {
		ids[i] = ref.Project.ID
	}
	empty, err := com.AwaitingEmptyAmong(ctx, org.ID, ids)
	if err != nil {
		fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer lo que espera respuesta.")
		return
	}
	var all []community.ProjectAwaiting
	looked, more := 0, false
	for _, ref := range refs {
		if !a.can(ctx, c, authz.ProjectSettings, ref.Project) {
			continue
		}
		if looked == community.OrgAwaitingProjects {
			more = true
			break
		}
		looked++
		may, good := a.awaitingMay(w, r, c, ref.Project)
		if !good {
			return
		}
		may.Empty = empty[ref.Project.ID]
		list, cut, err := com.AwaitingReply(ctx, c.actor, ref.Project, days, may)
		if err != nil {
			fail(w, http.StatusInternalServerError, "server_error", "No se pudo leer lo que espera respuesta.")
			return
		}
		more = more || cut
		for _, x := range list {
			all = append(all, community.ProjectAwaiting{Project: org.Slug + "/" + ref.Project.Slug, Awaiting: x})
		}
	}
	all, more = community.MergeAwaiting(all, more)
	base := strings.TrimRight(a.d.BaseURL, "/") + "/"
	out := awaitingJSON{Days: days, Data: []awaitingItemJSON{}, More: more}
	for _, x := range all {
		out.Data = append(out.Data, awaitingItemJSON{Project: x.Project, Reason: x.Reason, Kind: x.Kind, Number: x.Number, Title: x.Title, Author: x.Author,
			Since: x.Since, URL: base + x.Project + x.Path})
	}
	w.Header().Set("Cache-Control", "no-store")
	ok(w, out)
}
