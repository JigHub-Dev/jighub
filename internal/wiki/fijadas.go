package wiki

// Páginas fijadas al principio del índice. Las decide quien mantiene el proyecto; soltarlas deshace.

import (
	"context"
	"errors"
	"net/http"

	"github.com/jackc/pgx/v5"

	"jighub/internal/authz"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// MaxPinned son las páginas que caben fijadas.
const MaxPinned = 10

var (
	errWhoPins = newError(http.StatusForbidden, textos.IssuesDWikiErrQuienFija)
	ErrPinned  = newError(http.StatusConflict, counted(textos.IssuesDWikiErrFijadas, MaxPinned))
)

// Pin fija la página de la dirección slug, o la suelta.
func (s *Service) Pin(ctx context.Context, p store.Project, who Who, slug string, pinned bool) error {
	fresh, err := s.q.GetProjectByID(ctx, p.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if err := s.canRead(ctx, fresh, who); err != nil {
		return err
	}
	if who.Actor.IsAnonymous() {
		return ErrLogin
	}
	if !s.authz.Can(ctx, who.Actor, authz.ProjectSettings, authz.ProjectRes(fresh)) {
		return errWhoPins
	}
	if err := frozen(fresh); err != nil {
		return err
	}
	page, _, _, err := s.open(ctx, fresh, who, slug)
	if err != nil {
		return err
	}
	return s.conv.DocTx(ctx, func(ctx context.Context, q *store.Queries) error {
		cur, err := q.LockWikiPage(ctx, page.ID)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if pinned && !cur.PinnedAt.Valid {
			if err := q.LockWikiPins(ctx, fresh.ID); err != nil {
				return err
			}
			n, err := q.CountPinnedWikiPages(ctx, fresh.ID)
			if err != nil {
				return err
			}
			if n >= MaxPinned {
				return ErrPinned
			}
		}
		return q.SetWikiPagePinned(ctx, store.SetWikiPagePinnedParams{Pinned: pinned, ID: cur.ID})
	})
}
