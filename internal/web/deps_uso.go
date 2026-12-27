package web

// Dónde se usa un paquete en una organización (internal/deps/uses.go, docs/diseno/DEPENDENCIAS.md). Solo se miran los proyectos
// que quien pregunta puede leer: de los demás no sale ni se cuenta nada.

import (
	"log/slog"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/deps"
	"jighub/internal/rls"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
)

func (s *Server) orgDepsUsePage(w http.ResponseWriter, r *http.Request, u store.User) {
	org, refs, ok := s.orgMilestoneScope(w, r, &u)
	if !ok {
		return
	}
	q := r.URL.Query()
	vm := vcodigo.OrgDepsUseVM{Slug: org.Slug, Package: strings.TrimSpace(q.Get("nombre")), Ecosystem: q.Get("ecosistema"), Only: strings.TrimSpace(q.Get("version"))}
	if vm.Package != "" {
		r, release, ok := s.depsRoom(w, r)
		if !ok {
			return
		}
		defer release()
		ctx := rls.WithOrg(r.Context(), org.ID)
		names, hrefs := map[uuid.UUID]string{}, map[uuid.UUID]string{}
		var ids []uuid.UUID
		for _, ref := range refs {
			if ref.Project.JigdUnlinkedName != nil || !s.authz.Can(ctx, actorOf(&u), authz.ProjectRead, authz.ProjectRes(ref.Project)) {
				continue
			}
			if len(ids) >= deps.MaxOrgProjects {
				vm.More = true
				break
			}
			id := ref.Project.ID
			ids = append(ids, id)
			names[id], hrefs[id] = ref.Project.Slug, ref.Base+"/dependencias"
		}
		list, more, err := s.deps.Uses(ctx, ids, vm.Ecosystem, vm.Package, vm.Only, deps.MaxUses)
		if err != nil {
			slog.ErrorContext(ctx, "dónde se usa un paquete", "org", org.Slug, "error", err)
			s.fail(w, r, http.StatusInternalServerError, textos.OrgCNoBuscamosPaquete.T(ctx), textos.OrgCReintentaMomento.T(ctx))
			return
		}
		vm.More = vm.More || more
		seen := map[uuid.UUID]bool{}
		for _, d := range list {
			seen[d.Project] = true
			vm.Rows = append(vm.Rows, vcodigo.OrgDepUse{Dependent: d, In: names[d.Project], Href: hrefs[d.Project]})
		}
		vm.Projects = len(seen)
	}
	vm.Page = s.liteUser(w, r, &u, "inicio", textos.OrgCDondeSeUsaEn.T(r.Context(), org.Name), vbase.Crumb{Label: org.Name, Href: "/" + org.Slug},
		vbase.Crumb{Label: textos.OrgCAvisosDep.T(r.Context()), Href: "/orgs/" + org.Slug + "/dependencias"}, vbase.Crumb{Label: textos.OrgCDondeSeUsa.T(r.Context())})
	s.render(w, r, http.StatusOK, vcodigo.OrgDepsUseView(vm))
}
