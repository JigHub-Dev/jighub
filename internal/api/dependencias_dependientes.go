package api

import (
	"net/http"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/codesearch"
	"jighub/internal/deps"
	"jighub/internal/rls"
)

// GET …/dependencies/dependents: qué otros proyectos tienen en sus archivos de bloqueo lo que este publica
// (internal/deps/dependientes.go). Solo se miran los que quien pregunta puede leer: de los demás no sale ni se cuenta nada.

type depPublishedJSON struct {
	Ecosystem string `json:"ecosystem"`
	Name      string `json:"name"`
	Manifest  string `json:"manifest"`
}

type depDependentJSON struct {
	Project   string `json:"project"` // organización/proyecto
	Ecosystem string `json:"ecosystem"`
	Name      string `json:"name"`
	Version   string `json:"version"`
	File      string `json:"file"`
	Direct    *bool  `json:"direct"` // null: el formato no lo dice
	Dev       *bool  `json:"dev"`
}

type depDependentsJSON struct {
	Packages   []depPublishedJSON `json:"packages"` // lo que este proyecto publica
	Dependents []depDependentJSON `json:"dependents"`
	Partial    bool               `json:"partial"` // no se leyeron todos sus manifiestos
	More       bool               `json:"more"`    // hay más dependientes o más proyectos de los que se miran
}

func (a *API) depsDependents(w http.ResponseWriter, r *http.Request, c caller) {
	_, p, good := a.depsProject(w, r, c, authz.ProjectRead)
	if !good {
		return
	}
	if a.t.JD == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "Las dependencias no están disponibles en este servidor.")
		return
	}
	r, good = a.heavy(w, r, depsAPIMemory)
	if !good {
		return
	}
	ctx := r.Context()
	published, partial, err := a.t.Deps.Published(rls.WithOrg(ctx, p.OrgID), a.t.JD, p)
	if err != nil {
		failDeps(w, err)
		return
	}
	out := depDependentsJSON{Packages: []depPublishedJSON{}, Dependents: []depDependentJSON{}, Partial: partial}
	for _, x := range published {
		out.Packages = append(out.Packages, depPublishedJSON{Ecosystem: x.Ecosystem, Name: x.Name, Manifest: x.Manifest})
	}
	if len(published) > 0 {
		targets, more, err := codesearch.Targets(ctx, a.d.Authz, a.d.Q, c.actor, codesearch.Range{}, deps.MaxDependentProjects)
		if err != nil {
			failDeps(w, err)
			return
		}
		byOrg, names := map[uuid.UUID][]uuid.UUID{}, map[uuid.UUID]string{}
		for _, t := range targets {
			x := t.Project
			if x.ID == p.ID || x.JigdDoubtMs != nil || x.JigdUnlinkedName != nil || !a.can(ctx, c, authz.ProjectRead, x) {
				continue
			}
			byOrg[x.OrgID], names[x.ID] = append(byOrg[x.OrgID], x.ID), t.Name()
		}
		list, cut, err := a.t.Deps.Dependents(ctx, byOrg, published)
		if err != nil {
			failDeps(w, err)
			return
		}
		out.More = more || cut
		for _, d := range list {
			out.Dependents = append(out.Dependents, depDependentJSON{Project: names[d.Project], Ecosystem: d.Ecosystem, Name: d.Name,
				Version: d.Version, File: d.Path, Direct: d.Direct, Dev: d.Dev})
		}
	}
	okDiff(w, out)
}
