package web

// Dónde se usa un paquete en una organización (internal/deps/uses.go, docs/diseno/DEPENDENCIAS.md). Solo se miran los proyectos
// que quien pregunta puede leer: de los demás no sale ni se cuenta nada.

import (
	"log/slog"
	"net/http"
	"net/url"
	"strings"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/deps"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// OrgDepsUseVM es el dato de la página.
type OrgDepsUseVM struct {
	Page
	Slug                     string
	Package, Ecosystem, Only string // lo que se busca; Only: la versión
	Rows                     []OrgDepUse
	Projects                 int // en cuántos proyectos está
	More                     bool
}

// OrgDepUse es una fila: un proyecto con el paquete en un archivo.
type OrgDepUse struct {
	deps.Dependent
	In, Href string
}

var depsEcosystems = []string{"npm", "Go", "crates.io", "PyPI", "RubyGems", "Maven", "Packagist", "NuGet"}

func orgDepsUseHref(org, ecosystem, name string) string {
	return "/orgs/" + org + "/dependencias/uso?" + url.Values{"nombre": {name}, "ecosistema": {ecosystem}}.Encode()
}

func (s *Server) orgDepsUsePage(w http.ResponseWriter, r *http.Request, u store.User) {
	org, refs, ok := s.orgMilestoneScope(w, r, &u)
	if !ok {
		return
	}
	q := r.URL.Query()
	vm := OrgDepsUseVM{Slug: org.Slug, Package: strings.TrimSpace(q.Get("nombre")), Ecosystem: q.Get("ecosistema"), Only: strings.TrimSpace(q.Get("version"))}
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
			s.fail(w, r, http.StatusInternalServerError, "No pudimos buscar el paquete", "Vuelve a intentarlo en un momento.")
			return
		}
		vm.More = vm.More || more
		seen := map[uuid.UUID]bool{}
		for _, d := range list {
			seen[d.Project] = true
			vm.Rows = append(vm.Rows, OrgDepUse{Dependent: d, In: names[d.Project], Href: hrefs[d.Project]})
		}
		vm.Projects = len(seen)
	}
	vm.Page = s.liteUser(w, r, &u, "inicio", "Dónde se usa un paquete en "+org.Name, Crumb{Label: org.Name, Href: "/" + org.Slug},
		Crumb{Label: "Avisos de dependencias", Href: "/orgs/" + org.Slug + "/dependencias"}, Crumb{Label: "Dónde se usa"})
	s.render(w, r, http.StatusOK, orgDepsUseView(vm))
}
