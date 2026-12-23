package api

// GET /api/v1/orgs/{org}/dependency-map: quién usa a quién entre los proyectos de la organización, en qué orden entrar un
// cambio y qué paquetes se declaran con versiones distintas (internal/deps/mapa.go). Solo se miran los que quien llama puede
// leer (project.read, con el alcance del token): de los demás no sale ni se cuenta nada.

import (
	"net/http"
	"slices"
	"strings"

	"jighub/internal/authz"
	"jighub/internal/deps"
	"jighub/internal/rls"
)

type depMapUseJSON struct {
	Ecosystem string `json:"ecosystem"`
	Name      string `json:"name"`
	Spec      string `json:"spec"`    // lo que piden los manifiestos; vacío si solo sale en un archivo de bloqueo
	Version   string `json:"version"` // la del archivo de bloqueo; vacío si no consta
	File      string `json:"file"`
	Direct    *bool  `json:"direct"` // null: el formato no lo dice
}

type depMapEdgeJSON struct {
	Project         string          `json:"project"` // quien usa, organización/proyecto
	Uses            string          `json:"uses"`    // a quién
	Packages        []depMapUseJSON `json:"packages"`
	Imports         []string        `json:"imports"`          // algunos archivos que lo importan
	ImportFiles     int             `json:"import_files"`     // cuántos se vieron
	ImportsComplete bool            `json:"imports_complete"` // se miró todo: cero es que no se importa
	Ambiguous       bool            `json:"ambiguous"`        // más de un proyecto publica alguno
}

type depMapNodeJSON struct {
	Project   string             `json:"project"`
	Publishes []depPublishedJSON `json:"publishes"`
}

type depMapStepJSON struct {
	Level    int      `json:"level"` // lo de un mismo nivel puede ir a la vez
	Projects []string `json:"projects"`
	Cycle    bool     `json:"cycle"` // se usan en círculo
}

type depMapVersionJSON struct {
	Project  string `json:"project"`
	Spec     string `json:"spec"`
	Version  string `json:"version"`
	Manifest string `json:"manifest"`
	Dev      bool   `json:"dev"`
}

type depMapDivergenceJSON struct {
	Ecosystem string              `json:"ecosystem"`
	Name      string              `json:"name"`
	Declared  []depMapVersionJSON `json:"declared"`
}

type depMapJSON struct {
	Projects []depMapNodeJSON       `json:"projects"`
	Edges    []depMapEdgeJSON       `json:"edges"`
	Order    []depMapStepJSON       `json:"order"`
	Versions []depMapDivergenceJSON `json:"versions"`
	Partial  []string               `json:"partial"` // qué quedó sin mirar
}

func (a *API) orgDepsMap(w http.ResponseWriter, r *http.Request, c caller) {
	org, refs, good := a.orgOpenProjects(w, r, c)
	if !good {
		return
	}
	if a.t.Deps == nil || a.t.JD == nil {
		fail(w, http.StatusServiceUnavailable, "unavailable", "Las dependencias no están disponibles en este servidor.")
		return
	}
	var members []deps.MapMember
	readable := map[string]bool{}
	for _, ref := range refs {
		if ref.Project.JigdUnlinkedName != nil || !a.can(r.Context(), c, authz.ProjectRead, ref.Project) {
			continue
		}
		members = append(members, deps.MapMember{Name: ref.Project.Slug, Project: ref.Project})
		if len(readable) < deps.MaxMapProjects { // refs viene por nombre: son los que entran en el mapa
			readable[ref.Project.Slug] = true
		}
	}
	var from []string
	for _, v := range r.URL.Query()["from"] {
		name := strings.TrimPrefix(strings.TrimSpace(v), org.Slug+"/")
		if name == "" || slices.Contains(from, name) {
			continue
		}
		// El mismo texto exista o no: no se dice qué proyectos hay.
		if !readable[name] {
			fail(w, http.StatusBadRequest, "invalid_request", "Un proyecto de `from` no está en el mapa: no existe aquí o no puedes leerlo.")
			return
		}
		from = append(from, name)
	}
	r, good = a.heavy(w, r, depsAPIMemory)
	if !good {
		return
	}
	m, err := a.t.Deps.Map(rls.WithOrg(r.Context(), org.ID), a.t.JD, members)
	if err != nil {
		failDeps(w, err)
		return
	}
	full := func(name string) string { return org.Slug + "/" + name }
	out := depMapJSON{Projects: []depMapNodeJSON{}, Edges: []depMapEdgeJSON{}, Order: []depMapStepJSON{}, Versions: []depMapDivergenceJSON{},
		Partial: append([]string{}, m.Partial...)}
	for _, n := range m.Nodes {
		node := depMapNodeJSON{Project: full(n.Name), Publishes: []depPublishedJSON{}}
		for _, p := range n.Publishes {
			node.Publishes = append(node.Publishes, depPublishedJSON{Ecosystem: p.Ecosystem, Name: p.Name, Manifest: p.Manifest})
		}
		out.Projects = append(out.Projects, node)
	}
	for _, e := range m.Edges {
		edge := depMapEdgeJSON{Project: full(e.From), Uses: full(e.To), Packages: []depMapUseJSON{}, Imports: append([]string{}, e.Imports...),
			ImportFiles: e.ImportFiles, ImportsComplete: e.ImportsComplete, Ambiguous: e.Ambiguous}
		for _, u := range e.Packages {
			edge.Packages = append(edge.Packages, depMapUseJSON{Ecosystem: u.Ecosystem, Name: u.Name, Spec: u.Spec, Version: u.Version, File: u.File, Direct: u.Direct})
		}
		out.Edges = append(out.Edges, edge)
	}
	for _, s := range deps.Order(m.Edges, from) {
		step := depMapStepJSON{Level: s.Level, Projects: []string{}, Cycle: s.Cycle}
		for _, name := range s.Projects {
			step.Projects = append(step.Projects, full(name))
		}
		out.Order = append(out.Order, step)
	}
	for _, d := range m.Versions {
		dv := depMapDivergenceJSON{Ecosystem: d.Ecosystem, Name: d.Name, Declared: []depMapVersionJSON{}}
		for _, u := range d.Uses {
			dv.Declared = append(dv.Declared, depMapVersionJSON{Project: full(u.Project), Spec: u.Spec, Version: u.Version, Manifest: u.Manifest, Dev: u.Dev})
		}
		out.Versions = append(out.Versions, dv)
	}
	okDiff(w, out)
}
