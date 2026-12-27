package web

// La historia de una prueba (internal/historiaprueba), a la que se llega pulsando su nombre. Mismos permisos que Verificación;
// los avisos de reparación, solo para miembros.

import (
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/historiaprueba"
	"jighub/internal/jigd"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vcodigo"
)

func (s *Server) testHistoryPage(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	name := r.URL.Query().Get("nombre")
	if !historiaprueba.NombreValido(name) {
		s.notFound(w, r)
		return
	}
	ctx := r.Context()
	p := ref.Project
	pg, err := s.projectPage(ctx, ref, u, "verificacion", textos.EntregaDTestHistory.T(r.Context()),
		vbase.Crumb{Label: textos.EntregaDVerification.T(r.Context()), Href: ref.Base() + "/verificacion"}, vbase.Crumb{Label: textos.EntregaDTest.T(r.Context())})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	v, err := s.verifyFor(ctx, p)
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	racha, err := memo(s.cache, "racha:"+s.llave(ctx, p), 10*time.Second, func() (historiaprueba.Racha, error) {
		return historiaprueba.LeerRacha(ctx, s.jd, p.JigdProject)
	})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	vm := vcodigo.TestHistoryVM{Page: pg, H: historiaprueba.Armar(name, v, racha)}
	if list := vm.H.Incidentes; len(list) > 0 && list[0].Sigue {
		switch o, err := s.q.GetIncidentOwner(ctx, store.GetIncidentOwnerParams{ProjectID: p.ID, IncidentID: list[0].ID}); {
		case err == nil:
			vm.OwnerName = o.DisplayName
		case errors.Is(err, pgx.ErrNoRows):
			vm.CanClaim = u != nil && s.authz.Can(ctx, actorOf(u), authz.ProjectLand, authz.ProjectRes(p))
		default: // sin saber quién lo lleva no se dice «nadie» ni se ofrece tomarlo
			s.logErr(r, err)
			vm.OwnerUnread = true
		}
	}
	if s.isMember(ctx, p, u) {
		if _, list, err := s.jd.RepairNotices(ctx, p.JigdProject); err == nil {
			vm.Repairs = historiaprueba.Reparaciones(list, name)
		} else {
			slog.DebugContext(ctx, "historia de una prueba sin los avisos de reparación", "proyecto", p.Slug, "error", err)
		}
	}
	s.titleMotives(ctx, p.ID, motiveFields(vm.H.Reversiones, func(r *jigd.Revert) *string { return &r.Motive })...)
	s.render(w, r, http.StatusOK, vcodigo.TestHistoryView(vm))
}
