package issues

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"jighub/internal/conv"
	"jighub/internal/store"
)

// Vuelve solo (docs/diseno/COLA-DE-AGENTES.md): un issue de la cola que cerró un cambio y que se reabre porque ese cambio se
// revirtió vuelve con lo que una persona le puso, contando el intento. Solo vuelve lo que ya estaba: lo guarda un disparador al
// cerrarlo un cambio, así que un `fixes` sobre un issue que nadie metió, o que alguien sacó, no mete nada.

// requeued es lo que hay que contar, ya confirmado, de un issue que volvió a la cola.
type requeued struct {
	back     queueBack
	priority int
	needs    []string
	waits    bool   // su texto cambió: no se reparte hasta que una persona lo vuelva a poner
	gone     string // a quién se quitó la asignación que puso la cola
}

// reopenByRevert reabre el issue que cerró el cambio de link (del proyecto p), revertido en @by, y lo devuelve a la cola. Las dos
// cosas y el estado del vínculo en una transacción: reabrirlo sin devolverlo perdería el trabajo, y con el vínculo todavía
// «cerrado» reponer el arreglo no lo volvería a cerrar.
func (s *Service) reopenByRevert(ctx context.Context, p, target conv.Project, link store.IssueLandLink, i Issue, by uint64, data map[string]any, revert landRef) error {
	var row store.Issue
	var again *requeued
	err := s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		locked, err := queueLock(ctx, q, target, i.Number)
		if err != nil {
			return err
		}
		// Antes de reabrir: el cambio de estado olvida lo guardado.
		was, err := q.QueueClosedTake(ctx, store.QueueClosedTakeParams{IssueID: locked.ID, LandProjectID: p.ID})
		queued := err == nil
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		row, err = q.ReopenIssue(ctx, store.ReopenIssueParams{ProjectID: target.ID, Number: int32(i.Number)})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrState
		}
		if err != nil {
			return err
		}
		if err := q.SetIssueLandLinkState(ctx, store.SetIssueLandLinkStateParams{ProjectID: p.ID, IssueProjectID: link.IssueProjectID,
			IssueNumber: link.IssueNumber, Tx: link.Tx, Rel: link.Rel, State: "reverted"}); err != nil || !queued {
			return err
		}
		again, err = s.requeue(ctx, q, p, target, i.Number, was, uint64(link.Tx), by)
		return err
	})
	if err != nil {
		return err
	}
	err = s.afterReopen(ctx, target, fromRow(row), conv.System, data, revert, i.DuplicateOf)
	if again != nil {
		b := again.back
		s.queueUnassigned(ctx, target, b.number, conv.System, again.gone)
		s.queueMoved(ctx, target, QueueMove{Number: b.number, Kind: b.kind, Agent: b.agent, Tries: b.tries, MaxTries: b.max, Tx: b.tx})
		s.queueNotify(ctx, target, nil, b)
		if b.tries < b.max && !again.waits {
			s.queueAdded(ctx, target, QueuedWork{Number: b.number, Priority: again.priority, Needs: again.needs})
		}
	}
	return err
}

// requeue pone otra vez, libre, lo que el issue tenía en la cola y anota el intento. nil: ya estaba en la cola. tx es el cambio
// de p que lo había cerrado; si p no es el proyecto del issue, ni su número ni su autor pasan a este.
func (s *Service) requeue(ctx context.Context, q *store.Queries, p, target conv.Project, number int, was store.IssueQueueClosed, tx, by uint64) (*requeued, error) {
	holder, takenAt := "", pgtype.Timestamptz{}
	if was.Held {
		h, err := q.QueueClosedHolder(ctx, store.QueueClosedHolderParams{IssueID: was.IssueID, DoneAt: was.ClosedAt})
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return nil, err
		}
		holder, takenAt = h.Holder, h.TakenAt
	}
	agent, why, what, shownTx := holder, fmt.Sprintf("su cambio @%d se revirtió en @%d", tx, by), fmt.Sprintf("se revirtió @%d", tx), tx
	if p.ID != target.ID {
		why, shownTx = "se revirtió el cambio de otro proyecto que lo había cerrado", 0
		what = why
		if agent == "" {
			agent = "otro proyecto"
		}
	} else if agent == "" {
		r, err := q.GetTrunkRecord(ctx, store.GetTrunkRecordParams{ProjectID: p.ID, Tx: int64(tx)})
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return nil, err
		}
		if agent = r.Agent; agent == "" {
			agent = "sin nombre"
		}
	}
	now := queueTime(s.Now())
	// Sin mirar el tope de la cola: vuelve a un sitio que ya era suyo, y rechazarlo lo perdería.
	n, err := q.QueueRestore(ctx, store.QueueRestoreParams{IssueID: was.IssueID, ProjectID: target.ID, Priority: was.Priority, Needs: was.Needs,
		Folders: was.Folders, Size: was.Size, Level: was.Level, ManualRank: was.ManualRank, AddedBy: was.AddedBy, AddedAt: was.AddedAt,
		Tries: was.Tries + 1, Relays: was.Relays, Changed: was.Changed, ReleaseReason: why, ReleasedAt: now})
	if err != nil || n == 0 {
		return nil, err
	}
	if err := q.QueueAttemptAdd(ctx, store.QueueAttemptAddParams{ProjectID: target.ID, IssueID: was.IssueID, Agent: agent, Outcome: AttemptReverted,
		Why: why, TakenAt: takenAt, EndedAt: now}); err != nil {
		return nil, err
	}
	out := &requeued{priority: int(was.Priority), needs: was.Needs, waits: was.Changed}
	if out.back, err = queueBackOf(ctx, q, was.IssueID, queueBack{number: number, agent: agent, what: what, kind: MoveReverted, tx: shownTx}); err != nil {
		return nil, err
	}
	// La asignación que puso la cola se quedó en el issue cerrado: con ella solo podría tomarlo el mismo nombre.
	if was.HolderAssigned && holder != "" {
		if out.gone, err = queueUnassign(ctx, q, target, number, was.IssueID, holder); err != nil {
			return nil, err
		}
	}
	return out, nil
}
