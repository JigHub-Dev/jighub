package web

// El mapa de dependencias de una organización (internal/deps/mapa.go, docs/diseno/DEPENDENCIAS.md): quién usa a quién, en qué
// orden entrar un cambio y qué paquetes se declaran con versiones distintas. Solo se miran los proyectos que quien pregunta
// puede leer: de los demás no sale ni se cuenta nada.

import (
	"log/slog"
	"net/http"
	"slices"
	"strings"

	"jighub/internal/authz"
	"jighub/internal/deps"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// OrgDepsMapVM es el dato de la página.
type OrgDepsMapVM struct {
	Page
	Slug, Name string
	From       string // el proyecto donde empieza el cambio; vacío: el orden de todo
	Choices    []string
	Hrefs      map[string]string // nombre del proyecto → su página de dependencias
	Map        deps.Map
	Order      []deps.MapStep
	Drawing    string // SVG ya escapado (deps_mapa_svg.go); vacío sin relaciones
	Off        bool   // sin conexión con jig no se puede leer
}

func (s *Server) orgDepsMapPage(w http.ResponseWriter, r *http.Request, u store.User) {
	org, refs, ok := s.orgMilestoneScope(w, r, &u)
	if !ok {
		return
	}
	vm := OrgDepsMapVM{Slug: org.Slug, Name: org.Name, Hrefs: map[string]string{}, Off: s.jd == nil}
	ctx := rls.WithOrg(r.Context(), org.ID)
	var members []deps.MapMember
	for _, ref := range refs {
		if ref.Project.JigdUnlinkedName != nil || !s.authz.Can(ctx, actorOf(&u), authz.ProjectRead, authz.ProjectRes(ref.Project)) {
			continue
		}
		members = append(members, deps.MapMember{Name: ref.Project.Slug, Project: ref.Project})
		vm.Hrefs[ref.Project.Slug] = ref.Base + "/dependencias"
	}
	if !vm.Off {
		r, release, ok := s.depsRoom(w, r)
		if !ok {
			return
		}
		defer release()
		ctx = rls.WithOrg(r.Context(), org.ID)
		m, err := s.deps.Map(ctx, s.jd, members)
		if err != nil {
			slog.ErrorContext(ctx, "mapa de dependencias", "org", org.Slug, "error", err)
			s.fail(w, r, http.StatusInternalServerError, "No pudimos armar el mapa", "Vuelve a intentarlo en un momento.")
			return
		}
		vm.Map = m
		for _, n := range m.Nodes {
			vm.Choices = append(vm.Choices, n.Name)
		}
		var from []string
		if v := strings.TrimSpace(r.URL.Query().Get("desde")); slices.Contains(vm.Choices, v) {
			vm.From, from = v, []string{v}
		}
		vm.Order = deps.Order(m.Edges, from)
		vm.Drawing = depsMapSVG(m)
	}
	vm.Page = s.liteUser(w, r, &u, "inicio", "Mapa de dependencias de "+org.Name, Crumb{Label: org.Name, Href: "/" + org.Slug},
		Crumb{Label: "Avisos de dependencias", Href: "/orgs/" + org.Slug + "/dependencias"}, Crumb{Label: "Mapa"})
	s.render(w, r, http.StatusOK, orgDepsMapView(vm))
}

// depsMapImports dice lo que consta de las importaciones de una relación.
func depsMapImports(e deps.MapEdge) string {
	switch {
	case e.ImportFiles > 0:
		return plural(e.ImportFiles, "archivo lo importa", "archivos lo importan")
	case e.ImportsComplete:
		return "Se declara y no se ve importado"
	}
	return "Sin mirar"
}

func depsMapWants(u deps.MapUse) string {
	switch {
	case u.Spec != "" && u.Version != "" && u.Spec != u.Version:
		return u.Spec + " (bloqueada " + u.Version + ")"
	case u.Spec != "":
		return u.Spec
	}
	return u.Version
}
