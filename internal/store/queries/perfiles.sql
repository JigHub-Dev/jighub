-- name: SetUserProfileReadme :exec
UPDATE users SET profile_readme = $2 WHERE id = $1;

-- name: SetOrgProfileReadme :exec
UPDATE organizations SET profile_readme = $2 WHERE id = $1;

-- name: SetUserAbout :exec
UPDATE users SET company = $2, location = $3, updated_at = now() WHERE id = $1;

-- name: UpsertAvatar :exec
INSERT INTO avatars (user_id, hash, content_type, large, small) VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (user_id) DO UPDATE SET hash = EXCLUDED.hash, content_type = EXCLUDED.content_type,
    large = EXCLUDED.large, small = EXCLUDED.small, updated_at = now();

-- name: DeleteAvatar :execrows
DELETE FROM avatars WHERE user_id = $1;

-- name: GetAvatar :one
SELECT a.content_type, a.large, a.small FROM avatars a JOIN users u ON u.id = a.user_id WHERE a.hash = $1 AND u.disabled_at IS NULL AND u.quarantined_at IS NULL LIMIT 1;

-- name: GetUserAvatarHash :one
SELECT hash FROM avatars WHERE user_id = $1;

-- name: ListAvatarRefs :many
SELECT u.handle, u.kind, a.hash FROM avatars a JOIN users u ON u.id = a.user_id WHERE u.disabled_at IS NULL AND u.quarantined_at IS NULL;

-- name: ListProjectsVisibleWithActivity :many
-- Lo que necesita el perfil de una cuenta: los proyectos donde ella o sus agentes dejaron algo y que quien mira (user_id; en
-- ceros, sin cuenta) puede ver, sin leer los demás. La condición de visibilidad es la de ListProjectsVisibleAmong y cambia con
-- ella. Los candidatos pueden sobrar (cada cifra vuelve a filtrar), nunca faltar: una fuente nueva del perfil se añade aquí.
WITH u AS (SELECT id FROM users WHERE handle = ANY(sqlc.arg(handles)::text[])),
candidatos AS (
  SELECT c.project_id AS id FROM change_authorship c JOIN u ON u.id = c.author_id WHERE c.trunk = ''
  UNION SELECT pr.project_id FROM proposals pr JOIN u ON u.id = pr.author_id
  UNION SELECT pr.project_id FROM proposals pr WHERE pr.author_id = ANY(sqlc.arg(family)::uuid[])
  UNION SELECT p.id FROM jig_name_links l JOIN u ON u.id = l.user_id JOIN projects p ON p.org_id = l.org_id
  UNION SELECT ia.project_id FROM identities i JOIN u ON u.id = i.user_id JOIN imported_authors ia ON ia.email = lower(i.email) WHERE i.email_verified
  UNION SELECT i.project_id FROM issues i WHERE i.closed_by = ANY(sqlc.arg(handles)::text[]) AND i.state = 'closed' AND i.close_reason = 'resolved' AND i.closed_by_tx IS NULL
  UNION SELECT r.project_id FROM land_reviews r WHERE r.reviewer_id = ANY(sqlc.arg(family)::uuid[])
  UNION SELECT v.project_id FROM proposal_verdicts v WHERE v.reviewer_id = ANY(sqlc.arg(family)::uuid[])
  UNION SELECT h.project_id FROM help_credits h WHERE h.user_id = sqlc.arg(account_id)::uuid
  UNION SELECT s.project_id FROM stars s WHERE s.user_id = sqlc.arg(account_id)::uuid
  UNION SELECT m.project_id FROM reputation_marks m WHERE m.user_id = sqlc.arg(account_id)::uuid
  UNION SELECT li.project_id FROM project_list_items li JOIN project_lists pl ON pl.id = li.list_id WHERE pl.user_id = sqlc.arg(account_id)::uuid
  UNION SELECT hp.id FROM projects hp JOIN organizations o ON o.id = hp.org_id JOIN org_members m ON m.org_id = o.id AND m.user_id = sqlc.arg(account_id)::uuid
        WHERE o.slug = sqlc.arg(home)::text
)
SELECT p.* FROM projects p
WHERE p.id IN (SELECT id FROM candidatos)
  AND (p.visibility = 'public'
   OR (p.visibility = 'internal' AND EXISTS (SELECT 1 FROM org_members m WHERE m.org_id = p.org_id AND m.user_id = sqlc.arg(user_id)::uuid))
   OR EXISTS (SELECT 1 FROM org_members m WHERE m.org_id = p.org_id AND m.user_id = sqlc.arg(user_id)::uuid AND m.role = 'owner')
   OR EXISTS (SELECT 1 FROM project_roles_live pr WHERE pr.project_id = p.id AND pr.user_id = sqlc.arg(user_id)::uuid)
   OR EXISTS (SELECT 1 FROM project_roles_live pr JOIN team_reach tm ON tm.team_id = pr.team_id WHERE pr.project_id = p.id AND tm.user_id = sqlc.arg(user_id)::uuid))
ORDER BY p.name;
