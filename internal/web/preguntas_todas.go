package web

import (
	"context"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/authz"
	"jighub/internal/issues"
	"jighub/internal/store"
)

// «Preguntas» (/preguntas): lo que esperan los agentes en todos los proyectos de quien mira, para contestarlo de corrido
// (docs/diseno/PREGUNTAS-DE-AGENTES.md). Solo sale lo que esa persona puede contestar, y cada respuesta entra por la ruta de
// su proyecto (questionAnswer), con los mismos permisos.

const (
	allQuestionsPath = "/preguntas"
	allQuestionsMax  = 50
)

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		g.HandleFunc("GET /preguntas", s.needUser(s.allQuestionsPage))
	})
}

// AllQuestionsVM es el dato de la página: primero las de tus agentes; después, las de otros donde gestionas issues.
type AllQuestionsVM struct {
	Page
	Mine, Others []AllQuestionRow
	More         bool // hay más de las que se enseñan
}

// AllQuestionRow es una pregunta con el proyecto del que viene.
type AllQuestionRow struct {
	QuestionRow
	Project string // organización/proyecto
}

func (s *Server) allQuestionsPage(w http.ResponseWriter, r *http.Request, u store.User) {
	pg := s.pageFor(w, r, u, "Preguntas", "preguntas", Crumb{Label: "Preguntas"})
	if kind, text := s.takeFlash(w, r); text != "" {
		pg.Flash, pg.FlashKind = text, kind
	}
	vm := AllQuestionsVM{Page: pg}
	if err := s.loadAllQuestions(r.Context(), &u, &vm); err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer las preguntas", err.Error())
		return
	}
	s.render(w, r, http.StatusOK, allQuestionsView(vm))
}

// loadAllQuestions llena vm. Los permisos se miran solo en los proyectos que tienen algo esperando, antes de cortar la lista:
// lo de un proyecto ajeno no ocupa sitio.
func (s *Server) loadAllQuestions(ctx context.Context, u *store.User, vm *AllQuestionsVM) error {
	projects, ids := s.visibleProjects(ctx, u)
	if len(ids) == 0 {
		return nil
	}
	now := pgtype.Timestamptz{Time: time.Now(), Valid: true}
	waiting, err := s.q.QuestionProjectsWaiting(ctx, store.QuestionProjectsWaitingParams{Projects: ids, Now: now})
	if err != nil || len(waiting) == 0 {
		return err
	}
	busy := make(map[uuid.UUID]bool, len(waiting))
	for _, id := range waiting {
		busy[id] = true
	}
	refs := map[uuid.UUID]ProjectRef{}
	var member, manages []uuid.UUID
	managed := map[uuid.UUID]bool{}
	for _, p := range projects {
		if !busy[p.ID] || !s.isMember(ctx, p, u) {
			continue
		}
		org, err := s.q.GetOrg(ctx, p.OrgID)
		if err != nil {
			return err
		}
		ref := ProjectRef{Org: org, Project: p}
		refs[p.ID] = ref
		member = append(member, p.ID)
		if s.can(ctx, u, authz.ProjectLand, ref) {
			managed[p.ID] = true
			manages = append(manages, p.ID)
		}
	}
	if len(member) == 0 {
		return nil
	}
	rows, err := s.q.QuestionsWaitingAcross(ctx, store.QuestionsWaitingAcrossParams{UserID: u.ID, Projects: member, Manages: manages,
		Now: now, MaxRows: allQuestionsMax + 1})
	if err != nil {
		return err
	}
	vm.More = len(rows) > allQuestionsMax
	for _, x := range rows[:min(len(rows), allQuestionsMax)] {
		ref := refs[x.ProjectID]
		q := issues.Question{ID: x.ID, Agent: x.Agent, Text: x.Question, Options: x.Options, Issue: int(x.Number), Path: x.Path,
			Blocked: x.Blocked, Hidden: x.Hidden, State: issues.QuestionWaiting, Owner: x.Owner, CreatedAt: x.CreatedAt.Time,
			ExpiresAt: x.ExpiresAt.Time}
		row := AllQuestionRow{Project: ref.Org.Slug + "/" + ref.Project.Slug, QuestionRow: QuestionRow{Question: q,
			CanAnswer: s.answerer(ctx, ref, u, q.Owner, managed[x.ProjectID]).CanAnswer(q)}}
		if x.Mine {
			vm.Mine = append(vm.Mine, row)
		} else {
			vm.Others = append(vm.Others, row)
		}
	}
	return nil
}
