-- Borrado de verdad de texto (internal/conv/purga.go). Las cuatro «Scrub» son la única vía para las copias de un comentario.

-- name: ScrubCommentNotices :exec
UPDATE conv_notices SET excerpt = '' WHERE comment_id = sqlc.arg(comment_id)::uuid AND excerpt <> '';

-- Avisos de la bandeja que enlazan a «#c-<id>».
-- name: ScrubCommentInbox :exec
UPDATE notifications SET body = ''
WHERE project_id = sqlc.arg(project_id)::uuid AND body <> '' AND right(href, 39) = '#c-' || sqlc.arg(comment_id)::uuid::text;

-- Eventos guardados de ese comentario (su clave acaba en «:comentario:<id>»).
-- name: ScrubCommentEvents :exec
UPDATE events SET body = ''
WHERE project_id = sqlc.arg(project_id)::uuid AND body <> '' AND right(dedupe_key, 48) = ':comentario:' || sqlc.arg(comment_id)::uuid::text;

-- La respuesta del receptor puede repetir el texto: se vacía también.
-- name: ScrubCommentDeliveries :exec
UPDATE webhook_deliveries SET payload = payload #- '{data,body}', response_excerpt = ''
WHERE event_type = 'comment.created' AND payload->'data'->>'comment_id' = sqlc.arg(comment_id)::uuid::text
  AND webhook_id IN (SELECT w.id FROM webhooks w JOIN projects p ON p.org_id = w.org_id WHERE p.id = sqlc.arg(project_id)::uuid);

-- ---- versiones (D28) ----

-- name: GetRevision :one
SELECT * FROM conv_revisions WHERE id = sqlc.arg(id) AND comment_id = sqlc.arg(comment_id);

-- name: PurgeRevision :execrows
UPDATE conv_revisions SET body = '', purged_at = now(), purged_by = sqlc.arg(purged_by)::text, purged_by_id = sqlc.arg(purged_by_id)
WHERE id = sqlc.arg(id) AND comment_id = sqlc.arg(comment_id) AND purged_at IS NULL;

-- El texto de un borrado, al eliminar la copia que guardó el borrado.
-- name: EmptyDeletedBody :exec
UPDATE conv_comments SET body = '' WHERE id = $1 AND deleted_at IS NOT NULL;

-- name: SetHeldBytes :exec
UPDATE conv_comments SET held_bytes = sqlc.narg(held_bytes) WHERE id = sqlc.arg(id);

-- La llave que el disparador reports_bloquea_texto toma compartida al crear un reporte («<tipo>:<id>»), en exclusiva
-- hasta el final de la transacción que borra.
-- name: LockReportTarget :exec
SELECT pg_advisory_xact_lock(hashtextextended(sqlc.arg(target)::text, 0));

-- Un reporte abierto sobre un comentario, o sobre la discusión cuya descripción es.
-- name: HasOpenTextReport :one
SELECT EXISTS (SELECT 1 FROM reports WHERE state = 'abierto' AND target_kind = sqlc.arg(target_kind)::text AND target_id = sqlc.arg(target_id)::text);

-- Quién borró: lo escribió quien borra (true) u otra persona (false).
-- name: SetDeletedByAuthor :exec
UPDATE conv_comments SET deleted_by_author = sqlc.arg(by_author)::boolean WHERE id = sqlc.arg(id);

-- El original de un traslado queda apuntando a su copia.
-- name: SetMovedTo :exec
UPDATE conv_comments SET moved_to = sqlc.arg(moved_to)::uuid WHERE id = sqlc.arg(id);

-- La protección de lo que borró la moderación (conv.PurgeReady): las dos columnas que la sostienen.
-- name: PurgeGuardColumns :one
SELECT count(*) FROM information_schema.columns
WHERE table_schema = current_schema() AND (table_name = 'conv_comments' AND column_name IN ('deleted_by_author', 'moved_to')
    OR table_name = 'conv_revisions' AND column_name IN ('by_id', 'minor'));

-- Un texto y todos sus traslados: los originales que llevan a él y las copias a las que fue.
-- name: CommentChain :many
WITH RECURSIVE cadena (id, moved_to) AS (
    SELECT s.id, s.moved_to FROM conv_comments s WHERE s.id = sqlc.arg(id)
    UNION
    SELECT n.id, n.moved_to FROM cadena k, LATERAL (
        SELECT a.id, a.moved_to FROM conv_comments a WHERE a.moved_to = k.id
        UNION ALL
        SELECT b.id, b.moved_to FROM conv_comments b WHERE b.id = k.moved_to
    ) n
)
SELECT cc.* FROM conv_comments cc WHERE cc.id IN (SELECT k.id FROM cadena k) ORDER BY cc.id;

-- ---- lo borrado (D25) ----

-- name: PurgeComment :execrows
UPDATE conv_comments SET body = '', anchor_ctx = NULL, held_bytes = NULL, purged_at = now()
WHERE id = $1 AND deleted_at IS NOT NULL AND purged_at IS NULL;

-- name: DeleteRevisionsOfComment :exec
DELETE FROM conv_revisions WHERE comment_id = $1;

-- name: DeleteReactionsOfComment :exec
DELETE FROM conv_reactions WHERE comment_id = $1;

-- Lo borrado de un proyecto que todavía no se ha eliminado. Sin el texto: solo cuánto ocupa.
-- name: ListTrash :many
SELECT c.id, c.subject_kind, c.subject_key, c.role, c.author_name, c.deleted_by, c.deleted_at,
       (octet_length(c.body) + COALESCE(octet_length(c.anchor_ctx::text), 0)
        + COALESCE((SELECT sum(octet_length(r.body)) FROM conv_revisions r WHERE r.comment_id = c.id), 0))::bigint AS bytes,
       EXISTS (SELECT 1 FROM reports p WHERE p.state = 'abierto' AND (
           (p.target_kind = 'comment' AND p.target_id = c.id::text)
           OR (c.role = 'description' AND c.subject_kind = 'discussion' AND p.target_kind = 'discussion'
               AND p.target_id = c.project_id::text || ':' || c.subject_key))) AS reported,
       (EXISTS (SELECT 1 FROM conv_moderation m WHERE m.comment_id = c.id AND m.kind = 'hidden')
        OR c.subject_kind = 'discussion' AND EXISTS (SELECT 1 FROM discussions d
            WHERE d.project_id = c.project_id AND d.number::text = c.subject_key AND d.hidden))::boolean AS hidden,
       c.author_id, c.deleted_by_author, (c.moved_to IS NOT NULL)::boolean AS moved
FROM conv_comments c
WHERE c.project_id = $1 AND c.deleted_at IS NOT NULL AND c.purged_at IS NULL
ORDER BY c.deleted_at, c.id LIMIT sqlc.arg(max_filas);

-- Lo que el trabajo de fondo eliminaría: borrado antes de «before» y sin un reporte abierto. Recorre por (deleted_at, id).
-- name: ListExpiredTrash :many
SELECT c.id, c.project_id, p.org_id, c.deleted_at,
       (octet_length(c.body) + COALESCE(octet_length(c.anchor_ctx::text), 0)
        + COALESCE((SELECT sum(octet_length(r.body)) FROM conv_revisions r WHERE r.comment_id = c.id), 0))::bigint AS bytes,
       COALESCE(c.held_bytes, 0)::bigint AS held
FROM conv_comments c JOIN projects p ON p.id = c.project_id
WHERE c.deleted_at IS NOT NULL AND c.purged_at IS NULL AND c.deleted_at < sqlc.arg(before)::timestamptz
  -- Solo lo que borró su autor: lo demás pide dos personas. El original de un traslado se va con su copia.
  AND c.deleted_by_author AND c.moved_to IS NULL
  AND (c.deleted_at, c.id) > (sqlc.arg(after_at)::timestamptz, sqlc.arg(after_id)::uuid)
  AND NOT EXISTS (SELECT 1 FROM reports r WHERE r.state = 'abierto' AND (r.target_kind = 'comment' AND r.target_id = c.id::text
        OR c.role = 'description' AND c.subject_kind = 'discussion' AND r.target_kind = 'discussion' AND r.target_id = c.project_id::text || ':' || c.subject_key))
ORDER BY c.deleted_at, c.id LIMIT sqlc.arg(max_filas);

-- ---- títulos anteriores (D28) ----

-- name: LockRenamedEvents :many
SELECT * FROM conv_events WHERE project_id = $1 AND subject_kind = $2 AND subject_key = $3 AND kind = 'renamed' ORDER BY id FOR UPDATE;

-- name: SetEventData :exec
UPDATE conv_events SET data = $2 WHERE id = $1;

-- Entregas de webhook guardadas con un título anterior. El proyecto de una entrega es su project_id; solo en las anteriores a
-- esa columna se reconoce por el webhook o, en los de organización, por el nombre que lleva la carga: vale si ningún otro
-- proyecto de la organización lo usa (así alcanza también a las de antes de renombrarlo).
-- name: ScrubIssueTitleDeliveries :exec
UPDATE webhook_deliveries d SET payload = d.payload #- '{data,title}', response_excerpt = ''
FROM webhooks w, projects p
WHERE w.id = d.webhook_id AND p.id = sqlc.arg(project_id)::uuid
  AND d.event_type LIKE 'issue.%' AND d.payload->'data'->>'number' = sqlc.arg(number)::text AND d.payload->'data'->>'title' = sqlc.arg(title)::text
  AND (d.project_id = p.id OR (d.project_id IS NULL AND w.org_id = p.org_id AND (w.project_id = p.id OR (w.project_id IS NULL AND NOT EXISTS (
        SELECT 1 FROM projects o WHERE o.org_id = p.org_id AND o.id <> p.id AND o.slug = d.payload->'project'->>'slug')))));

-- name: ScrubSubjectTitleDeliveries :exec
UPDATE webhook_deliveries d SET payload = d.payload #- '{data,subject,title}', response_excerpt = ''
FROM webhooks w, projects p
WHERE w.id = d.webhook_id AND p.id = sqlc.arg(project_id)::uuid
  AND d.event_type = 'comment.created' AND d.payload->'data'->'subject'->>'kind' = 'issue'
  AND d.payload->'data'->'subject'->>'key' = sqlc.arg(number)::text AND d.payload->'data'->'subject'->>'title' = sqlc.arg(title)::text
  AND (d.project_id = p.id OR (d.project_id IS NULL AND w.org_id = p.org_id AND (w.project_id = p.id OR (w.project_id IS NULL AND NOT EXISTS (
        SELECT 1 FROM projects o WHERE o.org_id = p.org_id AND o.id <> p.id AND o.slug = d.payload->'project'->>'slug')))));

-- ---- eliminar texto ajeno: la segunda persona (D111, conv/segunda.go) ----

-- name: OpenPurgeRequest :one
SELECT * FROM purge_requests
WHERE project_id = sqlc.arg(project_id) AND target = sqlc.arg(target) AND done_at IS NULL AND cancelled_at IS NULL
FOR UPDATE;

-- name: CreatePurgeRequest :one
INSERT INTO purge_requests (project_id, target, comment_id, requested_by, requested_by_name)
VALUES (sqlc.arg(project_id), sqlc.arg(target), sqlc.arg(comment_id), sqlc.arg(requested_by), sqlc.arg(requested_by_name))
RETURNING *;

-- alone_since es desde cuándo está sola quien pidió (nulo: alguien más del proyecto puede confirmar).
-- name: SetPurgeRequestAlone :one
UPDATE purge_requests SET alone_since = CASE WHEN sqlc.arg(alone)::boolean THEN COALESCE(alone_since, now()) END
WHERE id = sqlc.arg(id) RETURNING *;

-- name: CompletePurgeRequest :exec
UPDATE purge_requests SET confirmed_by = sqlc.narg(confirmed_by), confirmed_by_name = sqlc.arg(confirmed_by_name)::text,
    confirmed_at = CASE WHEN sqlc.narg(confirmed_by)::uuid IS NULL THEN NULL ELSE now() END, done_at = now()
WHERE id = sqlc.arg(id);

-- Lo eliminado por otra vía (quien lo escribió, el barrido) no deja peticiones abiertas.
-- name: CloseTargetPurgeRequests :exec
UPDATE purge_requests SET done_at = now()
WHERE project_id = sqlc.arg(project_id) AND target = sqlc.arg(target) AND done_at IS NULL AND cancelled_at IS NULL;

-- Las de textos de revisión se anclan en el comentario sin ser suyas: eliminarlo no las cumple.
-- name: CloseCommentPurgeRequests :exec
UPDATE purge_requests SET done_at = now()
WHERE comment_id = sqlc.arg(comment_id) AND done_at IS NULL AND cancelled_at IS NULL
  AND target NOT LIKE 'review:%' AND target NOT LIKE 'summary:%';

-- name: CancelPurgeRequest :execrows
UPDATE purge_requests SET cancelled_at = now(), cancelled_by = sqlc.narg(cancelled_by), cancelled_by_name = sqlc.arg(cancelled_by_name)::text
WHERE id = sqlc.arg(id) AND project_id = sqlc.arg(project_id) AND done_at IS NULL AND cancelled_at IS NULL;

-- Las peticiones de un proyecto, las abiertas primero.
-- name: ListPurgeRequests :many
SELECT * FROM purge_requests WHERE project_id = $1
ORDER BY (done_at IS NULL AND cancelled_at IS NULL) DESC, requested_at DESC LIMIT sqlc.arg(max_filas);

-- name: HasOpenPurgeRequestOn :one
SELECT EXISTS (SELECT 1 FROM purge_requests WHERE comment_id = $1 AND done_at IS NULL AND cancelled_at IS NULL);

-- Los reportes ya cerrados de un texto: quién reportó y quién lo cerró.
-- name: ClosedReportsOn :many
SELECT reporter_id, resolved_by, resolved_at FROM reports
WHERE state <> 'abierto' AND target_kind = sqlc.arg(target_kind)::text AND target_id = sqlc.arg(target_id)::text;

-- Quién oculta una discusión que estaba a la vista (se llama antes de ocultarla).
-- name: SetDiscussionHiddenBy :exec
UPDATE discussions SET hidden_by = sqlc.narg(hidden_by)
WHERE project_id = sqlc.arg(project_id) AND number = sqlc.arg(number) AND NOT hidden;

-- ---- títulos anteriores de una propuesta (D106) ----

-- Avisos y eventos de la propuesta que terminan en el título. «pattern» (proposals/purga.go) solo casa con el hueco donde
-- avisos.go y stale.go escriben el título, así uno corto no muerde el «#N» ni el título vigente.
-- name: ScrubProposalTitleNotices :exec
UPDATE notifications SET title = regexp_replace(title, sqlc.arg(pattern)::text, '\1(título eliminado)')
WHERE project_id = sqlc.arg(project_id)::uuid AND kind = 'propuesta' AND subject = sqlc.arg(subject)::text AND title ~ sqlc.arg(pattern)::text;

-- name: ScrubProposalTitleEvents :exec
UPDATE events SET title = regexp_replace(title, sqlc.arg(pattern)::text, '\1(título eliminado)')
WHERE project_id = sqlc.arg(project_id)::uuid AND kind = 'propuesta' AND subject = sqlc.arg(subject)::text AND title ~ sqlc.arg(pattern)::text;

-- La marca de reputación «propuesta unida» guarda el título que tenía al unirse.
-- name: ScrubProposalTitleMarks :exec
UPDATE reputation_marks SET note = ''
WHERE project_id = sqlc.arg(project_id)::uuid AND kind = 'propuesta-unida' AND ref = sqlc.arg(ref)::text AND note = sqlc.arg(title)::text;

-- El título de un lote de reemplazo es el de sus propuestas (internal/reemplazo): se quita de la fila de esta y de las del
-- mismo lote que no llegaron a tener propuesta.
-- name: ScrubProposalTitleBatches :exec
UPDATE replace_batch_items SET title = '(título eliminado)'
WHERE title = sqlc.arg(title)::text AND (project_id = sqlc.arg(project_id)::uuid AND proposal = sqlc.arg(number)::integer
  OR proposal IS NULL AND batch_id IN (SELECT b.batch_id FROM replace_batch_items b
     WHERE b.project_id = sqlc.arg(project_id)::uuid AND b.proposal = sqlc.arg(number)::integer));

-- Como ScrubIssueTitleDeliveries y ScrubSubjectTitleDeliveries, para una propuesta. El proyecto de una entrega es su
-- project_id; solo en las anteriores a esa columna se reconoce por el webhook o por el nombre que lleva la carga.
-- name: ScrubProposalTitleDeliveries :exec
UPDATE webhook_deliveries d SET payload = d.payload #- '{data,title}', response_excerpt = ''
FROM webhooks w, projects p
WHERE w.id = d.webhook_id AND p.id = sqlc.arg(project_id)::uuid
  AND d.event_type LIKE 'proposal.%' AND d.payload->'data'->>'number' = sqlc.arg(number)::text AND d.payload->'data'->>'title' = sqlc.arg(title)::text
  AND (d.project_id = p.id OR (d.project_id IS NULL AND w.org_id = p.org_id AND (w.project_id = p.id OR (w.project_id IS NULL AND NOT EXISTS (
        SELECT 1 FROM projects o WHERE o.org_id = p.org_id AND o.id <> p.id AND o.slug = d.payload->'project'->>'slug')))));

-- name: ScrubProposalSubjectTitleDeliveries :exec
UPDATE webhook_deliveries d SET payload = d.payload #- '{data,subject,title}', response_excerpt = ''
FROM webhooks w, projects p
WHERE w.id = d.webhook_id AND p.id = sqlc.arg(project_id)::uuid
  AND d.event_type = 'comment.created' AND d.payload->'data'->'subject'->>'kind' = 'proposal'
  AND d.payload->'data'->'subject'->>'key' = sqlc.arg(number)::text AND d.payload->'data'->'subject'->>'title' = sqlc.arg(title)::text
  AND (d.project_id = p.id OR (d.project_id IS NULL AND w.org_id = p.org_id AND (w.project_id = p.id OR (w.project_id IS NULL AND NOT EXISTS (
        SELECT 1 FROM projects o WHERE o.org_id = p.org_id AND o.id <> p.id AND o.slug = d.payload->'project'->>'slug')))));

-- Los @N que entraron con este título, con su motivo entero: de él salen los recortes que jig hace al revertirlos. Antes de
-- ScrubProposalMotiveIndex, que se lo quita.
-- name: ListProposalMotives :many
SELECT tx, motive FROM trunk_index WHERE project_id = sqlc.arg(project_id)::uuid AND motive ~ sqlc.arg(pattern)::text ORDER BY tx;

-- El aviso de una reversión empieza con el motivo recortado del @N revertido (subject, «@N»): cut es ese recorte y clean, él
-- sin el título.
-- name: ScrubRevertedNotices :exec
UPDATE notifications SET body = sqlc.arg(clean)::text || substr(body, char_length(sqlc.arg(cut)::text) + 1)
WHERE project_id = sqlc.arg(project_id)::uuid AND kind = 'reversion' AND subject = sqlc.arg(subject)::text AND starts_with(body, sqlc.arg(cut)::text);

-- name: ScrubRevertedEvents :exec
UPDATE events SET body = sqlc.arg(clean)::text || substr(body, char_length(sqlc.arg(cut)::text) + 1)
WHERE project_id = sqlc.arg(project_id)::uuid AND kind = 'reversion' AND subject = sqlc.arg(subject)::text AND starts_with(body, sqlc.arg(cut)::text);

-- name: ScrubRevertedDeliveries :exec
UPDATE webhook_deliveries d SET response_excerpt = '',
    payload = jsonb_set(d.payload, '{data,summary}',
        to_jsonb(sqlc.arg(clean)::text || substr(d.payload->'data'->>'summary', char_length(sqlc.arg(cut)::text) + 1)))
FROM webhooks w, projects p
WHERE w.id = d.webhook_id AND p.id = sqlc.arg(project_id)::uuid
  AND d.event_type = 'revert' AND d.payload->'data'->>'tx' = sqlc.arg(tx)::text
  AND starts_with(d.payload->'data'->>'summary', sqlc.arg(cut)::text)
  AND (d.project_id = p.id OR (d.project_id IS NULL AND w.org_id = p.org_id AND (w.project_id = p.id OR (w.project_id IS NULL AND NOT EXISTS (
        SELECT 1 FROM projects o WHERE o.org_id = p.org_id AND o.id <> p.id AND o.slug = d.payload->'project'->>'slug')))));

-- El motivo de la reversión del verificador lleva detrás el del @N revertido.
-- name: ListRevertMotives :many
SELECT tx, motive FROM trunk_index WHERE project_id = sqlc.arg(project_id)::uuid AND kind = 'revert' AND of_tx = sqlc.arg(of_tx)::bigint;

-- name: SetTrunkMotive :exec
UPDATE trunk_index SET motive = sqlc.arg(motive)::text WHERE project_id = sqlc.arg(project_id)::uuid AND tx = sqlc.arg(tx)::bigint;

-- Copias que jighub guardó del motivo de un @N de la propuesta: land, aprobación pendiente de una zona y reversión
-- (live/watcher.go). El de jig no se puede cambiar. «pattern» solo casa con el título delante de la marca y de «(propuesta #N».
-- name: ScrubProposalMotiveIndex :exec
UPDATE trunk_index SET motive = regexp_replace(motive, sqlc.arg(pattern)::text, '\1(título eliminado)\2')
WHERE project_id = sqlc.arg(project_id)::uuid AND motive ~ sqlc.arg(pattern)::text;

-- name: ScrubProposalMotiveEvents :exec
UPDATE events SET title = regexp_replace(title, sqlc.arg(pattern)::text, '\1(título eliminado)\2'),
    body = regexp_replace(body, sqlc.arg(pattern)::text, '\1(título eliminado)\2')
WHERE project_id = sqlc.arg(project_id)::uuid AND (title ~ sqlc.arg(pattern)::text OR body ~ sqlc.arg(pattern)::text);

-- name: ScrubProposalMotiveNotices :exec
UPDATE notifications SET title = regexp_replace(title, sqlc.arg(pattern)::text, '\1(título eliminado)\2'),
    body = regexp_replace(body, sqlc.arg(pattern)::text, '\1(título eliminado)\2')
WHERE project_id = sqlc.arg(project_id)::uuid AND (title ~ sqlc.arg(pattern)::text OR body ~ sqlc.arg(pattern)::text);

-- name: ScrubProposalMotiveDeliveries :exec
UPDATE webhook_deliveries d SET response_excerpt = '',
    payload = jsonb_set(d.payload, ARRAY['data', sqlc.arg(field)::text],
        to_jsonb(regexp_replace(d.payload->'data'->>(sqlc.arg(field)::text), sqlc.arg(pattern)::text, '\1(título eliminado)\2')))
FROM webhooks w, projects p
WHERE w.id = d.webhook_id AND p.id = sqlc.arg(project_id)::uuid
  AND d.payload->'data'->>(sqlc.arg(field)::text) ~ sqlc.arg(pattern)::text
  AND (d.project_id = p.id OR (d.project_id IS NULL AND w.org_id = p.org_id AND (w.project_id = p.id OR (w.project_id IS NULL AND NOT EXISTS (
        SELECT 1 FROM projects o WHERE o.org_id = p.org_id AND o.id <> p.id AND o.slug = d.payload->'project'->>'slug')))));

--- Los resúmenes de versiones guardan el motivo entero de cada @N (releases.Summary: tasks[].items[].motive), borradores incluidos.
-- name: ScrubProposalMotiveReleases :exec
UPDATE releases r SET summary = jsonb_set(r.summary, '{tasks}', (
    SELECT COALESCE(jsonb_agg(jsonb_set(g.grp, '{items}', (
        SELECT COALESCE(jsonb_agg(CASE WHEN i.item->>'motive' ~ sqlc.arg(pattern)::text
            THEN jsonb_set(i.item, '{motive}', to_jsonb(regexp_replace(i.item->>'motive', sqlc.arg(pattern)::text, '\1(título eliminado)\2')))
            ELSE i.item END ORDER BY i.pos), '[]'::jsonb)
        FROM jsonb_array_elements(g.grp->'items') WITH ORDINALITY AS i(item, pos))) ORDER BY g.pos), '[]'::jsonb)
    FROM jsonb_array_elements(r.summary->'tasks') WITH ORDINALITY AS g(grp, pos)))
WHERE r.project_id = sqlc.arg(project_id)::uuid
  AND EXISTS (SELECT 1 FROM jsonb_path_query(r.summary, '$.tasks[*].items[*].motive') AS m(val) WHERE m.val #>> '{}' ~ sqlc.arg(pattern)::text);

-- ---- textos de revisión (conv/purga_resenas.go) ----

-- Quién tenía ese nombre en ese momento, para los textos que solo guardan el nombre de quien los escribió.
-- name: HandleHolderAt :one
SELECT user_id FROM user_handles
WHERE handle = sqlc.arg(handle) AND desde <= sqlc.arg(moment) AND (hasta IS NULL OR sqlc.arg(moment) < hasta)
ORDER BY desde DESC LIMIT 1;

-- name: LockReview :one
SELECT * FROM land_reviews WHERE id = sqlc.arg(id) AND project_id = sqlc.arg(project_id) FOR UPDATE;

-- name: PurgeReviewBody :execrows
UPDATE land_reviews SET body = '', body_purged_at = now(), body_purged_by = sqlc.arg(purged_by)::text, body_purged_by_id = sqlc.arg(purged_by_id)
WHERE id = sqlc.arg(id) AND project_id = sqlc.arg(project_id) AND body_purged_at IS NULL;

-- name: PurgeReviewResolution :execrows
UPDATE land_reviews SET resolution = '', resolution_purged_at = now(), resolution_purged_by = sqlc.arg(purged_by)::text,
    resolution_purged_by_id = sqlc.arg(purged_by_id)
WHERE id = sqlc.arg(id) AND project_id = sqlc.arg(project_id) AND resolution_purged_at IS NULL;

-- El extracto del resumen en la línea de tiempo.
-- name: ScrubReviewEvents :exec
UPDATE conv_events SET data = (data - 'body') || '{"body_purged": true}'::jsonb
WHERE project_id = sqlc.arg(project_id) AND subject_kind = 'land' AND subject_key = sqlc.arg(subject_key)
  AND kind IN ('reviewed', 'concern') AND data->>'review' = sqlc.arg(review)::text AND data->>'body' <> '';

-- name: ScrubReviewNotices :exec
UPDATE conv_notices SET excerpt = ''
WHERE project_id = sqlc.arg(project_id) AND subject_kind = 'land' AND subject_key = sqlc.arg(subject_key)
  AND kind IN ('review', 'review_ok') AND excerpt <> '';

-- El resumen de una revisión por lotes sin resultado solo vive en su entrada de la línea de tiempo.
-- name: GetSummaryEvent :one
SELECT * FROM conv_events
WHERE id = sqlc.arg(id) AND project_id = sqlc.arg(project_id) AND subject_kind = 'land' AND subject_key = sqlc.arg(subject_key)
  AND kind = 'review_submitted';

-- name: LockSummaryEvent :one
SELECT * FROM conv_events
WHERE id = sqlc.arg(id) AND project_id = sqlc.arg(project_id) AND subject_kind = 'land' AND subject_key = sqlc.arg(subject_key)
  AND kind = 'review_submitted'
FOR UPDATE;

-- ---- la copia que deja convertir una discusión en issue (conv/purga.go, purgeIssueCopy) ----

-- name: DescriptionID :one
SELECT id FROM conv_comments
WHERE project_id = sqlc.arg(project_id) AND subject_kind = sqlc.arg(subject_kind) AND subject_key = sqlc.arg(subject_key) AND role = 'description';

-- Sustituye en la copia el texto eliminado; lo anterior no se guarda como versión.
-- name: ReplaceCopiedBody :exec
UPDATE conv_comments SET body = sqlc.arg(body) WHERE id = sqlc.arg(id);

-- Una versión anterior de la copia a la que se le añadió texto: se quita la copia y lo añadido se queda.
-- name: ReplaceCopiedRevision :exec
UPDATE conv_revisions SET body = sqlc.arg(body)
WHERE id = sqlc.arg(id) AND comment_id = sqlc.arg(comment_id) AND purged_at IS NULL;
