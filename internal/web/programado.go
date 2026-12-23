package web

// «Trabajo programado» (docs/diseno/issues-repetidos.md): lo que se repite en un proyecto, con su última y su próxima vez, y
// «lanzar ahora». Lo ven los miembros; quién puede cada cosa lo comprueba internal/automations.

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/automations"
	"jighub/internal/store"
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, _, p *http.ServeMux) {
		p.HandleFunc("GET /{org}/{proj}/programado", s.project(s.scheduledPage))
		p.HandleFunc("POST /{org}/{proj}/programado/{id}/lanzar", s.project(s.writer(authz.ProjectComment, s.scheduledLaunch)))
	})
}

// ScheduledVM es la página del trabajo programado.
type ScheduledVM struct {
	Page
	Base string // /org/proyecto
	List []automations.Recurring
	// Person: puede ofrecérsele «lanzar ahora». Land y Settings: lo que pide según lo que haga cada repetición.
	Person, Land, Settings bool
}

// CanLaunch dice si a quien mira se le ofrece lanzar esa repetición.
func (vm ScheduledVM) CanLaunch(r automations.Recurring) bool {
	if !vm.Person || r.Hold != "" {
		return false
	}
	if r.Work() {
		return vm.Land
	}
	return vm.Settings
}

// scheduledWhat dice en llano qué crea.
func scheduledWhat(r automations.Recurring) string {
	switch {
	case len(r.Plan) > 0:
		n := 0
		for _, t := range r.Plan {
			if t.Queue {
				n++
			}
		}
		return fmt.Sprintf("Plan de %d tareas, %d a la cola de agentes", len(r.Plan), n)
	case r.Queue:
		return "Un issue, a la cola de agentes"
	}
	return "Un issue"
}

func (s *Server) scheduledPage(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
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
		s.fail(w, r, http.StatusInternalServerError, "No se pudo leer el trabajo programado", "Es un fallo nuestro; inténtalo de nuevo.")
		return
	}
	pg, err := s.issuePage0(ctx, ref, u, "Trabajo programado", Crumb{Label: "Trabajo programado"})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	pg.FlashKind, pg.Flash = s.avisoTake(w, r)
	s.render(w, r, http.StatusOK, scheduledView(ScheduledVM{Page: pg, Base: ref.Base(), List: list, Person: u.Kind != "agent",
		Land: s.can(ctx, u, authz.ProjectLand, ref), Settings: s.can(ctx, u, authz.ProjectSettings, ref)}))
}

func (s *Server) scheduledLaunch(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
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
	s.finish(w, r, ref.Base()+"/programado", automationErr(err), fmt.Sprintf("Creado el #%d.", n))
}
