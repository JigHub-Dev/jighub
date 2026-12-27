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
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
)

func (s *Server) depsDependentsPage(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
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
		s.fail(w, r, http.StatusInternalServerError, textos.CodigoAnalisisNoQuienDepende.T(r.Context()), textos.CodigoAnalisisEnUnMomento.T(r.Context()))
	}
	vm := vcodigo.DepsDependentsVM{Base: ref.Base()}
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
			vm.Dependents = append(vm.Dependents, vcodigo.DepsDependent{Dependent: d, Of: names[d.Project]})
		}
	}
	pg, err := s.dbPage(ctx, ref, u, "dependencias", textos.CodigoAnalisisQuienDepProy.T(ctx), vbase.Crumb{Label: textos.CodigoAnalisisDependencias.T(ctx), Href: ref.Base() + "/dependencias"}, vbase.Crumb{Label: textos.CodigoAnalisisDependientes.T(ctx)})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	vm.Page = pg
	s.render(w, r, http.StatusOK, vcodigo.DepsDependentsView(vm))
}
