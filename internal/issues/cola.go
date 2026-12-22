package issues

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/conv"
	"jighub/internal/horario"
	"jighub/internal/store"
)

// La cola de trabajo para agentes (docs/diseno/COLA-DE-AGENTES.md): una persona pone issues y un agente pide «el siguiente».
// Tomarlo lo asigna al agente por un plazo que se renueva; al soltarlo o caducar vuelve a la cola, y cerrarlo lo saca (con
// disparadores, igual que la espera tras un cambio de título o descripción). Los permisos los deciden la web y la API.
//
// Toda escritura de la cola va bajo un cierre por proyecto (así los topes son exactos) y bloquea primero la fila del issue y
// después la de la cola, el mismo orden que cerrar un issue.

const (
	QueueLease      = 2 * time.Hour // plazo de lo tomado; renovar lo cuenta otra vez desde ese momento
	QueuePerAgent   = 3             // tomados a la vez por un agente en un proyecto
	QueuePerOwner   = 10            // tomados a la vez por los agentes de un mismo responsable en un proyecto
	QueuePerProject = 30            // tomados a la vez en un proyecto
	QueueMax        = 500           // issues en la cola de un proyecto
	queueReasonMax  = 200
)

var (
	ErrQueueAgent  = errors.New("di con qué nombre trabajas (el de JIG_AGENT): el de tu cuenta de agente, el de un agente tuyo o uno que no sea de otra cuenta")
	ErrQueueLimit  = errors.New("no se pueden tomar más issues a la vez: entrega o suelta alguno")
	ErrQueueFull   = errors.New("la cola de este proyecto está llena")
	ErrNotQueued   = errors.New("ese issue no está en la cola")
	ErrNotHolder   = errors.New("no tienes tomado ese issue: caducó, se soltó o lo tiene otro")
	ErrQueueReason = errors.New("di en pocas palabras por qué lo sueltas (hasta 200 caracteres)")
	ErrPriority    = errors.New("prioridad desconocida: alta, normal o baja")
)

func queueTime(t time.Time) pgtype.Timestamptz { return pgtype.Timestamptz{Time: t, Valid: true} }

// Taker es quien toma, renueva o suelta: la cuenta del token, quien responde por ella y el nombre con que trabaja.
type Taker struct {
	Actor    conv.Actor
	Owner    uuid.UUID  // persona u organización responsable; la propia cuenta si es una persona
	Agent    string     // nombre del agente, el que pondrá en JIG_AGENT
	Assignee *uuid.UUID // cuenta de ese agente, si la tiene
}

// QueueTaker decide con qué nombre toma quien llama. Una cuenta de agente toma con el suyo; una persona dice el de su agente,
// que no puede ser la cuenta de otra persona ni la de un agente ajeno.
func (s *Service) QueueTaker(ctx context.Context, actor conv.Actor, owner uuid.UUID, asked string) (Taker, error) {
	t := Taker{Actor: actor, Owner: owner}
	asked = strings.TrimPrefix(strings.TrimSpace(asked), "@")
	if actor.UserID == nil {
		return t, ErrQueueAgent
	}
	if actor.Kind == "agent" {
		if asked != "" && !strings.EqualFold(asked, actor.Name) {
			return t, ErrQueueAgent
		}
		t.Agent, t.Assignee = actor.Name, actor.UserID
		return t, nil
	}
	if !agentName.MatchString(asked) || strings.EqualFold(asked, "jig") || strings.EqualFold(asked, "jigd") {
		return t, ErrQueueAgent
	}
	u, err := s.q.AssigneeUser(ctx, asked)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		t.Agent = asked
	case err != nil:
		return t, err
	case u.Kind != "agent" || u.ResponsibleUserID == nil || *u.ResponsibleUserID != *actor.UserID:
		return t, ErrQueueAgent
	default:
		id := u.ID
		t.Agent, t.Assignee = u.Handle, &id
	}
	return t, nil
}

// Enqueue pone un issue abierto en la cola, o cambia su prioridad. Volver a ponerlo da por visto su texto actual.
func (s *Service) Enqueue(ctx context.Context, p conv.Project, number int, by uuid.UUID, priority int) error {
	if priority < -1 || priority > 1 {
		return ErrPriority
	}
	if err := s.expireQueue(ctx, p); err != nil {
		return err
	}
	return s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		i, err := queueLock(ctx, q, p, number)
		if err != nil {
			return err
		}
		if i.State != "open" {
			return ErrState
		}
		if _, err := q.QueuePeek(ctx, i.ID); errors.Is(err, pgx.ErrNoRows) {
			n, err := q.QueueCount(ctx, p.ID)
			if err != nil {
				return err
			}
			if n >= QueueMax {
				return ErrQueueFull
			}
		} else if err != nil {
			return err
		}
		_, err = q.QueuePut(ctx, store.QueuePutParams{IssueID: i.ID, ProjectID: p.ID, Priority: int16(priority), AddedBy: &by})
		return err
	})
}

// queueLock toma el cierre de la cola del proyecto y la fila del issue, en ese orden.
func queueLock(ctx context.Context, q *store.Queries, p conv.Project, number int) (store.Issue, error) {
	if err := q.LockIssueRelations(ctx, "cola:"+p.ID.String()); err != nil {
		return store.Issue{}, err
	}
	i, err := q.GetIssueForUpdate(ctx, store.GetIssueForUpdateParams{ProjectID: p.ID, Number: int32(number)})
	if errors.Is(err, pgx.ErrNoRows) {
		return i, ErrNotFound
	}
	return i, err
}

// Dequeue saca un issue de la cola; si la cola lo había asignado, quita la asignación.
func (s *Service) Dequeue(ctx context.Context, p conv.Project, number int, actor conv.Actor) error {
	gone := ""
	err := s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		i, err := queueLock(ctx, q, p, number)
		if err != nil {
			return err
		}
		row, err := q.QueueRemove(ctx, i.ID)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotQueued
		}
		if err != nil || row.Holder == "" || !row.HolderAssigned {
			return err
		}
		gone, err = queueUnassign(ctx, q, p, number, i.ID, row.Holder)
		return err
	})
	if err != nil {
		return err
	}
	s.queueUnassigned(ctx, p, number, actor, gone)
	return nil
}

// queueUnassign quita la asignación que puso la cola. Devuelve a quién quitó, o "" si ya no estaba.
func queueUnassign(ctx context.Context, q *store.Queries, p conv.Project, number int, issue uuid.UUID, name string) (string, error) {
	n, err := q.UnassignIssue(ctx, store.UnassignIssueParams{IssueID: issue, Lower: name})
	if err != nil || n == 0 {
		return "", err
	}
	return name, q.TouchIssue(ctx, store.TouchIssueParams{ProjectID: p.ID, Number: int32(number)})
}

// queueUnassigned anota en la línea de tiempo, ya confirmado el cambio, que la cola quitó a un agente.
func (s *Service) queueUnassigned(ctx context.Context, p conv.Project, number int, actor conv.Actor, name string) {
	if name == "" {
		return
	}
	if err := s.conv.RecordEvent(ctx, Subject(p, number), actor, "unassigned", map[string]any{"who": name}); err != nil {
		slog.WarnContext(ctx, "cola: no se pudo anotar la desasignación", "proyecto", p.Slug, "issue", number, "error", err)
	}
}

// expireQueue devuelve a la cola lo que pasó su plazo. Se hace antes de cada lectura o escritura de la cola y, para lo que nadie
// mira, en la pasada de fondo (SweepQueue).
func (s *Service) expireQueue(ctx context.Context, p conv.Project) error {
	type gone struct {
		number int
		name   string
	}
	var all []gone
	err := s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		if err := q.LockIssueRelations(ctx, "cola:"+p.ID.String()); err != nil {
			return err
		}
		now := queueTime(s.Now())
		rows, err := q.QueueExpired(ctx, store.QueueExpiredParams{ProjectID: p.ID, Now: now})
		if err != nil {
			return err
		}
		for _, r := range rows {
			// released_by vacío: quien lo dejó caducar puede volver a recibirlo (un agente que se reinició).
			if err := q.QueueFree(ctx, store.QueueFreeParams{IssueID: r.IssueID, ReleasedBy: "", Reason: "caducó el plazo de " + r.Holder, Now: now}); err != nil {
				return err
			}
			if !r.HolderAssigned {
				continue
			}
			name, err := queueUnassign(ctx, q, p, int(r.Number), r.IssueID, r.Holder)
			if err != nil {
				return err
			}
			all = append(all, gone{int(r.Number), name})
		}
		return nil
	})
	if err != nil {
		return err
	}
	for _, g := range all {
		s.queueUnassigned(ctx, p, g.number, conv.System, g.name)
	}
	return nil
}

// Taken es un issue recién tomado: lo que hace falta para escribir su encargo, leído en la misma transacción que lo tomó.
type Taken struct {
	Issue Issue
	Body  string // markdown de la descripción
	Until time.Time
}

// Take da a t el siguiente issue de la cola y se lo asigna. nil sin error: no hay ninguno que pueda tomar.
func (s *Service) Take(ctx context.Context, p conv.Project, t Taker) (*Taken, error) {
	// Fuera de su horario no se le reparte (*horario.Closed dice cuándo vuelve), aunque pida con el token de una persona.
	if t.Assignee != nil {
		closed, err := horario.Check(ctx, s.q, *t.Assignee, s.Now())
		if err != nil {
			return nil, err
		}
		if closed != nil {
			return nil, closed
		}
	}
	if err := s.expireQueue(ctx, p); err != nil {
		return nil, err
	}
	var out *Taken
	assigned := false
	err := s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		if err := q.LockIssueRelations(ctx, "cola:"+p.ID.String()); err != nil {
			return err
		}
		held, err := q.QueueHeld(ctx, store.QueueHeldParams{ProjectID: p.ID, Agent: t.Agent, Owner: t.Owner})
		if err != nil {
			return err
		}
		switch {
		case held.ByAgent >= QueuePerAgent:
			return fmt.Errorf("%w (%s ya tiene %d)", ErrQueueLimit, t.Agent, held.ByAgent)
		case held.ByOwner >= QueuePerOwner:
			return fmt.Errorf("%w (tus agentes ya tienen %d en este proyecto)", ErrQueueLimit, held.ByOwner)
		case held.Total >= QueuePerProject:
			return fmt.Errorf("%w (este proyecto ya tiene %d tomados)", ErrQueueLimit, held.Total)
		}
		next, err := q.QueueNext(ctx, store.QueueNextParams{ProjectID: p.ID, Agent: t.Agent})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		n, err := q.AssignIssue(ctx, store.AssignIssueParams{IssueID: next.ID, Name: t.Agent, Kind: "agent", UserID: t.Assignee, AssignedBy: t.Actor.Name})
		if err != nil {
			return err
		}
		assigned = n > 0
		if assigned {
			if err := q.TouchIssue(ctx, store.TouchIssueParams{ProjectID: p.ID, Number: next.Number}); err != nil {
				return err
			}
		}
		now := s.Now()
		until := now.Add(QueueLease)
		owner := t.Owner
		if err := q.QueueTake(ctx, store.QueueTakeParams{IssueID: next.ID, Holder: t.Agent, HolderUser: t.Actor.UserID, HolderOwner: &owner,
			Assigned: assigned, Now: queueTime(now), Expires: queueTime(until)}); err != nil {
			return err
		}
		row, err := q.GetIssue(ctx, store.GetIssueParams{ProjectID: p.ID, Number: next.Number})
		if err != nil {
			return err
		}
		d, err := q.GetDescription(ctx, store.GetDescriptionParams{ProjectID: p.ID, SubjectKind: "issue", SubjectKey: Subject(p, int(next.Number)).Key})
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		out = &Taken{Issue: fromRow(row), Body: d.Body, Until: until}
		return nil
	})
	if err != nil || out == nil {
		return nil, err
	}
	// Sin el nombre del tipo el encargo sigue sirviendo: el issue ya está tomado.
	if err := s.fillTypes(ctx, []conv.Project{p}, []*Issue{&out.Issue}); err != nil {
		slog.WarnContext(ctx, "cola: no se pudo leer el tipo", "proyecto", p.Slug, "issue", out.Issue.Number, "error", err)
	}
	if assigned {
		// Ya está tomado: un fallo al anotar o avisar no se le devuelve a quien lo tomó, que se quedaría sin saber cuál es.
		sub := Subject(p, out.Issue.Number)
		err := s.conv.RecordEvent(ctx, sub, t.Actor, "assigned", map[string]any{"who": t.Agent, "kind": "agent"})
		if err == nil && t.Assignee != nil {
			err = s.conv.AutoSubscribe(ctx, sub, *t.Assignee, conv.ReasonAssigned)
		}
		if err == nil {
			err = s.conv.Notify(ctx, sub, nil, t.Agent, "assigned", t.Actor, out.Issue.Title)
		}
		if err != nil {
			slog.WarnContext(ctx, "cola: no se pudo anotar la asignación", "proyecto", p.Slug, "issue", out.Issue.Number, "error", err)
		}
	}
	return out, nil
}

// RenewTaken vuelve a contar el plazo de lo que t tiene tomado.
func (s *Service) RenewTaken(ctx context.Context, p conv.Project, number int, t Taker) (time.Time, error) {
	var until time.Time
	if err := s.expireQueue(ctx, p); err != nil {
		return until, err
	}
	err := s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		i, err := queueLock(ctx, q, p, number)
		if err != nil {
			return err
		}
		e, err := q.QueueEntry(ctx, i.ID)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotQueued
		}
		if err != nil {
			return err
		}
		if t.Actor.UserID == nil || e.HolderUser == nil || *e.HolderUser != *t.Actor.UserID || !strings.EqualFold(e.Holder, t.Agent) {
			return ErrNotHolder
		}
		until = s.Now().Add(QueueLease)
		return q.QueueRenew(ctx, store.QueueRenewParams{IssueID: i.ID, Expires: queueTime(until)})
	})
	return until, err
}

// Releaser es quien suelta. Sin Force solo suelta lo suyo: lo que tomó con su token (con Agent, solo si lo tiene ese nombre) o,
// si es una persona, lo que tienen los agentes por los que responde.
type Releaser struct {
	User  uuid.UUID
	Agent string
	Force bool // una persona que gestiona issues
}

// Release devuelve un issue a la cola con un motivo corto. No se le vuelve a dar a quien lo tenía.
func (s *Service) Release(ctx context.Context, p conv.Project, number int, actor conv.Actor, by Releaser, reason string) error {
	reason = strings.Join(strings.Fields(reason), " ")
	if reason == "" || utf8.RuneCountInString(reason) > queueReasonMax {
		return ErrQueueReason
	}
	if err := s.expireQueue(ctx, p); err != nil {
		return err
	}
	gone := ""
	err := s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		i, err := queueLock(ctx, q, p, number)
		if err != nil {
			return err
		}
		e, err := q.QueueEntry(ctx, i.ID)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotQueued
		}
		if err != nil {
			return err
		}
		mine := e.HolderUser != nil && *e.HolderUser == by.User && (by.Agent == "" || strings.EqualFold(e.Holder, by.Agent))
		answers := by.Agent == "" && e.HolderOwner != nil && *e.HolderOwner == by.User
		if e.Holder == "" || !(by.Force || mine || answers) {
			return ErrNotHolder
		}
		if err := q.QueueFree(ctx, store.QueueFreeParams{IssueID: i.ID, ReleasedBy: e.Holder, Reason: reason, Now: queueTime(s.Now())}); err != nil {
			return err
		}
		if e.HolderAssigned {
			gone, err = queueUnassign(ctx, q, p, number, i.ID, e.Holder)
		}
		return err
	})
	if err != nil {
		return err
	}
	s.queueUnassigned(ctx, p, number, actor, gone)
	return nil
}

// QueueItem es un issue en la cola.
type QueueItem struct {
	Number        int
	Title         string
	Priority      int // alta 1, normal 0, baja -1
	AddedBy       string
	AddedAt       time.Time
	Holder        string // "" libre
	HolderUser    *uuid.UUID
	HolderOwner   *uuid.UUID
	TakenAt       time.Time
	ExpiresAt     time.Time
	Blocked       bool
	Awaiting      bool // un cambio con «fixes» ya entró y falta @verde
	Changed       bool // el título o la descripción cambiaron desde que se puso
	Others        string
	ReleasedBy    string
	ReleaseReason string
}

// Waiting dice por qué un issue libre no se reparte; "" si se puede tomar.
func (i QueueItem) Waiting() string {
	switch {
	case i.Holder != "":
		return ""
	case i.Changed:
		return "cambió su texto: hay que volver a ponerlo"
	case i.Awaiting:
		return "entregado, esperando las pruebas"
	case i.Blocked:
		return "bloqueado por otro issue abierto"
	case i.Others != "":
		return "asignado a " + i.Others
	}
	return ""
}

// ParsePriority lee la prioridad en palabras; "" es normal.
func ParsePriority(s string) (int, error) {
	switch s {
	case "alta":
		return 1, nil
	case "", "normal":
		return 0, nil
	case "baja":
		return -1, nil
	}
	return 0, ErrPriority
}

// PriorityLabel es la prioridad en palabras.
func PriorityLabel(p int) string {
	switch {
	case p > 0:
		return "alta"
	case p < 0:
		return "baja"
	}
	return "normal"
}

// Queue lista la cola: lo tomado primero y lo libre en el orden en que se reparte.
func (s *Service) Queue(ctx context.Context, p conv.Project) ([]QueueItem, error) {
	if err := s.expireQueue(ctx, p); err != nil {
		return nil, err
	}
	rows, err := s.q.QueueList(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	out := make([]QueueItem, len(rows))
	for k, r := range rows {
		out[k] = QueueItem{Number: int(r.Number), Title: r.Title, Priority: int(r.Priority), AddedBy: r.AddedByHandle, AddedAt: r.AddedAt.Time,
			Holder: r.Holder, HolderUser: r.HolderUser, HolderOwner: r.HolderOwner, TakenAt: r.TakenAt.Time, ExpiresAt: r.ExpiresAt.Time,
			Blocked: r.Blocked, Awaiting: r.Awaiting, Changed: r.Changed, Others: r.Others, ReleasedBy: r.ReleasedBy, ReleaseReason: r.ReleaseReason}
	}
	return out, nil
}

// Queued dice si el issue está en la cola, con qué prioridad y quién lo tiene.
func (s *Service) Queued(ctx context.Context, issue uuid.UUID) (queued bool, priority int, holder string, err error) {
	r, err := s.q.QueuePeek(ctx, issue)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, 0, "", nil
	}
	if err != nil {
		return false, 0, "", err
	}
	return true, int(r.Priority), r.Holder, nil
}
