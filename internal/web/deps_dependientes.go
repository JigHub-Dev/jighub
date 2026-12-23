package web

// Quién depende del proyecto (internal/deps/dependientes.go): los otros proyectos, de los que quien mira puede leer, que
// tienen en sus archivos de bloqueo lo que este publica.

import (
	"log/slog"
	"net/http"

	"github.com/google/uuid"

	"jighub/internal/codesearch"
	"jighub/internal/deps"
	"jighub/internal/store"
)

// DepsDependentsVM es el dato de la página.
type DepsDependentsVM struct {
	Page
	Base          string
	Published     []deps.Published
	Dependents    []DepsDependent
	Partial, More bool
}

// DepsDependent es una fila: un proyecto que tiene uno de los paquetes.
type DepsDependent struct {
	deps.Dependent
	Of string // organización/proyecto
}

func (s *Server) depsDependentsPage(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	if u == nil {
		http.Redirect(w, r, "/entrar", http.StatusSeeOther)
		return
	}
	r, release, ok := s.depsRoom(w, r)
	if !ok {
		return
	}
	defer release()
	ctx := r.Context()
	fail := func(err error) {
		slog.ErrorContext(ctx, "dependientes", "proyecto", ref.Project.Slug, "error", err)
		s.fail(w, r, http.StatusInternalServerError, "No pudimos mirar quién depende", "Vuelve a intentarlo en un momento.")
	}
	vm := DepsDependentsVM{Base: ref.Base()}
	if s.jd != nil {
		var err error
		if vm.Published, vm.Partial, err = s.deps.Published(ctx, s.jd, ref.Project); err != nil {
			fail(err)
			return
		}
	}
	if len(vm.Published) > 0 {
		targets, more, err := codesearch.Targets(ctx, s.authz, s.q, actorOf(u), codesearch.Range{}, deps.MaxDependentProjects)
		if err != nil {
			fail(err)
			return
		}
		byOrg, names := map[uuid.UUID][]uuid.UUID{}, map[uuid.UUID]string{}
		for _, t := range targets {
			p := t.Project
			if p.ID == ref.Project.ID || p.JigdDoubtMs != nil || p.JigdUnlinkedName != nil {
				continue
			}
			byOrg[p.OrgID], names[p.ID] = append(byOrg[p.OrgID], p.ID), t.Name()
		}
		list, cut, err := s.deps.Dependents(ctx, byOrg, vm.Published)
		if err != nil {
			fail(err)
			return
		}
		vm.More = more || cut
		for _, d := range list {
			vm.Dependents = append(vm.Dependents, DepsDependent{Dependent: d, Of: names[d.Project]})
		}
	}
	pg, err := s.dbPage(ctx, ref, u, "dependencias", "Quién depende de este proyecto", Crumb{Label: "Dependencias", Href: ref.Base() + "/dependencias"}, Crumb{Label: "Dependientes"})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	vm.Page = pg
	s.render(w, r, http.StatusOK, depsDependentsView(vm))
}
