package web

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/issues"
	"jighub/internal/store"
)

// Preguntas de los agentes en la web (docs/diseno/PREGUNTAS-DE-AGENTES.md): las ven los miembros; responde, y solo aquí, una
// persona con sesión que responda por el agente o gestione issues (project.land). Lo que un agente hizo porque nadie contestó
// a tiempo queda a la vista aparte: esa misma persona lo da por visto o lo corrige, por la misma ruta.

// QuestionsVM es el dato de la página «Preguntas» de un proyecto.
type QuestionsVM struct {
	Page
	Base            string // /org/proyecto
	Waiting, Closed []QuestionRow
	Proceeded       []QuestionRow // siguieron sin respuesta y nadie lo ha mirado
	Hours           int           // lo que espera una pregunta nueva antes de caducar
	CanLimits       bool          // puede cambiar el plazo y los topes
}

// QuestionRow es una pregunta tal como la ve quien mira.
type QuestionRow struct {
	issues.Question
	CanAnswer bool
	Chosen    int // la opción (desde 1) que traía el enlace del correo; 0, ninguna. Solo la señala: no contesta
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
	limits, err := s.issues.QuestionLimits(ctx, convProject(ref))
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer las preguntas", err.Error())
		return
	}
	vm := QuestionsVM{Page: pg, Base: ref.Base(), Hours: limits.Hours, CanLimits: s.can(ctx, u, authz.ProjectSettings, ref)}
	manages := s.can(ctx, u, authz.ProjectLand, ref)
	// El enlace de una opción en el correo: abrirlo no contesta (lo abren también los filtros de correo), solo la señala.
	linked, chosen := r.URL.Query().Get("contestar"), 0
	if linked != "" {
		chosen, _ = strconv.Atoi(r.URL.Query().Get("opcion"))
	}
	for _, q := range items {
		row := QuestionRow{Question: q}
		if q.ID.String() == linked && chosen >= 1 && chosen <= len(q.Options) {
			row.Chosen = chosen
		}
		if q.State == issues.QuestionWaiting || q.Proceeded() {
			row.CanAnswer = s.answerer(ctx, ref, u, q.Owner, manages).CanAnswer(q)
		}
		switch {
		case q.State == issues.QuestionWaiting:
			vm.Waiting = append(vm.Waiting, row)
		case q.Proceeded() && q.ReviewedAt.IsZero() && time.Since(q.ClosedAt) < issues.ProceededShown:
			vm.Proceeded = append(vm.Proceeded, row)
		default:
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
	code := "pregunta-respondida"
	if err == nil {
		a := s.answerer(ctx, ref, &u, q.Owner, s.can(ctx, &u, authz.ProjectLand, ref))
		if r.PostFormValue("visto") == "si" {
			code = "pregunta-vista"
			err = s.issues.ReviewQuestion(ctx, p, id, a)
		} else {
			if q.Correctable() {
				code = "pregunta-corregida"
			}
			option, _ := strconv.Atoi(r.PostFormValue("opcion")) // sin elegir, 0
			err = s.issues.AnswerQuestion(ctx, p, id, a, option, r.PostFormValue("respuesta"))
		}
	}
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
	if to, ok := inboxReturn(r.PostFormValue("volver")); ok { // contestada desde el aviso (paramirar_preguntas.go)
		s.setFlash(w, code)
		http.Redirect(w, r, to, http.StatusSeeOther)
		return
	}
	s.done(w, r, ref, code, "p-"+id.String())
}

// questionErase elimina para siempre una pregunta con su respuesta. La ruta pide los ajustes del proyecto; además, solo una
// persona y marcando que sabe que no se deshace.
func (s *Server) questionErase(w http.ResponseWriter, r *http.Request, ref ProjectRef, u store.User) {
	ctx := r.Context()
	id, err := uuid.Parse(r.PathValue("id"))
	if err != nil || !s.isMember(ctx, ref.Project, &u) {
		s.notFound(w, r)
		return
	}
	if u.Kind == "agent" {
		s.done(w, r, ref, "nopuedes", "")
		return
	}
	if r.PostFormValue("confirmar") != "si" {
		s.done(w, r, ref, "pregunta-confirma", "p-"+id.String())
		return
	}
	err = s.issues.EraseQuestion(ctx, convProject(ref), id)
	if errors.Is(err, issues.ErrNoQuestion) {
		s.notFound(w, r)
		return
	}
	if err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos borrar la pregunta", err.Error())
		return
	}
	s.audit.Log(ctx, audit.Event{OrgID: &ref.Project.OrgID, Action: audit.QuestionErased, ResourceKind: "project", ResourceID: ref.Project.Slug,
		Detail: map[string]any{"pregunta": id.String()}, IP: clientIP(r)}.By(authz.ActorOf(u)))
	s.setFlash(w, "pregunta-borrada")
	http.Redirect(w, r, ref.Base()+"/preguntas", http.StatusSeeOther)
}
