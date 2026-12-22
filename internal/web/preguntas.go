package web

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"github.com/google/uuid"

	"jighub/internal/authz"
	"jighub/internal/issues"
	"jighub/internal/store"
)

// Preguntas de los agentes en la web (docs/diseno/PREGUNTAS-DE-AGENTES.md): las ven los miembros; responde, y solo aquí, una
// persona con sesión que responda por el agente o gestione issues (project.land).

// QuestionsVM es el dato de la página «Preguntas» de un proyecto.
type QuestionsVM struct {
	Page
	Base            string // /org/proyecto
	Waiting, Closed []QuestionRow
}

// QuestionRow es una pregunta tal como la ve quien mira.
type QuestionRow struct {
	issues.Question
	CanAnswer bool
}

// answerer dice con qué permisos mira u las preguntas de quien responde owner. Con un token en la petición no responde.
func (s *Server) answerer(ctx context.Context, ref ProjectRef, u *store.User, owner uuid.UUID, manages bool) issues.Answerer {
	a, has := ctxActor(ctx)
	out := issues.Answerer{User: u.ID, Human: u.Kind != "agent" && (!has || a.Token == nil), Manages: manages}
	if owner != u.ID && !manages { // un agente de una organización: responden sus dueñas
		role, err := s.q.GetOrgMemberRole(ctx, store.GetOrgMemberRoleParams{OrgID: owner, UserID: u.ID})
		out.OrgOwner = err == nil && role == string(authz.RoleOwner)
	}
	return out
}

func (s *Server) questionsPage(w http.ResponseWriter, r *http.Request, ref ProjectRef, u *store.User) {
	ctx := r.Context()
	if !s.isMember(ctx, ref.Project, u) {
		s.notFound(w, r)
		return
	}
	pg, err := s.issuePage0(ctx, ref, u, "Preguntas", Crumb{Label: "Preguntas"})
	if err != nil {
		s.jigdFail(w, r, err)
		return
	}
	if kind, text := s.takeFlash(w, r); text != "" {
		pg.Flash, pg.FlashKind = text, kind
	}
	items, err := s.issues.Questions(ctx, convProject(ref), "")
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer las preguntas", err.Error())
		return
	}
	vm := QuestionsVM{Page: pg, Base: ref.Base()}
	manages := s.can(ctx, u, authz.ProjectLand, ref)
	for _, q := range items {
		row := QuestionRow{Question: q}
		if q.State == issues.QuestionWaiting {
			row.CanAnswer = s.answerer(ctx, ref, u, q.Owner, manages).CanAnswer(q)
			vm.Waiting = append(vm.Waiting, row)
		} else {
			vm.Closed = append(vm.Closed, row)
		}
	}
	s.render(w, r, http.StatusOK, questionsView(vm))
}

func (s *Server) questionAnswer(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	ctx := r.Context()
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil || !s.isMember(ctx, ref.Project, &u) {
		s.notFound(w, r)
		return
	}
	p := convProject(ref)
	q, err := s.issues.Question(ctx, p, id)
	if errors.Is(err, issues.ErrNoQuestion) {
		s.notFound(w, r)
		return
	}
	if err == nil {
		option, _ := strconv.Atoi(r.PostFormValue("opcion")) // sin elegir, 0
		a := s.answerer(ctx, ref, &u, q.Owner, s.can(ctx, &u, authz.ProjectLand, ref))
		err = s.issues.AnswerQuestion(ctx, p, id, a, option, r.PostFormValue("respuesta"))
	}
	code := "pregunta-respondida"
	switch {
	case errors.Is(err, issues.ErrNotAnswerer):
		code = "nopuedes"
	case errors.Is(err, issues.ErrAnswerText):
		code = "pregunta-vacia"
	case errors.Is(err, issues.ErrQuestionClosed):
		code = "pregunta-cerrada"
	case err != nil:
		s.fail(w, r, http.StatusInternalServerError, "No pudimos guardar la respuesta", err.Error())
		return
	}
	if r.PostFormValue("volver") == allQuestionsPath { // contestada desde la página de todos los proyectos
		s.setFlash(w, code)
		http.Redirect(w, r, allQuestionsPath, http.StatusSeeOther)
		return
	}
	s.done(w, r, ref, code, "p-"+id.String())
}
