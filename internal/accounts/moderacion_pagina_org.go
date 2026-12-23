package accounts

import (
	"context"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/store"
)

// BlankOrgPage guarda y retira lo que una organización escribe en su página: imagen, nombre visible, descripción, sitio,
// enlaces, presentaciones, contacto y el aviso a sus miembros. El nombre corto se queda. Mientras la acción siga vigente, sus dueños no pueden poner otros
// (disparadores de la base). Es aparte de retirar el diseño propio: se puede lo uno, lo otro o los dos.
func (s *Service) BlankOrgPage(ctx context.Context, c Caller, slug, reason string) (store.Organization, error) {
	reason, err := s.moderationReason(ctx, c, reason)
	if err != nil {
		return store.Organization{}, err
	}
	all := moderationCtx(ctx)
	slug = strings.ToLower(strings.Trim(strings.TrimSpace(slug), "/"))
	org, err := s.q.GetOrgBySlug(all, slug)
	if errors.Is(err, pgx.ErrNoRows) {
		return org, notFound("No hay ninguna organización con el nombre «%s».", slug)
	}
	if err != nil {
		return org, err
	}
	tx, err := s.pool.Begin(all)
	if err != nil {
		return org, err
	}
	defer tx.Rollback(all)
	_, err = tx.Exec(all, `
		INSERT INTO moderation_actions (page_org_id, reason, by_id, saved)
		SELECT o.id, $2, $3, jsonb_build_object(
			'name', o.name,
			'description', o.description,
			'website', o.website,
			'profile_readme', o.profile_readme,
			'links', (SELECT jsonb_agg(jsonb_build_object('position', l.position, 'label', l.label, 'url', l.url)) FROM org_links l WHERE l.org_id = o.id),
			'member_readme', (SELECT m.readme FROM org_member_readmes m WHERE m.org_id = o.id),
			'contact', (SELECT jsonb_build_object('location', c.location, 'email', c.contact_email) FROM org_contacts c WHERE c.org_id = o.id),
			'announcement', (SELECT jsonb_build_object('body', a.body, 'starts_at', a.starts_at, 'ends_at', a.ends_at) FROM org_announcements a WHERE a.org_id = o.id),
			'image', (SELECT jsonb_build_object('hash', i.hash, 'content_type', i.content_type, 'large', encode(i.large, 'base64'), 'small', encode(i.small, 'base64'))
				FROM org_images i WHERE i.org_id = o.id))
		FROM organizations o WHERE o.id = $1`, org.ID, reason, c.Actor.ID)
	if err != nil {
		if isUnique(err) {
			return org, conflict("La página de esa organización ya está retirada.")
		}
		return org, err
	}
	for _, q := range []string{
		`UPDATE organizations SET name = slug, description = '', website = '', profile_readme = '' WHERE id = $1`,
		`DELETE FROM org_images WHERE org_id = $1`,
		`DELETE FROM org_links WHERE org_id = $1`,
		`DELETE FROM org_member_readmes WHERE org_id = $1`,
		`DELETE FROM org_contacts WHERE org_id = $1`,
		`DELETE FROM org_announcements WHERE org_id = $1`,
	} {
		if _, err := tx.Exec(all, q, org.ID); err != nil {
			return org, err
		}
	}
	if err := audit.Write(all, store.New(tx), audit.Event{OrgID: &org.ID, Action: "moderation.org.page.blank", ResourceKind: "org", ResourceID: org.Slug, IP: c.IP,
		Detail: map[string]any{"motivo": reason}}.By(c.Actor)); err != nil {
		return org, err
	}
	return org, tx.Commit(all)
}

// restoreOrgPage son las consultas que devuelven lo guardado al deshacer; cada una recibe el id de la acción.
var restoreOrgPage = []string{
	`UPDATE organizations o SET name = a.saved->>'name', description = a.saved->>'description', website = a.saved->>'website',
		profile_readme = a.saved->>'profile_readme' FROM moderation_actions a
		WHERE a.id = $1 AND o.id = a.page_org_id`,
	`INSERT INTO org_links (org_id, position, label, url)
		SELECT a.page_org_id, (l.v->>'position')::smallint, l.v->>'label', l.v->>'url'
		FROM moderation_actions a CROSS JOIN LATERAL jsonb_array_elements(
			CASE WHEN jsonb_typeof(a.saved->'links') = 'array' THEN a.saved->'links' ELSE '[]'::jsonb END) AS l(v)
		WHERE a.id = $1 AND a.page_org_id IS NOT NULL ON CONFLICT DO NOTHING`,
	`INSERT INTO org_member_readmes (org_id, readme)
		SELECT page_org_id, saved->>'member_readme' FROM moderation_actions
		WHERE id = $1 AND page_org_id IS NOT NULL AND saved->>'member_readme' IS NOT NULL ON CONFLICT DO NOTHING`,
	`INSERT INTO org_contacts (org_id, location, contact_email)
		SELECT page_org_id, saved->'contact'->>'location', saved->'contact'->>'email' FROM moderation_actions
		WHERE id = $1 AND page_org_id IS NOT NULL AND jsonb_typeof(saved->'contact') = 'object' ON CONFLICT DO NOTHING`,
	`INSERT INTO org_announcements (org_id, body, starts_at, ends_at)
		SELECT page_org_id, saved->'announcement'->>'body', (saved->'announcement'->>'starts_at')::timestamptz, (saved->'announcement'->>'ends_at')::timestamptz
		FROM moderation_actions WHERE id = $1 AND page_org_id IS NOT NULL AND jsonb_typeof(saved->'announcement') = 'object' ON CONFLICT DO NOTHING`,
	`INSERT INTO org_images (org_id, hash, content_type, large, small)
		SELECT page_org_id, saved->'image'->>'hash', saved->'image'->>'content_type', decode(saved->'image'->>'large', 'base64'), decode(saved->'image'->>'small', 'base64')
		FROM moderation_actions WHERE id = $1 AND page_org_id IS NOT NULL AND jsonb_typeof(saved->'image') = 'object' ON CONFLICT DO NOTHING`,
}
