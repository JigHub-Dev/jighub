package web

// «Trabajo programado» (docs/diseno/issues-repetidos.md): lo que se repite en un proyecto, con su última y su próxima vez, y
// «lanzar ahora». Lo ven los miembros; quién puede cada cosa lo comprueba internal/automations.

import (
	"errors"
	"net/http"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/automations"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/web/vistas/vbase"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, _, p *http.ServeMux) {
		p.HandleFunc("GET /{org}/{proj}/programado", s.project(s.scheduledPage))
		p.HandleFunc("POST /{org}/{proj}/programado/{id}/lanzar", s.project(s.writer(authz.ProjectComment, s.scheduledLaunch)))
	})
}

func (s *Server) scheduledPage(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u *store.User) {
	ctx := r.Context()
	if u == nil {
		s.notFound(w, r)
		return
	}
	list, err := s.automations.ListRecurring(ctx, authz.ActorOf(*u), convProject(ref))
	if errors.Is(err, automations.ErrForbidden) {
		s.notFound(w, r)
		return
	}
	if err != nil {
		s.logErr(r, err)
		s.fail(w, r, http.StatusInternalServerError, textos.EnjambreParteNoLeimosProgramado.T(ctx), textos.EnjambreParteFalloNuestro.T(ctx))
		return
	}
	pg, err := s.issuePage0(ctx, ref, u, textos.EnjambreParteTrabajoProgramado.T(ctx), vbase.Crumb{Label: textos.EnjambreParteTrabajoProgramado.T(ctx)})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	pg.FlashKind, pg.Flash = s.avisoTake(w, r)
	s.render(w, r, http.StatusOK, vbase.ScheduledView(vbase.ScheduledVM{Page: pg, Base: ref.Base(), List: list, Person: u.Kind != "agent",
		Land: s.can(ctx, u, authz.ProjectLand, ref), Settings: s.can(ctx, u, authz.ProjectSettings, ref)}))
}

func (s *Server) scheduledLaunch(w http.ResponseWriter, r *http.Request, ref vbase.ProjectRef, u store.User) {
	c, ok := s.projectCaller(w, r, &u)
	if !ok || !s.formOrFail(w, r) {
		return
	}
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil {
		s.notFound(w, r)
		return
	}
	n, err := s.automations.LaunchRecurring(automations.WithIP(r.Context(), c.IP), c.Actor, convProject(ref), id)
	s.finish(w, r, ref.Base()+"/programado", automationErrIn(r.Context(), err), textos.EnjambreParteCreado.T(r.Context(), n))
}
