package accounts

import (
	"context"

	"jighub/internal/audit"
	"jighub/internal/store"
	"jighub/internal/textos"
)

// BlankProjectText guarda y retira la descripción, los temas y el sitio de un proyecto, sin cerrarlo. Mientras la acción siga
// vigente no se pueden poner otros (disparador de la base), y lo ya exportado caduca.
func (s *Service) BlankProjectText(ctx context.Context, c Caller, p store.Project, reason string) error {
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
	_, err = tx.Exec(all, `
		INSERT INTO moderation_actions (text_project_id, reason, by_id, saved)
		SELECT p.id, $2, $3, jsonb_build_object('description', p.description, 'topics', to_jsonb(p.topics), 'homepage', p.homepage,
			'announcement', (SELECT jsonb_build_object('body', a.body, 'starts_at', a.starts_at, 'ends_at', a.ends_at)
				FROM project_announcements a WHERE a.project_id = p.id))
		FROM projects p WHERE p.id = $1`, p.ID, reason, c.Actor.ID)
	if err != nil {
		if isUnique(err) {
			return errFijo(KindConflict, textos.OrgFProjectTextGone)
		}
		return err
	}
	for _, q := range []string{
		`UPDATE projects SET description = '', topics = '{}', homepage = '' WHERE id = $1`,
		`DELETE FROM project_announcements WHERE project_id = $1`,
		`UPDATE project_exports SET state = 'expired' WHERE project_id = $1 AND state IN ('running', 'ready')`,
	} {
		if _, err := tx.Exec(all, q, p.ID); err != nil {
			return err
		}
	}
	if err := audit.Write(all, store.New(tx), audit.Event{OrgID: &p.OrgID, Action: "moderation.project.text.blank", ResourceKind: "project", ResourceID: p.Slug, IP: c.IP,
		Detail: map[string]any{"motivo": reason}}.By(c.Actor)); err != nil {
		return err
	}
	return tx.Commit(all)
}

// restoreProjectText devuelve lo retirado al deshacer; recibe el id de la acción y no hace nada si era de otra cosa.
const restoreProjectText = `UPDATE projects p SET description = a.saved->>'description',
	topics = ARRAY(SELECT jsonb_array_elements_text(a.saved->'topics')), homepage = a.saved->>'homepage'
	FROM moderation_actions a WHERE a.id = $1 AND p.id = a.text_project_id`

// restoreProjectNotice devuelve el anuncio que se retiró con los textos, si todavía no venció.
const restoreProjectNotice = `INSERT INTO project_announcements (project_id, body, starts_at, ends_at)
	SELECT text_project_id, saved->'announcement'->>'body', (saved->'announcement'->>'starts_at')::timestamptz, (saved->'announcement'->>'ends_at')::timestamptz
	FROM moderation_actions WHERE id = $1 AND text_project_id IS NOT NULL AND jsonb_typeof(saved->'announcement') = 'object'
		AND (saved->'announcement'->>'ends_at')::timestamptz > now() ON CONFLICT DO NOTHING`
