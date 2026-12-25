package web

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/authz"
	"jighub/internal/claves"
	"jighub/internal/community"
	"jighub/internal/issues"
	"jighub/internal/secciones"
	"jighub/internal/store"
	"jighub/internal/web/vistas/vbase"
	"jighub/internal/web/vistas/vtrabajo"
)

// «Preguntas» (/preguntas): lo que esperan los agentes en todos los proyectos de quien mira, para contestarlo de corrido
// (docs/diseno/PREGUNTAS-DE-AGENTES.md). Solo sale lo que esa persona puede contestar, y cada respuesta entra por la ruta de
// su proyecto (questionAnswer), con los mismos permisos. Con «Contestar varias» (?varias=1) se envían juntas a POST /preguntas,
// que comprueba una por una lo mismo que la ruta del proyecto.

func init() {
	cuentasRoutes = append(cuentasRoutes, func(s *Server, g, _ *http.ServeMux) {
		g.HandleFunc("GET /preguntas", s.needUser(s.allQuestionsPage))
		g.HandleFunc("POST /preguntas", s.needUser(s.allQuestionsAnswer))
	})
}

func (s *Server) allQuestionsPage(w http.ResponseWriter, r *http.Request, u store.User) {
	pg := s.pageFor(w, r, u, "Preguntas", "preguntas", vbase.Crumb{Label: "Preguntas"})
	if kind, text := s.takeFlash(w, r); text != "" {
		pg.Flash, pg.FlashKind = text, kind
	}
	vm := vtrabajo.AllQuestionsVM{Page: pg, Batch: r.URL.Query().Get("varias") == "1"}
	if err := s.loadAllQuestions(r.Context(), &u, &vm); err != nil {
		s.fail(w, r, http.StatusInternalServerError, "No pudimos leer las preguntas", err.Error())
		return
	}
	s.render(w, r, http.StatusOK, vtrabajo.AllQuestionsView(vm))
}

// loadAllQuestions llena vm. Los permisos se miran solo en los proyectos que tienen algo, antes de cortar la lista: lo de un
// proyecto ajeno no ocupa sitio.
func (s *Server) loadAllQuestions(ctx context.Context, u *store.User, vm *vtrabajo.AllQuestionsVM) error {
	projects, ids := s.visibleProjects(ctx, u)
	if len(ids) == 0 {
		return nil
	}
	now := pgtype.Timestamptz{Time: time.Now(), Valid: true}
	since := pgtype.Timestamptz{Time: now.Time.Add(-issues.ProceededShown), Valid: true}
	waiting, err := s.q.QuestionProjectsWaiting(ctx, store.QuestionProjectsWaitingParams{Projects: ids, Now: now})
	if err != nil {
		return err
	}
	proceeded, err := s.q.QuestionProjectsProceeded(ctx, store.QuestionProjectsProceededParams{Projects: ids, Since: since})
	if err != nil {
		return err
	}
	busy := map[uuid.UUID]bool{}
	for _, id := range slices.Concat(waiting, proceeded) {
		busy[id] = true
	}
	if len(busy) == 0 {
		return nil
	}
	refs := map[uuid.UUID]vbase.ProjectRef{}
	var member, manages []uuid.UUID
	managed := map[uuid.UUID]bool{}
	orgs := map[uuid.UUID]store.Organization{}
	for _, p := range projects {
		if !busy[p.ID] || !s.isMember(ctx, p, u) {
			continue
		}
		org, ok := orgs[p.OrgID]
		if !ok {
			if org, err = s.q.GetOrg(ctx, p.OrgID); err != nil {
				return err
			}
			orgs[p.OrgID] = org
		}
		ref := vbase.ProjectRef{Org: org, Project: p}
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
	row := func(project uuid.UUID, q issues.Question) vtrabajo.AllQuestionRow {
		ref := refs[project]
		return vtrabajo.AllQuestionRow{Project: ref.Org.Slug + "/" + ref.Project.Slug, ProjectID: project, QuestionRow: vbase.QuestionRow{Question: q,
			CanAnswer: s.answerer(ctx, ref, u, q.Owner, managed[project]).CanAnswer(q)}}
	}
	rows, err := s.q.QuestionsWaitingAcross(ctx, store.QuestionsWaitingAcrossParams{UserID: u.ID, Projects: member, Manages: manages,
		Now: now, MaxRows: vtrabajo.AllQuestionsMax + 1})
	if err != nil {
		return err
	}
	vm.More = len(rows) > vtrabajo.AllQuestionsMax
	for _, x := range rows[:min(len(rows), vtrabajo.AllQuestionsMax)] {
		q := issues.Question{ID: x.ID, Agent: x.Agent, Text: claves.Redact(x.Question), Options: issues.RedactAll(x.Options), Issue: int(x.Number), Path: x.Path,
			Blocked: x.Blocked, Hidden: x.Hidden, State: issues.QuestionWaiting, Owner: x.Owner, CreatedAt: x.CreatedAt.Time,
			ExpiresAt: x.ExpiresAt.Time, IfNoAnswer: claves.Redact(x.Fallback)}
		if x.Mine {
			vm.Mine = append(vm.Mine, row(x.ProjectID, q))
		} else {
			vm.Others = append(vm.Others, row(x.ProjectID, q))
		}
	}
	gone, err := s.q.QuestionsProceededAcross(ctx, store.QuestionsProceededAcrossParams{UserID: u.ID, Projects: member, Manages: manages,
		Since: since, MaxRows: vtrabajo.AllQuestionsMax})
	if err != nil {
		return err
	}
	for _, x := range gone {
		vm.Proceeded = append(vm.Proceeded, row(x.ProjectID, issues.Question{ID: x.ID, Agent: x.Agent, Text: claves.Redact(x.Question), Options: issues.RedactAll(x.Options),
			Issue: int(x.Number), Path: x.Path, Blocked: x.Blocked, Hidden: x.Hidden, State: issues.QuestionExpired, Owner: x.Owner,
			CreatedAt: x.CreatedAt.Time, ExpiresAt: x.ExpiresAt.Time, ClosedAt: x.ClosedAt.Time, IfNoAnswer: claves.Redact(x.Fallback)}))
	}
	return nil
}

// batchItem es una respuesta del envío conjunto, ya con su proyecto.
type batchItem struct {
	ref    vbase.ProjectRef
	Id     uuid.UUID `json:"-"`
	option int
	text   string
}

// allQuestionsAnswer contesta varias de golpe. Cada una pasa lo mismo que en la ruta de su proyecto (mayAnswerIn y las reglas de
// AnswerQuestion: solo una persona con sesión que pueda); la que se deja en blanco sigue esperando. Las políticas de entrada de
// cada organización se miran todas antes de contestar ninguna.
func (s *Server) allQuestionsAnswer(w http.ResponseWriter, r *http.Request, u store.User) {
	ctx := r.Context()
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	if err := r.ParseForm(); err != nil {
		s.fail(w, r, http.StatusBadRequest, "No pudimos leer las respuestas", "El envío es demasiado grande o llegó incompleto.")
		return
	}
	visible, _ := s.visibleProjects(ctx, &u)
	byID := make(map[uuid.UUID]store.Project, len(visible))
	for _, p := range visible {
		byID[p.ID] = p
	}
	var items []batchItem
	orgs := map[uuid.UUID]store.Organization{}
	left := 0 // las que no se pudieron
	asked := r.PostForm["q"]
	for _, raw := range asked[:min(len(asked), vtrabajo.AllQuestionsMax)] {
		option, _ := strconv.Atoi(r.PostForm.Get("opcion-" + raw))
		text := r.PostForm.Get("respuesta-" + raw)
		if option == 0 && strings.TrimSpace(text) == "" {
			continue
		}
		id, err := uuid.Parse(raw)
		project, perr := uuid.Parse(r.PostForm.Get("proyecto-" + raw))
		p, ok := byID[project]
		if err != nil || perr != nil || !ok {
			left++
			continue
		}
		org, ok := orgs[p.OrgID]
		if !ok {
			if org, err = s.q.GetOrg(ctx, p.OrgID); err != nil {
				s.fail(w, r, http.StatusInternalServerError, "No pudimos guardar las respuestas", err.Error())
				return
			}
			if s.strongAuthWall(w, r, org, actorOf(&u)) {
				return
			}
			orgs[p.OrgID] = org
		}
		items = append(items, batchItem{ref: vbase.ProjectRef{Org: org, Project: p}, Id: id, option: option, text: text})
	}
	done := 0
	for _, it := range items {
		if !s.mayAnswerIn(ctx, it.ref, u) {
			left++
			continue
		}
		p := convProject(it.ref)
		q, err := s.issues.Question(ctx, p, it.Id)
		if err == nil {
			a := s.answerer(ctx, it.ref, &u, q.Owner, s.can(ctx, &u, authz.ProjectLand, it.ref))
			err = s.issues.AnswerQuestion(ctx, p, it.Id, a, it.option, it.text)
		}
		switch {
		case err == nil:
			done++
		case errors.Is(err, issues.ErrNoQuestion), errors.Is(err, issues.ErrNotAnswerer), errors.Is(err, issues.ErrAnswerText),
			errors.Is(err, issues.ErrQuestionClosed):
			left++
		default:
			s.fail(w, r, http.StatusInternalServerError, "No pudimos guardar todas las respuestas",
				"Se guardaron "+strconv.Itoa(done)+". "+err.Error())
			return
		}
	}
	switch {
	case done+left == 0:
		s.avisoSet(w, "aviso", "No contestaste ninguna.")
	case left == 0:
		s.avisoSet(w, "ok", "Respuestas enviadas: "+strconv.Itoa(done)+".")
	default:
		s.avisoSet(w, "aviso", "Respuestas enviadas: "+strconv.Itoa(done)+". Sin enviar: "+strconv.Itoa(left)+
			" (ya no esperaban, no puedes contestarlas o el texto era demasiado largo).")
	}
	http.Redirect(w, r, vtrabajo.AllQuestionsPath, http.StatusSeeOther)
}

// mayAnswerIn repite para el envío conjunto lo que la ruta de un proyecto comprueba antes de escribir (project, mayWrite con
// project.comment): sección, archivado, miembro, permiso, bloqueos y límites de interacción.
func (s *Server) mayAnswerIn(ctx context.Context, ref vbase.ProjectRef, u store.User) bool {
	p := ref.Project
	if secciones.Off(p, secciones.Issues) || p.ArchivedAt.Valid || p.JigdDoubtMs != nil || !s.isMember(ctx, p, &u) ||
		!s.can(ctx, &u, authz.ProjectComment, ref) {
		return false
	}
	if blocked, err := s.com.BlockedInProject(ctx, p.ID, u); err != nil || blocked {
		return false
	}
	member, maintainer := s.comAccess(ctx, u, p)
	return maintainer || s.com.GateAs(ctx, p, u, community.ActComment, member) == nil
}
