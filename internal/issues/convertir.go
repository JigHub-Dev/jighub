package issues

import (
	"context"
	"errors"
	"log/slog"

	"github.com/jackc/pgx/v5"

	"jighub/internal/conv"
	"jighub/internal/store"
)

// Convertir un issue en discusión: el issue queda cerrado, con su conversación, y no se reabre.
var (
	ErrConverted      = errors.New("este issue se convirtió en una discusión: el trabajo sigue allí")
	ErrFromDiscussion = errors.New("este issue salió de una discusión: no se convierte de vuelta")
)

// notConverted es ErrConverted si el issue se convirtió en una discusión de su proyecto.
func (s *Service) notConverted(ctx context.Context, p conv.Project, number int) error {
	d, err := s.q.DiscussionFromIssue(ctx, store.DiscussionFromIssueParams{ProjectID: p.ID, Issue: int32(number)})
	if errors.Is(err, pgx.ErrNoRows) || err == nil && d.FromIssueUndone {
		return nil
	}
	if err != nil {
		return err
	}
	return ErrConverted
}

// ToDiscussion cierra el issue porque pasa a ser una discusión. create la abre en la misma transacción, con la fila del issue
// bloqueada, y devuelve su número: si algo falla no queda nada hecho. Con varias réplicas, quien llega segundo espera esa fila
// y recibe ErrConverted. Un issue abierto queda cerrado como «no se hará»; uno ya cerrado conserva su motivo.
func (s *Service) ToDiscussion(ctx context.Context, p conv.Project, number int, actor conv.Actor, create func(context.Context, *store.Queries, store.Issue) (int32, error)) (int32, error) {
	var (
		discussion int32
		row        store.Issue
		closed     bool
		notify     func(context.Context)
	)
	err := s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
		cur, err := q.GetIssueForUpdate(ctx, store.GetIssueForUpdateParams{ProjectID: p.ID, Number: int32(number)})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		} else if err != nil {
			return err
		}
		if _, err := q.GetIssueTransferFrom(ctx, store.GetIssueTransferFromParams{FromProjectID: p.ID, FromNumber: int32(number)}); err == nil {
			return ErrTransferred
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		became, born, err := conv.IssueDiscussions(ctx, q, p.ID, int32(number))
		if err != nil {
			return err
		}
		if became != nil && !became.FromIssueUndone {
			return ErrConverted
		}
		if born != nil {
			return ErrFromDiscussion
		}
		if discussion, err = create(ctx, q, cur); err != nil {
			return err
		}
		row = cur
		kind, data := "to_discussion", map[string]any{"discussion": discussion}
		if cur.State == "open" {
			reason := NotPlanned
			if row, err = q.CloseIssue(ctx, store.CloseIssueParams{ProjectID: p.ID, Number: int32(number), CloseReason: &reason, ClosedBy: &actor.Name}); err != nil {
				return err
			}
			kind, closed = "closed", true
			data["reason"] = reason
		}
		notify, err = s.conv.RecordEventIn(ctx, q, Subject(p, number), actor, kind, data)
		return err
	})
	if err != nil {
		return 0, err
	}
	// Ya está hecho: lo que sigue son avisos, los mismos de cerrar un issue a mano.
	after := context.WithoutCancel(ctx)
	notify(after)
	if closed {
		if s.OnState != nil {
			s.OnState(after, p.ID, number, "closed")
		}
		i := fromRow(row)
		if err := s.notifyState(after, p, i, actor, "closed", landRef{}); err != nil {
			slog.ErrorContext(after, "issues: no se pudo avisar del cierre", "issue", number, "error", err)
		}
		if err := s.notifyUnblocked(after, p, i, actor); err != nil {
			slog.ErrorContext(after, "issues: no se pudo avisar a los desbloqueados", "issue", number, "error", err)
		}
	}
	return discussion, nil
}
