package web

import (
	"context"
	"net/http"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/issues"
	"jighub/internal/store"
)

// La cola de trabajo para agentes en la web (docs/diseno/COLA-DE-AGENTES.md): la ven los miembros; pone y saca quien gestiona
// issues (project.land) y es una persona; suelta esa misma gente o quien responde por el agente que lo tiene.

// SweepQueue devuelve a la cola lo que pasó su plazo; lo llama la pasada de fondo (jobs.WithQueueSweep).
func (s *Server) SweepQueue(ctx context.Context) error { return s.issues.SweepQueue(ctx) }

// AgentQueueVM es el dato de la página de la cola de agentes («Cola» a secas es la de land, cola.go).
type AgentQueueVM struct {
	Page
	Base   string // /org/proyecto/issues
	Items  []issues.QueueItem
	Triage bool
	Me     uuid.UUID
}

// CanRelease dice si a quien mira se le ofrece soltar ese issue.
func (vm AgentQueueVM) CanRelease(i issues.QueueItem) bool {
	is := func(id *uuid.UUID) bool { return id != nil && *id == vm.Me }
	return i.Holder != "" && (vm.Triage || is(i.HolderUser) || is(i.HolderOwner))
}

// issueQueueState es lo que la ficha de un issue dice de la cola a quien lo gestiona.
type issueQueueState struct {
	In       bool
	Priority int
	Holder   string
}

func (s *Server) agentQueuePage(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	ctx := r.Context()
	if !s.isMember(ctx, ref.Project, u) {
		s.notFound(w, r)
		return
	}
	pg, err := s.issuePage0(ctx, ref, u, "Cola de agentes", Crumb{Label: "Cola de agentes"})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	if kind, text := s.takeFlash(w, r); text != "" {
		pg.Flash, pg.FlashKind = text, kind
	}
	items, err := s.issues.Queue(ctx, convProject(ref))
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer la cola", err.Error())
		return
	}
	vm := AgentQueueVM{Page: pg, Base: ref.Base() + "/issues", Items: items, Triage: s.can(ctx, u, authz.ProjectLand, ref), Me: u.ID}
	s.render(w, r, http.StatusOK, issueQueueView(vm))
}

// agentQueueSet pone, cambia la prioridad o saca.
func (s *Server) agentQueueSet(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	i, ok := s.issueOf(w, r, ref)
	if !ok {
		return
	}
	if u.Kind == "agent" {
		s.done(w, r, ref, "nopuedes", "")
		return
	}
	ctx, p := r.Context(), convProject(ref)
	if r.PostFormValue("accion") == "sacar" {
		s.issueBack(w, r, ref, i, s.issues.Dequeue(ctx, p, i.Number, convActor(u)), "cola-sacado", "cola")
		return
	}
	priority, err := issues.ParsePriority(r.PostFormValue("prioridad"))
	if err == nil {
		err = s.issues.Enqueue(ctx, p, i.Number, u.ID, priority)
	}
	s.issueBack(w, r, ref, i, err, "cola-puesto", "cola")
}

func (s *Server) agentQueueRelease(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	i, ok := s.issueOf(w, r, ref)
	if !ok {
		return
	}
	ctx := r.Context()
	if !s.isMember(ctx, ref.Project, &u) {
		s.done(w, r, ref, "nopuedes", "")
		return
	}
	by := issues.Releaser{User: u.ID, Force: s.can(ctx, &u, authz.ProjectLand, ref)}
	err := s.issues.Release(ctx, convProject(ref), i.Number, convActor(u), by, r.PostFormValue("motivo"))
	s.issueBack(w, r, ref, i, err, "cola-soltado", "")
}
