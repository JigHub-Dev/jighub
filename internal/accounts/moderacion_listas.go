package accounts

import (
	"context"
	"errors"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/idioma"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// Retirar el nombre y la descripción de una lista de proyectos o de una colección. La dirección salía del nombre, así que
// también cambia. Los proyectos que reúne se quedan. Mientras la acción siga vigente no se pueden poner otros textos
// (disparadores de la base).

// BlankList retira los textos de una lista de proyectos, de una cuenta o de una organización.
func (s *Service) BlankList(ctx context.Context, c Caller, id uuid.UUID, reason string) error {
	return s.blankTexts(ctx, c, id, reason, blankTarget{
		save: `INSERT INTO moderation_actions (list_id, reason, by_id, saved)
			SELECT l.id, $2, $3, jsonb_build_object('name', l.name, 'description', l.description, 'slug', l.slug)
			FROM project_lists l WHERE l.id = $1
			RETURNING (SELECT l.org_id FROM project_lists l WHERE l.id = list_id)`,
		blank: `UPDATE project_lists SET name = 'Lista retirada', description = '',
			slug = 'retirada-' || left(replace(id::text, '-', ''), 12), updated_at = now() WHERE id = $1`,
		action: "moderation.list.blank", kind: "project_list",
		missing: textos.OrgHListaNoExiste, twice: textos.OrgHListaYaRetirada,
	})
}

// BlankCollection retira los textos de una colección.
func (s *Service) BlankCollection(ctx context.Context, c Caller, id uuid.UUID, reason string) error {
	return s.blankTexts(ctx, c, id, reason, blankTarget{
		save: `INSERT INTO moderation_actions (collection_id, reason, by_id, saved)
			SELECT x.id, $2, $3, jsonb_build_object('title', x.title, 'description', x.description, 'slug', x.slug)
			FROM collections x WHERE x.id = $1
			RETURNING (SELECT x.org_id FROM collections x WHERE x.id = collection_id)`,
		blank: `UPDATE collections SET title = 'Colección retirada', description = '',
			slug = 'retirada-' || left(replace(id::text, '-', ''), 12), updated_at = now() WHERE id = $1`,
		action: "moderation.collection.blank", kind: "collection",
		missing: textos.OrgHColeccionNoExiste, twice: textos.OrgHColeccionYaRetirada,
	})
}

type blankTarget struct {
	save, blank, action, kind string
	missing, twice            idioma.Texto
}

func (s *Service) blankTexts(ctx context.Context, c Caller, id uuid.UUID, reason string, t blankTarget) error {
	reason, err := s.moderationReason(ctx, c, reason)
	if err != nil {
		return err
	}
	all := moderationCtx(ctx)
	tx, err := s.pool.Begin(all)
	if err != nil {
		return err
	}
	defer tx.Rollback(all)
	var org *uuid.UUID
	err = tx.QueryRow(all, t.save, id, reason, c.Actor.ID).Scan(&org)
	if errors.Is(err, pgx.ErrNoRows) {
		return errFijo(KindNotFound, t.missing)
	}
	if err != nil {
		if isUnique(err) {
			return errFijo(KindConflict, t.twice)
		}
		return err
	}
	if _, err := tx.Exec(all, t.blank, id); err != nil {
		return err
	}
	if err := audit.Write(all, store.New(tx), audit.Event{OrgID: org, Action: t.action, ResourceKind: t.kind, ResourceID: id.String(), IP: c.IP,
		Detail: map[string]any{"motivo": reason}}.By(c.Actor)); err != nil {
		return err
	}
	return tx.Commit(all)
}

// restoreLists devuelven lo retirado al deshacer; cada una recibe el id de la acción y no hace nada si era de otra cosa. Si
// entretanto alguien tomó la dirección de antes, se queda la de ahora.
var restoreLists = []string{
	`UPDATE project_lists l SET name = a.saved->>'name', description = a.saved->>'description',
		slug = CASE WHEN EXISTS (SELECT 1 FROM project_lists y WHERE y.id <> l.id AND y.slug = a.saved->>'slug'
			AND y.user_id IS NOT DISTINCT FROM l.user_id AND y.org_id IS NOT DISTINCT FROM l.org_id) THEN l.slug ELSE a.saved->>'slug' END
		FROM moderation_actions a WHERE a.id = $1 AND l.id = a.list_id`,
	`UPDATE collections x SET title = a.saved->>'title', description = a.saved->>'description',
		slug = CASE WHEN EXISTS (SELECT 1 FROM collections y WHERE y.id <> x.id AND y.slug = a.saved->>'slug') THEN x.slug ELSE a.saved->>'slug' END
		FROM moderation_actions a WHERE a.id = $1 AND x.id = a.collection_id`,
}
