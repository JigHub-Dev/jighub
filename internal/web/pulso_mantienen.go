package web

// /{org}/{proyecto}/comunidad/mantienen: a quién preguntar por cada parte (community.AreaOwners).

import (
	"log/slog"
	"net/http"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/community"
	"jighub/internal/notify"
	"jighub/internal/store"
)

// AreasVM es la pantalla «A quién preguntar».
type AreasVM struct {
	Page Page
	Ref  ProjectRef
	Data community.ProjectAreas
}

func (s *Server) areasPage(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	ctx := r.Context()
	vm := AreasVM{Ref: ref}
	vm.Page = s.lite(w, r, ref, u, "comunidad", "A quién preguntar", Crumb{Label: "Comunidad", Href: ref.Base() + "/comunidad"}, Crumb{Label: "A quién preguntar"})
	fail := func(err error) {
		slog.ErrorContext(ctx, "a quién preguntar", "proyecto", ref.Project.ID, "error", err)
		s.fail(w, r, http.StatusServiceUnavailable, "No pudimos leer quién mantiene cada parte", "jig o la base de datos no responden. Vuelve a cargar en unos segundos.")
	}
	tx, err := s.tipOf(ctx, ref.Project)
	if err != nil {
		fail(err)
		return
	}
	var who []uuid.UUID
	if actor := actorOf(u); s.authz.Member(ctx, actor, authz.ProjectRes(ref.Project)) {
		if who, err = notify.Maintainers(authz.WithSession(ctx, nil), s.q, s.authz, ref.Project); err != nil {
			fail(err)
			return
		}
	}
	if vm.Data, err = s.com.AreaOwners(ctx, actorOf(u), ref.Project, tx, s.codeownersOf(ctx, ref.Project, tx), who); err != nil {
		fail(err)
		return
	}
	s.render(w, r, http.StatusOK, areasPageView(vm))
}
