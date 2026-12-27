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
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
)

func (s *Server) orgDepsMapPage(w http.ResponseWriter, r *http.Request, u store.User) {
	org, refs, ok := s.orgMilestoneScope(w, r, &u)
	if !ok {
		return
	}
	vm := vcodigo.OrgDepsMapVM{Slug: org.Slug, Name: org.Name, Hrefs: map[string]string{}, Off: s.jd == nil}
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
			s.fail(w, r, http.StatusInternalServerError, textos.CodigoAnalisisNoMapa.T(r.Context()), textos.CodigoAnalisisEnUnMomento.T(r.Context()))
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
		vm.Drawing = depsMapDrawing(r.Context(), m)
	}
	vm.Page = s.liteUser(w, r, &u, "inicio", textos.CodigoAnalisisMapaDe.T(r.Context(), org.Name), vbase.Crumb{Label: org.Name, Href: "/" + org.Slug},
		vbase.Crumb{Label: textos.CodigoAnalisisAvisosDeps.T(r.Context()), Href: "/orgs/" + org.Slug + "/dependencias"}, vbase.Crumb{Label: textos.CodigoAnalisisMapa.T(r.Context())})
	s.render(w, r, http.StatusOK, vcodigo.OrgDepsMapView(vm))
}
