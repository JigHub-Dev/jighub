package api

// GET /api/v1/orgs/{org}/community-health: qué les falta en comunidad a los proyectos de la organización que quien llama
// mantiene (community.SumOrgHealth).

import (
	"net/http"

	"jighub/internal/authz"
	"jighub/internal/community"
)

func (a *API) registerOrgCommunityHealth() {
	a.handle("GET /api/v1/orgs/{org}/community-health", a.need(a.orgCommunityHealth))
}

func init() {
	docs["GET /api/v1/orgs/{org}/community-health"] = opDoc{Tag: tCommunity, Summary: "Salud de comunidad de los proyectos de una organización", Perm: authz.ProjectSettings, Resp: community.OrgHealth{},
		Desc: "De cada proyecto sin archivar en el que tienes `project.settings`, cuántos estándares de comunidad cumple y cuáles le faltan (los mismos de `…/community-health` de cada proyecto); primero los que más les falta. En `missing`, a cuántos proyectos les falta cada cosa y, con `shared`, si basta con añadirla al proyecto `perfil` de la organización. De los demás proyectos no se lee ni se cuenta nada. Hasta 100; `more` dice que hay más."}
}

func (a *API) orgCommunityHealth(w http.ResponseWriter, r *http.Request, c caller) {
	com, good := a.community(w)
	if !good {
		return
	}
	org, refs, good := a.orgOpenProjects(w, r, c)
	if !good {
		return
	}
	if r, good = a.heavy(w, r, readMemory); !good {
		return
	}
	ctx := r.Context()
	var list []community.ProjectHealth
	more := false
	for _, ref := range refs {
		if !a.can(ctx, c, authz.ProjectSettings, ref.Project) {
			continue
		}
		if len(list) == community.OrgHealthMax {
			more = true
			break
		}
		standards, err := a.standardsOf(ctx, c, com, org, ref.Project)
		if err != nil {
			fail(w, http.StatusInternalServerError, "server_error", "No se pudieron leer los archivos de los proyectos.")
			return
		}
		list = append(list, community.NewProjectHealth(org.Slug+"/"+ref.Project.Slug, standards))
	}
	w.Header().Set("Cache-Control", "no-store")
	ok(w, community.SumOrgHealth(list, more))
}
