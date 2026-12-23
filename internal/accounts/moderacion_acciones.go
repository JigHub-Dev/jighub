package accounts

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"jighub/internal/audit"
	"jighub/internal/authz"
	"jighub/internal/rls"
	"jighub/internal/store"
)

// Acciones de la cola de moderación de la instalación: ocultar un proyecto o retirar sus textos (moderacion_textos_proyecto.go), vaciar los datos públicos de un perfil, y retirar
// el diseño propio, o lo que escribe en su página (moderacion_pagina_org.go), de una organización. No borran
// nada: lo que había queda en moderation_actions, con quién y por qué, y deshacer lo devuelve. Mientras la acción siga vigente,
// el proyecto no se puede volver a abrir (setVisibility) y el perfil no se vuelve a llenar (disparadores de la base).

var errModerationHidden = conflict("Quien administra la instalación ocultó este proyecto. Escríbele para pedir que lo revise.")

// ModerationAction es una acción vigente.
type ModerationAction struct {
	ID         uuid.UUID
	Label      string // «org/proyecto», «@cuenta» o «diseño de org»
	Href       string
	Reason, By string
	At         time.Time
}

type moderationSaved struct {
	Visibility string      `json:"visibility,omitempty"`
	Copies     []uuid.UUID `json:"copies,omitempty"` // copias públicas que bajaron con él
}

func moderationCtx(ctx context.Context) context.Context {
	return rls.Maintenance(ctx, "moderación de la instalación: actúa sobre proyectos y cuentas de cualquier organización, por id")
}

func (s *Service) moderationReason(ctx context.Context, c Caller, reason string) (string, error) {
	if err := s.mustAdmin(ctx, c, "moderacion"); err != nil {
		return "", err
	}
	if reason = strings.TrimSpace(reason); reason == "" || utf8.RuneCountInString(reason) > maxSuspensionReason {
		return "", invalid("Escribe el motivo, hasta %d caracteres.", maxSuspensionReason)
	}
	return reason, nil
}

// HideProject deja el proyecto en privado y no permite volver a abrirlo hasta que se deshaga.
func (s *Service) HideProject(ctx context.Context, c Caller, p store.Project, reason string) error {
	reason, err := s.moderationReason(ctx, c, reason)
	if err != nil {
		return err
	}
	all := moderationCtx(ctx)
	copies, err := s.q.ListPublicCopies(all, p.ID)
	if err != nil {
		return err
	}
	saved := moderationSaved{Visibility: p.Visibility}
	if p.Visibility == authz.VisPrivate { // si lo cerró una suspensión, deshacer apunta a lo que tenía antes
		var was string
		err := s.pool.QueryRow(all, `SELECT hidden->'projects'->>($1::text) FROM account_suspensions WHERE hidden->'projects' ? ($1::text) LIMIT 1`, p.ID.String()).Scan(&was)
		if err == nil {
			saved.Visibility = was
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
	}
	for _, x := range copies {
		saved.Copies = append(saved.Copies, x.ID)
	}
	raw, err := json.Marshal(saved)
	if err != nil {
		return err
	}
	// Primero el registro: cerrar siempre se permite, y así nadie lo reabre entre las dos cosas.
	if _, err := s.pool.Exec(all, `INSERT INTO moderation_actions (project_id, reason, saved, by_id) VALUES ($1, $2, $3, $4)`, p.ID, reason, raw, c.Actor.ID); err != nil {
		if !isUnique(err) {
			return err
		}
		if p.Visibility == authz.VisPrivate {
			return conflict("Ese proyecto ya está oculto.")
		}
		// Quedó apuntado pero no se llegó a cerrar (jig sin responder): se termina ahora, con lo guardado la primera vez.
	}
	s.au.Log(ctx, audit.Event{OrgID: &p.OrgID, Action: "moderation.project.hide", ResourceKind: "project", ResourceID: p.Slug, IP: c.IP,
		Detail: map[string]any{"motivo": reason}}.By(c.Actor))
	if p.Visibility != authz.VisPrivate {
		if _, err := s.SetVisibility(ctx, c, p, authz.VisPrivate); err != nil {
			return err
		}
	}
	return nil
}

// BlankProfile guarda y vacía los datos públicos de una cuenta: nombre visible, presentación, enlaces, foto, estado y diseño.
func (s *Service) BlankProfile(ctx context.Context, c Caller, handle, reason string) (store.User, error) {
	reason, err := s.moderationReason(ctx, c, reason)
	if err != nil {
		return store.User{}, err
	}
	u, err := s.userByHandle(ctx, strings.TrimPrefix(strings.TrimSpace(handle), "@"))
	if err != nil {
		return u, err
	}
	if u.IsInstanceAdmin {
		return u, invalid("No se vacía el perfil de quien administra la instalación.")
	}
	all := moderationCtx(ctx)
	tx, err := s.pool.Begin(all)
	if err != nil {
		return u, err
	}
	defer tx.Rollback(all)
	if _, err := tx.Exec(all, `SELECT 1 FROM users WHERE id = $1 FOR UPDATE`, u.ID); err != nil {
		return u, err
	}
	_, err = tx.Exec(all, `
		INSERT INTO moderation_actions (user_id, reason, by_id, saved)
		SELECT u.id, $2, $3, jsonb_build_object(
			'user', jsonb_build_object('display_name', u.display_name, 'bio', u.bio, 'company', u.company, 'location', u.location,
				'avatar_url', u.avatar_url, 'profile_readme', u.profile_readme),
			'avatar', (SELECT jsonb_build_object('hash', a.hash, 'content_type', a.content_type, 'large', encode(a.large, 'base64'), 'small', encode(a.small, 'base64'))
				FROM avatars a WHERE a.user_id = u.id),
			'links', coalesce((SELECT jsonb_agg(jsonb_build_object('position', l.position, 'label', l.label, 'url', l.url)) FROM profile_links l WHERE l.user_id = u.id), '[]'::jsonb),
			'status', (SELECT jsonb_build_object('message', p.message, 'availability', p.availability) FROM profile_status p WHERE p.user_id = u.id),
			'design', (SELECT d.published FROM profile_designs d WHERE d.user_id = u.id),
			'images', coalesce((SELECT jsonb_agg(i.hash) FROM profile_design_images i WHERE i.user_id = u.id AND i.public), '[]'::jsonb))
		FROM users u WHERE u.id = $1`, u.ID, reason, c.Actor.ID)
	if err != nil {
		if isUnique(err) {
			return u, conflict("Ese perfil ya está vaciado.")
		}
		return u, err
	}
	// El disparador deja en blanco las columnas de users; lo demás se quita aquí.
	for _, q := range []string{
		`UPDATE users SET display_name = handle, updated_at = now() WHERE id = $1`,
		`DELETE FROM avatars WHERE user_id = $1`,
		`DELETE FROM profile_links WHERE user_id = $1`,
		`DELETE FROM profile_status WHERE user_id = $1`,
		`UPDATE profile_designs SET published = NULL WHERE user_id = $1`,
		`UPDATE profile_design_images SET public = false WHERE user_id = $1`,
	} {
		if _, err := tx.Exec(all, q, u.ID); err != nil {
			return u, err
		}
	}
	if err := audit.Write(all, store.New(tx), audit.Event{Action: "moderation.profile.blank", ResourceKind: "user", ResourceID: u.Handle, IP: c.IP,
		Detail: map[string]any{"motivo": reason}}.By(c.Actor)); err != nil {
		return u, err
	}
	return u, tx.Commit(all)
}

// BlankOrgDesign guarda y retira el diseño propio de la página de una organización. Mientras la acción siga vigente, los
// dueños no pueden publicarlo de nuevo (disparadores de la base).
func (s *Service) BlankOrgDesign(ctx context.Context, c Caller, slug, reason string) (store.Organization, error) {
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
		INSERT INTO moderation_actions (organization_id, reason, by_id, saved)
		SELECT o.id, $2, $3, jsonb_build_object(
			'design', (SELECT d.published FROM org_designs d WHERE d.org_id = o.id),
			'images', coalesce((SELECT jsonb_agg(i.hash) FROM org_design_images i WHERE i.org_id = o.id AND i.public), '[]'::jsonb))
		FROM organizations o WHERE o.id = $1`, org.ID, reason, c.Actor.ID)
	if err != nil {
		if isUnique(err) {
			return org, conflict("El diseño de esa organización ya está retirado.")
		}
		return org, err
	}
	for _, q := range []string{
		`UPDATE org_designs SET published = NULL WHERE org_id = $1`,
		`UPDATE org_design_images SET public = false WHERE org_id = $1`,
	} {
		if _, err := tx.Exec(all, q, org.ID); err != nil {
			return org, err
		}
	}
	if err := audit.Write(all, store.New(tx), audit.Event{OrgID: &org.ID, Action: "moderation.org.design.blank", ResourceKind: "org", ResourceID: org.Slug, IP: c.IP,
		Detail: map[string]any{"motivo": reason}}.By(c.Actor)); err != nil {
		return org, err
	}
	return org, tx.Commit(all)
}

// UndoModeration deshace una acción vigente y devuelve lo que guardó.
func (s *Service) UndoModeration(ctx context.Context, c Caller, id uuid.UUID) error {
	if err := s.mustAdmin(ctx, c, "moderacion"); err != nil {
		return err
	}
	all := moderationCtx(ctx)
	tx, err := s.pool.Begin(all)
	if err != nil {
		return err
	}
	defer tx.Rollback(all)
	var project, user, organization *uuid.UUID
	var raw []byte
	// Primero se cierra la acción, en la misma transacción: con ella cerrada los disparadores dejan volver lo guardado.
	err = tx.QueryRow(all, `UPDATE moderation_actions SET undone_at = now(), undone_by = $2 WHERE id = $1 AND undone_at IS NULL
		RETURNING project_id, user_id, organization_id, saved`, id, c.Actor.ID).Scan(&project, &user, &organization, &raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return conflict("Esa acción ya estaba deshecha.")
	}
	if err != nil {
		return err
	}
	if user != nil {
		for _, q := range []string{
			`UPDATE users u SET display_name = a.saved->'user'->>'display_name', bio = a.saved->'user'->>'bio', company = a.saved->'user'->>'company',
				location = a.saved->'user'->>'location', avatar_url = a.saved->'user'->>'avatar_url',
				profile_readme = a.saved->'user'->>'profile_readme', updated_at = now()
				FROM moderation_actions a WHERE a.id = $1 AND u.id = a.user_id`,
			`INSERT INTO avatars (user_id, hash, content_type, large, small)
				SELECT user_id, saved->'avatar'->>'hash', saved->'avatar'->>'content_type', decode(saved->'avatar'->>'large', 'base64'), decode(saved->'avatar'->>'small', 'base64')
				FROM moderation_actions WHERE id = $1 AND jsonb_typeof(saved->'avatar') = 'object' ON CONFLICT DO NOTHING`,
			`INSERT INTO profile_links (user_id, position, label, url)
				SELECT a.user_id, (l.v->>'position')::smallint, l.v->>'label', l.v->>'url'
				FROM moderation_actions a CROSS JOIN LATERAL jsonb_array_elements(a.saved->'links') AS l(v) WHERE a.id = $1 ON CONFLICT DO NOTHING`,
			`INSERT INTO profile_status (user_id, message, availability)
				SELECT user_id, saved->'status'->>'message', saved->'status'->>'availability'
				FROM moderation_actions WHERE id = $1 AND jsonb_typeof(saved->'status') = 'object' ON CONFLICT DO NOTHING`,
			`UPDATE profile_designs d SET published = a.saved->'design' FROM moderation_actions a
				WHERE a.id = $1 AND d.user_id = a.user_id AND jsonb_typeof(a.saved->'design') = 'object'`,
			`UPDATE profile_design_images i SET public = true FROM moderation_actions a
				WHERE a.id = $1 AND i.user_id = a.user_id AND a.saved->'images' ? i.hash`,
		} {
			if _, err := tx.Exec(all, q, id); err != nil {
				return err
			}
		}
	}
	if organization != nil {
		for _, q := range []string{
			`UPDATE org_designs d SET published = a.saved->'design' FROM moderation_actions a
				WHERE a.id = $1 AND d.org_id = a.organization_id AND jsonb_typeof(a.saved->'design') = 'object'`,
			`UPDATE org_design_images i SET public = true FROM moderation_actions a
				WHERE a.id = $1 AND i.org_id = a.organization_id AND a.saved->'images' ? i.hash`,
		} {
			if _, err := tx.Exec(all, q, id); err != nil {
				return err
			}
		}
	}
	// Solo hacen algo si la acción era de la página de una organización, de una lista o de una colección.
	for _, q := range slices.Concat(restoreOrgPage, restoreLists) {
		if _, err := tx.Exec(all, q, id); err != nil {
			return err
		}
	}
	for _, q := range []string{restoreProjectText, restoreProjectNotice} {
		if _, err := tx.Exec(all, q, id); err != nil {
			return err
		}
	}
	if err := audit.Write(all, store.New(tx), audit.Event{Action: "moderation.undo", ResourceKind: "moderation", ResourceID: id.String(), IP: c.IP}.By(c.Actor)); err != nil {
		return err
	}
	if err := tx.Commit(all); err != nil {
		return err
	}
	if project == nil {
		return nil
	}
	var saved moderationSaved
	if err := json.Unmarshal(raw, &saved); err != nil {
		return err
	}
	// El original antes que sus copias: una copia no puede ser más visible que él.
	restore := append([]uuid.UUID{*project}, saved.Copies...)
	for i, pid := range restore {
		was := authz.VisPublic
		if i == 0 {
			was = saved.Visibility
		}
		p, err := s.q.GetProjectByID(all, pid)
		if errors.Is(err, pgx.ErrNoRows) || err == nil && (was == authz.VisPrivate || p.Visibility != authz.VisPrivate) {
			continue
		}
		if err != nil {
			return err
		}
		// Si una suspensión cerró su organización no se publica ahora: pasa a ella, y levantarla lo devuelve.
		tag, err := s.pool.Exec(all, `UPDATE account_suspensions
			SET hidden = jsonb_set(hidden, '{projects}', coalesce(hidden->'projects', '{}'::jsonb) || jsonb_build_object($1::text, $2::text))
			WHERE hidden->'closed' ? ($3::text)`, pid.String(), was, p.OrgID.String())
		if err != nil {
			return err
		}
		if tag.RowsAffected() > 0 {
			continue
		}
		if _, err := s.SetVisibility(ctx, c, p, was); err != nil {
			if i == 0 {
				return invalid("Se quitó la ocultación, pero el proyecto sigue en privado: %v", err)
			}
			slog.Warn("moderación: una copia sigue en privado", "proyecto", p.ID, "error", err)
		}
	}
	return nil
}

// ModerationActions son las acciones vigentes, la más reciente primero.
func (s *Service) ModerationActions(ctx context.Context, c Caller) ([]ModerationAction, error) {
	if err := s.mustAdmin(ctx, c, "moderacion"); err != nil {
		return nil, err
	}
	rows, err := s.pool.Query(moderationCtx(ctx), `
		SELECT a.id, CASE WHEN a.list_id IS NOT NULL THEN 'lista de ' || coalesce(lo.slug, '@' || lu.handle)
				WHEN a.collection_id IS NOT NULL THEN 'colección ' || col.slug
				WHEN a.text_project_id IS NOT NULL THEN 'textos de ' || xo.slug || '/' || x.slug
				WHEN a.page_org_id IS NOT NULL THEN 'página de ' || n.slug
				WHEN a.organization_id IS NOT NULL THEN 'diseño de ' || m.slug
				WHEN a.user_id IS NULL THEN o.slug || '/' || p.slug ELSE '@' || t.handle END,
			CASE WHEN a.list_id IS NOT NULL THEN coalesce('/orgs/' || lo.slug, '/u/' || lu.handle) || '/listas/' || li.slug
				WHEN a.collection_id IS NOT NULL THEN '/colecciones/' || col.slug
				WHEN a.text_project_id IS NOT NULL THEN '/' || xo.slug || '/' || x.slug
				WHEN a.page_org_id IS NOT NULL THEN '/' || n.slug WHEN a.organization_id IS NOT NULL THEN '/' || m.slug
				WHEN a.user_id IS NULL THEN '/' || o.slug || '/' || p.slug ELSE '/u/' || t.handle END,
			a.reason, coalesce(b.handle, ''), a.created_at
		FROM moderation_actions a
		LEFT JOIN projects p ON p.id = a.project_id
		LEFT JOIN organizations o ON o.id = p.org_id
		LEFT JOIN organizations m ON m.id = a.organization_id
		LEFT JOIN organizations n ON n.id = a.page_org_id
		LEFT JOIN project_lists li ON li.id = a.list_id
		LEFT JOIN users lu ON lu.id = li.user_id
		LEFT JOIN organizations lo ON lo.id = li.org_id
		LEFT JOIN collections col ON col.id = a.collection_id
		LEFT JOIN projects x ON x.id = a.text_project_id
		LEFT JOIN organizations xo ON xo.id = x.org_id
		LEFT JOIN users t ON t.id = a.user_id
		LEFT JOIN users b ON b.id = a.by_id
		WHERE a.undone_at IS NULL ORDER BY a.created_at DESC LIMIT 200`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[ModerationAction])
}
