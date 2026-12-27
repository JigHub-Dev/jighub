package web

// /{org}/{proyecto}/comunidad/mantienen: a quién preguntar por cada parte (community.AreaOwners).

import (
	"log/slog"
	"net/http"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/notify"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

func (s *Server) areasPage(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	ctx := r.Context()
	vm := vbase.AreasVM{Ref: ref}
	vm.Page = s.lite(w, r, ref, u, "comunidad", textos.ComunidadGenteAPreguntar.T(ctx), vbase.Crumb{Label: textos.ComunidadGenteComunidad.T(ctx), Href: ref.Base() + "/comunidad"}, vbase.Crumb{Label: textos.ComunidadGenteAPreguntar.T(ctx)})
	fail := func(err error) {
		slog.ErrorContext(ctx, "a quién preguntar", "proyecto", ref.Project.ID, "error", err)
		s.fail(w, r, http.StatusServiceUnavailable, textos.ComunidadGenteMantieneNoLeido.T(ctx), textos.ComunidadGenteJigBaseNoResponde.T(ctx))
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
	s.render(w, r, http.StatusOK, vbase.AreasPageView(vm))
}
