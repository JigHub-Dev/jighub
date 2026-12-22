package issues

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/conv"
	"jighub/internal/notify"
	"jighub/internal/store"
)

// Preguntas de los agentes (docs/diseno/PREGUNTAS-DE-AGENTES.md): un agente pide una decisión, una persona la responde y el
// agente vuelve a preguntar hasta tener respuesta. Quién pregunta lo decide QueueTaker, como en la cola. Lo que escribe cada
// parte se guarda ya sin texto oculto y se pinta siempre como texto, sin markdown. Los permisos de proyecto los deciden la web
// y la API; aquí va la regla que no depende de la ruta: un agente no responde (AnswerQuestion).
//
// No publica ningún evento: el hilo de actividad y los webhooks los ve más gente que los miembros. El aviso se escribe directo
// a quien responde por el agente.

const (
	QuestionTTL          = 72 * time.Hour
	QuestionMaxText      = 1000
	QuestionMaxOption    = 120
	QuestionMaxAnswer    = 2000
	questionMaxPath      = 300
	QuestionsPerAgent    = 5   // esperando a la vez, de un agente en un proyecto
	QuestionsPerOwner    = 20  // esperando a la vez, de los agentes de un mismo responsable
	QuestionsPerProject  = 100 // esperando a la vez en un proyecto
	QuestionsPerDayOwner = 100 // hechas en 24 h por los agentes de un responsable: retirar no libera para volver a avisar sin fin
	questionsListed      = 150
)

// Estados de una pregunta.
const (
	QuestionWaiting   = "waiting"
	QuestionAnswered  = "answered"
	QuestionWithdrawn = "withdrawn"
	QuestionExpired   = "expired"
)

var (
	ErrQuestionText    = errors.New("escribe la pregunta: hasta 1000 caracteres")
	ErrQuestionOptions = errors.New("las opciones son de 2 a 4, distintas y de hasta 120 caracteres, o ninguna")
	ErrQuestionPath    = errors.New("la ruta es demasiado larga (hasta 300 caracteres)")
	ErrQuestionLimit   = errors.New("hay demasiadas preguntas sin responder: espera una respuesta o retira alguna")
	ErrNoQuestion      = errors.New("no existe esa pregunta")
	ErrQuestionClosed  = errors.New("esa pregunta ya no espera respuesta")
	ErrNotAnswerer     = errors.New("responde quien responde por el agente o quien gestiona issues, y siempre una persona")
	ErrNotAsker        = errors.New("solo la retira quien la hizo")
	ErrAnswerText      = errors.New("elige una opción o escribe la respuesta: hasta 2000 caracteres")
)

// Question es una pregunta de un agente.
type Question struct {
	ID         uuid.UUID
	Agent      string
	Text       string
	Options    []string
	Issue      int // 0: ninguno
	Path       string
	Blocked    bool // el agente está parado por ella
	Hidden     bool // se quitó texto oculto de lo que escribió
	State      string
	Answer     string
	AnsweredBy string
	Asker      *uuid.UUID
	Owner      uuid.UUID
	CreatedAt  time.Time
	ExpiresAt  time.Time
	ClosedAt   time.Time
}

// AskInput es lo que dice el agente.
type AskInput struct {
	Text    string
	Options []string
	Issue   int
	Path    string
	Blocked bool
}

// questionText deja un texto como se enseña: sin caracteres ocultos ni marcas apiladas y sin líneas en blanco.
func questionText(s string) (string, bool) {
	var out []string
	hidden := false
	for _, line := range strings.Split(strings.ReplaceAll(s, "\r\n", "\n"), "\n") {
		clean, h := VisibleLine(line)
		hidden = hidden || h
		if clean != "" {
			out = append(out, clean)
		}
	}
	return strings.Join(out, "\n"), hidden
}

// clean valida lo que dice el agente y lo deja como se guarda.
func (in AskInput) clean() (AskInput, bool, error) {
	switch {
	case len(in.Options) > 4:
		return in, false, ErrQuestionOptions
	case utf8.RuneCountInString(in.Path) > questionMaxPath:
		return in, false, ErrQuestionPath
	case utf8.RuneCountInString(in.Text) > 4*QuestionMaxText: // antes de limpiarlo: no se trabaja sobre un texto enorme
		return in, false, ErrQuestionText
	}
	var hidden bool
	in.Text, hidden = questionText(in.Text)
	if in.Text == "" || utf8.RuneCountInString(in.Text) > QuestionMaxText {
		return in, false, ErrQuestionText
	}
	opts := []string{}
	for _, o := range in.Options {
		clean, h := VisibleLine(o)
		hidden = hidden || h
		if clean == "" || utf8.RuneCountInString(clean) > QuestionMaxOption || slices.Contains(opts, clean) {
			return in, false, ErrQuestionOptions
		}
		opts = append(opts, clean)
	}
	if len(opts) == 1 {
		return in, false, ErrQuestionOptions
	}
	in.Options = opts
	path, h := VisibleLine(in.Path)
	in.Path, hidden = path, hidden || h
	return in, hidden, nil
}

func questionSubject(id uuid.UUID) string { return "pregunta " + id.String() }

// lockQuestions es el cierre de las preguntas de un proyecto: con él los topes son exactos.
func lockQuestions(ctx context.Context, q *store.Queries, p conv.Project) error {
	return q.LockIssueRelations(ctx, "preguntas:"+p.ID.String())
}

// expireQuestions caduca lo que pasó su plazo, antes de cada lectura o escritura (y en la pasada de avisos).
func (s *Service) expireQuestions(ctx context.Context, p conv.Project) error {
	pid := p.ID
	return s.q.QuestionsExpire(ctx, store.QuestionsExpireParams{ProjectID: &pid, Now: queueTime(s.Now())})
}

// Ask anota la pregunta de t y avisa a quien responde por él. Si el agente está parado y el issue es el que tiene tomado de
// la cola, su plazo se alarga mientras espera.
func (s *Service) Ask(ctx context.Context, p conv.Project, t Taker, in AskInput) (Question, error) {
	var out Question
	in, hidden, err := in.clean()
	if err != nil {
		return out, err
	}
	if t.Actor.UserID == nil || t.Agent == "" {
		return out, ErrQueueAgent
	}
	if err := s.expireQuestions(ctx, p); err != nil {
		return out, err
	}
	if in.Issue > 0 {
		if err := s.expireQueue(ctx, p); err != nil { // un plazo ya vencido no se revive
			return out, err
		}
	}
	err = s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		var issue *uuid.UUID
		if in.Issue > 0 {
			i, err := queueLock(ctx, q, p, in.Issue) // el orden de la cola: su cierre y la fila del issue
			if err != nil {
				return err
			}
			id := i.ID
			issue = &id
		}
		if err := lockQuestions(ctx, q, p); err != nil {
			return err
		}
		now := s.Now()
		n, err := q.QuestionCounts(ctx, store.QuestionCountsParams{ProjectID: p.ID, Agent: t.Agent, Owner: t.Owner, Since: queueTime(now.Add(-24 * time.Hour))})
		if err != nil {
			return err
		}
		switch {
		case n.ByAgent >= QuestionsPerAgent:
			return fmt.Errorf("%w (%s ya tiene %d)", ErrQuestionLimit, t.Agent, n.ByAgent)
		case n.ByOwner >= QuestionsPerOwner:
			return fmt.Errorf("%w (tus agentes ya tienen %d en este proyecto)", ErrQuestionLimit, n.ByOwner)
		case n.Total >= QuestionsPerProject:
			return fmt.Errorf("%w (este proyecto ya tiene %d)", ErrQuestionLimit, n.Total)
		case n.Recent >= QuestionsPerDayOwner:
			return fmt.Errorf("%w (tus agentes hicieron %d en las últimas 24 horas)", ErrQuestionLimit, n.Recent)
		}
		expires := now.Add(QuestionTTL)
		id, err := q.QuestionInsert(ctx, store.QuestionInsertParams{ProjectID: p.ID, Agent: t.Agent, Asker: t.Actor.UserID, Owner: t.Owner,
			Question: in.Text, Options: in.Options, IssueID: issue, Path: in.Path, Blocked: in.Blocked, Hidden: hidden,
			CreatedAt: queueTime(now), ExpiresAt: queueTime(expires)})
		if err != nil {
			return err
		}
		if issue != nil && in.Blocked {
			// Con el plazo de la pregunta queda además el de siempre para recoger el final.
			if err := q.QuestionHoldLease(ctx, store.QuestionHoldLeaseParams{IssueID: *issue, HolderUser: *t.Actor.UserID, Holder: t.Agent,
				Until: queueTime(expires.Add(QueueLease))}); err != nil {
				return err
			}
		}
		out = Question{ID: id, Agent: t.Agent, Text: in.Text, Options: in.Options, Issue: in.Issue, Path: in.Path, Blocked: in.Blocked,
			Hidden: hidden, State: QuestionWaiting, Asker: t.Actor.UserID, Owner: t.Owner, CreatedAt: now, ExpiresAt: expires}
		return s.noticeQuestion(ctx, q, p, out)
	})
	if err != nil {
		return Question{}, err
	}
	return out, nil
}

// noticeQuestion deja el aviso a quien responde por el agente: la persona, o los dueños de la organización responsable.
func (s *Service) noticeQuestion(ctx context.Context, q *store.Queries, p conv.Project, x Question) error {
	people := []uuid.UUID{x.Owner}
	if _, err := q.GetUser(ctx, x.Owner); errors.Is(err, pgx.ErrNoRows) {
		rows, err := q.ListOrgMemberIDs(ctx, x.Owner)
		if err != nil {
			return err
		}
		people = people[:0]
		for _, r := range rows {
			if r.Role == "owner" {
				people = append(people, r.UserID)
			}
		}
	} else if err != nil {
		return err
	}
	title := x.Agent + " pregunta"
	if x.Blocked {
		title += " (está parado)"
	}
	line := strings.ReplaceAll(x.Text, "\n", " ")
	if r := []rune(line); len(r) > 120 {
		line = string(r[:120]) + "…"
	}
	// «correo»: es algo dirigido a quien lo recibe; sale por correo salvo que apague las respuestas.
	detail, err := json.Marshal(map[string]any{"correo": notify.CatReply, "por": x.Agent})
	if err != nil {
		return err
	}
	pid := p.ID
	for _, u := range people {
		if s.CanUserRead != nil && !s.CanUserRead(ctx, u, p.ID) {
			continue
		}
		if _, err := q.InsertNotification(ctx, store.InsertNotificationParams{UserID: u, ProjectID: &pid, Kind: string(notify.KindQuestion),
			Urgency: string(notify.Immediate), Subject: questionSubject(x.ID), Title: title + ": " + line, Body: x.Text,
			Href: "/" + p.OrgSlug + "/" + p.Slug + "/preguntas#p-" + x.ID.String(), Detail: detail}); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) listQuestions(ctx context.Context, p conv.Project, id *uuid.UUID, agent string) ([]Question, error) {
	if err := s.expireQuestions(ctx, p); err != nil {
		return nil, err
	}
	rows, err := s.q.QuestionList(ctx, store.QuestionListParams{ProjectID: p.ID, ID: id, Agent: agent, MaxRows: questionsListed})
	if err != nil {
		return nil, err
	}
	out := make([]Question, len(rows))
	for k, r := range rows {
		out[k] = Question{ID: r.ID, Agent: r.Agent, Text: r.Question, Options: r.Options, Issue: int(r.Number), Path: r.Path, Blocked: r.Blocked,
			Hidden: r.Hidden, State: r.State, Answer: r.Answer, AnsweredBy: r.AnsweredHandle, Asker: r.Asker, Owner: r.Owner,
			CreatedAt: r.CreatedAt.Time, ExpiresAt: r.ExpiresAt.Time, ClosedAt: r.ClosedAt.Time}
	}
	return out, nil
}

// Questions lista las preguntas de un proyecto, lo que espera primero; con agent, solo las suyas.
func (s *Service) Questions(ctx context.Context, p conv.Project, agent string) ([]Question, error) {
	return s.listQuestions(ctx, p, nil, agent)
}

// Question es una pregunta del proyecto.
func (s *Service) Question(ctx context.Context, p conv.Project, id uuid.UUID) (Question, error) {
	list, err := s.listQuestions(ctx, p, &id, "")
	if err != nil {
		return Question{}, err
	}
	if len(list) == 0 {
		return Question{}, ErrNoQuestion
	}
	return list[0], nil
}

// Answerer es quien quiere responder.
type Answerer struct {
	User     uuid.UUID
	Human    bool // una persona en su sesión: ni una cuenta de agente ni un token
	Manages  bool // project.land en el proyecto
	OrgOwner bool // dueña de la organización que responde por el agente
}

// CanAnswer dice si a puede responder x. Que sea miembro del proyecto lo comprueba quien llama.
func (a Answerer) CanAnswer(x Question) bool {
	return a.Human && a.User != uuid.Nil && (a.Manages || a.OrgOwner || x.Owner == a.User)
}

// AnswerQuestion responde: con una de las opciones (option, desde 1; 0 ninguna), con texto libre o con las dos.
func (s *Service) AnswerQuestion(ctx context.Context, p conv.Project, id uuid.UUID, a Answerer, option int, text string) error {
	x, err := s.Question(ctx, p, id)
	if err != nil {
		return err
	}
	if !a.CanAnswer(x) {
		return ErrNotAnswerer
	}
	if x.State != QuestionWaiting {
		return ErrQuestionClosed
	}
	if utf8.RuneCountInString(text) > 4*QuestionMaxAnswer || option < 0 || option > len(x.Options) {
		return ErrAnswerText
	}
	answer, _ := questionText(text)
	if utf8.RuneCountInString(answer) > QuestionMaxAnswer {
		return ErrAnswerText
	}
	if option > 0 {
		answer = strings.TrimSpace(x.Options[option-1] + "\n" + answer)
	}
	if answer == "" {
		return ErrAnswerText
	}
	return s.closeQuestion(ctx, p, id, func(ctx context.Context, q *store.Queries, now pgtype.Timestamptz) (int64, error) {
		return q.QuestionAnswer(ctx, store.QuestionAnswerParams{ProjectID: p.ID, ID: id, Answer: answer, AnsweredBy: a.User, Now: now})
	})
}

// WithdrawQuestion la retira quien la hizo: la cuenta del token con que preguntó y, con agent, ese mismo nombre.
func (s *Service) WithdrawQuestion(ctx context.Context, p conv.Project, id, user uuid.UUID, agent string) error {
	x, err := s.Question(ctx, p, id)
	if err != nil {
		return err
	}
	if x.Asker == nil || *x.Asker != user || agent != "" && !strings.EqualFold(x.Agent, agent) {
		return ErrNotAsker
	}
	if x.State != QuestionWaiting {
		return ErrQuestionClosed
	}
	return s.closeQuestion(ctx, p, id, func(ctx context.Context, q *store.Queries, now pgtype.Timestamptz) (int64, error) {
		return q.QuestionWithdraw(ctx, store.QuestionWithdrawParams{ProjectID: p.ID, ID: id, Now: now})
	})
}

// closeQuestion cierra una pregunta que esperaba, apaga sus avisos y devuelve a su plazo de siempre lo que tenía tomado.
func (s *Service) closeQuestion(ctx context.Context, p conv.Project, id uuid.UUID, write func(context.Context, *store.Queries, pgtype.Timestamptz) (int64, error)) error {
	return s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		if err := q.LockIssueRelations(ctx, "cola:"+p.ID.String()); err != nil {
			return err
		}
		if err := lockQuestions(ctx, q, p); err != nil {
			return err
		}
		now := s.Now()
		n, err := write(ctx, q, queueTime(now))
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrQuestionClosed
		}
		if err := q.QuestionNoticesDone(ctx, store.QuestionNoticesDoneParams{ProjectID: p.ID, Subject: questionSubject(id)}); err != nil {
			return err
		}
		return q.QuestionReleaseLease(ctx, store.QuestionReleaseLeaseParams{ID: id, Until: queueTime(now.Add(QueueLease))})
	})
}
