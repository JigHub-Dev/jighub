package wiki

// Las páginas borradas cuyo texto aún se conserva: verlas y restaurarlas. Eliminarlas para siempre es de personas y va aparte
// (Ajustes → Borrado).

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/conv"
	"jighub/internal/hechos"
	"jighub/internal/store"
)

// Trashed es una página borrada que se puede restaurar.
type Trashed struct {
	ID          uuid.UUID
	Slug, Title string
	DeletedAt   time.Time
	DeletedBy   string
	Hidden      bool
}

// restorable dice, para quien ya puede editar la wiki, qué borradas puede restaurar: las que borró su cuenta y, si mantiene
// el proyecto, cualquiera. Así quien solo escribe no deshace lo que otra persona quitó. Una oculta, solo quien modera.
func (s *Service) restorable(ctx context.Context, p store.Project, who Who) (func(store.ListDeletedWikiPagesRow) bool, error) {
	if err := s.canEdit(ctx, p, who); err != nil {
		return nil, err
	}
	role, err := s.authz.ProjectRole(ctx, who.Actor, authz.ProjectRes(p))
	if err != nil {
		return nil, err
	}
	maintains, mod := role.AtLeast(authz.RoleMaintainer), s.moderator(ctx, p, who)
	return func(r store.ListDeletedWikiPagesRow) bool {
		if r.Hidden && !mod {
			return false
		}
		return maintains || r.DeletedByID != nil && *r.DeletedByID == who.User.ID
	}, nil
}

// Deleted son las páginas borradas que who puede restaurar, de la última a la primera (como mucho MaxPages).
func (s *Service) Deleted(ctx context.Context, p store.Project, who Who) ([]Trashed, error) {
	may, err := s.restorable(ctx, p, who)
	if err != nil {
		return nil, err
	}
	rows, err := s.q.ListDeletedWikiPages(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	out := []Trashed{}
	for _, r := range rows {
		if !may(r) {
			continue
		}
		by := ""
		if r.DeletedBy != nil {
			by = *r.DeletedBy
		}
		out = append(out, Trashed{ID: r.ID, Slug: r.Slug, Title: r.Title, DeletedAt: r.DeletedAt.Time, DeletedBy: by, Hidden: r.Hidden})
	}
	return out, nil
}

// Undelete restaura la página borrada de ese id, con su historia, y devuelve su dirección. Si otra página tomó la dirección
// entretanto, vuelve con un final en la suya.
func (s *Service) Undelete(ctx context.Context, p store.Project, who Who, id uuid.UUID, ip string) (string, error) {
	may, err := s.restorable(ctx, p, who)
	if err != nil {
		return "", err
	}
	rows, err := s.q.ListDeletedWikiPages(ctx, p.ID)
	if err != nil {
		return "", err
	}
	found, hidden := false, false
	for _, r := range rows {
		if r.ID == id {
			found, hidden = may(r), r.Hidden
			break
		}
	}
	if !found { // la que no existe y la que no le toca se contestan igual
		return "", ErrNotFound
	}
	var to, title string
	var number int32
	err = s.conv.DocTx(ctx, func(ctx context.Context, q *store.Queries) error {
		cur, err := q.LockDeletedWikiPage(ctx, store.LockDeletedWikiPageParams{ProjectID: p.ID, ID: id})
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		to, title, number = cur.Slug, cur.Title, cur.Number
		if _, err := q.GetWikiPage(ctx, store.GetWikiPageParams{ProjectID: p.ID, Slug: to}); err == nil {
			to = suffixed(to)
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if err := s.conv.RestoreDoc(ctx, q, cur.CommentID); err != nil {
			return err
		}
		if err := q.DeleteWikiAlias(ctx, store.DeleteWikiAliasParams{ProjectID: p.ID, Slug: to}); err != nil {
			return err
		}
		if err := q.UndeleteWikiPage(ctx, store.UndeleteWikiPageParams{ID: cur.ID, Slug: to}); err != nil {
			return err
		}
		// Sin el título, como al borrar.
		return audit.Write(ctx, q, audit.Event{OrgID: &p.OrgID, Action: audit.WikiPageRestore, ResourceKind: "project", ResourceID: p.ID.String(),
			IP: ip, Detail: map[string]any{"page": cur.Number}}.By(who.Actor))
	})
	if errors.Is(err, conv.ErrNotFound) {
		err = ErrNotFound
	}
	if unique(err) {
		err = ErrTaken
	}
	if err != nil {
		return "", err
	}
	hechos.Apuntar(ctx, s.q, p, hechos.WikiRestored, who.Actor, nil)
	if !hidden {
		s.avisar(ctx, p, who, hechos.WikiRestored, pageData(number, to, title))
	}
	return to, nil
}
