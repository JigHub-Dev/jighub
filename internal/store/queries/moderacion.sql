-- Moderación avanzada (docs/COMUNIDAD-WEB.md): límites de interacción, interruptor del proyecto, conversaciones y sanciones.

-- ---- límites de interacción ----

-- name: ActiveInteractionLimit :one
SELECT * FROM interaction_limits
WHERE project_id = $1 AND lifted_at IS NULL AND expires_at > now()
ORDER BY created_at DESC LIMIT 1;

-- name: LiftInteractionLimits :exec
UPDATE interaction_limits SET lifted_at = now(), lifted_by = $2
WHERE project_id = $1 AND lifted_at IS NULL AND expires_at > now();

-- name: CreateInteractionLimit :one
INSERT INTO interaction_limits (project_id, kind, new_days, reason, created_by, expires_at)
VALUES ($1, $2, $3, $4, $5, $6) RETURNING *;

-- name: ListInteractionLimits :many
SELECT l.*, coalesce(c.handle, '') AS created_by_handle, coalesce(x.handle, '') AS lifted_by_handle
FROM interaction_limits l
LEFT JOIN users c ON c.id = l.created_by
LEFT JOIN users x ON x.id = l.lifted_by
WHERE l.project_id = $1
ORDER BY l.created_at DESC LIMIT $2;

-- name: CountLandsOfHandles :one
-- Parte de las cuentas, como community.mineSet: solo se pregunta a change_authors por los @N que podrían ser suyos.
WITH u AS (SELECT id FROM users WHERE handle = ANY($2::text[])),
k AS (
    SELECT c.project_id, c.tx FROM change_authorship c JOIN u ON u.id = c.author_id WHERE c.project_id = $1 AND c.trunk = ''
    UNION SELECT pr.project_id, pr.merged_tx FROM proposals pr JOIN u ON u.id = pr.author_id
        WHERE pr.project_id = $1 AND pr.merged_tx IS NOT NULL
    UNION SELECT n.project_id, n.tx FROM jig_name_links l JOIN u ON u.id = l.user_id
        JOIN projects p ON p.org_id = l.org_id AND p.id = $1
        JOIN trunk_index n ON n.project_id = p.id AND (lower(split_part(n.agent, '/', 1)) = l.name OR lower(coalesce(n.human, '')) = l.name)
    UNION SELECT ia.project_id, ia.tx FROM identities i JOIN u ON u.id = i.user_id
        JOIN imported_authors ia ON ia.email = lower(i.email)
        WHERE i.email_verified AND ia.project_id = $1
)
SELECT count(*) FROM k
JOIN change_authors ca ON ca.project_id = k.project_id AND ca.tx = k.tx
JOIN trunk_index t ON t.project_id = ca.project_id AND t.tx = ca.tx AND t.kind = 'land'
JOIN u ON u.id = ca.author_id;

-- ---- interruptor general del proyecto ----

-- name: GetProjectInteraction :one
SELECT * FROM project_interaction WHERE project_id = $1;

-- name: SetProjectInteraction :one
INSERT INTO project_interaction (project_id, proposals_who, requires_accepted_issue, discussions_non_members, comments_non_members, updated_by, updated_at)
VALUES ($1, $2, $3, $4, $5, $6, now())
ON CONFLICT (project_id) DO UPDATE SET proposals_who = EXCLUDED.proposals_who, requires_accepted_issue = EXCLUDED.requires_accepted_issue,
    discussions_non_members = EXCLUDED.discussions_non_members, comments_non_members = EXCLUDED.comments_non_members,
    updated_by = EXCLUDED.updated_by, updated_at = now()
RETURNING *;

-- name: HasAcceptedIssue :one
SELECT EXISTS (SELECT 1 FROM issues WHERE project_id = $1 AND number = ANY($2::int[]) AND accepted);

-- ---- ocultar comentarios y bloquear hilos (conv_moderation) ----

-- name: ListConvModeration :many
SELECT * FROM conv_moderation WHERE project_id = $1 AND subject_kind = $2 AND subject_key = $3;

-- name: GetConvHidden :one
SELECT * FROM conv_moderation WHERE comment_id = $1 AND kind = 'hidden';

-- name: InsertConvHidden :one
INSERT INTO conv_moderation (project_id, subject_kind, subject_key, kind, comment_id, reason, by_id, by_name)
VALUES ($1, $2, $3, 'hidden', $4, $5, $6, $7) RETURNING *;

-- name: DeleteConvHidden :execrows
DELETE FROM conv_moderation WHERE comment_id = $1 AND kind = 'hidden';

-- name: GetConvLock :one
SELECT * FROM conv_moderation WHERE project_id = $1 AND subject_kind = $2 AND subject_key = $3 AND kind = 'locked';

-- name: InsertConvLock :one
INSERT INTO conv_moderation (project_id, subject_kind, subject_key, kind, reason, by_id, by_name)
VALUES ($1, $2, $3, 'locked', $4, $5, $6)
ON CONFLICT (project_id, subject_kind, subject_key) WHERE kind = 'locked' DO UPDATE SET reason = EXCLUDED.reason, by_id = EXCLUDED.by_id, by_name = EXCLUDED.by_name, created_at = now()
RETURNING *;

-- name: DeleteConvLock :execrows
DELETE FROM conv_moderation WHERE project_id = $1 AND subject_kind = $2 AND subject_key = $3 AND kind = 'locked';

-- ---- sanciones, conducta y apelaciones ----

-- name: GetProjectConduct :one
SELECT * FROM project_conduct WHERE project_id = $1;

-- name: SetProjectConduct :one
INSERT INTO project_conduct (project_id, steps, note, updated_by, updated_at) VALUES ($1, $2, $3, $4, now())
ON CONFLICT (project_id) DO UPDATE SET steps = EXCLUDED.steps, note = EXCLUDED.note, updated_by = EXCLUDED.updated_by, updated_at = now()
RETURNING *;

-- name: InsertSanction :one
INSERT INTO sanctions (project_id, user_id, level, note, report_id, weight, expires_at, created_by)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8) RETURNING *;

-- name: GetSanction :one
SELECT * FROM sanctions WHERE id = $1;

-- name: LiftSanction :one
UPDATE sanctions SET lifted_at = now(), lifted_by = $2, lift_reason = $3 WHERE id = $1 AND lifted_at IS NULL RETURNING *;

-- name: ListSanctionsOfUser :many
SELECT s.*, coalesce(u.handle, '') AS by_handle, a.id AS appeal_id, a.state AS appeal_state, a.body AS appeal_body, a.resolution_note AS appeal_note,
       coalesce(r.handle, '') AS appeal_by_handle, a.resolved_at AS appeal_resolved_at
FROM sanctions s
LEFT JOIN users u ON u.id = s.created_by
LEFT JOIN appeals a ON a.sanction_id = s.id
LEFT JOIN users r ON r.id = a.resolved_by
WHERE s.project_id = $1 AND s.user_id = ANY(@roots::uuid[])
ORDER BY s.created_at DESC;

-- name: ListSanctionsOfProject :many
SELECT s.*, t.handle AS target_handle, t.display_name AS target_name, coalesce(u.handle, '') AS by_handle, a.id AS appeal_id, a.state AS appeal_state
FROM sanctions s
JOIN users t ON t.id = s.user_id
LEFT JOIN users u ON u.id = s.created_by
LEFT JOIN appeals a ON a.sanction_id = s.id
WHERE s.project_id = $1
ORDER BY s.created_at DESC LIMIT $2;

-- name: ActiveSanctionIDsOfUser :many
SELECT id FROM sanctions WHERE project_id = $1 AND user_id = $2 AND lifted_at IS NULL;

-- name: SanctionBlock :exec
INSERT INTO project_blocks (project_id, user_id, reason, created_by, expires_at, sanction_id) VALUES ($1, $2, $3, $4, $5, $6)
ON CONFLICT (project_id, user_id) DO UPDATE SET reason = EXCLUDED.reason, created_by = EXCLUDED.created_by, sanction_id = EXCLUDED.sanction_id,
    expires_at = CASE WHEN project_blocks.expires_at IS NULL OR EXCLUDED.expires_at IS NULL THEN NULL ELSE greatest(project_blocks.expires_at, EXCLUDED.expires_at) END;

-- name: UnblockSanction :exec
DELETE FROM project_blocks WHERE project_id = $1 AND user_id = $2 AND sanction_id = $3;

-- name: InsertAppeal :one
INSERT INTO appeals (sanction_id, project_id, user_id, body) VALUES ($1, $2, $3, $4) RETURNING *;

-- name: GetAppeal :one
SELECT * FROM appeals WHERE id = $1;

-- name: ResolveAppeal :one
UPDATE appeals SET state = $2, resolution_note = $3, resolved_by = $4, resolved_at = now() WHERE id = $1 AND state = 'abierta' RETURNING *;

-- name: ListAppealsOfProject :many
SELECT a.*, s.level AS sanction_level, s.note AS sanction_note, s.created_by AS sanction_by, s.created_at AS sanction_at, s.expires_at AS sanction_expires_at,
       t.handle AS user_handle, t.display_name AS user_name, coalesce(c.handle, '') AS sanction_by_handle, coalesce(r.handle, '') AS resolved_by_handle
FROM appeals a
JOIN sanctions s ON s.id = a.sanction_id
JOIN users t ON t.id = a.user_id
LEFT JOIN users c ON c.id = s.created_by
LEFT JOIN users r ON r.id = a.resolved_by
WHERE a.project_id = $1
ORDER BY (a.state = 'abierta') DESC, a.created_at DESC LIMIT $2;

-- name: CountOpenModerationOfProject :one
SELECT ((SELECT count(*) FROM reports r WHERE r.project_id = @project_id AND r.state = 'abierto' AND NOT r.escalated) + (SELECT count(*) FROM appeals a WHERE a.project_id = @project_id AND a.state = 'abierta'))::bigint;

-- name: ListProjectModerators :many
SELECT u.id FROM users u WHERE u.kind <> 'agent' AND u.disabled_at IS NULL AND (
    u.is_instance_admin
    OR EXISTS (SELECT 1 FROM org_members m WHERE m.org_id = @org_id AND m.user_id = u.id AND (m.role = 'owner' OR (m.role = 'maintainer' AND @visibility::text <> 'private')))
    OR EXISTS (SELECT 1 FROM project_roles_live pr WHERE pr.project_id = @project_id AND pr.user_id = u.id AND pr.role IN ('maintainer', 'owner'))
    OR EXISTS (SELECT 1 FROM project_roles_live pr JOIN team_reach tm ON tm.team_id = pr.team_id WHERE pr.project_id = @project_id AND tm.user_id = u.id AND pr.role IN ('maintainer', 'owner')));

-- ListProjectModerators sin quien solo entra por administrar la instalación: a quién cuenta una eliminación pedida (D111).
-- name: ListProjectOwnModerators :many
SELECT u.id FROM users u WHERE u.kind <> 'agent' AND u.disabled_at IS NULL AND (
    EXISTS (SELECT 1 FROM org_members m WHERE m.org_id = @org_id AND m.user_id = u.id AND (m.role = 'owner' OR (m.role = 'maintainer' AND @visibility::text <> 'private')))
    OR EXISTS (SELECT 1 FROM project_roles_live pr WHERE pr.project_id = @project_id AND pr.user_id = u.id AND pr.role IN ('maintainer', 'owner'))
    OR EXISTS (SELECT 1 FROM project_roles_live pr JOIN team_reach tm ON tm.team_id = pr.team_id WHERE pr.project_id = @project_id AND tm.user_id = u.id AND pr.role IN ('maintainer', 'owner')));

-- name: StrongestBlockingSanction :one
SELECT * FROM sanctions
WHERE project_id = $1 AND user_id = $2 AND lifted_at IS NULL AND level IN ('limite', 'bloqueo') AND (expires_at IS NULL OR expires_at > now())
ORDER BY (expires_at IS NULL) DESC, expires_at DESC LIMIT 1;

-- ---- en bloque: lo de una cuenta (y sus agentes) en un proyecto ----

-- name: ListCommentsOfAccounts :many
-- Lo que se ve: comentarios y descripciones ya enviados, sin borrar y sin ocultar. Las descripciones de sus issues entran aunque la
-- fila no lleve el id de quien las escribió.
SELECT c.id FROM conv_comments c
WHERE c.project_id = @project_id AND c.created_at >= @since AND c.deleted_at IS NULL AND c.pending_by IS NULL
  AND (c.author_id = ANY(@ids::uuid[])
    OR (c.author_id IS NULL AND c.author_kind = 'agent' AND c.author_name = ANY(@agents::text[]))
    OR (c.role = 'description' AND c.subject_kind = 'issue' AND EXISTS (SELECT 1 FROM issues i
        WHERE i.project_id = c.project_id AND i.number::text = c.subject_key AND i.author_id = ANY(@ids::uuid[]))))
  AND NOT EXISTS (SELECT 1 FROM conv_moderation m WHERE m.comment_id = c.id AND m.kind = 'hidden')
ORDER BY c.created_at DESC
LIMIT @max_rows;

-- name: ListHiddenCommentsOfAccounts :many
SELECT c.id FROM conv_moderation m JOIN conv_comments c ON c.id = m.comment_id
WHERE m.project_id = @project_id AND m.kind = 'hidden' AND m.reason = @reason AND c.created_at >= @since
  AND (c.author_id = ANY(@ids::uuid[])
    OR (c.author_id IS NULL AND c.author_kind = 'agent' AND c.author_name = ANY(@agents::text[]))
    OR (c.role = 'description' AND c.subject_kind = 'issue' AND EXISTS (SELECT 1 FROM issues i
        WHERE i.project_id = c.project_id AND i.number::text = c.subject_key AND i.author_id = ANY(@ids::uuid[]))))
ORDER BY c.created_at DESC
LIMIT @max_rows;

-- name: ListIssuesOfAccounts :many
SELECT number, state, locked FROM issues
WHERE project_id = @project_id AND created_at >= @since AND author_id = ANY(@ids::uuid[])
ORDER BY number DESC
LIMIT @max_rows;

-- name: ListDiscussionNumbersOfAccounts :many
SELECT number FROM discussions
WHERE project_id = @project_id AND created_at >= @since AND author_id = ANY(@ids::uuid[]) AND hidden = @hidden
ORDER BY number DESC
LIMIT @max_rows;
