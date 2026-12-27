package issues

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"

	"jighub/internal/conv"
	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// ErrNotConverted: no hay conversión en discusión que deshacer en este issue.
var ErrNotConverted = idioma.NuevoError(textos.IssuesENoConvertido)

// UndoDiscussion deshace la conversión del issue en discusión. No borra nada: la discusión conserva sus comentarios y sus
// enlaces, y el issue los suyos. reopened: se reabrió porque lo había cerrado la conversión; uno que ya estaba cerrado
// antes sigue como estaba.
func (s *Service) UndoDiscussion(ctx context.Context, p conv.Project, number int, actor conv.Actor) (discussion int32, reopened bool, err error) {
	var (
		closedByIt bool
		notify     func(context.Context)
	)
	err = s.inTx(ctx, func(ctx context.Context, q *store.Queries) error {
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
		// Deshacer escribe en la discusión: en solo lectura, no.
		if pr, err := q.GetProjectByID(ctx, p.ID); err != nil {
			return err
		} else if pr.DiscussionsOn && pr.DiscussionsReadOnly {
			return conv.ErrReadOnly
		}
		d, err := q.DiscussionFromIssue(ctx, store.DiscussionFromIssueParams{ProjectID: p.ID, Issue: int32(number)})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotConverted
		} else if err != nil {
			return err
		}
		if d.FromIssueUndone {
			return ErrNotConverted
		}
		discussion = d.Number
		// La conversión abre la discusión y cierra el issue en la misma transacción: las dos horas son la misma.
		closedByIt = cur.State == "closed" && cur.ClosedAt.Valid && cur.ClosedAt.Time.Equal(convertedAt(d))
		if err := q.UndoDiscussionFromIssue(ctx, d.ID); err != nil {
			return err
		}
		notify, err = s.conv.RecordEventIn(ctx, q, Subject(p, number), actor, "conversion_undone", map[string]any{"discussion": d.Number})
		return err
	})
	if err != nil {
		return 0, false, err
	}
	after := context.WithoutCancel(ctx)
	notify(after)
	if closedByIt {
		if err := s.Reopen(after, p, number, actor); err != nil {
			slog.ErrorContext(after, "issues: conversión deshecha, pero no se pudo reabrir", "issue", number, "error", err)
		} else {
			reopened = true
		}
	}
	return discussion, reopened, nil
}

// convertedAt es cuándo se hizo la conversión que está en pie.
func convertedAt(d store.Discussion) time.Time {
	if d.FromIssueAt.Valid {
		return d.FromIssueAt.Time
	}
	return d.CreatedAt.Time
}
