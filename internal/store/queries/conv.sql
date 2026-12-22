-- name: InsertComment :one
INSERT INTO conv_comments (project_id, subject_kind, subject_key, role, thread_id, author_kind, author_id, author_name, body,
                           anchor_tx, anchor_path, anchor_side, anchor_line, anchor_ctx, pending_by)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15)
RETURNING *;

-- name: GetComment :one
SELECT * FROM conv_comments WHERE id = $1;

-- name: LockComment :one
SELECT * FROM conv_comments WHERE id = $1 FOR UPDATE;

-- Los comentarios pendientes de una revisión por lotes (pending_by) solo los ve su autor: viewer es quien mira (NULL, nadie).
-- name: ListComments :many
SELECT * FROM conv_comments
WHERE project_id = sqlc.arg(project_id) AND subject_kind = sqlc.arg(subject_kind) AND subject_key = sqlc.arg(subject_key)
  AND (pending_by IS NULL OR pending_by = sqlc.narg(viewer)::uuid)
ORDER BY created_at, id;

-- name: EnsureDescription :one
INSERT INTO conv_comments (project_id, subject_kind, subject_key, role, author_kind, author_name, body)
VALUES ($1, $2, $3, 'description', 'system', '', '')
ON CONFLICT (project_id, subject_kind, subject_key) WHERE role = 'description' DO UPDATE SET project_id = EXCLUDED.project_id
RETURNING *;

-- name: GetDescriptionBody :one
SELECT body FROM conv_comments WHERE project_id = $1 AND subject_kind = $2 AND subject_key = $3 AND role = 'description';

-- name: UpdateCommentBody :one
UPDATE conv_comments SET body = $2, rev = rev + 1, edited_at = now() WHERE id = $1 AND deleted_at IS NULL RETURNING *;

-- name: SoftDeleteComment :one
UPDATE conv_comments SET deleted_at = now(), deleted_by = $2 WHERE id = $1 AND deleted_at IS NULL RETURNING *;

-- name: SetThreadResolved :exec
UPDATE conv_comments SET resolved_at = CASE WHEN $2::boolean THEN now() ELSE NULL END, resolved_by = CASE WHEN $2::boolean THEN $3::text ELSE NULL END
WHERE id = $1 AND thread_id IS NULL;

-- name: AddRevision :exec
INSERT INTO conv_revisions (comment_id, rev, body, action, by_name, by_id, minor) VALUES ($1, $2, $3, $4, $5, $6, $7);

-- name: ListRevisions :many
SELECT * FROM conv_revisions WHERE comment_id = $1 ORDER BY id;

-- name: AddReaction :execrows
INSERT INTO conv_reactions (comment_id, user_id, emoji) VALUES ($1, $2, $3) ON CONFLICT DO NOTHING;

-- name: RemoveReaction :execrows
DELETE FROM conv_reactions WHERE comment_id = $1 AND user_id = $2 AND emoji = $3;

-- name: ListReactions :many
SELECT r.comment_id, r.emoji, r.user_id, u.handle
FROM conv_reactions r
JOIN conv_comments c ON c.id = r.comment_id
JOIN users u ON u.id = r.user_id
WHERE c.project_id = $1 AND c.subject_kind = $2 AND c.subject_key = $3 AND c.pending_by IS NULL
ORDER BY r.created_at;

-- name: InsertEvent :one
INSERT INTO conv_events (project_id, subject_kind, subject_key, kind, actor_kind, actor_name, data, charged_to)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8) RETURNING *;

-- name: ListEvents :many
SELECT * FROM conv_events WHERE project_id = $1 AND subject_kind = $2 AND subject_key = $3 ORDER BY id;

-- name: InsertRef :exec
INSERT INTO conv_refs (project_id, source_kind, source_key, comment_id, target_project_id, target_kind, target_key)
VALUES ($1, $2, $3, $4, $5, $6, $7) ON CONFLICT DO NOTHING;

-- name: DeleteRefsOfComment :exec
DELETE FROM conv_refs WHERE comment_id = $1;

-- name: DeleteRefsOfSource :exec
DELETE FROM conv_refs WHERE project_id = $1 AND source_kind = $2 AND source_key = $3 AND comment_id IS NULL;

-- name: ListRefsTo :many
SELECT r.id, r.project_id, r.source_kind, r.source_key, r.comment_id, r.created_at, p.slug AS source_slug, p.name AS source_name
FROM conv_refs r
JOIN projects p ON p.id = r.project_id
LEFT JOIN conv_comments c ON c.id = r.comment_id
WHERE r.target_project_id = $1 AND r.target_kind = $2 AND r.target_key = $3 AND (c.id IS NULL OR (c.deleted_at IS NULL AND c.pending_by IS NULL))
ORDER BY r.created_at, r.id;

-- name: InsertNotice :exec
-- Menciones, respuestas y revisiones salen además por correo (ListPendingNoticeMail).
INSERT INTO conv_notices (recipient_user_id, recipient_agent, project_id, kind, subject_kind, subject_key, comment_id, from_name, excerpt, mail_pending, stranger)
VALUES (sqlc.narg(recipient_user_id)::uuid, sqlc.narg(recipient_agent)::text, sqlc.arg(project_id)::uuid, sqlc.arg(kind)::text,
    sqlc.arg(subject_kind)::text, sqlc.arg(subject_key)::text, sqlc.narg(comment_id)::uuid, sqlc.arg(from_name)::text, sqlc.arg(excerpt)::text,
    sqlc.arg(kind)::text IN ('mention', 'reply', 'review', 'review_ok', 'purge_request', 'purge_confirm') AND NOT sqlc.arg(quiet)::boolean, sqlc.arg(stranger)::boolean);

-- El extracto de un comentario borrado, oculto, de una discusión oculta o editado después del aviso no se pinta: se comprueba al leer.
-- name: ListNoticesForUser :many
SELECT n.id, n.recipient_user_id, n.recipient_agent, n.project_id, n.kind, n.subject_kind, n.subject_key, n.comment_id, n.from_name,
       (CASE WHEN EXISTS (SELECT 1 FROM conv_comments c WHERE c.id = n.comment_id AND (c.deleted_at IS NOT NULL OR c.edited_at > n.created_at))
               OR EXISTS (SELECT 1 FROM conv_moderation h WHERE h.comment_id = n.comment_id AND h.kind = 'hidden')
               OR EXISTS (SELECT 1 FROM discussions dh WHERE dh.project_id = n.project_id AND n.subject_kind = 'discussion' AND dh.number::text = n.subject_key AND dh.hidden)
             THEN '' ELSE n.excerpt END)::text AS excerpt,
       n.created_at, n.read_at, n.snoozed_until, n.saved_at, n.request_id, n.mail_pending,
       p.slug AS project_slug, p.name AS project_name, o.slug AS org_slug
FROM conv_notices n JOIN projects p ON p.id = n.project_id JOIN organizations o ON o.id = p.org_id
WHERE n.recipient_user_id = $1
ORDER BY (n.read_at IS NULL) DESC, n.created_at DESC LIMIT $2;

-- name: CountUnreadNotices :one
SELECT count(*) FROM conv_notices WHERE recipient_user_id = $1 AND read_at IS NULL AND (snoozed_until IS NULL OR snoozed_until <= now());

-- name: MarkNoticesRead :exec
UPDATE conv_notices SET read_at = now() WHERE recipient_user_id = $1 AND read_at IS NULL AND saved_at IS NULL
  AND (snoozed_until IS NULL OR snoozed_until <= now());

-- name: ListAgentNotices :many
SELECT * FROM conv_notices WHERE project_id = $1 AND recipient_agent = $2 ORDER BY created_at DESC LIMIT $3;

-- name: CountCommentsBySubject :many
SELECT subject_key, count(*)::bigint AS n FROM conv_comments
WHERE project_id = $1 AND subject_kind = $2 AND role = 'comment' AND deleted_at IS NULL AND pending_by IS NULL AND subject_key = ANY($3::text[])
GROUP BY subject_key;

-- name: UsersByHandles :many
SELECT * FROM users WHERE handle = ANY($1::text[]);

-- name: KnownAgents :many
SELECT DISTINCT agent FROM trunk_index WHERE project_id = $1 AND agent = ANY($2::text[]);

-- name: ProjectBySlug :one
SELECT * FROM projects WHERE org_id = $1 AND slug = $2;

-- name: UpdateDescription :one
-- Escribirla por primera vez (estaba vacía y sin ediciones) no la marca como «editada».
UPDATE conv_comments SET body = $2, author_kind = $3, author_id = $4, author_name = $5, rev = rev + 1,
    edited_at = CASE WHEN body = '' AND edited_at IS NULL THEN NULL ELSE now() END
WHERE id = $1 AND role = 'description' RETURNING *;

-- name: ProjectByID :one
SELECT * FROM projects WHERE id = $1;

-- name: OrgByID :one
SELECT * FROM organizations WHERE id = $1;

-- name: InsertLink :execrows
INSERT INTO conv_links (project_id, subject_kind, subject_key, rel, target_project_id, target_kind, target_key, created_by)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8) ON CONFLICT DO NOTHING;

-- name: GetLink :one
SELECT * FROM conv_links WHERE id = $1;

-- name: DeleteLink :execrows
DELETE FROM conv_links WHERE id = $1 AND project_id = $2;

-- name: ListLinksFrom :many
SELECT l.*, p.slug AS target_slug, p.name AS target_name
FROM conv_links l JOIN projects p ON p.id = l.target_project_id
WHERE l.project_id = $1 AND l.subject_kind = $2 AND l.subject_key = $3 ORDER BY l.id;

-- name: ListLinksTo :many
SELECT l.*, p.slug AS source_slug, p.name AS source_name
FROM conv_links l JOIN projects p ON p.id = l.project_id
WHERE l.target_project_id = $1 AND l.target_kind = $2 AND l.target_key = $3 ORDER BY l.id;

-- ---- revisión por lotes: comentarios pendientes ----

-- name: CountPendingComments :one
SELECT count(*)::bigint FROM conv_comments
WHERE pending_by = $1 AND project_id = $2 AND subject_kind = $3 AND subject_key = $4 AND deleted_at IS NULL;

-- Publica de golpe los pendientes de una persona en un sujeto; el reloj pasa a la hora del envío para que queden al final de la línea de tiempo.
-- name: PublishPendingComments :many
UPDATE conv_comments SET pending_by = NULL, created_at = now()
WHERE pending_by = $1 AND project_id = $2 AND subject_kind = $3 AND subject_key = $4 AND deleted_at IS NULL
RETURNING *;

-- name: PendingBodies :many
SELECT body FROM conv_comments
WHERE pending_by = $1 AND project_id = $2 AND subject_kind = $3 AND subject_key = $4 AND deleted_at IS NULL;

-- name: DiscardPendingComments :many
DELETE FROM conv_comments WHERE pending_by = $1 AND project_id = $2 AND subject_kind = $3 AND subject_key = $4
RETURNING *;

-- name: DeletePendingComment :execrows
DELETE FROM conv_comments WHERE id = $1 AND pending_by = $2;

-- name: PruneRevisions :exec
-- Deja, de cada quien editó un comentario, sus últimas `keep` versiones y la primera (la primera de todas es una de esas;
-- «Mis datos» mira quién editó). Las ediciones de uno no echan las de otro: pueden ser lo que guarda la moderación. keep_ids
-- son los textos de quien escribió que otra persona reemplazó: no los suelta nadie editando en bucle (nunca nulo). Tampoco se
-- suelta la versión que tiene una eliminación pedida (el objetivo de conv.VersionTarget): podarla la eliminaría sin la segunda
-- persona.
DELETE FROM conv_revisions r WHERE r.comment_id = sqlc.arg(comment_id) AND r.id NOT IN (sqlc.arg(first)::bigint, sqlc.arg(last)::bigint)
    AND r.id <> ALL(sqlc.arg(keep_ids)::bigint[])
    AND NOT EXISTS (SELECT 1 FROM purge_requests p WHERE p.comment_id = r.comment_id AND p.done_at IS NULL AND p.cancelled_at IS NULL
        AND p.target = 'version:' || r.comment_id::text || ':' || r.id::text)
    AND r.id NOT IN (SELECT n.id FROM (SELECT v.id, row_number() OVER (PARTITION BY v.by_name ORDER BY v.id DESC) AS age
        FROM conv_revisions v WHERE v.comment_id = sqlc.arg(comment_id)) n WHERE n.age <= sqlc.arg(keep)::bigint)
    AND r.id NOT IN (SELECT DISTINCT ON (f.by_name) f.id FROM conv_revisions f WHERE f.comment_id = sqlc.arg(comment_id) ORDER BY f.by_name, f.id);

-- name: SubjectCreator :one
-- Quien abrió un issue, una discusión o una propuesta (un cambio del tronco no tiene: no sale ninguna fila).
SELECT i.author_id FROM issues i
WHERE sqlc.arg(kind)::text = 'issue' AND i.project_id = sqlc.arg(project_id)::uuid AND i.number = sqlc.arg(number)::integer
UNION ALL
SELECT d.author_id FROM discussions d
WHERE sqlc.arg(kind)::text = 'discussion' AND d.project_id = sqlc.arg(project_id)::uuid AND d.number = sqlc.arg(number)::integer
UNION ALL
SELECT p.author_id FROM proposals p
WHERE sqlc.arg(kind)::text = 'proposal' AND p.project_id = sqlc.arg(project_id)::uuid AND p.number = sqlc.arg(number)::integer;

-- name: ProposalHeldBy :one
-- La propuesta cuya unión retuvo esa aprobación de zona: se anota al retenerla y sigue ahí cuando ya se decidió.
SELECT subject_key FROM conv_events
WHERE project_id = $1 AND subject_kind = 'proposal' AND kind = 'proposal_merge_pending' AND data->>'approval' = sqlc.arg(approval)::text
ORDER BY id DESC LIMIT 1;

-- name: LastSubjectEvent :one
-- La última entrada del sujeto, solo si después de ella nadie comentó: un comentario puede estar hablando de ella.
SELECT e.* FROM conv_events e
WHERE e.project_id = $1 AND e.subject_kind = $2 AND e.subject_key = $3
  AND NOT EXISTS (SELECT 1 FROM conv_comments c WHERE c.project_id = e.project_id AND c.subject_kind = e.subject_kind
                  AND c.subject_key = e.subject_key AND c.role = 'comment' AND c.created_at >= e.created_at)
ORDER BY e.id DESC LIMIT 1;

-- name: DeleteConvEvent :exec
DELETE FROM conv_events WHERE id = $1;

-- name: GetDescription :one
-- La fila de la descripción, para quien no necesita el resto de la conversación.
SELECT * FROM conv_comments WHERE project_id = $1 AND subject_kind = $2 AND subject_key = $3 AND role = 'description';

-- name: ConversationSize :one
-- Lo que pesa traer la conversación de un sujeto, sin leerla: con eso se aparta la memoria antes (conv.Size). bytes son los
-- textos con su contexto del diff y los datos de los eventos; entries, las filas que se traen (comentarios, reacciones, eventos
-- y referencias entrantes). Los pendientes de una revisión por lotes no cuentan: quien mira sin ser su autor no los carga.
SELECT
    ((SELECT COALESCE(sum(octet_length(c.body) + COALESCE(octet_length(c.anchor_ctx::text), 0)), 0) FROM conv_comments c
        WHERE c.project_id = sqlc.arg(project_id)::uuid AND c.subject_kind = sqlc.arg(subject_kind)::text AND c.subject_key = sqlc.arg(subject_key)::text AND c.pending_by IS NULL)
      + (SELECT COALESCE(sum(octet_length(e.data::text)), 0) FROM conv_events e WHERE e.project_id = sqlc.arg(project_id)::uuid AND e.subject_kind = sqlc.arg(subject_kind)::text AND e.subject_key = sqlc.arg(subject_key)::text))::bigint AS bytes,
    ((SELECT count(*) FROM conv_comments c WHERE c.project_id = sqlc.arg(project_id)::uuid AND c.subject_kind = sqlc.arg(subject_kind)::text AND c.subject_key = sqlc.arg(subject_key)::text AND c.pending_by IS NULL)
      + (SELECT count(*) FROM conv_reactions x JOIN conv_comments c ON c.id = x.comment_id WHERE c.project_id = sqlc.arg(project_id)::uuid AND c.subject_kind = sqlc.arg(subject_kind)::text AND c.subject_key = sqlc.arg(subject_key)::text AND c.pending_by IS NULL)
      + (SELECT count(*) FROM conv_events e WHERE e.project_id = sqlc.arg(project_id)::uuid AND e.subject_kind = sqlc.arg(subject_kind)::text AND e.subject_key = sqlc.arg(subject_key)::text)
      + (SELECT count(*) FROM conv_refs f WHERE f.target_project_id = sqlc.arg(project_id)::uuid AND f.target_kind = sqlc.arg(subject_kind)::text AND f.target_key = sqlc.arg(subject_key)::text))::bigint AS entries;
