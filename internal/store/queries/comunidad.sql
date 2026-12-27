-- ---- presentación de proyectos y organizaciones ----

-- name: SetProjectPresentation :exec
UPDATE projects SET description = $2, topics = $3, homepage = $4, discussions_on = $5 WHERE id = $1;

-- name: ListPublicProjectsOfOrg :many
SELECT * FROM projects WHERE org_id = $1 AND visibility = 'public' ORDER BY name;

-- name: ListCollectionsOfOrg :many
SELECT slug, title FROM collections WHERE org_id = $1 ORDER BY slug;

-- name: SetOrgPrivate :exec
UPDATE organizations SET private = $2 WHERE id = $1;

-- name: ListPublicAgentsOfOrg :many
SELECT * FROM users WHERE kind = 'agent' AND responsible_org_id = $1 AND agent_public AND disabled_at IS NULL ORDER BY handle;

-- name: SetUserProfileFlags :exec
UPDATE users SET profile_hidden = $2, agent_public = $3, declared_model = $4 WHERE id = $1;

-- name: SetUserProfileHidden :exec
UPDATE users SET profile_hidden = $2 WHERE id = $1;

-- ---- estrellas ----

-- name: StarProject :exec
INSERT INTO stars (user_id, project_id) VALUES ($1, $2) ON CONFLICT DO NOTHING;

-- name: UnstarProject :exec
DELETE FROM stars WHERE user_id = $1 AND project_id = $2;

-- name: IsStarred :one
SELECT EXISTS (SELECT 1 FROM stars WHERE user_id = $1 AND project_id = $2);

-- name: CountStars :one
SELECT count(*) FROM stars WHERE project_id = $1;

-- name: ListStargazers :many
SELECT u.id, u.handle, u.display_name, u.kind, u.profile_hidden, u.agent_public, u.responsible_org_id, s.created_at AS starred_at
FROM stars s JOIN users u ON u.id = s.user_id
WHERE s.project_id = $1 AND u.disabled_at IS NULL AND u.quarantined_at IS NULL
ORDER BY s.created_at DESC LIMIT $2;

-- name: ListStarredProjectIDs :many
SELECT project_id FROM stars WHERE user_id = $1 ORDER BY created_at DESC LIMIT $2;

-- Los destacados de una cuenta entre los proyectos dados, todos, lo último destacado primero.
-- name: ListStarredAmong :many
SELECT project_id FROM stars WHERE user_id = sqlc.arg(user_id) AND project_id = ANY(sqlc.arg(projects)::uuid[]) ORDER BY created_at DESC;

-- ---- observar (sobre project_subscriptions) ----

-- name: SetWatch :exec
INSERT INTO project_subscriptions (user_id, project_id, level, explicit) VALUES ($1, $2, $3, true)
ON CONFLICT (user_id, project_id) DO UPDATE SET level = EXCLUDED.level, explicit = true, updated_at = now();

-- name: ClearWatch :exec
UPDATE project_subscriptions SET explicit = false, updated_at = now() WHERE user_id = $1 AND project_id = $2;

-- name: GetWatch :one
SELECT level, explicit FROM project_subscriptions WHERE user_id = $1 AND project_id = $2;

-- name: CountWatchers :one
SELECT count(*) FROM project_subscriptions WHERE project_id = $1 AND explicit AND level <> 'silencio';

-- name: ListWatchers :many
SELECT u.id, u.handle, u.display_name, u.kind, u.profile_hidden, u.agent_public, u.responsible_org_id, ps.level
FROM project_subscriptions ps JOIN users u ON u.id = ps.user_id
WHERE ps.project_id = $1 AND ps.explicit AND ps.level <> 'silencio' AND u.disabled_at IS NULL AND u.quarantined_at IS NULL
ORDER BY ps.updated_at DESC LIMIT $2;

-- ---- seguir ----

-- name: FollowUser :exec
INSERT INTO follows (follower_id, followee_user_id) VALUES ($1, $2) ON CONFLICT DO NOTHING;

-- name: UnfollowUser :exec
DELETE FROM follows WHERE follower_id = $1 AND followee_user_id = $2;

-- name: FollowOrg :exec
INSERT INTO follows (follower_id, followee_org_id) VALUES ($1, $2) ON CONFLICT DO NOTHING;

-- name: UnfollowOrg :exec
DELETE FROM follows WHERE follower_id = $1 AND followee_org_id = $2;

-- name: IsFollowingUser :one
SELECT EXISTS (SELECT 1 FROM follows WHERE follower_id = $1 AND followee_user_id = $2);

-- name: IsFollowingOrg :one
SELECT EXISTS (SELECT 1 FROM follows WHERE follower_id = $1 AND followee_org_id = $2);

-- Las cifras cuentan lo que las listas enseñan: ni cuentas ocultas o suspendidas ni organizaciones privadas, que la cifra
-- delataría.
-- name: CountFollowersOfUser :one
SELECT count(*) FROM follows f JOIN users u ON u.id = f.follower_id
WHERE f.followee_user_id = $1 AND u.disabled_at IS NULL AND NOT u.profile_hidden;

-- name: CountFollowersOfOrg :one
SELECT count(*) FROM follows f JOIN users u ON u.id = f.follower_id
WHERE f.followee_org_id = $1 AND u.disabled_at IS NULL AND NOT u.profile_hidden;

-- name: CountFollowingOfUser :one
SELECT count(*) FROM follows f
LEFT JOIN users u ON u.id = f.followee_user_id
LEFT JOIN organizations o ON o.id = f.followee_org_id
WHERE f.follower_id = $1 AND u.disabled_at IS NULL AND u.profile_hidden IS NOT TRUE AND o.private IS NOT TRUE;

-- name: ListFollowedUsers :many
SELECT u.id, u.handle, u.display_name, u.kind, u.profile_hidden, u.agent_public, u.responsible_org_id
FROM follows f JOIN users u ON u.id = f.followee_user_id
WHERE f.follower_id = $1 AND u.disabled_at IS NULL
ORDER BY f.created_at DESC LIMIT $2;

-- name: ListFollowedOrgs :many
SELECT o.id, o.slug, o.name
FROM follows f JOIN organizations o ON o.id = f.followee_org_id
WHERE f.follower_id = $1 ORDER BY f.created_at DESC LIMIT $2;

-- ---- derivados ----

-- name: SetProjectOrigin :exec
UPDATE projects SET origin_project_id = $2, origin_tx = $3, fork_state = $4, fork_via = $5 WHERE id = $1;

-- name: ListForksAcrossOrgs :many
-- Los derivados de un proyecto, estén en la organización que estén (se pide con rls.Maintenance): solo lo público y lo que
-- la cuenta alcanza por pertenencia o por rol. Quien la llama decide además con authz, en la organización de cada uno.
SELECT p.*, o.slug AS org_slug, o.name AS org_name
FROM projects p JOIN organizations o ON o.id = p.org_id
WHERE p.origin_project_id = sqlc.arg(origin_id)::uuid
  AND (p.visibility = 'public'
       OR p.org_id IN (SELECT m.org_id FROM org_members m WHERE m.user_id = sqlc.narg(viewer)::uuid)
       OR p.id IN (SELECT r.project_id FROM project_roles_live r WHERE r.user_id = sqlc.narg(viewer)::uuid))
  -- Con members_only, solo donde la cuenta pertenece o tiene rol: sin lo público de otros.
  AND (NOT sqlc.arg(members_only)::boolean
       OR p.org_id IN (SELECT m.org_id FROM org_members m WHERE m.user_id = sqlc.narg(viewer)::uuid)
       OR p.id IN (SELECT r.project_id FROM project_roles_live r WHERE r.user_id = sqlc.narg(viewer)::uuid))
  -- En cuarentena o cerrado al restaurar no lo ve nadie, aunque la fila siga diciendo «public».
  AND p.quarantined_at IS NULL AND p.restore_closed_at IS NULL
  -- Para seguir: los que van detrás del último de la página anterior.
  AND (sqlc.narg(before_at)::timestamptz IS NULL
       OR p.created_at < sqlc.narg(before_at)::timestamptz
       OR (p.created_at = sqlc.narg(before_at)::timestamptz AND p.id < sqlc.narg(before_id)::uuid))
ORDER BY p.created_at DESC, p.id DESC
LIMIT 200;

-- name: CountPublicForksOf :one
-- El número que ve cualquiera: solo los derivados públicos (un derivado privado, en duda, en cuarentena o cerrado no se cuenta).
SELECT count(*) FROM projects WHERE origin_project_id = sqlc.arg(origin_id)::uuid AND visibility = 'public'
  AND jigd_doubt_ms IS NULL AND quarantined_at IS NULL AND restore_closed_at IS NULL;

-- ---- bloqueos ----

-- name: BlockUser :exec
INSERT INTO user_blocks (blocker_id, blocked_id) VALUES ($1, $2) ON CONFLICT DO NOTHING;

-- name: UnblockUser :exec
DELETE FROM user_blocks WHERE blocker_id = $1 AND blocked_id = $2;

-- name: ListUserBlocks :many
SELECT u.id, u.handle, u.display_name, u.kind, b.created_at
FROM user_blocks b JOIN users u ON u.id = b.blocked_id
WHERE b.blocker_id = $1 ORDER BY b.created_at DESC;

-- name: BlocksBetween :one
-- ¿Hay un bloqueo de a hacia b o de b hacia a, contando al responsable de cada cuenta y a todos sus agentes?
SELECT EXISTS (
    SELECT 1 FROM user_blocks ub
    WHERE (ub.blocker_id = ANY(@root_a::uuid[]) AND ub.blocked_id = ANY(@root_b::uuid[]))
       OR (ub.blocker_id = ANY(@root_b::uuid[]) AND ub.blocked_id = ANY(@root_a::uuid[])));

-- name: BlockedAmong :many
-- De estas cuentas (raíces), las que tienen un bloqueo personal con root, en cualquier sentido (BlocksBetween, de una vez).
SELECT CASE WHEN blocker_id = @root::uuid THEN blocked_id ELSE blocker_id END::uuid AS other FROM user_blocks
WHERE (blocker_id = @root::uuid AND blocked_id = ANY(@others::uuid[])) OR (blocked_id = @root::uuid AND blocker_id = ANY(@others::uuid[]));

-- name: BlockersAmong :many
-- De estas cuentas (raíces), las que bloquearon a alguna de las otras: una mención de esas no les llega.
SELECT DISTINCT blocker_id FROM user_blocks WHERE blocked_id = ANY(@blocked::uuid[]) AND blocker_id = ANY(@blockers::uuid[]);

-- name: UnblockProjectUser :execrows
DELETE FROM project_blocks WHERE project_id = $1 AND user_id = $2;

-- name: IsBlockedInProject :one
SELECT EXISTS (SELECT 1 FROM project_blocks WHERE project_id = $1 AND user_id = ANY(@roots::uuid[]) AND (expires_at IS NULL OR expires_at > now()));

-- name: ListProjectBlocks :many
SELECT u.id, u.handle, u.display_name, u.kind, b.reason, b.created_at, b.expires_at
FROM project_blocks b JOIN users u ON u.id = b.user_id
WHERE b.project_id = $1 AND (b.expires_at IS NULL OR b.expires_at > now()) ORDER BY b.created_at DESC;

-- ---- reportes ----

-- name: CreateReport :one
INSERT INTO reports (reporter_id, target_kind, target_id, target_label, target_href, target_user_id, project_id, reason, detail, escalated)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10) RETURNING *;

-- name: GetReport :one
SELECT * FROM reports WHERE id = $1;

-- name: ListReportsOfProject :many
SELECT r.*, COALESCE(ru.handle, '') AS reporter_handle, COALESCE(tu.handle, '') AS target_handle
FROM reports r
LEFT JOIN users ru ON ru.id = r.reporter_id
LEFT JOIN users tu ON tu.id = r.target_user_id
WHERE r.project_id = $1 AND NOT r.escalated AND (@only_open::boolean = false OR r.state = 'abierto')
ORDER BY (r.state = 'abierto') DESC, r.created_at DESC LIMIT $2;

-- name: ListReportsOfInstance :many
SELECT r.*, COALESCE(ru.handle, '') AS reporter_handle, COALESCE(tu.handle, '') AS target_handle,
       COALESCE(o.slug, '')::text AS org_slug, COALESCE(p.slug, '')::text AS project_slug
FROM reports r
LEFT JOIN users ru ON ru.id = r.reporter_id
LEFT JOIN users tu ON tu.id = r.target_user_id
LEFT JOIN projects p ON p.id = r.project_id
LEFT JOIN organizations o ON o.id = p.org_id
WHERE (r.project_id IS NULL OR r.escalated OR r.reason IN ('seguridad', 'derechos', 'suplantacion', 'phishing')) AND (@only_open::boolean = false OR r.state = 'abierto')
  AND (sqlc.narg(since)::timestamptz IS NULL OR r.created_at > sqlc.narg(since)::timestamptz)
ORDER BY (r.state = 'abierto') DESC, (r.reporter_id IS NULL), r.created_at DESC LIMIT $1;

-- name: CountOpenReportsOfInstance :one
-- Cuenta hasta `tope`: la cabecera pinta «99+».
SELECT count(*) FROM (
    SELECT 1 FROM reports WHERE state = 'abierto' AND (project_id IS NULL OR escalated OR reason IN ('seguridad', 'derechos', 'suplantacion', 'phishing')) LIMIT sqlc.arg(tope)
) t;

-- Todos los reportes desde `since`, también los de proyecto: para ver si llegan en masa.
-- name: CountReportsSince :one
SELECT count(*) FROM reports WHERE created_at > sqlc.arg(since)::timestamptz;

-- name: CountReportsBy :one
SELECT count(*) FROM reports WHERE reporter_id = $1 AND created_at > $2;

-- name: HasOpenReport :one
SELECT EXISTS (SELECT 1 FROM reports WHERE reporter_id = $1 AND target_kind = $2 AND target_id = $3 AND state = 'abierto');

-- name: ResolveReport :one
UPDATE reports SET state = $2, resolution = $3, resolution_note = $4, resolved_by = $5, resolved_at = now()
WHERE id = $1 AND state = 'abierto' RETURNING *;

-- ---- reputación ----

-- name: AddReputationMark :exec
INSERT INTO reputation_marks (user_id, kind, weight, project_id, ref, note, created_by) VALUES ($1, $2, $3, $4, $5, $6, $7);

-- name: SumReputationMarks :one
SELECT COALESCE(sum(weight), 0)::int AS total, COALESCE(sum(weight) FILTER (WHERE kind = 'propuesta-unida'), 0)::int AS merged
FROM reputation_marks WHERE user_id = $1;

-- name: UpsertReputation :exec
INSERT INTO reputation (user_id, level, score, kept, reverted, merged, marks, computed_at)
VALUES ($1, $2, $3, $4, $5, $6, $7, now())
ON CONFLICT (user_id) DO UPDATE SET level = EXCLUDED.level, score = EXCLUDED.score, kept = EXCLUDED.kept,
    reverted = EXCLUDED.reverted, merged = EXCLUDED.merged, marks = EXCLUDED.marks, computed_at = now();

-- name: GetReputation :one
SELECT * FROM reputation WHERE user_id = $1;

-- ---- discusiones ----

-- name: ListDiscussionCategories :many
SELECT * FROM discussion_categories WHERE project_id = $1 ORDER BY position, name;

-- name: CreateDiscussionCategory :one
INSERT INTO discussion_categories (project_id, slug, name, description, kind, position) VALUES ($1, $2, $3, $4, $5, $6)
ON CONFLICT (project_id, slug) DO UPDATE SET name = EXCLUDED.name RETURNING *;

-- name: GetDiscussionCategory :one
SELECT * FROM discussion_categories WHERE project_id = $1 AND slug = $2;

-- name: GetDiscussionCategoryByID :one
SELECT * FROM discussion_categories WHERE id = $1;

-- name: NextDiscussionNumber :one
SELECT (COALESCE(max(number), 0) + 1)::int FROM discussions WHERE project_id = $1;

-- name: LockDiscussionNumbers :exec
SELECT pg_advisory_xact_lock(hashtextextended('discussions:' || @project_id::text, 0));

-- name: CreateDiscussion :one
INSERT INTO discussions (project_id, number, category_id, title, author_id, author_name)
VALUES ($1, $2, $3, $4, $5, $6) RETURNING *;

-- name: GetDiscussion :one
SELECT * FROM discussions WHERE project_id = $1 AND number = $2;

-- name: DiscussionsFound :many
-- Las que existen de esos números; la oculta, sin título.
SELECT number, (CASE WHEN hidden THEN '' ELSE title END)::text AS title FROM discussions
WHERE project_id = sqlc.arg(project_id)::uuid AND number = ANY(sqlc.arg(numbers)::integer[]);

-- name: LockDiscussion :one
SELECT * FROM discussions WHERE project_id = $1 AND number = $2 FOR UPDATE;

-- name: ListDiscussions :many
SELECT d.*, c.slug AS category_slug, c.name AS category_name, c.kind AS category_kind,
       COALESCE((SELECT count(*) FROM discussion_votes v WHERE v.target_id = d.id), 0)::int AS votes,
       -- Con respuesta aceptada a la vista (community/respuesta.go).
       EXISTS (SELECT 1 FROM conv_comments a WHERE a.id = d.answer_comment_id AND a.project_id = d.project_id AND a.thread_id IS NULL AND a.deleted_at IS NULL
         AND NOT EXISTS (SELECT 1 FROM conv_moderation m WHERE m.comment_id = a.id AND m.kind = 'hidden')) AS answered,
       -- El trozo del texto o de una respuesta que coincide con lo buscado, si el título no coincide.
       COALESCE((SELECT regexp_replace(substr(s.body, greatest(strpos(lower(s.body), lower(@needle::text)) - 60, 1), 200), '\s+', ' ', 'g')
         FROM conv_comments s WHERE @query::text <> '' AND NOT d.hidden AND d.title NOT ILIKE '%' || @query::text || '%'
           AND s.project_id = d.project_id AND s.subject_kind = 'discussion' AND s.subject_key = (SELECT d.number::text) AND s.pending_by IS NULL
           AND s.deleted_at IS NULL AND s.body ILIKE '%' || @query::text || '%'
           AND NOT EXISTS (SELECT 1 FROM conv_moderation sm WHERE sm.comment_id = s.id AND sm.kind = 'hidden')
         ORDER BY (s.role = 'description') DESC, s.created_at, s.id LIMIT 1), '')::text AS snippet
FROM discussions d JOIN discussion_categories c ON c.id = d.category_id
WHERE d.project_id = $1
  AND (@answered::text = '' OR (c.kind = 'pregunta' AND (@answered::text = 'si') = EXISTS (SELECT 1 FROM conv_comments a WHERE a.id = d.answer_comment_id AND a.project_id = d.project_id AND a.thread_id IS NULL AND a.deleted_at IS NULL
         AND NOT EXISTS (SELECT 1 FROM conv_moderation m WHERE m.comment_id = a.id AND m.kind = 'hidden'))))
  AND (@category::text = '' OR c.slug = @category::text)
  AND (@state::text = '' OR d.state = @state::text)
  AND (@reason::text = '' OR (d.state = 'cerrada' AND d.close_reason = @reason::text))
  AND (d.hidden = false OR @show_hidden::boolean)
  AND (@author::text = '' OR d.author_id IN (SELECT fu.id FROM users fu WHERE lower(fu.handle) = lower(@author::text)))
  AND (@query::text = '' OR (NOT d.hidden AND (d.title ILIKE '%' || @query::text || '%'
       OR EXISTS (SELECT 1 FROM conv_comments s WHERE s.project_id = d.project_id AND s.subject_kind = 'discussion' AND s.subject_key = (SELECT d.number::text) AND s.pending_by IS NULL
           AND s.deleted_at IS NULL AND s.body ILIKE '%' || @query::text || '%'
           AND NOT EXISTS (SELECT 1 FROM conv_moderation sm WHERE sm.comment_id = s.id AND sm.kind = 'hidden')))))
  AND (NOT @hide_agents::boolean OR NOT EXISTS (SELECT 1 FROM users au WHERE au.id = d.author_id AND au.kind = 'agent'))
  AND (@label::text = '' OR EXISTS (SELECT 1 FROM label_applications la JOIN labels l ON l.id = la.label_id
       WHERE la.project_id = d.project_id AND la.subject_kind = 'discussion' AND la.subject_key = (SELECT d.number::text) AND lower(l.name) = lower(@label::text)))
ORDER BY d.pinned DESC,
         (CASE WHEN @sort::text = 'votos' THEN COALESCE((SELECT count(*) FROM discussion_votes v WHERE v.target_id = d.id), 0) ELSE 0 END) DESC,
         d.last_activity_at DESC
LIMIT $2 OFFSET $3;

-- name: CountDiscussions :one
SELECT count(*) FROM discussions d JOIN discussion_categories c ON c.id = d.category_id
WHERE d.project_id = $1 AND (@category::text = '' OR c.slug = @category::text) AND (@state::text = '' OR d.state = @state::text)
  AND (@answered::text = '' OR (c.kind = 'pregunta' AND (@answered::text = 'si') = EXISTS (SELECT 1 FROM conv_comments a WHERE a.id = d.answer_comment_id AND a.project_id = d.project_id AND a.thread_id IS NULL AND a.deleted_at IS NULL
         AND NOT EXISTS (SELECT 1 FROM conv_moderation m WHERE m.comment_id = a.id AND m.kind = 'hidden'))))
  AND (@reason::text = '' OR (d.state = 'cerrada' AND d.close_reason = @reason::text))
  AND (d.hidden = false OR @show_hidden::boolean)
  AND (@author::text = '' OR d.author_id IN (SELECT fu.id FROM users fu WHERE lower(fu.handle) = lower(@author::text)))
  AND (@query::text = '' OR (NOT d.hidden AND (d.title ILIKE '%' || @query::text || '%'
       OR EXISTS (SELECT 1 FROM conv_comments s WHERE s.project_id = d.project_id AND s.subject_kind = 'discussion' AND s.subject_key = (SELECT d.number::text) AND s.pending_by IS NULL
           AND s.deleted_at IS NULL AND s.body ILIKE '%' || @query::text || '%'
           AND NOT EXISTS (SELECT 1 FROM conv_moderation sm WHERE sm.comment_id = s.id AND sm.kind = 'hidden')))))
  AND (NOT @hide_agents::boolean OR NOT EXISTS (SELECT 1 FROM users au WHERE au.id = d.author_id AND au.kind = 'agent'))
  AND (@label::text = '' OR EXISTS (SELECT 1 FROM label_applications la JOIN labels l ON l.id = la.label_id
       WHERE la.project_id = d.project_id AND la.subject_kind = 'discussion' AND la.subject_key = (SELECT d.number::text) AND lower(l.name) = lower(@label::text)));

-- closed_by es quien la cerró y no cambia al cerrar una ya cerrada; el motivo (`reason`, `duplicate_of`) tampoco, así que nadie
-- reescribe el que puso quien la cerró, y reabrir lo quita. Con `author` (quien la abrió, sin moderar ni triaje) solo se
-- reabre si no está bloqueada y la cerró esa cuenta: la comprobación y el cambio son la misma sentencia (D36).
-- name: SetDiscussionState :execrows
UPDATE discussions SET state = $3,
    closed_by = CASE WHEN $3 = 'abierta' THEN NULL WHEN state = 'cerrada' THEN closed_by ELSE sqlc.arg(by)::uuid END,
    close_reason = CASE WHEN $3 = 'abierta' THEN NULL WHEN state = 'cerrada' THEN close_reason ELSE sqlc.narg(reason)::text END,
    duplicate_of = CASE WHEN $3 = 'abierta' THEN NULL WHEN state = 'cerrada' THEN duplicate_of ELSE sqlc.narg(duplicate_of)::integer END,
    last_activity_at = now()
WHERE project_id = $1 AND number = $2
  AND ($3 <> 'abierta' OR sqlc.narg(author)::uuid IS NULL OR (NOT locked AND closed_by = sqlc.narg(author)::uuid));

-- Cada acción de moderación escribe solo lo suyo: con el valor leído antes, «fijar» o «bloquear» volvería a mostrar lo que
-- otra persona acaba de ocultar.
-- name: SetDiscussionLocked :exec
UPDATE discussions SET locked = $3 WHERE project_id = $1 AND number = $2;

-- name: SetDiscussionPinned :execrows
UPDATE discussions SET pinned = $3 WHERE project_id = $1 AND number = $2 AND (NOT hidden OR NOT $3);

-- name: HideDiscussion :exec
UPDATE discussions SET hidden = true, pinned = false WHERE project_id = $1 AND number = $2;

-- name: ShowDiscussion :exec
UPDATE discussions SET hidden = false WHERE project_id = $1 AND number = $2;

-- name: SetDiscussionAnswer :exec
UPDATE discussions SET answer_comment_id = $3, last_activity_at = now() WHERE project_id = $1 AND number = $2;

-- name: TouchDiscussion :exec
UPDATE discussions SET last_activity_at = now() WHERE project_id = $1 AND number = $2;

-- name: ListDiscussionTimesBy :many
-- Las fechas y no solo cuántas: con el cupo del día gastado se dice cuándo vuelve a caber. Con autor y proyecto, porque lo que
-- una persona abre donde mantiene no lo gasta.
SELECT author_id, project_id, created_at FROM discussions
WHERE author_id = ANY(sqlc.arg(authors)::uuid[]) AND created_at > sqlc.arg(since)::timestamptz ORDER BY created_at;

-- name: LockDiscussionQuota :exec
-- Hasta el fin de la transacción: dos altas a la vez no se saltan el cupo del mismo responsable.
SELECT pg_advisory_xact_lock(hashtextextended('discussion-quota:' || sqlc.arg(owner)::uuid::text, 0));

-- name: SealCopy :execrows
-- Una copia de algo que no es público hecha fuera de jighub en otra organización: privada y sin poder subir nunca.
UPDATE projects SET visibility = 'private', visibility_cap = 'private', visibility_cap_inherited = 'private'
WHERE id = $1 AND visibility_cap_inherited IS DISTINCT FROM 'private';
