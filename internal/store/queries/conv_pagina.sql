-- Lectura paginada de una conversación (internal/conv/pagina.go). Ninguna petición trae la conversación entera: primero se
-- eligen las filas sin leer sus textos y después se leen solo las elegidas. «Visible» es lo mismo en todas: lo borrado solo
-- sale para quien puede leer su historial (quien modera, quien lo escribió o quien puede responder por el agente que lo
-- escribió) o, en la raíz de un hilo, si le quedan respuestas; conv afina después cada caso.

-- name: PageTimeline :many
-- La línea de tiempo (hilos, eventos y referencias entrantes) numerada, sin textos: salen el principio (head), el final (tail),
-- el tramo (skip, skip+span], los hilos de keep, la transferencia a otro proyecto (de la que depende qué títulos se ocultan)
-- y el último cambio de título, junto al que sale el enlace para eliminar los anteriores.
SELECT x.src::int AS src, x.comment_id::uuid AS comment_id, x.seq::bigint AS seq, x.at::timestamptz AS at, x.pos::bigint AS pos
FROM (
    SELECT t.src, t.comment_id, t.seq, t.at, t.pinned,
        row_number() OVER (ORDER BY t.at, t.src, t.comment_id, t.seq) AS pos,
        count(*) OVER () AS total
    FROM (
        SELECT 0 AS src, c.id AS comment_id, 0::bigint AS seq, c.created_at AS at, (c.id = ANY(sqlc.arg(keep)::uuid[])) AS pinned
        FROM conv_comments c
        WHERE c.project_id = sqlc.arg(project_id)::uuid AND c.subject_kind = sqlc.arg(subject_kind)::text AND c.subject_key = sqlc.arg(subject_key)::text
          AND c.role = 'comment' AND c.thread_id IS NULL AND c.pending_by IS NULL
          AND (c.deleted_at IS NULL OR sqlc.arg(moderator)::boolean OR c.author_id = sqlc.narg(viewer)::uuid
               OR (sqlc.narg(viewer)::uuid IS NOT NULL AND EXISTS (SELECT 1 FROM users u WHERE u.id = c.author_id AND u.kind = 'agent'))
               OR EXISTS (SELECT 1 FROM conv_comments rp WHERE rp.thread_id = c.id AND rp.deleted_at IS NULL))
        UNION ALL
        SELECT 1, '00000000-0000-0000-0000-000000000000'::uuid, e.id, e.created_at, (e.kind = 'transferred_out'
            OR e.id = (SELECT max(n.id) FROM conv_events n WHERE n.project_id = sqlc.arg(project_id)::uuid
                AND n.subject_kind = sqlc.arg(subject_kind)::text AND n.subject_key = sqlc.arg(subject_key)::text AND n.kind = 'renamed'))
        FROM conv_events e
        WHERE e.project_id = sqlc.arg(project_id)::uuid AND e.subject_kind = sqlc.arg(subject_kind)::text AND e.subject_key = sqlc.arg(subject_key)::text
        UNION ALL
        SELECT 2, '00000000-0000-0000-0000-000000000000'::uuid, r.id, r.created_at, false
        FROM conv_refs r LEFT JOIN conv_comments rc ON rc.id = r.comment_id
        WHERE r.target_project_id = sqlc.arg(project_id)::uuid AND r.target_kind = sqlc.arg(subject_kind)::text AND r.target_key = sqlc.arg(subject_key)::text
          AND (rc.id IS NULL OR (rc.deleted_at IS NULL AND rc.pending_by IS NULL))
          AND r.project_id = ANY(sqlc.arg(sources)::uuid[])
          AND NOT EXISTS (SELECT 1 FROM conv_moderation h WHERE h.comment_id = r.comment_id AND h.kind = 'hidden')
          AND NOT (r.source_kind = 'discussion' AND EXISTS (SELECT 1 FROM discussions d WHERE d.project_id = r.project_id AND d.number::text = r.source_key AND d.hidden))
          AND jighub_asunto_abierto(r.project_id, r.source_kind)
    ) t
) x
WHERE x.pos <= sqlc.arg(head)::bigint OR x.pos > x.total - sqlc.arg(tail)::bigint
   OR (x.pos > sqlc.arg(skip)::bigint AND x.pos <= sqlc.arg(skip)::bigint + sqlc.arg(span)::bigint) OR x.pinned
ORDER BY x.pos;

-- name: PageEntriesBefore :one
-- Cuántas entradas de la línea de tiempo van antes de un hilo (su posición menos uno).
SELECT ((SELECT count(*) FROM conv_comments c
        WHERE c.project_id = sqlc.arg(project_id)::uuid AND c.subject_kind = sqlc.arg(subject_kind)::text AND c.subject_key = sqlc.arg(subject_key)::text
          AND c.role = 'comment' AND c.thread_id IS NULL AND c.pending_by IS NULL
          AND (c.deleted_at IS NULL OR sqlc.arg(moderator)::boolean OR c.author_id = sqlc.narg(viewer)::uuid
               OR (sqlc.narg(viewer)::uuid IS NOT NULL AND EXISTS (SELECT 1 FROM users u WHERE u.id = c.author_id AND u.kind = 'agent'))
               OR EXISTS (SELECT 1 FROM conv_comments rp WHERE rp.thread_id = c.id AND rp.deleted_at IS NULL))
          AND (c.created_at < sqlc.arg(at)::timestamptz OR (c.created_at = sqlc.arg(at)::timestamptz AND c.id < sqlc.arg(id)::uuid)))
    + (SELECT count(*) FROM conv_events e
        WHERE e.project_id = sqlc.arg(project_id)::uuid AND e.subject_kind = sqlc.arg(subject_kind)::text AND e.subject_key = sqlc.arg(subject_key)::text
          AND e.created_at < sqlc.arg(at)::timestamptz)
    + (SELECT count(*) FROM conv_refs r LEFT JOIN conv_comments rc ON rc.id = r.comment_id
        WHERE r.target_project_id = sqlc.arg(project_id)::uuid AND r.target_kind = sqlc.arg(subject_kind)::text AND r.target_key = sqlc.arg(subject_key)::text
          AND (rc.id IS NULL OR (rc.deleted_at IS NULL AND rc.pending_by IS NULL)) AND r.created_at < sqlc.arg(at)::timestamptz
          AND r.project_id = ANY(sqlc.arg(sources)::uuid[])
          AND NOT EXISTS (SELECT 1 FROM conv_moderation h WHERE h.comment_id = r.comment_id AND h.kind = 'hidden')
          AND NOT (r.source_kind = 'discussion' AND EXISTS (SELECT 1 FROM discussions d WHERE d.project_id = r.project_id AND d.number::text = r.source_key AND d.hidden))
          AND jighub_asunto_abierto(r.project_id, r.source_kind)))::bigint AS n;

-- name: PageReplyIDs :many
-- De unos hilos, qué respuestas se leen: las primeras (head), las últimas (tail) y, del hilo focus, el tramo (skip, skip+span].
-- pos es el puesto de cada una en su hilo; total, cuántas tiene; bytes, lo que pesa su texto.
SELECT x.id::uuid AS id, x.thread_id::uuid AS thread_id, x.at::timestamptz AS at, x.pos::bigint AS pos, x.total::bigint AS total,
    x.bytes::bigint AS bytes
FROM (
    SELECT c.id, c.thread_id, c.created_at AS at, octet_length(c.body) AS bytes,
        row_number() OVER (PARTITION BY c.thread_id ORDER BY c.created_at, c.id) AS pos,
        count(*) OVER (PARTITION BY c.thread_id) AS total
    FROM conv_comments c
    WHERE c.thread_id = ANY(sqlc.arg(threads)::uuid[]) AND c.pending_by IS NULL
      AND (c.deleted_at IS NULL OR sqlc.arg(moderator)::boolean OR c.author_id = sqlc.narg(viewer)::uuid
           OR (sqlc.narg(viewer)::uuid IS NOT NULL AND EXISTS (SELECT 1 FROM users u WHERE u.id = c.author_id AND u.kind = 'agent')))
) x
WHERE x.pos <= sqlc.arg(head)::bigint OR x.pos > x.total - sqlc.arg(tail)::bigint
   OR (x.thread_id = sqlc.arg(focus)::uuid AND x.pos > sqlc.arg(skip)::bigint AND x.pos <= sqlc.arg(skip)::bigint + sqlc.arg(span)::bigint)
ORDER BY x.thread_id, x.pos;

-- name: PageRepliesBefore :one
SELECT count(*)::bigint FROM conv_comments c
WHERE c.thread_id = sqlc.arg(thread)::uuid AND c.pending_by IS NULL
  AND (c.deleted_at IS NULL OR sqlc.arg(moderator)::boolean OR c.author_id = sqlc.narg(viewer)::uuid
       OR (sqlc.narg(viewer)::uuid IS NOT NULL AND EXISTS (SELECT 1 FROM users u WHERE u.id = c.author_id AND u.kind = 'agent')))
  AND (c.created_at < sqlc.arg(at)::timestamptz OR (c.created_at = sqlc.arg(at)::timestamptz AND c.id < sqlc.arg(id)::uuid));

-- name: PageComments :many
SELECT * FROM conv_comments
WHERE project_id = sqlc.arg(project_id)::uuid AND subject_kind = sqlc.arg(subject_kind)::text AND subject_key = sqlc.arg(subject_key)::text
  AND id = ANY(sqlc.arg(ids)::uuid[]) AND (pending_by IS NULL OR pending_by = sqlc.narg(viewer)::uuid)
ORDER BY created_at, id;

-- name: PageEvents :many
SELECT * FROM conv_events
WHERE project_id = sqlc.arg(project_id)::uuid AND subject_kind = sqlc.arg(subject_kind)::text AND subject_key = sqlc.arg(subject_key)::text
  AND id = ANY(sqlc.arg(ids)::bigint[])
ORDER BY id;

-- name: PageRefs :many
-- Las columnas de ListRefsTo, en su orden.
SELECT r.id, r.project_id, r.source_kind, r.source_key, r.comment_id, r.created_at, p.slug AS source_slug, p.name AS source_name,
    p.org_id AS source_org_id, o.slug AS source_org, COALESCE(c.role = 'description', false)::boolean AS in_description
FROM conv_refs r
JOIN projects p ON p.id = r.project_id
JOIN organizations o ON o.id = p.org_id
LEFT JOIN conv_comments c ON c.id = r.comment_id
WHERE r.target_project_id = sqlc.arg(project_id)::uuid AND r.target_kind = sqlc.arg(subject_kind)::text AND r.target_key = sqlc.arg(subject_key)::text
  AND r.id = ANY(sqlc.arg(ids)::bigint[])
ORDER BY r.created_at, r.id;

-- name: PageReactions :many
-- Las columnas de ListReactions, en su orden.
SELECT r.comment_id, r.emoji, r.user_id, u.handle
FROM conv_reactions r
JOIN users u ON u.id = r.user_id
WHERE r.comment_id = ANY(sqlc.arg(ids)::uuid[])
ORDER BY r.created_at;

-- name: PageModeration :many
-- El bloqueo del sujeto y lo oculto entre los comentarios que se van a enseñar.
SELECT * FROM conv_moderation
WHERE project_id = sqlc.arg(project_id)::uuid AND subject_kind = sqlc.arg(subject_kind)::text AND subject_key = sqlc.arg(subject_key)::text
  AND (kind = 'locked' OR comment_id = ANY(sqlc.arg(ids)::uuid[]));

-- name: PageCounts :one
-- Los contadores de la conversación entera: comentarios vivos, hilos por línea sin resolver y pendientes de quien mira.
SELECT
    (SELECT count(*) FROM conv_comments c
        WHERE c.project_id = sqlc.arg(project_id)::uuid AND c.subject_kind = sqlc.arg(subject_kind)::text AND c.subject_key = sqlc.arg(subject_key)::text
          AND c.role = 'comment' AND c.deleted_at IS NULL AND c.pending_by IS NULL)::bigint AS live,
    (SELECT count(*) FROM conv_comments c
        WHERE c.project_id = sqlc.arg(project_id)::uuid AND c.subject_kind = sqlc.arg(subject_kind)::text AND c.subject_key = sqlc.arg(subject_key)::text
          AND c.role = 'comment' AND c.thread_id IS NULL AND c.pending_by IS NULL AND c.resolved_at IS NULL
          AND c.anchor_path IS NOT NULL AND c.anchor_side IS NOT NULL AND c.anchor_line IS NOT NULL
          AND (c.deleted_at IS NULL OR EXISTS (SELECT 1 FROM conv_comments rp WHERE rp.thread_id = c.id AND rp.deleted_at IS NULL)))::bigint AS open_lines,
    (SELECT count(*) FROM conv_comments c
        WHERE c.project_id = sqlc.arg(project_id)::uuid AND c.subject_kind = sqlc.arg(subject_kind)::text AND c.subject_key = sqlc.arg(subject_key)::text
          AND c.thread_id IS NULL AND c.pending_by = sqlc.narg(viewer)::uuid)::bigint AS pending;

-- name: PageThreadRoots :many
-- Los hilos que siguen a after (del más antiguo al más nuevo), sin los borrados: la lista de la API.
SELECT c.id::uuid AS id, (octet_length(c.body) + COALESCE(octet_length(c.anchor_ctx::text), 0))::bigint AS bytes
FROM conv_comments c
LEFT JOIN conv_comments a ON a.id = sqlc.narg(after)::uuid
WHERE c.project_id = sqlc.arg(project_id)::uuid AND c.subject_kind = sqlc.arg(subject_kind)::text AND c.subject_key = sqlc.arg(subject_key)::text
  AND c.role = 'comment' AND c.thread_id IS NULL AND c.pending_by IS NULL AND c.deleted_at IS NULL
  AND (a.id IS NULL OR c.created_at > a.created_at OR (c.created_at = a.created_at AND c.id > a.id))
ORDER BY c.created_at, c.id
LIMIT sqlc.arg(n)::int;

-- name: PageLineRoots :many
-- Los hilos por línea anteriores a before, del más nuevo al más antiguo: la isla del diff.
SELECT c.id::uuid AS id
FROM conv_comments c
LEFT JOIN conv_comments b ON b.id = sqlc.narg(before)::uuid
WHERE c.project_id = sqlc.arg(project_id)::uuid AND c.subject_kind = sqlc.arg(subject_kind)::text AND c.subject_key = sqlc.arg(subject_key)::text
  AND c.role = 'comment' AND c.thread_id IS NULL
  AND c.anchor_path IS NOT NULL AND c.anchor_side IS NOT NULL AND c.anchor_line IS NOT NULL
  AND (c.pending_by IS NULL OR c.pending_by = sqlc.narg(viewer)::uuid)
  AND (c.deleted_at IS NULL OR sqlc.arg(moderator)::boolean OR c.author_id = sqlc.narg(viewer)::uuid
       OR (sqlc.narg(viewer)::uuid IS NOT NULL AND EXISTS (SELECT 1 FROM users u WHERE u.id = c.author_id AND u.kind = 'agent'))
       OR EXISTS (SELECT 1 FROM conv_comments rp WHERE rp.thread_id = c.id AND rp.deleted_at IS NULL))
  AND (b.id IS NULL OR c.created_at < b.created_at OR (c.created_at = b.created_at AND c.id < b.id))
ORDER BY c.created_at DESC, c.id DESC
LIMIT sqlc.arg(n)::int;

-- name: PageFlatComments :many
-- Los comentarios vivos uno a uno, hilo tras hilo, a partir del que sigue a after: la ficha de un issue en la API.
SELECT c.id::uuid AS id, h.id::uuid AS root,
    (octet_length(c.body) + COALESCE(octet_length(c.anchor_ctx::text), 0))::bigint AS bytes
FROM conv_comments c
-- CASE y no COALESCE: con la RLS, `id = COALESCE(…)` no usa el índice.
JOIN conv_comments h ON h.id = CASE WHEN c.thread_id IS NULL THEN c.id ELSE c.thread_id END
LEFT JOIN conv_comments a ON a.id = sqlc.narg(after)::uuid
LEFT JOIN conv_comments ah ON ah.id = CASE WHEN a.thread_id IS NULL THEN a.id ELSE a.thread_id END
WHERE c.project_id = sqlc.arg(project_id)::uuid AND c.subject_kind = sqlc.arg(subject_kind)::text AND c.subject_key = sqlc.arg(subject_key)::text
  AND c.role = 'comment' AND c.deleted_at IS NULL AND c.pending_by IS NULL
  AND (a.id IS NULL
       OR (h.created_at, h.id, (c.thread_id IS NOT NULL), c.created_at, c.id) > (ah.created_at, ah.id, (a.thread_id IS NOT NULL), a.created_at, a.id))
ORDER BY h.created_at, h.id, (c.thread_id IS NOT NULL), c.created_at, c.id
LIMIT sqlc.arg(n)::int;

-- name: HasCommentBy :one
-- Si esa cuenta escribió algún comentario de la conversación.
SELECT EXISTS (SELECT 1 FROM conv_comments c
    WHERE c.project_id = sqlc.arg(project_id)::uuid AND c.subject_kind = sqlc.arg(subject_kind)::text AND c.subject_key = sqlc.arg(subject_key)::text
      AND c.role <> 'description' AND c.author_id = sqlc.arg(user_id)::uuid)::boolean AS found;

-- name: AgentCommenters :many
-- Las cuentas de agente que comentaron en la conversación.
SELECT u.* FROM users u
WHERE u.kind = 'agent' AND EXISTS (SELECT 1 FROM conv_comments c
    WHERE c.author_id = u.id AND c.project_id = sqlc.arg(project_id)::uuid AND c.subject_kind = sqlc.arg(subject_kind)::text
      AND c.subject_key = sqlc.arg(subject_key)::text AND c.role <> 'description' AND c.pending_by IS NULL);

-- name: PageReactionCount :one
SELECT count(*)::bigint FROM conv_reactions WHERE comment_id = ANY(sqlc.arg(ids)::uuid[]);
