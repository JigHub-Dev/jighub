package issues

// La cola no cuenta como freno a quien ya no tiene acceso: el asignado que no puede leer el proyecto (salió del equipo, se
// traspasó, o quien responde por el agente lo perdió) ni la pregunta «bloqueado» de una cuenta que ya no puede trabajar aquí.
// La asignación no se quita: eso lo decide una persona, y quien gestiona los issues ve quién es (QueueItem.NoAccess). Tampoco
// cuenta como quien puede tomar algo el que pidió y ya no puede trabajar aquí (markUnmatched, internal/porque).

import (
	"context"
	"errors"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/store"
)

// AccessCheck dice si una cuenta todavía puede leer el proyecto y si puede trabajar en él.
type AccessCheck func(ctx context.Context, userID, projectID uuid.UUID) (reads, works bool)

// Works dice si la cuenta puede todavía trabajar en el proyecto; sin comprobación, sí.
func (a AccessCheck) Works(ctx context.Context, userID, projectID uuid.UUID) bool {
	if a == nil {
		return true
	}
	_, works := a(ctx, userID, projectID)
	return works
}

// AccountOff dice si la cuenta de un agente está desactivada o borrada: no se le reparte.
func AccountOff(u store.User) bool { return u.DisabledAt.Valid || u.DeletedAt.Valid }

// QueueAccessFrom es el AccessCheck con los permisos de hoy. Trabajar pide un rol: el piso de lector de un proyecto público
// no basta. Si no se puede saber, o la cuenta solo está en pausa, cuenta que sí.
func QueueAccessFrom(q store.Querier, az *authz.Authorizer) AccessCheck {
	return func(ctx context.Context, userID, projectID uuid.UUID) (reads, works bool) {
		ctx = authz.WithoutOrigin(authz.WithoutSession(ctx)) // se pregunta por otra cuenta
		u, err := q.GetUser(ctx, userID)
		if err != nil || u.PausedAt.Valid {
			return true, true
		}
		p, err := q.ProjectByID(ctx, projectID)
		if err != nil {
			return true, true
		}
		actor, res := authz.ActorOf(u), authz.ProjectRes(p)
		d, err := az.Decide(ctx, actor, authz.ProjectRead, res)
		if err != nil {
			return true, true
		}
		if !d.Allowed {
			return false, false
		}
		has, err := az.HasRole(ctx, actor, res)
		return true, err != nil || has
	}
}

// Las cuentas que hoy frenan algo de la cola: asignadas a un issue abierto de ella o a un sub-issue abierto suyo, y (asked)
// las que dejaron en él una pregunta «bloqueado» sin contestar. Mismas filas que miran QueueNext y QueueList.
const queueAccountsSQL = `
SELECT a.user_id, false AS asked
FROM issue_queue q JOIN issues i ON i.id = q.issue_id JOIN issue_assignees a ON a.issue_id = i.id
WHERE q.project_id = $1 AND i.state = 'open' AND a.user_id IS NOT NULL
UNION
SELECT a.user_id, false
FROM issue_queue q JOIN issue_parents ip ON ip.parent_id = q.issue_id JOIN issues c ON c.id = ip.child_id AND c.state = 'open'
    JOIN issue_assignees a ON a.issue_id = c.id
WHERE q.project_id = $1 AND a.user_id IS NOT NULL
UNION
SELECT aq.asker, true
FROM issue_queue q JOIN agent_questions aq ON aq.issue_id = q.issue_id
WHERE q.project_id = $1 AND aq.state = 'waiting' AND aq.blocked AND aq.asker IS NOT NULL`

// queueGone son las cuentas que la cola deja de contar.
type queueGone struct {
	assigned []uuid.UUID // asignadas que no pueden leer el proyecto
	asked    []uuid.UUID // con una pregunta «bloqueado» que no pueden trabajar en él
}

func (s *Service) queueGone(ctx context.Context, p conv.Project) (queueGone, error) {
	out := queueGone{assigned: []uuid.UUID{}, asked: []uuid.UUID{}}
	if s.QueueAccess == nil {
		return out, nil
	}
	rows, err := s.pool.Query(ctx, queueAccountsSQL, p.ID)
	if err != nil {
		return out, err
	}
	type held struct {
		user  uuid.UUID
		asked bool
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (held, error) {
		var h held
		err := row.Scan(&h.user, &h.asked)
		return h, err
	})
	if err != nil {
		return out, err
	}
	type access struct{ reads, works bool }
	seen := map[uuid.UUID]access{}
	for _, h := range list {
		a, known := seen[h.user]
		if !known {
			a.reads, a.works = s.QueueAccess(ctx, h.user, p.ID)
			seen[h.user] = a
		}
		switch {
		case h.asked && !a.works:
			out.asked = append(out.asked, h.user)
		case !h.asked && !a.reads:
			out.assigned = append(out.assigned, h.user)
		}
	}
	return out, nil
}

// freeStranded devuelve a la cola, sin gastar intento, lo que tiene tomado quien ya no puede trabajar en el proyecto: con la
// cuenta desactivada o sin su rol no puede renovarlo, entregarlo ni soltarlo, y se quedaría parado hasta caducar. Lo que
// llevaba guardado queda como intento retirado. Se mira cuando alguien pide trabajo.
func (s *Service) freeStranded(ctx context.Context, p conv.Project) error {
	if s.QueueAccess == nil {
		return nil
	}
	rows, err := s.pool.Query(ctx, `SELECT q.issue_id, i.number, q.holder_user FROM issue_queue q JOIN issues i ON i.id = q.issue_id
WHERE q.project_id = $1 AND q.holder <> '' AND q.holder_user IS NOT NULL
    AND NOT EXISTS (SELECT 1 FROM issue_land_links l WHERE l.issue_project_id = i.project_id AND l.issue_number = i.number AND l.rel = 'fixes' AND l.state = 'pending')`, p.ID)
	if err != nil {
		return err
	}
	type claim struct {
		issue  uuid.UUID
		number int32
		user   uuid.UUID
	}
	held, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (claim, error) {
		var c claim
		err := row.Scan(&c.issue, &c.number, &c.user)
		return c, err
	})
	if err != nil {
		return err
	}
	var stuck []claim
	works := map[uuid.UUID]bool{}
	for _, c := range held {
		w, known := works[c.user]
		if !known {
			w = s.QueueAccess.Works(ctx, c.user, p.ID)
			works[c.user] = w
		}
		if !w {
			stuck = append(stuck, c)
		}
	}
	if len(stuck) == 0 {
		return nil
	}
	type freed struct {
		number            int
		agent, unassigned string
	}
	var done []freed
	err = s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		if err := q.LockIssueRelations(ctx, "cola:"+p.ID.String()); err != nil {
			return err
		}
		for _, c := range stuck {
			e, err := q.QueueEntry(ctx, c.issue)
			if errors.Is(err, pgx.ErrNoRows) {
				continue
			}
			if err != nil {
				return err
			}
			// Entre la lectura y el cierre pudo soltarse, o tomarlo otro.
			if e.Holder == "" || e.HolderUser == nil || *e.HolderUser != c.user {
				continue
			}
			why := e.Holder + " ya no puede trabajar en el proyecto"
			if err := s.keepState(ctx, q, p, c.issue, e, why); err != nil {
				return err
			}
			if err := q.QueueFree(ctx, store.QueueFreeParams{IssueID: c.issue, ReleasedBy: "", Reason: why, Now: queueTime(s.Now())}); err != nil {
				return err
			}
			f := freed{number: int(c.number), agent: e.Holder}
			if e.HolderAssigned {
				if f.unassigned, err = queueUnassign(ctx, q, p, f.number, c.issue, e.Holder); err != nil {
					return err
				}
			}
			done = append(done, f)
		}
		return nil
	})
	if err != nil {
		return err
	}
	for _, f := range done {
		s.queueUnassigned(ctx, p, f.number, conv.System, f.unassigned)
		s.queueMoved(ctx, p, QueueMove{Number: f.number, Kind: MoveTakenBack, Agent: f.agent})
	}
	return nil
}

// splitNames parte la lista «a, b» de QueueList (un nombre no lleva comas); nil si está vacía.
func splitNames(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(s, ", ")
}
