package issues

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/claves"
	"jighub/internal/conv"
	"jighub/internal/db"
	"jighub/internal/horario"
	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
	"jighub/internal/tope"
)

// La cola de trabajo para agentes (docs/diseno/COLA-DE-AGENTES.md): una persona pone issues y un agente pide «el siguiente».
// Tomarlo lo asigna al agente por un plazo que se renueva; al soltarlo o caducar vuelve a la cola, y cerrarlo lo saca (con
// disparadores, igual que la espera tras un cambio de título o descripción). Los permisos los deciden la web y la API.
//
// Toda escritura de la cola va bajo un cierre por proyecto (así los topes son exactos) y bloquea primero la fila del issue y
// después la de la cola, el mismo orden que cerrar un issue.

// Los de fábrica: cada proyecto puede cambiarlos (cola_ajustes.go). QueueMax es además el mayor que admite.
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
	ErrQueueLimit  = idioma.NuevoError(textos.IssuesETope)
	ErrQueueFull   = idioma.NuevoError(textos.IssuesEColaLlena)
	ErrNotQueued   = idioma.NuevoError(textos.IssuesENoEnCola)
	ErrNotHolder   = idioma.NuevoError(textos.IssuesENoLoTienes)
	ErrQueueReason = idioma.NuevoError(textos.IssuesEColaMotivo)
	ErrPriority    = idioma.NuevoError(textos.IssuesEPrioridad)
)

func queueTime(t time.Time) pgtype.Timestamptz { return pgtype.Timestamptz{Time: t, Valid: true} }

// queueActor es la cuenta de quien mueve la cola; cero si no es de nadie.
func queueActor(a conv.Actor) uuid.UUID {
	if a.UserID == nil {
		return uuid.Nil
	}
	return *a.UserID
}

// Taker es quien toma, renueva o suelta: la cuenta del token, quien responde por ella y el nombre con que trabaja.
type Taker struct {
	Actor    conv.Actor
	Owner    uuid.UUID  // persona u organización responsable; la propia cuenta si es una persona
	Agent    string     // nombre del agente, el que pondrá en JIG_AGENT
	Assignee *uuid.UUID // cuenta de ese agente, si la tiene

	// Solo para Take: lo que declara saber (cola_capacidades.go, cola_reparto.go) y, si quiere menos que el tope del proyecto,
	// cuántos a la vez. MaxSize 0 es cualquier talla; Level 0, ningún nivel declarado.
	Can, Folders   []string
	MaxSize, Level int
	Max            int
	// Rules las pone Declared: lo que una persona le fijó a su agente.
	Rules QueueRules
	// Only, si no es nil, deja tomar solo estos números (cola_plan.go).
	Only map[int]bool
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
	return s.EnqueueAsking(ctx, p, number, by, priority, QueueWants{})
}

// EnqueueAsking es Enqueue diciendo además qué pide el issue; lo que venga nil en wants se queda como estaba.
func (s *Service) EnqueueAsking(ctx context.Context, p conv.Project, number int, by uuid.UUID, priority int, wants QueueWants) error {
	if priority < -1 || priority > 1 {
		return ErrPriority
	}
	needs, folders := wants.Needs, wants.Folders
	if needs != nil {
		var err error
		if needs, err = ParseSkills(needs, QueueNeedsMax); err != nil {
			return err
		}
	}
	if folders != nil {
		var err error
		if folders, err = ParseFolders(folders, QueueFoldersMax); err != nil {
			return err
		}
	}
	var size, level *int16
	if wants.Size != nil {
		if *wants.Size < 0 || *wants.Size >= len(queueSizes) {
			return ErrQueueSize
		}
		v := int16(*wants.Size)
		size = &v
	}
	if wants.Level != nil {
		if *wants.Level < 0 || *wants.Level >= len(queueLevels) {
			return ErrQueueLevel
		}
		v := int16(*wants.Level)
		level = &v
	}
	if err := s.expireQueue(ctx, p); err != nil {
		return err
	}
	// Trabajo nuevo es lo que entra en la cola y lo que vuelve a repartirse tras agotar sus intentos.
	fresh, asks := false, needs
	err := s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		i, err := queueLock(ctx, q, p, number)
		if err != nil {
			return err
		}
		if i.State != "open" {
			return ErrState
		}
		if was, err := q.QueuePeek(ctx, store.QueuePeekParams{IssueID: i.ID, MaxTries: QueueMaxTries}); errors.Is(err, pgx.ErrNoRows) {
			fresh = true
			n, err := q.QueueCount(ctx, p.ID)
			if err != nil {
				return err
			}
			limits, err := queueLimits(ctx, q, p.ID)
			if err != nil {
				return err
			}
			if n >= int64(limits.Max) {
				return &tope.Lleno{Name: "queue_issues", Limit: int64(limits.Max), Used: n, How: "Se libera cuando salen issues de la cola.",
					Err: &textos.IssuesEDetalle{Causa: ErrQueueFull, Frase: func(ctx context.Context) string {
						return textos.IssuesEColaCaben.T(ctx, textos.IssuesEColaLlena.T(ctx), limits.Max)
					}}}
			}
			if err := takeQueueHint(ctx, q, p.ID, i.ID, &needs, &folders, &size, &level); err != nil {
				return err
			}
			asks = needs
		} else if err != nil {
			return err
		} else if was.Holder == "" && int(was.Tries) >= int(was.MaxTries) {
			fresh = true
			if asks == nil {
				asks = was.Needs
			}
		}
		if _, err = q.QueuePut(ctx, store.QueuePutParams{IssueID: i.ID, ProjectID: p.ID, Priority: int16(priority), AddedBy: &by, Needs: needs,
			Folders: folders, Size: size, Level: level}); err != nil {
			return err
		}
		return q.QueueCapReset(ctx, i.ID)
	})
	if err != nil {
		return err
	}
	s.queueNoticesDone(ctx, p, number)
	if fresh {
		s.queueAdded(ctx, p, QueuedWork{Number: number, Priority: priority, Needs: asks, By: by})
	}
	return nil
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
	gone, held := "", ""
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
		if err := s.keepState(ctx, q, p, i.ID, e, "se sacó de la cola"); err != nil {
			return err
		}
		row, err := q.QueueRemove(ctx, i.ID)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotQueued
		}
		held = row.Holder
		if err == nil {
			err = q.QueueCapDelete(ctx, i.ID)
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
	s.queueNoticesDone(ctx, p, number)
	s.queueMoved(ctx, p, QueueMove{Number: number, Kind: MoveRemoved, Agent: held, By: queueActor(actor)})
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
	ctx = db.Mantenimiento(ctx)
	type gone struct {
		number int
		name   string
	}
	var all []gone
	var back []queueBack
	var capped []capHit
	err := s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		if err := q.LockIssueRelations(ctx, "cola:"+p.ID.String()); err != nil {
			return err
		}
		at := s.Now()
		now := queueTime(at)
		rows, err := q.QueueExpired(ctx, store.QueueExpiredParams{ProjectID: p.ID, Now: now})
		if err != nil {
			return err
		}
		limits, err := queueLimits(ctx, q, p.ID)
		if err != nil {
			return err
		}
		for _, r := range rows {
			// Con su propuesta en revisión sigue siendo suyo: ni caduca, ni gasta intento, ni se reparte.
			keep, lost, err := s.queueProposal(ctx, q, p, r, at, limits.Lease())
			if err != nil {
				return err
			}
			if !keep.IsZero() {
				if err := q.QueueRenew(ctx, store.QueueRenewParams{IssueID: r.IssueID, Expires: queueTime(keep)}); err != nil {
					return err
				}
				continue
			}
			// Cuenta como intento: sin esto, algo que tumba a sus agentes daría vueltas solo.
			outcome, why := AttemptExpired, "caducó el plazo sin dejar nota"
			if r.ProgressDone != "" || r.ProgressRemaining != "" || r.ProgressWhere != "" {
				why = "caducó el plazo; había guardado su estado"
			}
			if lost != "" {
				why = lost
			}
			if r.RevertedTx != 0 {
				outcome, why = AttemptReverted, fmt.Sprintf("su cambio @%d se revirtió", r.RevertedTx)
			}
			if err := q.QueueAttemptAdd(ctx, store.QueueAttemptAddParams{ProjectID: p.ID, IssueID: r.IssueID, Agent: r.Holder, Outcome: outcome,
				Why: why, Tried: r.ProgressDone, Remaining: r.ProgressRemaining, JigWhere: r.ProgressWhere, Hidden: r.ProgressHidden,
				TakenAt: r.TakenAt, EndedAt: now}); err != nil {
				return err
			}
			// released_by vacío: quien lo dejó caducar puede volver a recibirlo (un agente que se reinició).
			if err := q.QueueFree(ctx, store.QueueFreeParams{IssueID: r.IssueID, ReleasedBy: "", Reason: "caducó el plazo de " + r.Holder, Now: now, Failed: true}); err != nil {
				return err
			}
			what := "caducó: lo tenía " + r.Holder
			if outcome == AttemptReverted {
				what = fmt.Sprintf("se revirtió @%d, de %s", r.RevertedTx, r.Holder)
			}
			kind, tx := MoveExpired, uint64(0)
			if outcome == AttemptReverted {
				kind, tx = MoveReverted, uint64(r.RevertedTx)
			}
			b, err := queueBackOf(ctx, q, r.IssueID, queueBack{number: int(r.Number), agent: r.Holder, what: what, kind: kind, tx: tx})
			if err != nil {
				return err
			}
			back = append(back, b)
			if !r.HolderAssigned {
				continue
			}
			name, err := queueUnassign(ctx, q, p, int(r.Number), r.IssueID, r.Holder)
			if err != nil {
				return err
			}
			all = append(all, gone{int(r.Number), name})
		}
		// Después de lo caducado: lo suyo ya está sumado a lo gastado.
		if capped, err = s.capsDue(ctx, q, p, at, limits.Lease()); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return err
	}
	for _, h := range capped {
		c := h.cap
		s.queueMoved(ctx, p, QueueMove{Number: h.number, Kind: MoveCapped, Agent: h.agent, Cap: &c, Released: h.released})
		if h.released {
			all = append(all, gone{h.number, h.unassigned})
			back = append(back, h.back)
		}
	}
	for _, g := range all {
		s.queueUnassigned(ctx, p, g.number, conv.System, g.name)
	}
	for _, b := range back {
		s.queueMoved(ctx, p, QueueMove{Number: b.number, Kind: b.kind, Agent: b.agent, Tries: b.tries, MaxTries: b.max, Tx: b.tx})
		s.queueNotify(ctx, p, nil, b)
	}
	return nil
}

// Taken es un issue recién tomado: lo que hace falta para escribir su encargo, leído en la misma transacción que lo tomó.
type Taken struct {
	Issue Issue
	Body  string // markdown de la descripción
	Until time.Time
	Needs []string // lo que pedía saber
	// Folders, Size y Level son lo demás que pedía (0: sin decir).
	Folders     []string
	Size, Level int
	// Attempts es lo que dejaron quienes lo tuvieron antes (AttemptsText lo escribe en el encargo).
	Attempts []Attempt
	// Reverted son los cambios que decían arreglarlo y se revirtieron, sin lo que sabe jig (lo pone quien entrega el encargo);
	// RevertedTotal, cuántos hay.
	Reverted      []RevertedTry
	RevertedTotal int
	// Clashes es quién más está en sus carpetas, sin contar a quien lo toma (cola_choques.go).
	Clashes []Clash
	// Holding es cuántos tiene ahora en este proyecto, con este; Limit, su tope.
	Holding, Limit int
	// Cap es el tope de la tarea y lo que ya lleva (cola_tope.go).
	Cap QueueCap
}

// Take da a t el siguiente issue de la cola y se lo asigna. nil sin error: no hay ninguno que pueda tomar.
func (s *Service) Take(ctx context.Context, p conv.Project, t Taker) (*Taken, error) {
	if s.Brake != nil {
		if err := s.Brake(ctx, p.ID, t.Assignee); err != nil {
			return nil, err
		}
	}
	t, err := s.Declared(ctx, t)
	if err != nil {
		return nil, err
	}
	limits, err := s.QueueLimits(ctx, p)
	if err != nil {
		return nil, err
	}
	if t.Max < 0 || t.Max > limits.PerAgent {
		return nil, fmt.Errorf("%w: va de 1 a %d en este proyecto", ErrQueueMax, limits.PerAgent)
	}
	limit := limits.PerAgent
	if t.Max > 0 {
		limit = t.Max
	}
	// Fuera de su horario no se le reparte (*horario.Closed dice cuándo vuelve), aunque pida con el token de una persona.
	if t.Assignee != nil {
		closed, err := horario.Check(ctx, s.q, *t.Assignee, s.Now())
		if err != nil {
			return nil, err
		}
		if closed != nil {
			if s.OnOffHours != nil {
				s.OnOffHours(ctx, p, *t.Assignee, closed.Until)
			}
			return nil, closed
		}
	}
	if err := s.breakerCheck(ctx, p, t); err != nil {
		return nil, err
	}
	if err := s.expireQueue(ctx, p); err != nil {
		return nil, err
	}
	if err := s.freeStranded(ctx, p); err != nil {
		return nil, err
	}
	// Solo sirve para avisar de lo que nadie puede tomar: si no se anota, se reparte igual.
	// Quien pide solo de un plan no cuenta: diría que alguien puede tomar lo de fuera.
	if t.Only == nil {
		if err := s.QueueAsked(ctx, p, t); err != nil {
			slog.WarnContext(ctx, "cola: no se pudo anotar quién pide", "proyecto", p.Slug, "error", err)
		}
	}
	// Con el reparto pausado queda anotado quién pide, pero no se le da nada.
	if limits.Pause.On() {
		return nil, &QueuePaused{limits.Pause}
	}
	peers, err := s.crossReadable(ctx, []uuid.UUID{p.ID})
	if err != nil {
		return nil, err
	}
	// A jig se le pregunta fuera de la transacción, y solo si algo libre dice sus carpetas.
	var around []occupant
	known := true
	folders, err := s.q.QueueWithFolders(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	if slices.ContainsFunc(folders, func(r store.QueueWithFoldersRow) bool { return r.Holder == "" }) {
		around, known = s.around(ctx, p.ID)
	}
	gone, err := s.queueGone(ctx, p)
	if err != nil {
		return nil, err
	}
	var out *Taken
	assigned := false
	err = s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		if err := q.LockIssueRelations(ctx, "cola:"+p.ID.String()); err != nil {
			return err
		}
		held, err := q.QueueHeld(ctx, store.QueueHeldParams{ProjectID: p.ID, Agent: t.Agent, Owner: t.Owner})
		if err != nil {
			return err
		}
		if err := HeldLimit(held, limits, t.Agent, limit); err != nil {
			return err
		}
		there, err := s.clashesNow(ctx, q, p.ID, t, around, known, limits.Lease())
		if err != nil {
			return err
		}
		// Lo de un plan pausado y lo que no es del plan pedido se salta como lo aplazado, también cuando solo queda lo que choca.
		paused, err := planPaused(ctx, q, p.ID)
		if err != nil {
			return err
		}
		outside := []int32{}
		for n := range paused {
			outside = append(outside, int32(n))
		}
		if t.Only != nil {
			rows, err := q.QueueList(ctx, store.QueueListParams{ProjectID: p.ID, CrossReadable: peers})
			if err != nil {
				return err
			}
			for _, r := range rows {
				if !t.Only[int(r.Number)] {
					outside = append(outside, r.Number)
				}
			}
		}
		pick := store.QueueNextParams{ProjectID: p.ID, Agent: t.Agent, Can: t.Can, CanFolders: t.Folders, MaxSize: int16(t.MaxSize),
			Level: int16(t.Level), RuleLabels: t.Rules.Labels, RuleFolders: t.Rules.Folders, MaxTries: int32(limits.Tries), CrossReadable: peers,
			Postponed: append(append([]int32{}, outside...), there.postponed...), Gone: gone.assigned, GoneAskers: gone.asked}
		next, err := q.QueueNext(ctx, pick)
		// Solo queda lo que choca: salvo que el proyecto mande esperar, se reparte, y el encargo dice quién está.
		if errors.Is(err, pgx.ErrNoRows) && !limits.WaitOnClash && len(there.postponed) > 0 {
			pick.Postponed = outside
			next, err = q.QueueNext(ctx, pick)
		}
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
		until := now.Add(limits.Lease())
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
		attempts, err := attemptsOf(ctx, q, p.ID, next.ID)
		if err != nil {
			return err
		}
		reverted, total, err := revertedFixesOf(ctx, q, p.ID, int(next.Number))
		if err != nil {
			return err
		}
		spend, err := queueCapIn(ctx, q, next.ID, now)
		if err != nil {
			return err
		}
		out = &Taken{Clashes: others(clashesIn(next.Folders, there.crowd), &t), Reverted: reverted, RevertedTotal: total, Issue: fromRow(row), Body: d.Body, Until: until, Needs: next.Needs, Folders: next.Folders, Size: int(next.Size), Level: int(next.Level), Holding: int(held.ByAgent) + 1, Limit: limit, Attempts: attempts, Cap: spend}
		return nil
	})
	if err != nil || out == nil {
		return nil, err
	}
	// Sin el nombre del tipo el encargo sigue sirviendo: el issue ya está tomado.
	if err := s.fillTypes(ctx, []conv.Project{p}, []*Issue{&out.Issue}); err != nil {
		slog.WarnContext(ctx, "cola: no se pudo leer el tipo", "proyecto", p.Slug, "issue", out.Issue.Number, "error", err)
	}
	s.queueMoved(ctx, p, QueueMove{Number: out.Issue.Number, Kind: MoveTaken, Agent: t.Agent, By: queueActor(t.Actor), Until: out.Until})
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

// heldError es ErrQueueLimit diciendo quién llegó a qué tope.
func heldError(why textos.IssuesEFrase) error {
	return &textos.IssuesEDetalle{Causa: ErrQueueLimit, Frase: func(ctx context.Context) string {
		return textos.IssuesEEntreParentesis.T(ctx, textos.IssuesETope.T(ctx), why(ctx))
	}}
}

// HeldLimit es el rechazo de Take por tener ya tomadas las que caben (*tope.Lleno); nil si cabe otra. limit es el del agente.
func HeldLimit(held store.QueueHeldRow, limits QueueLimits, agent string, limit int) error {
	switch {
	case held.ByAgent >= int64(limit):
		return &tope.Lleno{Name: "queue_held_agent", Limit: int64(limit), Used: held.ByAgent, How: "Entrega o suelta alguno.",
			Err: heldError(func(ctx context.Context) string {
				return textos.IssuesETomadasAgente.T(ctx, agent, held.ByAgent, limit)
			})}
	case held.ByOwner >= int64(limits.PerOwner):
		return &tope.Lleno{Name: "queue_held_owner", Limit: int64(limits.PerOwner), Used: held.ByOwner, How: "Entrega o suelta alguno.",
			Err: heldError(func(ctx context.Context) string {
				return textos.IssuesETomadasResponsable.T(ctx, held.ByOwner, limits.PerOwner)
			})}
	case held.Total >= int64(limits.PerProject):
		return &tope.Lleno{Name: "queue_held_project", Limit: int64(limits.PerProject), Used: held.Total, How: "Se libera cuando se entreguen o suelten.",
			Err: heldError(func(ctx context.Context) string {
				return textos.IssuesETomadasProyecto.T(ctx, held.Total, limits.PerProject)
			})}
	}
	return nil
}

// RenewTaken vuelve a contar el plazo de lo que t tiene tomado.
func (s *Service) RenewTaken(ctx context.Context, p conv.Project, number int, t Taker) (time.Time, error) {
	return s.renewTaken(ctx, p, number, t, nil)
}

// renewTaken renueva y, en la misma transacción y ya sabido que es suyo, corre also.
func (s *Service) renewTaken(ctx context.Context, p conv.Project, number int, t Taker, also func(context.Context, *store.Queries, store.Issue) error) (time.Time, error) {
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
			if i.State != "open" { // cerrar lo saca de la cola: quien lo tenía no debe seguir trabajando en él
				return fmt.Errorf("%w: ya está cerrado, no sigas con él", ErrNotQueued)
			}
			return ErrNotQueued
		}
		if err != nil {
			return err
		}
		if t.Actor.UserID == nil || e.HolderUser == nil || *e.HolderUser != *t.Actor.UserID || !strings.EqualFold(e.Holder, t.Agent) {
			c, err := queueCapIn(ctx, q, i.ID, s.Now())
			if err != nil {
				return err
			}
			if c.TakeAway && c.Over() {
				return fmt.Errorf("%w: pasó el tope de la tarea (%s); no sigas con ella", ErrNotHolder, c.Text())
			}
			return ErrNotHolder
		}
		limits, err := queueLimits(ctx, q, p.ID)
		if err != nil {
			return err
		}
		if also != nil {
			if err := also(ctx, q, i); err != nil {
				return err
			}
		}
		until = s.Now().Add(limits.Lease())
		return q.QueueRenew(ctx, store.QueueRenewParams{IssueID: i.ID, Expires: queueTime(until)})
	})
	return until, err
}

// Releaser es quien suelta. Sin Force solo suelta lo suyo: lo que tomó con su token (con Agent, solo si lo tiene ese nombre) o,
// si es una persona, lo que tienen los agentes por los que responde. El valor cero es el estricto: hay que decir qué se intentó
// y se gasta un intento.
type Releaser struct {
	User  uuid.UUID
	Agent string
	Force bool // una persona que gestiona issues
	// Tried es qué se intentó (en un relevo, qué se hizo).
	Tried string
	// Remaining es qué falta: con él, soltar es un relevo. Where, la carpeta o lote de jig donde iba.
	Remaining string
	Where     string
	// Tokens: los que dice que gastó en la toma, en total; 0 no dice. Cuentan para el tope de la tarea.
	Tokens int64
	// Person: la sesión web de una persona. Es el único caso que suelta sin decir qué intentó y sin gastar un intento: con un
	// token (API, MCP, jh), diga o no un nombre de agente, puede ser un agente con el token de su persona.
	Person bool
}

// Release devuelve un issue a la cola con un motivo corto y, salvo desde la web, lo que se intentó; queda en sus intentos. No se
// le vuelve a dar a quien lo tenía. Lo soltado con un token cuenta para el tope de intentos; lo que retira una persona en la web, no.
// Un relevo (by.Remaining) no cuenta hasta QueueMaxRelays y lo puede seguir cualquiera, también el mismo nombre en otra sesión.
func (s *Service) Release(ctx context.Context, p conv.Project, number int, actor conv.Actor, by Releaser, reason string) error {
	reason, hiddenWhy, err := attemptText(reason, queueReasonMax, ErrQueueReason)
	if err == nil && reason == "" {
		err = ErrQueueReason
	}
	if err != nil {
		return err
	}
	tried, hiddenTried, err := attemptText(by.Tried, queueTriedMax, ErrQueueTried)
	if err == nil && tried == "" && !by.Person {
		err = ErrQueueTried
	}
	if err != nil {
		return err
	}
	remaining, hiddenRemaining, err := attemptText(by.Remaining, queueTriedMax, ErrQueueRemaining)
	if err != nil {
		return err
	}
	where, hiddenWhere, err := attemptText(by.Where, queueWhereMax, ErrQueueWhere)
	if err != nil {
		return err
	}
	if by.Tokens < 0 || by.Tokens > QueueCapMaxTokens {
		return ErrQueueCap
	}
	relay := remaining != ""
	if where != "" && !relay {
		return ErrQueueRemaining
	}
	if err := s.expireQueue(ctx, p); err != nil {
		return err
	}
	gone := ""
	var back queueBack
	err = s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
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
		outcome := AttemptReleased
		// Quien lo retira no sabe por dónde iba: queda lo que el agente tenía guardado.
		if by.Person {
			outcome = AttemptRemoved
			if tried == "" && remaining == "" && where == "" {
				tried, remaining, where, hiddenTried = e.ProgressDone, e.ProgressRemaining, e.ProgressWhere, e.ProgressHidden
			}
		}
		now := queueTime(s.Now())
		writer := by.User
		// Un relevo dentro del tope no gasta intento y queda, como lo caducado, para quien sea: quien sigue puede llamarse igual.
		free := relay && int(e.Relays) < QueueMaxRelays
		releasedBy := e.Holder
		if free {
			releasedBy = ""
		}
		if err := q.QueueAttemptAdd(ctx, store.QueueAttemptAddParams{ProjectID: p.ID, IssueID: i.ID, Agent: e.Holder, WrittenBy: &writer,
			Outcome: outcome, Tried: tried, Why: reason, Relay: relay, Remaining: remaining, JigWhere: where,
			Hidden: hiddenWhy || hiddenTried || hiddenRemaining || hiddenWhere, TakenAt: e.TakenAt, EndedAt: now}); err != nil {
			return err
		}
		// Antes de soltar: al soltar se suma a lo gastado.
		if by.Tokens > 0 {
			if err := q.QueueCapSpend(ctx, store.QueueCapSpendParams{Tokens: by.Tokens, IssueID: i.ID}); err != nil {
				return err
			}
		}
		if err := q.QueueFree(ctx, store.QueueFreeParams{IssueID: i.ID, ReleasedBy: releasedBy, Reason: reason, Now: now, Failed: !by.Person && !free, Relayed: relay}); err != nil {
			return err
		}
		what, kind := "lo soltó "+e.Holder, MoveReleased
		switch {
		case relay:
			what, kind = "lo dejó de relevo "+e.Holder, MoveRelayed
		case by.Person:
			what, kind = "una persona se lo quitó a "+e.Holder, MoveTakenBack
		}
		if back, err = queueBackOf(ctx, q, i.ID, queueBack{number: number, agent: e.Holder, what: what, kind: kind}); err != nil {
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
	var except *uuid.UUID
	if by.Person {
		except = &by.User
	}
	s.queueMoved(ctx, p, QueueMove{Number: number, Kind: back.kind, Agent: back.agent, By: by.User, Tries: back.tries, MaxTries: back.max})
	s.queueNotify(ctx, p, except, back)
	return nil
}

// HeldBy es el nombre con que alguien tiene tomado el issue de la cola; "" si nadie (lo caducado ya no cuenta).
func (s *Service) HeldBy(ctx context.Context, p conv.Project, number int, issue uuid.UUID) (string, error) {
	if err := s.expireQueue(ctx, p); err != nil {
		return "", err
	}
	q, err := s.Queued(ctx, issue)
	return q.Holder, err
}

// QueueItem es un issue en la cola.
type QueueItem struct {
	Number      int
	Title       string
	Priority    int      // alta 1, normal 0, baja -1
	Needs       []string // lo que pide saber
	Folders     []string // carpetas que toca
	Size        int      // talla; 0 sin decir
	Level       int      // nivel mínimo; 0 ninguno
	Labels      []string // etiquetas del issue, en minúsculas: solo para las reglas de un agente
	Unmatched   string   // por qué ninguno de los que piden puede tomarlo; "" si alguno puede
	Tries       int      // intentos sin éxito desde que se puso
	MaxTries    int      // con cuántos espera a una persona, en este proyecto
	AddedBy     string
	AddedAt     time.Time
	Holder      string // "" libre
	HolderUser  *uuid.UUID
	HolderOwner *uuid.UUID
	TakenAt     time.Time
	ExpiresAt   time.Time
	Blocked     bool
	Awaiting    bool // un cambio con «fixes» ya entró y falta @verde
	Changed     bool // el título o la descripción cambiaron desde que se puso
	Others      string
	// NoAccess son los asignados que ya no pueden leer el proyecto: no frenan la cola (cola_sin_acceso.go). Solo se enseña a
	// quien gestiona los issues.
	NoAccess      []string
	ReleasedBy    string
	ReleaseReason string
	// Saved: lo que quien lo tiene apuntó de su trabajo (cola_estado.go); vacío si está libre o no apuntó nada.
	Saved WorkState
	// Sub-issues abiertos: alguno en la cola, y quién tiene asignados los demás. Con eso el padre no se reparte.
	PartsQueued bool
	PartAgents  []string
	// Asking: quien lo tuvo dejó una pregunta «bloqueado» que nadie ha contestado.
	Asking bool
	// Paused: el reparto de la cola está pausado (cola_pausa.go).
	Paused bool
	// PlanPaused: el issue del plan pausado que lo alcanza (cola_plan.go); 0 si ninguno.
	PlanPaused int
	// Cap es el tope de la tarea y lo que lleva (cola_tope.go).
	Cap QueueCap
	// Clashes es quién está en sus carpetas, con lo libre (cola_choques.go). Defer: por eso sale después de lo que no choca.
	// Hold: además el proyecto manda esperar y no se reparte. Las dos, como mucho un plazo desde que se vio.
	Clashes     []Clash
	Defer, Hold bool
	clashes     []Clash // sin juntar, para quitar lo de quien pide
	clashSince  time.Time
}

// Exhausted dice si agotó sus intentos y espera a una persona.
func (i QueueItem) Exhausted() bool { return i.Holder == "" && i.Tries >= i.MaxTries }

// TakeableBy dice si Take podría darle este issue a t, ya pasado por Declared (las mismas condiciones que QueueNext).
func (i QueueItem) TakeableBy(t Taker) bool { return i.takeable(t) && !(i.Hold && i.Postponed(t)) }

// partsBusy dice si sus sub-issues abiertos están en la cola o en manos de otro que agent (como QueueNext).
func (i QueueItem) partsBusy(agent string) bool {
	return i.PartsQueued || slices.ContainsFunc(i.PartAgents, func(a string) bool { return !strings.EqualFold(a, agent) })
}

// takeable es TakeableBy sin mirar quién está en sus carpetas.
func (i QueueItem) takeable(t Taker) bool {
	if t.Only != nil && !t.Only[i.Number] {
		return false
	}
	if i.Paused || i.PlanPaused != 0 || i.Holder != "" || i.Changed || i.Exhausted() || i.Cap.Over() || i.Awaiting || i.Blocked || i.Asking || strings.EqualFold(i.ReleasedBy, t.Agent) ||
		i.Others != "" && !strings.EqualFold(i.Others, t.Agent) || i.partsBusy(t.Agent) {
		return false
	}
	return i.fits(t)
}

// QueuedProjects son los proyectos que tienen algo en la cola, sin mirar quién puede verlos.
func (s *Service) QueuedProjects(ctx context.Context) ([]uuid.UUID, error) {
	return s.q.QueueProjects(ctx)
}

// Stops son los motivos de la tarea por los que un issue libre no se reparte, todos y en el orden en que se dicen; nil si no
// tiene ninguno.
func (i QueueItem) Stops() []string { return i.StopsIn(textos.IssuesEEspanol()) }

// StopsIn son los Stops en el idioma de ctx.
func (i QueueItem) StopsIn(ctx context.Context) []string {
	if i.Holder != "" {
		return nil
	}
	var out []string
	add := func(stops bool, why string) {
		if stops {
			out = append(out, why)
		}
	}
	add(i.Changed, textos.IssuesEEsperaCambio.T(ctx))
	add(i.Exhausted(), textos.IssuesEEsperaIntentos.T(ctx, i.Tries))
	add(i.Awaiting, textos.IssuesEEsperaPruebas.T(ctx))
	add(i.Cap.Over(), textos.IssuesEEsperaTope.T(ctx))
	add(i.Blocked, textos.IssuesEEsperaBloqueo.T(ctx))
	add(i.Asking, textos.IssuesEEsperaPregunta.T(ctx))
	add(i.Others != "", textos.IssuesEEsperaAsignado.T(ctx, i.Others))
	add(i.partsBusy(""), textos.IssuesEEsperaReparto.T(ctx))
	add(i.Paused, textos.IssuesEEsperaPausa.T(ctx)) // en español empieza por espera.RepartoPausado
	add(i.PlanPaused != 0, textos.IssuesEEsperaPlan.T(ctx, i.PlanPaused))
	add(i.Hold, textos.IssuesEEsperaChoque.T(ctx, ClashLineIn(ctx, i.Clashes)))
	return out
}

// Waiting dice por qué un issue libre no se reparte (el primero de Stops o, sin ninguno, Unmatched); "" si se puede tomar.
func (i QueueItem) Waiting() string { return i.WaitingIn(textos.IssuesEEspanol()) }

// WaitingIn es Waiting en el idioma de ctx.
func (i QueueItem) WaitingIn(ctx context.Context) string {
	if i.Holder != "" {
		return ""
	}
	if stops := i.StopsIn(ctx); len(stops) > 0 {
		return stops[0]
	}
	return i.UnmatchedIn(ctx)
}

// UnmatchedIn es Unmatched en el idioma de ctx.
func (i QueueItem) UnmatchedIn(ctx context.Context) string {
	switch i.Unmatched {
	case unmatchedNobody:
		return textos.IssuesENadiePidio.T(ctx)
	case unmatchedNoneCan:
		return textos.IssuesENadiePuede.T(ctx)
	}
	return i.Unmatched
}

// QueueWordIn dice en el idioma de ctx una prioridad, una talla o un nivel (PriorityLabel, SizeLabel, LevelLabel), que en
// formularios y API van siempre en español. Lo que no conoce sale igual.
func QueueWordIn(ctx context.Context, word string) string {
	switch word {
	case "alta":
		return textos.IssuesEPrioridadAlta.T(ctx)
	case "normal":
		return textos.IssuesEPrioridadNormal.T(ctx)
	case "baja":
		return textos.IssuesEPrioridadBaja.T(ctx)
	case "pequeña":
		return textos.IssuesETallaPequena.T(ctx)
	case "mediana":
		return textos.IssuesETallaMediana.T(ctx)
	case "grande":
		return textos.IssuesETallaGrande.T(ctx)
	case "bajo":
		return textos.IssuesENivelBajo.T(ctx)
	case "medio":
		return textos.IssuesENivelMedio.T(ctx)
	case "alto":
		return textos.IssuesENivelAlto.T(ctx)
	}
	return word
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
	return s.QueueNow(ctx, p)
}

// queueDue pregunta, sin bloquear nada, si expireQueue tendría algo que hacer: algún plazo vencido o algún tope pasado sin
// atender. Cubre de sobra a QueueExpired y QueueCapsDue: si dice que no, la transacción no habría cambiado nada.
const queueDue = `SELECT EXISTS (SELECT 1 FROM issue_queue WHERE project_id = $1 AND holder <> '' AND expires_at <= $2::timestamptz)
    OR EXISTS (SELECT 1 FROM issue_queue_caps c JOIN issue_queue q ON q.issue_id = c.issue_id
        WHERE c.project_id = $1 AND (c.told_at IS NULL OR c.take_away AND q.holder <> '')
          AND jighub_cola_pasada(c.max_tokens, c.spent_tokens + c.take_tokens, c.max_minutes,
              jighub_cola_segundos(c.spent_seconds, q.taken_at, $2::timestamptz)))`

// ExpireIfDue es expireQueue abriendo la transacción solo si hay algo que devolver o anotar: para las páginas, que así lo
// preguntan en una lectura que viaja con otras (db.Juntas) y la escritura, casi nunca necesaria, va después.
func (s *Service) ExpireIfDue(p conv.Project) (due, expire func(context.Context) error) {
	var pending bool
	due = func(ctx context.Context) error {
		return db.Joined{Pool: s.pool}.QueryRow(ctx, queueDue, p.ID, queueTime(s.Now())).Scan(&pending)
	}
	expire = func(ctx context.Context) error {
		if !pending {
			return nil
		}
		return s.expireQueue(ctx, p)
	}
	return due, expire
}

// QueueNow es Queue sin devolver antes lo caducado: para quien ya lo hizo (ExpireIfDue).
func (s *Service) QueueNow(ctx context.Context, p conv.Project) ([]QueueItem, error) {
	var peers []uuid.UUID
	var gone queueGone
	var limits QueueLimits
	if err := db.Juntas(ctx,
		func(ctx context.Context) (err error) {
			peers, err = s.crossReadable(ctx, []uuid.UUID{p.ID})
			return err
		},
		func(ctx context.Context) (err error) { gone, err = s.queueGone(ctx, p); return err },
		func(ctx context.Context) (err error) { limits, err = s.QueueLimits(ctx, p); return err },
	); err != nil {
		return nil, err
	}
	rows, err := s.q.QueueList(ctx, store.QueueListParams{ProjectID: p.ID, CrossReadable: peers, Gone: gone.assigned, GoneAskers: gone.asked})
	if err != nil {
		return nil, err
	}
	out := queueItems(rows, limits)
	if err := markPlanPauses(ctx, s.q, p.ID, out); err != nil {
		return nil, err
	}
	if err := markCaps(ctx, s.q, p.ID, out, s.Now()); err != nil {
		return nil, err
	}
	s.markClashes(ctx, p.ID, out, limits)
	if err := markUnmatched(ctx, s.q, s.QueueAccess, p.ID, out, s.Now()); err != nil {
		return nil, err
	}
	return out, nil
}

func queueItems(rows []store.QueueListRow, limits QueueLimits) []QueueItem {
	out := make([]QueueItem, len(rows))
	for k, r := range rows {
		out[k] = QueueItem{Number: int(r.Number), Title: r.Title, Priority: int(r.Priority), Needs: r.Needs, Folders: r.Folders, Size: int(r.Size), Level: int(r.Level),
			Labels: r.Labels, Tries: int(r.Tries), MaxTries: limits.Tries, Paused: limits.Pause.On(), AddedBy: r.AddedByHandle, AddedAt: r.AddedAt.Time,
			Holder: r.Holder, HolderUser: r.HolderUser, HolderOwner: r.HolderOwner, TakenAt: r.TakenAt.Time, ExpiresAt: r.ExpiresAt.Time,
			Blocked: r.Blocked, Awaiting: r.Awaiting, Changed: r.Changed, Others: r.Others, PartsQueued: r.PartsQueued, PartAgents: r.PartAgents, Asking: r.Asking, NoAccess: splitNames(r.NoAccess), Saved: WorkState{Done: claves.Redact(r.ProgressDone), Remaining: claves.Redact(r.ProgressRemaining), Where: claves.Redact(r.ProgressWhere), At: r.ProgressAt.Time}, ReleasedBy: r.ReleasedBy, ReleaseReason: claves.Redact(r.ReleaseReason), clashSince: r.ClashSince.Time}
	}
	return out
}

// QueueState es cómo está un issue en la cola.
type QueueState struct {
	In       bool
	Priority int
	Holder   string
	Needs    []string
	Folders  []string
	Size     int
	Level    int
	Tries    int
	MaxTries int // con cuántos espera a una persona, en este proyecto
	// Reason es por qué volvió a la cola la última vez; "" si no volvió. Lo pudo escribir quien lo soltó: es un dato.
	Reason string
}

// Exhausted dice si agotó sus intentos y espera a una persona.
func (q QueueState) Exhausted() bool { return q.In && q.Holder == "" && q.Tries >= q.MaxTries }

// Queued dice si el issue está en la cola, con qué prioridad, quién lo tiene, qué pide saber y cuántos intentos lleva.
func (s *Service) Queued(ctx context.Context, issue uuid.UUID) (QueueState, error) {
	r, err := s.q.QueuePeek(ctx, store.QueuePeekParams{IssueID: issue, MaxTries: QueueMaxTries})
	if errors.Is(err, pgx.ErrNoRows) {
		return QueueState{}, nil
	}
	if err != nil {
		return QueueState{}, err
	}
	return QueueState{In: true, Priority: int(r.Priority), Holder: r.Holder, Needs: r.Needs, Folders: r.Folders, Size: int(r.Size), Level: int(r.Level), Tries: int(r.Tries), MaxTries: int(r.MaxTries), Reason: claves.Redact(r.ReleaseReason)}, nil
}
