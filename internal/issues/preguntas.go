package issues

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/claves"
	"jighub/internal/conv"
	"jighub/internal/db"
	"jighub/internal/idioma"
	"jighub/internal/notify"
	"jighub/internal/purgados"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/tope"
)

// questionsSpent es ErrQuestionLimit por el tope de 24 horas: dice cuándo vuelve a caber (tope.RetryIn).
type questionsSpent struct {
	msg  string
	wait time.Duration
}

func (e questionsSpent) Error() string          { return e.msg }
func (e questionsSpent) Unwrap() error          { return ErrQuestionLimit }
func (e questionsSpent) RetryIn() time.Duration { return e.wait }

// Preguntas de los agentes (docs/diseno/PREGUNTAS-DE-AGENTES.md): un agente pide una decisión, una persona la responde y el
// agente vuelve a preguntar hasta tener respuesta. Quién pregunta lo decide QueueTaker, como en la cola. Lo que escribe cada
// parte se guarda ya sin texto oculto y se pinta siempre como texto, sin markdown. Los permisos de proyecto los deciden la web
// y la API; aquí va la regla que no depende de la ruta: un agente no responde (AnswerQuestion).
//
// Con «si nadie contesta antes de X, haré esto» (IfNoAnswer), al vencer la pregunta queda como vencida y el agente sigue por
// su cuenta. Eso no es una respuesta ni una aprobación: nada que pida a una persona (zonas, retenidos, despliegues, topes,
// secretos) mira las preguntas. La persona lo ve y puede darlo por visto (ReviewQuestion) o corregirlo (AnswerQuestion).
//
// No publica ningún evento en el hilo de actividad, que ve más gente que los miembros. El aviso se escribe directo a quien
// responde por el agente. A los webhooks que las marcaron llega sin nada de lo escrito (OnQuestion).

const (
	QuestionTTL         = 72 * time.Hour // de fábrica; cada proyecto puede cambiar el plazo y los topes (preguntas_ajustes.go)
	QuestionMaxText     = 1000
	QuestionMaxOption   = 120
	QuestionMaxAnswer   = 2000
	questionMaxPath     = 300
	QuestionMaxFallback = 500
	QuestionMinWait     = 5 * time.Minute // el plazo más corto que puede poner un agente
	// ProceededShown es cuánto sigue a la vista lo que un agente hizo sin respuesta y nadie ha mirado.
	ProceededShown       = 30 * 24 * time.Hour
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
	ErrNoQuestion      = idioma.NuevoError(textos.IssuesEPreguntaNoExiste)
	ErrQuestionClosed  = idioma.NuevoError(textos.IssuesEPreguntaCerrada)
	ErrNotAnswerer     = idioma.NuevoError(textos.IssuesEQuienResponde)
	ErrNotAsker        = errors.New("solo la retira quien la hizo")
	ErrAnswerText      = idioma.NuevoError(textos.IssuesERespuesta)
	ErrQuestionElse    = errors.New("lo que harás si nadie contesta va en hasta 500 caracteres")
	ErrQuestionWait    = errors.New("el plazo propio es de 5 minutos o más y va con lo que harás si nadie contesta")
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
	IfNoAnswer string    // lo que el agente anunció que haría si nadie contestaba: texto ajeno
	ReviewedAt time.Time // una persona miró lo que hizo sin respuesta
}

// Proceeded dice si venció sin respuesta a tiempo y el agente siguió con lo que había anunciado. Answer, si la hay, es la
// corrección que llegó después.
func (x Question) Proceeded() bool { return x.State == QuestionExpired && x.IfNoAnswer != "" }

// Correctable dice si una persona aún puede contestar tarde para corregirlo.
func (x Question) Correctable() bool { return x.Proceeded() && x.Answer == "" }

// AskInput es lo que dice el agente.
type AskInput struct {
	Text    string
	Options []string
	Issue   int
	Path    string
	Blocked bool
	// IfNoAnswer es lo que hará si nadie contesta; vacío, nada anunciado. Wait acorta el plazo del proyecto (0: el del
	// proyecto) y pide IfNoAnswer.
	IfNoAnswer string
	Wait       time.Duration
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
	return redactText(strings.Join(out, "\n")), hidden
}

// redactText tapa las claves de un texto de varias líneas. Con tantas que no se pueden mirar todas, no se enseña nada de él.
func redactText(s string) string {
	out, ok := claves.RedactFile(s)
	if !ok {
		return claves.Mask
	}
	return out
}

// RedactText es redactText para quien lee las filas guardadas sin pasar por este paquete.
func RedactText(s string) string { return redactText(s) }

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
		opts = append(opts, claves.Redact(clean))
	}
	if len(opts) == 1 {
		return in, false, ErrQuestionOptions
	}
	in.Options = opts
	path, h := VisibleLine(in.Path)
	in.Path, hidden = path, hidden || h
	if utf8.RuneCountInString(in.IfNoAnswer) > 4*QuestionMaxFallback {
		return in, false, ErrQuestionElse
	}
	in.IfNoAnswer, h = questionText(in.IfNoAnswer)
	hidden = hidden || h
	if utf8.RuneCountInString(in.IfNoAnswer) > QuestionMaxFallback {
		return in, false, ErrQuestionElse
	}
	if in.Wait != 0 && (in.Wait < QuestionMinWait || in.IfNoAnswer == "") {
		return in, false, ErrQuestionWait
	}
	return in, hidden, nil
}

func questionSubject(id uuid.UUID) string { return "pregunta " + id.String() }

// lockQuestions es el cierre de las preguntas de un proyecto: con él los topes son exactos.
func lockQuestions(ctx context.Context, q *store.Queries, p conv.Project) error {
	return q.LockIssueRelations(ctx, "preguntas:"+p.ID.String())
}

// expireQuestions caduca lo que pasó su plazo, antes de cada lectura o escritura (y en la pasada de avisos).
func (s *Service) expireQuestions(ctx context.Context, p conv.Project) error {
	ctx = db.Mantenimiento(ctx)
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
		limits, err := questionLimits(ctx, q, p.ID)
		if err != nil {
			return err
		}
		now := s.Now()
		n, err := q.QuestionCounts(ctx, store.QuestionCountsParams{ProjectID: p.ID, Agent: t.Agent, Owner: t.Owner, Since: queueTime(now.Add(-24 * time.Hour))})
		if err != nil {
			return err
		}
		switch {
		case n.ByAgent >= int64(limits.PerAgent):
			return &tope.Lleno{Name: "questions_waiting_agent", Limit: int64(limits.PerAgent), Used: n.ByAgent, How: "Se libera al responderse, retirarse o vencer alguna.",
				Err: fmt.Errorf("%w (%s ya tiene %d; el tope por agente es %d)", ErrQuestionLimit, t.Agent, n.ByAgent, limits.PerAgent)}
		case n.ByOwner >= int64(limits.PerOwner):
			return &tope.Lleno{Name: "questions_waiting_owner", Limit: int64(limits.PerOwner), Used: n.ByOwner, How: "Se libera al responderse, retirarse o vencer alguna.",
				Err: fmt.Errorf("%w (tus agentes ya tienen %d en este proyecto; el tope es %d)", ErrQuestionLimit, n.ByOwner, limits.PerOwner)}
		case n.Total >= int64(limits.PerProject):
			return &tope.Lleno{Name: "questions_waiting_project", Limit: int64(limits.PerProject), Used: n.Total, How: "Se libera al responderse, retirarse o vencer alguna.",
				Err: fmt.Errorf("%w (este proyecto ya tiene %d; el tope es %d)", ErrQuestionLimit, n.Total, limits.PerProject)}
		case n.Recent >= int64(limits.PerDayOwner):
			oldest, err := q.OldestQuestionSince(ctx, store.OldestQuestionSinceParams{ProjectID: p.ID, Owner: t.Owner, Since: queueTime(now.Add(-24 * time.Hour))})
			if err != nil {
				return err
			}
			wait := max(oldest.Time.Add(24*time.Hour).Sub(now), time.Second)
			return &tope.Lleno{Name: "questions_per_day", Limit: int64(limits.PerDayOwner), Used: n.Recent, Err: questionsSpent{fmt.Sprintf("tus agentes llegaron al máximo de %d preguntas en 24 horas en este proyecto (retirar una no devuelve el cupo): vuelve a intentarlo dentro de %s", limits.PerDayOwner, tope.Wait(wait)), wait}}
		}
		expires := now.Add(time.Duration(limits.Hours) * time.Hour)
		if in.Wait > 0 && now.Add(in.Wait).Before(expires) { // más largo que el del proyecto no se puede
			expires = now.Add(in.Wait)
		}
		id, err := q.QuestionInsert(ctx, store.QuestionInsertParams{ProjectID: p.ID, Agent: t.Agent, Asker: t.Actor.UserID, Owner: t.Owner,
			Question: in.Text, Options: in.Options, IssueID: issue, Path: in.Path, Blocked: in.Blocked, Hidden: hidden,
			Fallback: in.IfNoAnswer, CreatedAt: queueTime(now), ExpiresAt: queueTime(expires)})
		if err != nil {
			return err
		}
		if issue != nil && in.Blocked {
			// Con el plazo de la pregunta queda además el de la cola para recoger el final.
			queue, err := queueLimits(ctx, q, p.ID)
			if err != nil {
				return err
			}
			if err := q.QuestionHoldLease(ctx, store.QuestionHoldLeaseParams{IssueID: *issue, HolderUser: *t.Actor.UserID, Holder: t.Agent,
				Until: queueTime(expires.Add(queue.Lease()))}); err != nil {
				return err
			}
		}
		out = Question{ID: id, Agent: t.Agent, Text: in.Text, Options: in.Options, Issue: in.Issue, Path: in.Path, Blocked: in.Blocked,
			Hidden: hidden, State: QuestionWaiting, Asker: t.Actor.UserID, Owner: t.Owner, CreatedAt: now, ExpiresAt: expires,
			IfNoAnswer: in.IfNoAnswer}
		return s.noticeQuestion(ctx, q, p, out)
	})
	if err != nil {
		return Question{}, err
	}
	if s.OnQuestion != nil {
		s.OnQuestion(ctx, p, out, *t.Actor.UserID)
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
	body := x.Text
	if x.IfNoAnswer != "" {
		body += "\n\nSi nadie contesta antes del " + x.ExpiresAt.UTC().Format("2006-01-02 15:04 UTC") + ", dice que hará esto:\n" + x.IfNoAnswer
	}
	// «correo»: es algo dirigido a quien lo recibe; sale por correo salvo que apague las respuestas. Con «opciones», el correo
	// lleva un enlace por cada una.
	extra := map[string]any{"correo": notify.CatReply, "por": x.Agent}
	if len(x.Options) > 0 {
		extra["opciones"] = x.Options
	}
	detail, err := json.Marshal(extra)
	if err != nil {
		return err
	}
	pid := p.ID
	for _, u := range people {
		if s.CanUserRead != nil && !s.CanUserRead(ctx, u, p.ID) {
			continue
		}
		if _, err := q.InsertNotification(ctx, store.InsertNotificationParams{UserID: u, ProjectID: &pid, Kind: string(notify.KindQuestion),
			Urgency: string(notify.Immediate), Subject: questionSubject(x.ID), Title: title + ": " + line, Body: body,
			Href: "/" + p.OrgSlug + "/" + p.Slug + "/preguntas#p-" + x.ID.String(), Detail: detail}); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) listQuestions(ctx context.Context, p conv.Project, id *uuid.UUID, agent string, onIssue int) ([]Question, error) {
	if err := s.expireQuestions(ctx, p); err != nil {
		return nil, err
	}
	rows, err := s.q.QuestionList(ctx, store.QuestionListParams{ProjectID: p.ID, ID: id, Agent: agent, OnIssue: int32(onIssue), MaxRows: questionsListed})
	if err != nil {
		return nil, err
	}
	out := make([]Question, len(rows))
	for k, r := range rows {
		out[k] = Question{ID: r.ID, Agent: r.Agent, Text: redactText(r.Question), Options: RedactAll(r.Options), Issue: int(r.Number), Path: r.Path, Blocked: r.Blocked,
			Hidden: r.Hidden, State: r.State, Answer: redactText(r.Answer), AnsweredBy: r.AnsweredHandle, Asker: r.Asker, Owner: r.Owner,
			CreatedAt: r.CreatedAt.Time, ExpiresAt: r.ExpiresAt.Time, ClosedAt: r.ClosedAt.Time, IfNoAnswer: redactText(r.Fallback),
			ReviewedAt: r.ReviewedAt.Time}
	}
	return out, nil
}

// answersShown son las respuestas sobre un issue que se entregan a quien lo toma.
const answersShown = 5

// AnswersOn son las preguntas sobre un issue que una persona contestó (también las corregidas tras vencer), las más recientes.
// Los permisos los decide quien llama.
func (s *Service) AnswersOn(ctx context.Context, p conv.Project, number int) ([]Question, error) {
	list, err := s.listQuestions(ctx, p, nil, "", number)
	if err != nil {
		return nil, err
	}
	return list[:min(len(list), answersShown)], nil
}

// AnswersText es lo que se añade al encargo de quien toma un issue sobre el que ya se preguntó; "" si nadie contestó nada.
func AnswersText(list []Question) string { return AnswersTextIn(textos.IssuesEEspanol(), list) }

// AnswersTextIn es AnswersText en el idioma de ctx.
func AnswersTextIn(ctx context.Context, list []Question) string {
	if len(list) == 0 {
		return ""
	}
	var b strings.Builder
	for _, x := range list {
		fmt.Fprintf(&b, "%s\n  %s\n", textos.EncargoPregunto.T(ctx, x.Agent, x.Text), textos.EncargoContesto.T(ctx, x.AnsweredBy, x.Answer))
	}
	return "\n" + textos.EncargoRespuestas.T(ctx) + "\n\n" + EnvelopeIn(ctx, b.String())
}

// Questions lista las preguntas de un proyecto, lo que espera primero; con agent, solo las suyas.
func (s *Service) Questions(ctx context.Context, p conv.Project, agent string) ([]Question, error) {
	return s.listQuestions(ctx, p, nil, agent, 0)
}

// Question es una pregunta del proyecto.
func (s *Service) Question(ctx context.Context, p conv.Project, id uuid.UUID) (Question, error) {
	list, err := s.listQuestions(ctx, p, &id, "", 0)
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

// AnswerQuestion responde: con una de las opciones (option, desde 1; 0 ninguna), con texto libre o con las dos. A una que
// venció y el agente siguió con lo anunciado, la corrige: sigue como vencida y la respuesta queda como corrección.
func (s *Service) AnswerQuestion(ctx context.Context, p conv.Project, id uuid.UUID, a Answerer, option int, text string) error {
	x, err := s.Question(ctx, p, id)
	if err != nil {
		return err
	}
	if !a.CanAnswer(x) {
		return ErrNotAnswerer
	}
	late := x.Correctable()
	if x.State != QuestionWaiting && !late {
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
	if err := s.closeQuestion(ctx, p, id, func(ctx context.Context, q *store.Queries, now pgtype.Timestamptz) (int64, error) {
		if late {
			return q.QuestionCorrect(ctx, store.QuestionCorrectParams{ProjectID: p.ID, ID: id, Answer: answer, ByUser: a.User, Now: now})
		}
		return q.QuestionAnswer(ctx, store.QuestionAnswerParams{ProjectID: p.ID, ID: id, Answer: answer, AnsweredBy: a.User, Now: now})
	}); err != nil {
		return err
	}
	// Ya está respondida: un fallo al avisar al agente no se le devuelve a quien respondió.
	if x.Asker != nil && *x.Asker != a.User {
		title := "Te respondieron: "
		if late {
			title = "Corrigen lo que hiciste sin respuesta: "
		}
		if err := s.tellAsker(ctx, p, x, title, answer); err != nil {
			slog.WarnContext(ctx, "preguntas: no se pudo avisar a quien preguntó", "proyecto", p.Slug, "pregunta", x.ID, "error", err)
		}
	}
	if s.OnQuestion != nil {
		x.State, x.Answer = QuestionAnswered, answer
		s.OnQuestion(ctx, p, x, a.User)
	}
	return nil
}

// ReviewQuestion da por visto lo que un agente hizo sin respuesta: deja de salir en lo que espera a la persona. No le dice
// nada al agente, y no es una respuesta ni una aprobación. Puede quien podría haber contestado.
func (s *Service) ReviewQuestion(ctx context.Context, p conv.Project, id uuid.UUID, a Answerer) error {
	x, err := s.Question(ctx, p, id)
	if err != nil {
		return err
	}
	if !a.CanAnswer(x) {
		return ErrNotAnswerer
	}
	if !x.Proceeded() || !x.ReviewedAt.IsZero() {
		return ErrQuestionClosed
	}
	return s.closeQuestion(ctx, p, id, func(ctx context.Context, q *store.Queries, now pgtype.Timestamptz) (int64, error) {
		return q.QuestionReview(ctx, store.QuestionReviewParams{ProjectID: p.ID, ID: id, ByUser: a.User, Now: now})
	})
}

// tellAsker deja la respuesta en los avisos del agente que preguntó, por si no se quedó esperándola: los lee por la API, MCP o
// jh. Una persona que preguntó con su propio token ya los tiene como responsable.
func (s *Service) tellAsker(ctx context.Context, p conv.Project, x Question, title, answer string) error {
	u, err := s.q.GetUser(ctx, *x.Asker)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && u.Kind != "agent" {
		return nil
	} else if err != nil {
		return err
	}
	if s.CanUserRead != nil && !s.CanUserRead(ctx, u.ID, p.ID) {
		return nil
	}
	line := []rune(strings.ReplaceAll(answer, "\n", " "))
	if len(line) > 120 {
		line = append(line[:120], '…')
	}
	pid := p.ID
	_, err = s.q.InsertNotification(ctx, store.InsertNotificationParams{UserID: u.ID, ProjectID: &pid, Kind: string(notify.KindQuestion),
		Urgency: string(notify.Immediate), Subject: questionSubject(x.ID), Title: title + string(line), Body: answer,
		Href: "/" + p.OrgSlug + "/" + p.Slug + "/preguntas#p-" + x.ID.String(), Detail: []byte("{}")})
	return err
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

// EraseQuestion elimina para siempre una pregunta, con su respuesta y sus avisos, y la anota en la lista de lo eliminado para
// que un respaldo anterior no la devuelva. Si esperaba y tenía parado a su agente, lo que él tomó vuelve a su plazo de siempre.
// Los correos ya enviados no se recogen. Quién puede lo decide quien llama.
func (s *Service) EraseQuestion(ctx context.Context, p conv.Project, id uuid.UUID) error {
	x, err := s.Question(ctx, p, id)
	if err != nil {
		return err
	}
	return s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		if err := q.LockIssueRelations(ctx, "cola:"+p.ID.String()); err != nil {
			return err
		}
		if err := lockQuestions(ctx, q, p); err != nil {
			return err
		}
		if x.State == QuestionWaiting { // antes de borrarla: la consulta parte de su fila
			queue, err := queueLimits(ctx, q, p.ID)
			if err != nil {
				return err
			}
			if err := q.QuestionReleaseLease(ctx, store.QuestionReleaseLeaseParams{ID: id, Until: queueTime(s.Now().Add(queue.Lease()))}); err != nil {
				return err
			}
		}
		n, err := q.QuestionDelete(ctx, store.QuestionDeleteParams{ProjectID: p.ID, ID: id})
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrNoQuestion
		}
		if err := q.QuestionNoticesDelete(ctx, store.QuestionNoticesDeleteParams{ProjectID: p.ID, Subject: questionSubject(id)}); err != nil {
			return err
		}
		return s.conv.Purged.Record(ctx, q, purgados.NewRow(purgados.Question, p.ID, id)) // lo último antes de confirmar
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
		queue, err := queueLimits(ctx, q, p.ID)
		if err != nil {
			return err
		}
		return q.QuestionReleaseLease(ctx, store.QuestionReleaseLeaseParams{ID: id, Until: queueTime(now.Add(queue.Lease()))})
	})
}

// RedactAll tapa las claves de cada opción de una pregunta guardada.
func RedactAll(in []string) []string {
	out := make([]string, len(in))
	for i, s := range in {
		out[i] = claves.Redact(s)
	}
	return out
}
