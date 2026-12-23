package issues

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/conv"
	"jighub/internal/notify"
	"jighub/internal/store"
)

// Avisos de la cola (docs/diseno/COLA-DE-AGENTES.md): quien mantiene el proyecto y quien puso el issue se enteran cuando se
// suelta, caduca o agota sus intentos. Sin inundar: por persona y proyecto, un solo aviso abierto para lo que vuelve a la cola
// (va en los resúmenes) y uno por issue agotado, que es el que pide hacer algo. Nunca llevan lo escrito por quien lo tuvo: ese
// texto se puede borrar y no debe tener copias.

// QueuedWork es un issue que acaba de quedar para repartir. Nada de lo escrito en él: quien lo quiera lo lee con sus permisos.
type QueuedWork struct {
	Number   int
	Priority int
	Needs    []string
	By       uuid.UUID // quien lo puso
}

const queueNewSubject = "cola-nueva"

// Qué le pasó a una tarea de la cola (QueueMove.Kind).
const (
	MoveTaken     = "taken"      // un agente la tomó
	MoveReleased  = "released"   // la soltó quien la tenía
	MoveTakenBack = "taken_back" // una persona se la quitó
	MoveRelayed   = "relayed"    // la dejó a medias para que otro siga
	MoveExpired   = "expired"    // se le acabó el plazo
	MoveReverted  = "reverted"   // su cambio se revirtió: al acabar el plazo, o ya cerrado el issue (cola_vuelta.go)
	MoveRemoved   = "removed"    // salió de la cola sin cerrarse
	MoveUnmatched = "unmatched"  // ningún agente la puede tomar (cola_barrido.go)
	MoveCapped    = "capped"     // llegó a su tope de tokens declarados o de tiempo (cola_tope.go)
)

// Por qué nadie la puede tomar (QueueMove.Reason).
const (
	ReasonNobodyAsked = "nobody_asked" // ningún agente ha pedido tarea en 24 horas
	ReasonNoneCan     = "none_can"     // ninguno de los que han pedido sirve
)

// QueueMove es un movimiento de la cola, ya confirmado. Como en QueuedWork, nada de lo escrito: ni el título, ni el motivo, ni lo
// que se intentó.
type QueueMove struct {
	Number int
	Kind   string
	Agent  string    // nombre con que la tenía; "" si nadie
	By     uuid.UUID // cuenta que lo causó; cero: la propia cola
	// Tries y MaxTries son los intentos sin éxito y con cuántos espera a una persona; cero si no vienen al caso.
	Tries, MaxTries int
	Tx              uint64    // el cambio revertido; 0 si es de otro proyecto
	Until           time.Time // hasta cuándo es suya (MoveTaken)
	Reason          string    // ReasonNobodyAsked o ReasonNoneCan (MoveUnmatched)
	Cap             *QueueCap // el tope y lo que lleva (MoveCapped)
	Released        bool      // al llegar al tope se le quitó (MoveCapped)
}

func (s *Service) queueMoved(ctx context.Context, p conv.Project, m QueueMove) {
	if s.OnQueueMove != nil {
		s.OnQueueMove(ctx, p, m)
	}
}

// queueAdded avisa, ya confirmado el cambio, de que hay trabajo nuevo: a OnQueued (webhooks) y a quien encendió el aviso.
func (s *Service) queueAdded(ctx context.Context, p conv.Project, w QueuedWork) {
	if s.OnQueued != nil {
		s.OnQueued(ctx, p, w)
	}
	if err := s.queueNewNotice(ctx, p, w.By); err != nil {
		slog.WarnContext(ctx, "cola: no se pudo avisar del trabajo nuevo", "proyecto", p.Slug, "issue", w.Number, "error", err)
	}
}

// queueNewNotice deja un solo aviso abierto por persona y proyecto, para los resúmenes: veinte issues puestos seguidos son un
// aviso. No nombra ningún issue.
func (s *Service) queueNewNotice(ctx context.Context, p conv.Project, by uuid.UUID) error {
	people, err := s.q.QueueNewWatchers(ctx, store.QueueNewWatchersParams{ProjectID: p.ID, OrgID: p.OrgID})
	if err != nil {
		return err
	}
	full := p.OrgSlug + "/" + p.Slug
	title, href, raw := full+": hay trabajo nuevo en la cola de agentes", "/"+full+"/issues/cola", []byte("{}")
	for _, u := range people {
		if u == by || s.CanUserRead != nil && !s.CanUserRead(ctx, u, p.ID) {
			continue
		}
		level, err := s.q.GetSubscriptionLevel(ctx, store.GetSubscriptionLevelParams{UserID: u, ProjectID: p.ID})
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if level == string(notify.LevelSilent) {
			continue
		}
		pid := p.ID
		_, err = s.q.QueueNoticeBump(ctx, store.QueueNoticeBumpParams{UserID: u, ProjectID: pid, Subject: queueNewSubject, Title: title, Href: href, Detail: raw})
		if errors.Is(err, pgx.ErrNoRows) {
			_, err = s.q.InsertNotification(ctx, store.InsertNotificationParams{UserID: u, ProjectID: &pid, Kind: string(notify.KindQueue),
				Urgency: string(notify.Summary), Subject: queueNewSubject, Title: title, Href: href, Detail: raw})
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// queueBack es un issue que volvió a la cola sin terminarse.
type queueBack struct {
	number  int
	agent   string // quién lo tenía
	what    string // cómo volvió, para el título
	addedBy *uuid.UUID
	tries   int
	max     int // con cuántos espera a una persona, en este proyecto
	// kind y tx son para QueueMove: cómo volvió y, si fue una reversión, de qué cambio.
	kind string
	tx   uint64
}

// queueBackOf completa b con quién puso el issue y cuántos intentos lleva; se llama después de soltarlo, en su transacción.
func queueBackOf(ctx context.Context, q *store.Queries, issue uuid.UUID, b queueBack) (queueBack, error) {
	r, err := q.QueueNoticeInfo(ctx, store.QueueNoticeInfoParams{IssueID: issue, MaxTries: QueueMaxTries})
	if err != nil {
		return b, err
	}
	b.addedBy, b.tries, b.max = r.AddedBy, int(r.Tries), int(r.MaxTries)
	return b, nil
}

// queueNotify avisa, ya confirmado el cambio: un fallo se apunta y no deshace nada. except es quien lo soltó desde la web.
func (s *Service) queueNotify(ctx context.Context, p conv.Project, except *uuid.UUID, b queueBack) {
	if b.tries >= b.max && s.OnExhausted != nil {
		s.OnExhausted(ctx, p, b.number, b.agent, b.tries, b.max)
	}
	if err := s.queueNotice(ctx, p, except, b); err != nil {
		slog.WarnContext(ctx, "cola: no se pudo avisar", "proyecto", p.Slug, "issue", b.number, "error", err)
	}
}

func (s *Service) queueNotice(ctx context.Context, p conv.Project, except *uuid.UUID, b queueBack) error {
	var people []uuid.UUID
	if s.Maintainers != nil {
		var err error
		if people, err = s.Maintainers(ctx, p.ID); err != nil {
			return err
		}
	}
	if b.addedBy != nil {
		people = append(people, *b.addedBy)
	}
	full := p.OrgSlug + "/" + p.Slug
	exhausted := b.tries >= b.max
	subject, urgency, href := "cola", notify.Summary, "/"+full+"/issues/cola"
	title := fmt.Sprintf("%s: #%d volvió a la cola de agentes (%s)", full, b.number, b.what)
	if exhausted {
		subject, urgency, href = queueSubject(b.number), notify.Immediate, "/"+full+"/issues/"+strconv.Itoa(b.number)+"#cola"
		title = fmt.Sprintf("%s: #%d agotó sus intentos en la cola de agentes y espera a una persona", full, b.number)
	}
	seen := map[uuid.UUID]bool{}
	for _, u := range people {
		if seen[u] || except != nil && u == *except {
			continue
		}
		seen[u] = true
		if s.CanUserRead != nil && !s.CanUserRead(ctx, u, p.ID) {
			continue
		}
		level, err := s.q.GetSubscriptionLevel(ctx, store.GetSubscriptionLevelParams{UserID: u, ProjectID: p.ID})
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if level == string(notify.LevelSilent) {
			continue
		}
		detail := map[string]any{"por": b.agent}
		// Quien lo puso lo recibe además por correo cuando se agota, salvo que apague las respuestas; el resto, según sus ajustes.
		if exhausted && b.addedBy != nil && u == *b.addedBy {
			detail["correo"] = notify.CatReply
		}
		raw, err := json.Marshal(detail)
		if err != nil {
			return err
		}
		pid := p.ID
		_, err = s.q.QueueNoticeBump(ctx, store.QueueNoticeBumpParams{UserID: u, ProjectID: pid, Subject: subject, Title: title, Href: href, Detail: raw})
		if errors.Is(err, pgx.ErrNoRows) {
			_, err = s.q.InsertNotification(ctx, store.InsertNotificationParams{UserID: u, ProjectID: &pid, Kind: string(notify.KindQueue),
				Urgency: string(urgency), Subject: subject, Title: title, Href: href, Detail: raw})
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func queueSubject(number int) string { return "cola #" + strconv.Itoa(number) }

// queueNoticesDone cierra el aviso de un issue agotado cuando ya no espera a nadie: se devolvió, se sacó o se cerró.
func (s *Service) queueNoticesDone(ctx context.Context, p conv.Project, number int) {
	if err := s.q.QueueNoticesDone(ctx, store.QueueNoticesDoneParams{ProjectID: p.ID, Subject: queueSubject(number)}); err != nil {
		slog.WarnContext(ctx, "cola: no se pudo cerrar el aviso", "proyecto", p.Slug, "issue", number, "error", err)
	}
}
