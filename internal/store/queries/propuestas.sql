-- name: InsertProposal :one
INSERT INTO proposals (project_id, number, title, trunk, base_tx, author_kind, author_id, author_name, author_display, responsible_id,
                       source_project_id, source_from_tx, source_to_tx, draft)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)
RETURNING *;

-- name: GetProposal :one
SELECT * FROM proposals WHERE project_id = $1 AND number = $2;

-- name: GetProposalForUpdate :one
SELECT * FROM proposals WHERE project_id = $1 AND number = $2 FOR UPDATE;

-- name: ProposalExists :one
SELECT EXISTS (SELECT 1 FROM proposals WHERE project_id = $1 AND number = $2);

-- name: ProposalTitle :one
SELECT title FROM proposals WHERE project_id = $1 AND number = $2;

-- name: SearchProposals :many
-- `subject_key = (SELECT p.number::text)` y no `= p.number::text`, como en issues.sql: la conversión no es «leakproof» y con RLS
-- impediría usar la clave del índice (project_id, subject_kind, subject_key).
-- Primero se filtra, se cuenta y se ordena (`s`), y solo para la página pedida se miran la revisión y los comentarios: las cuentas
-- por estado llaman a esta consulta con max_rows = 1. Con la revisión dentro de `s`, el plan genérico (estima 1 fila por tantos
-- filtros opcionales) recorría todas las revisiones una vez por propuesta.
SELECT p.*, r.files, r.added, r.removed,
       (SELECT count(*) FROM conv_comments c WHERE c.project_id = p.project_id AND c.subject_kind = 'proposal' AND c.subject_key = (SELECT p.number::text)
          AND c.role = 'comment' AND c.deleted_at IS NULL AND c.pending_by IS NULL)::bigint AS comment_count,
       GREATEST(p.updated_at, COALESCE((SELECT max(c.created_at) FROM conv_comments c WHERE c.project_id = p.project_id AND c.subject_kind = 'proposal'
          AND c.subject_key = (SELECT p.number::text) AND c.deleted_at IS NULL AND c.pending_by IS NULL), p.updated_at))::timestamptz AS activity_at,
       s.total_count
FROM (
  SELECT p.id,
         count(*) OVER ()::bigint AS total_count,
         row_number() OVER (ORDER BY
           CASE WHEN sqlc.arg(sort)::text = 'antiguas' THEN p.created_at END ASC,
           CASE WHEN sqlc.arg(sort)::text = 'actividad' THEN GREATEST(p.updated_at, COALESCE((SELECT max(c.created_at) FROM conv_comments c WHERE c.project_id = p.project_id
                AND c.subject_kind = 'proposal' AND c.subject_key = (SELECT p.number::text) AND c.deleted_at IS NULL AND c.pending_by IS NULL), p.updated_at)) END DESC,
           CASE WHEN sqlc.arg(sort)::text = 'comentadas' THEN (SELECT count(*) FROM conv_comments c WHERE c.project_id = p.project_id AND c.subject_kind = 'proposal'
                AND c.subject_key = (SELECT p.number::text) AND c.role = 'comment' AND c.deleted_at IS NULL AND c.pending_by IS NULL) END DESC,
           p.created_at DESC) AS pos
  FROM proposals p
  WHERE p.project_id = sqlc.arg(project_id)
    AND (sqlc.arg(state)::text = '' OR p.state = sqlc.arg(state))
    AND (sqlc.arg(draft)::text = '' OR (sqlc.arg(draft) = 'borrador' AND p.state = 'open' AND p.draft)
         OR (sqlc.arg(draft) = 'lista' AND p.state = 'open' AND NOT p.draft AND p.pending_approval IS NULL))
    AND (sqlc.arg(author)::text = '' OR lower(p.author_name) = lower(sqlc.arg(author)))
    AND (sqlc.arg(author_kind)::text = '' OR p.author_kind = sqlc.arg(author_kind))
    AND (sqlc.arg(review)::text = '' OR (sqlc.arg(review) = 'comentada' AND EXISTS (
            SELECT 1 FROM conv_comments c WHERE c.project_id = p.project_id AND c.subject_kind = 'proposal' AND c.subject_key = (SELECT p.number::text)
              AND c.role = 'comment' AND c.deleted_at IS NULL AND c.pending_by IS NULL))
         OR (sqlc.arg(review) = 'sin-revisar' AND NOT EXISTS (
            SELECT 1 FROM conv_comments c WHERE c.project_id = p.project_id AND c.subject_kind = 'proposal' AND c.subject_key = (SELECT p.number::text)
              AND c.role = 'comment' AND c.deleted_at IS NULL AND c.pending_by IS NULL AND lower(c.author_name) <> lower(p.author_name))))
    AND (sqlc.arg(stale)::boolean = false OR (p.state = 'open' AND EXISTS (
            SELECT 1 FROM proposal_checks k WHERE k.proposal_id = p.id AND k.rev = p.rev AND k.name = 'aplica' AND k.state = 'fail')))
    -- `is:esperando`: con la unión pedida, como las marca la lista (ListProposalAutoMergesAmong).
    AND (sqlc.arg(waiting)::boolean = false OR (p.state = 'open' AND EXISTS (
            SELECT 1 FROM proposal_auto_merges am WHERE am.project_id = p.project_id AND am.proposal_id = p.id)))
    AND (sqlc.arg(no_label)::boolean = false OR NOT EXISTS (SELECT 1 FROM label_applications la WHERE la.project_id = p.project_id AND la.subject_kind = 'proposal' AND la.subject_key = (SELECT p.number::text)))
    AND (cardinality(sqlc.arg(label_ids)::uuid[]) = 0 OR NOT EXISTS (
          SELECT 1 FROM unnest(sqlc.arg(label_ids)::uuid[]) AS want(id)
          WHERE NOT EXISTS (SELECT 1 FROM label_applications la WHERE la.project_id = p.project_id AND la.subject_kind = 'proposal' AND la.subject_key = (SELECT p.number::text) AND la.label_id = want.id)))
    AND (cardinality(sqlc.arg(not_label_ids)::uuid[]) = 0 OR NOT EXISTS (
          SELECT 1 FROM label_applications la WHERE la.project_id = p.project_id AND la.subject_kind = 'proposal' AND la.subject_key = (SELECT p.number::text)
            AND la.label_id = ANY(sqlc.arg(not_label_ids)::uuid[])))
    -- `revisor:`: se le pidió y no ha comentado desde entonces (como en ListProposalReviewsAskedOf).
    AND (sqlc.arg(reviewer)::text = '' OR EXISTS (
          SELECT 1 FROM proposal_review_requests a JOIN users u ON u.id = a.user_id
          WHERE a.project_id = p.project_id AND a.number = p.number AND lower(u.handle) = lower(sqlc.arg(reviewer))
            AND NOT EXISTS (SELECT 1 FROM conv_comments c WHERE c.project_id = a.project_id AND c.subject_kind = 'proposal' AND c.subject_key = (SELECT a.number::text)
                  AND c.author_id = a.user_id AND c.role = 'comment' AND c.pending_by IS NULL AND c.deleted_at IS NULL AND c.pending_by IS NULL AND c.created_at > a.created_at)))
    AND (sqlc.arg(commenter)::text = '' OR EXISTS (
          SELECT 1 FROM conv_comments c WHERE c.project_id = p.project_id AND c.subject_kind = 'proposal' AND c.subject_key = (SELECT p.number::text)
            AND c.role = 'comment' AND lower(c.author_name) = lower(sqlc.arg(commenter)) AND c.deleted_at IS NULL AND c.pending_by IS NULL AND NOT EXISTS (SELECT 1 FROM conv_moderation h WHERE h.comment_id = c.id AND h.kind = 'hidden')))
    -- `participa:`: la subió (o su agente), se le pidió revisar, comentó o la mencionaron.
    AND (sqlc.arg(involves)::text = '' OR lower(p.author_name) = lower(sqlc.arg(involves)) OR p.responsible_id = sqlc.arg(involves_user)::uuid
         OR EXISTS (SELECT 1 FROM proposal_review_requests a WHERE a.project_id = p.project_id AND a.number = p.number AND a.user_id = sqlc.arg(involves_user)::uuid)
         OR EXISTS (SELECT 1 FROM conv_comments c WHERE c.project_id = p.project_id AND c.subject_kind = 'proposal' AND c.subject_key = (SELECT p.number::text)
                    AND c.role = 'comment' AND lower(c.author_name) = lower(sqlc.arg(involves)) AND c.deleted_at IS NULL AND c.pending_by IS NULL AND NOT EXISTS (SELECT 1 FROM conv_moderation h WHERE h.comment_id = c.id AND h.kind = 'hidden'))
         OR EXISTS (SELECT 1 FROM conv_notices n WHERE n.project_id = p.project_id AND n.subject_kind = 'proposal' AND n.subject_key = (SELECT p.number::text)
                    AND n.kind = 'mention' AND (n.recipient_user_id = sqlc.arg(involves_user)::uuid OR lower(n.recipient_agent) = lower(sqlc.arg(involves)))))
    AND (sqlc.arg(text)::text = '' OR strpos(lower(p.title), lower(sqlc.arg(text))) > 0
         OR EXISTS (SELECT 1 FROM conv_comments c WHERE c.project_id = p.project_id AND c.subject_kind = 'proposal' AND c.subject_key = (SELECT p.number::text)
                    AND c.role = 'description' AND c.deleted_at IS NULL AND c.pending_by IS NULL AND strpos(lower(c.body), lower(sqlc.arg(text))) > 0
                    AND NOT EXISTS (SELECT 1 FROM conv_moderation h WHERE h.comment_id = c.id AND h.kind = 'hidden'))
         OR p.number::text = ltrim(sqlc.arg(text), '#'))
  ORDER BY pos
  LIMIT sqlc.arg(max_rows) OFFSET sqlc.arg(skip_rows)
) s
JOIN proposals p ON p.id = s.id
JOIN proposal_revisions r ON r.proposal_id = p.id AND r.rev = p.rev
ORDER BY s.pos;

-- name: CountProposals :many
SELECT state, count(*)::bigint AS n FROM proposals WHERE project_id = $1 GROUP BY state;

-- name: CountOpenProposalsBy :one
SELECT count(*)::bigint FROM proposals WHERE project_id = $1 AND state = 'open' AND (author_id = $2 OR (responsible_id IS NOT NULL AND responsible_id = $3));

-- name: ListProposalsMergedInto :many
SELECT number, title, merged_tx, author_name FROM proposals WHERE project_id = $1 AND merged_tx = ANY($2::bigint[]);

-- name: SetProposalTitle :exec
UPDATE proposals SET title = $3, updated_at = now() WHERE project_id = $1 AND number = $2;

-- name: BumpProposalRev :one
UPDATE proposals SET rev = rev + 1, base_tx = $3, checks_approved_by = NULL, updated_at = now() WHERE project_id = $1 AND number = $2 RETURNING *;

-- name: MergeProposal :one
UPDATE proposals SET state = 'merged', merged_tx = $3, merged_by_id = $4, merged_by_name = $5, merged_at = now(), authorship = $6, updated_at = now(),
       draft = false, pending_approval = NULL, pending_by_id = NULL, pending_by_name = NULL, pending_at = NULL
WHERE project_id = $1 AND number = $2 AND state = 'open' RETURNING *;

-- name: CloseProposal :one
UPDATE proposals SET state = 'closed', closed_by = $3, close_reason = $4, closed_at = now(), updated_at = now()
WHERE project_id = $1 AND number = $2 AND state = 'open' AND pending_approval IS NULL RETURNING *;

-- name: ReopenProposal :one
UPDATE proposals SET state = 'open', closed_by = NULL, close_reason = NULL, closed_at = NULL, stale_noticed_at = NULL, updated_at = now()
WHERE project_id = $1 AND number = $2 AND state = 'closed' RETURNING *;

-- name: SetProposalDraft :one
UPDATE proposals SET draft = $3, updated_at = now() WHERE project_id = $1 AND number = $2 AND state = 'open' AND draft <> $3 AND pending_approval IS NULL RETURNING *;

-- name: SetProposalPending :one
UPDATE proposals SET pending_approval = $3, pending_by_id = $4, pending_by_name = $5, pending_at = now(), updated_at = now()
WHERE project_id = $1 AND number = $2 AND state = 'open' AND pending_approval IS NULL RETURNING *;

-- name: ClearProposalPending :one
UPDATE proposals SET pending_approval = NULL, pending_by_id = NULL, pending_by_name = NULL, pending_at = NULL, updated_at = now()
WHERE project_id = $1 AND number = $2 AND pending_approval = $3 RETURNING *;

-- name: ListPendingProposals :many
SELECT * FROM proposals WHERE project_id = $1 AND pending_approval IS NOT NULL ORDER BY number;

-- name: ListOpenProposalsForChecks :many
SELECT * FROM proposals WHERE project_id = $1 AND state = 'open' ORDER BY updated_at DESC LIMIT $2;

-- name: ApproveProposalChecks :execrows
UPDATE proposals SET checks_approved_by = $3, updated_at = now() WHERE project_id = $1 AND number = $2 AND rev = sqlc.arg(rev);

-- name: InsertProposalRevision :one
INSERT INTO proposal_revisions (proposal_id, rev, base_tx, note, by_name, files, added, removed, charged_user, charged_org, outside,
                                source_project_id, source_outside)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13) RETURNING *;

-- El origen que se muestra es el de la última versión que lo trajo de otro proyecto.
-- name: SetProposalSource :exec
UPDATE proposals SET source_project_id = sqlc.arg(source_project_id), source_from_tx = sqlc.arg(source_from_tx),
    source_to_tx = sqlc.arg(source_to_tx) WHERE id = sqlc.arg(id);

-- Si alguna versión trajo contenido de otra organización (o de un proyecto que hoy es de otra): cuenta para siempre.
-- name: ProposalFromOutside :one
SELECT EXISTS (
  SELECT 1 FROM proposal_revisions r
  WHERE r.proposal_id = sqlc.arg(proposal_id)
    AND (r.source_outside OR (r.source_project_id IS NOT NULL
         AND NOT EXISTS (SELECT 1 FROM projects s WHERE s.id = r.source_project_id AND s.org_id = sqlc.arg(org_id)))));

-- name: MyReviewedProposals :many
-- De cada propuesta pedida: la versión actual, la última en la que esa cuenta comentó una línea (0: en ninguna) y si la actual la
-- subió ella. Una consulta para toda una página de la lista; `subject_key = ANY` deja usar el índice (ver SearchProposals).
SELECT p.number, p.rev, COALESCE(max(c.anchor_tx), 0)::bigint AS reviewed, (r.by_name = sqlc.arg(handle)::text)::boolean AS own
FROM proposals p
JOIN proposal_revisions r ON r.proposal_id = p.id AND r.rev = p.rev
LEFT JOIN conv_comments c ON c.project_id = p.project_id AND c.subject_kind = 'proposal' AND c.subject_key = ANY(sqlc.arg(keys)::text[])
  AND c.subject_key = p.number::text AND c.author_id = sqlc.arg(user_id)::uuid AND c.anchor_tx IS NOT NULL AND c.pending_by IS NULL
WHERE p.project_id = sqlc.arg(project_id)::uuid AND p.number = ANY(sqlc.arg(numbers)::integer[])
GROUP BY p.number, p.rev, r.by_name;

-- name: ListProposalRevisions :many
SELECT * FROM proposal_revisions WHERE proposal_id = $1 ORDER BY rev;

-- name: GetProposalRevision :one
SELECT * FROM proposal_revisions WHERE proposal_id = $1 AND rev = $2;

-- name: InsertProposalChange :exec
INSERT INTO proposal_changes (revision_id, position, path, old_path, op, executable, base_hash, new_hash, new_content, is_binary, diff, added, removed, reused)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14);

-- name: ListProposalChanges :many
SELECT id, revision_id, position, path, old_path, op, executable, base_hash, new_hash, is_binary, diff, added, removed, COALESCE(length(new_content), 0)::bigint AS size, purged_bytes
FROM proposal_changes WHERE revision_id = $1 ORDER BY position;

-- name: ListProposalChangesFull :many
SELECT * FROM proposal_changes WHERE revision_id = $1 ORDER BY position;

-- name: ListProposalFiles :many
-- Los archivos de una versión sin contenidos ni diffs: para listarlos y compararlos por huella sin cargar nada pesado.
SELECT path, old_path, op, executable, base_hash, new_hash, is_binary, added, removed, (octet_length(diff) > 0)::bool AS has_diff,
       (purged_bytes IS NOT NULL)::bool AS purged
FROM proposal_changes WHERE revision_id = $1 ORDER BY position;

-- name: GetProposalFile :one
SELECT path, old_path, op, executable, base_hash, new_hash, is_binary, diff, added, removed, purged_bytes FROM proposal_changes WHERE revision_id = $1 AND path = $2 ORDER BY position LIMIT 1;

-- name: ProposalStoredBytes :one
-- Lo que pesa una versión guardada (archivos y diffs), sin leerla: con eso se aparta la memoria antes de cargarla.
-- Lo borrado cuenta como si estuviera: rearmarlo desde el tronco carga lo mismo.
SELECT COALESCE(sum(COALESCE(octet_length(c.new_content), 0) + octet_length(c.diff) + COALESCE(c.purged_bytes, 0)), 0)::bigint AS bytes
FROM proposal_revisions r JOIN proposal_changes c ON c.revision_id = r.id
WHERE r.proposal_id = $1 AND r.rev = $2;

-- name: UpsertProposalCheck :exec
INSERT INTO proposal_checks (proposal_id, rev, name, state, detail) VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (proposal_id, rev, name) DO UPDATE SET state = $4, detail = $5, created_at = now();

-- name: ListProposalChecks :many
SELECT * FROM proposal_checks WHERE proposal_id = $1 AND rev = $2 ORDER BY name;

-- name: GetProposalSettings :one
SELECT * FROM proposal_settings WHERE project_id = $1;

-- name: UpsertProposalSettings :exec
INSERT INTO proposal_settings (project_id, stale_enabled, stale_days, stale_close_days) VALUES ($1, $2, $3, $4)
ON CONFLICT (project_id) DO UPDATE SET stale_enabled = $2, stale_days = $3, stale_close_days = $4, updated_at = now();

-- name: SetProposalRequireResolved :exec
INSERT INTO proposal_settings (project_id, require_resolved) VALUES (sqlc.arg(project_id), sqlc.arg(require_resolved))
ON CONFLICT (project_id) DO UPDATE SET require_resolved = EXCLUDED.require_resolved, updated_at = now();

-- name: ListOpenProposalActivity :many
-- Las propuestas abiertas con su última actividad: la última versión o edición, o el último comentario (no los eventos de la línea de tiempo).
SELECT p.*, GREATEST(p.updated_at, COALESCE((SELECT max(c.created_at) FROM conv_comments c
        WHERE c.project_id = p.project_id AND c.subject_kind = 'proposal' AND c.subject_key = (SELECT p.number::text) AND c.role = 'comment' AND c.pending_by IS NULL), p.updated_at))::timestamptz AS last_activity
FROM proposals p WHERE p.project_id = $1 AND p.state = 'open' ORDER BY p.number;

-- name: SetProposalStaleNoticed :exec
UPDATE proposals SET stale_noticed_at = $3 WHERE project_id = $1 AND number = $2 AND state = 'open';

-- name: ListInstanceAdminHandles :many
-- A quién pedir lo que solo arregla quien administra la instalación.
SELECT handle FROM users WHERE is_instance_admin AND disabled_at IS NULL ORDER BY handle LIMIT 5;

-- name: LimitProposalRun :exec
UPDATE proposals SET run_limited = true WHERE id = $1;

-- name: ProposalRunLimited :one
SELECT run_limited FROM proposals WHERE id = $1;

-- El token con el que la autora creó la propuesta o subió su última versión (nulo: no fue con un token).
-- name: SetProposalOrigin :exec
UPDATE proposals SET origin_token_id = sqlc.narg(token_id) WHERE id = sqlc.arg(id) AND author_id = sqlc.arg(author_id)::uuid;

-- name: GetProposalOrigin :one
SELECT author_id, origin_token_id FROM proposals WHERE id = $1;

-- name: ClearProposalOrigin :exec
UPDATE proposals SET origin_token_id = NULL WHERE id = sqlc.arg(id) AND author_id IS DISTINCT FROM sqlc.arg(uploader_id)::uuid;

-- Entre proyectos (/propuestas). Quien llama pasa solo los proyectos que la persona puede leer. «Mía» es la que subió o la que
-- subió un agente suyo (responsible_id); «por revisar», la abierta y lista que no es suya.
-- name: ListProposalsAcross :many
SELECT sqlc.embed(p), r.files, r.added, r.removed, s.total_count
FROM (
  SELECT q.id, count(*) OVER ()::bigint AS total_count
  FROM proposals q
  WHERE q.project_id = ANY(sqlc.arg(project_ids)::uuid[])
    AND q.state = sqlc.arg(state)::text
    AND (NOT sqlc.arg(only_mine)::boolean OR q.author_id = sqlc.arg(me)::uuid OR q.responsible_id = sqlc.arg(me)::uuid)
    AND (NOT sqlc.arg(to_review)::boolean OR (q.state = 'open' AND NOT q.draft AND q.author_id IS DISTINCT FROM sqlc.arg(me)::uuid
         AND q.responsible_id IS DISTINCT FROM sqlc.arg(me)::uuid))
    AND NOT coalesce(q.id = ANY(sqlc.arg(except_ids)::uuid[]), false)
    AND (NOT sqlc.arg(asked)::boolean OR EXISTS (SELECT 1 FROM proposal_review_requests a
          WHERE a.project_id = q.project_id AND a.number = q.number AND a.user_id = sqlc.arg(me)::uuid AND q.state = 'open'
          AND NOT EXISTS (SELECT 1 FROM conv_comments c WHERE c.project_id = a.project_id AND c.subject_kind = 'proposal' AND c.subject_key = a.number::text
                AND c.author_id = a.user_id AND c.role = 'comment' AND c.pending_by IS NULL AND c.deleted_at IS NULL AND c.created_at > a.created_at)))
  ORDER BY q.updated_at DESC, q.id
  LIMIT sqlc.arg(max_rows) OFFSET sqlc.arg(skip_rows)
) s
JOIN proposals p ON p.id = s.id
JOIN proposal_revisions r ON r.proposal_id = p.id AND r.rev = p.rev
ORDER BY p.updated_at DESC, p.id;

-- Solo de estos proyectos hace falta preguntar si la persona puede unir.
-- name: ListProjectsAwaitingReview :many
SELECT DISTINCT project_id FROM proposals
WHERE project_id = ANY(sqlc.arg(project_ids)::uuid[]) AND state = 'open' AND NOT draft
  AND author_id IS DISTINCT FROM sqlc.arg(me)::uuid AND responsible_id IS DISTINCT FROM sqlc.arg(me)::uuid;

-- Pedir revisión. `answered`: la persona comentó (ya publicado) después de la última vez que se le pidió.
-- name: ListProposalReviewRequests :many
SELECT r.user_id, u.handle, u.kind, r.created_at,
       EXISTS (SELECT 1 FROM conv_comments c WHERE c.project_id = r.project_id AND c.subject_kind = 'proposal' AND c.subject_key = (SELECT r.number::text)
          AND c.author_id = r.user_id AND c.role = 'comment' AND c.pending_by IS NULL AND c.deleted_at IS NULL AND c.created_at > r.created_at)::boolean AS answered, r.requested_by
FROM proposal_review_requests r JOIN users u ON u.id = r.user_id
WHERE r.project_id = sqlc.arg(project_id) AND r.number = sqlc.arg(number)
ORDER BY r.created_at, u.handle;

-- name: UpsertProposalReviewRequest :exec
INSERT INTO proposal_review_requests (project_id, number, user_id, requested_by)
VALUES (sqlc.arg(project_id), sqlc.arg(number), sqlc.arg(user_id), sqlc.arg(requested_by)::uuid)
ON CONFLICT (project_id, number, user_id) DO UPDATE SET requested_by = excluded.requested_by, created_at = now();

-- name: DeleteProposalReviewRequest :execrows
DELETE FROM proposal_review_requests WHERE project_id = sqlc.arg(project_id) AND number = sqlc.arg(number) AND user_id = sqlc.arg(user_id);

-- Las que esperan por esta persona en esos proyectos.
-- name: ListProposalReviewsAskedOf :many
SELECT r.project_id, r.number FROM proposal_review_requests r
JOIN proposals p ON p.project_id = r.project_id AND p.number = r.number AND p.state = 'open'
WHERE r.user_id = sqlc.arg(user_id) AND r.project_id = ANY(sqlc.arg(project_ids)::uuid[])
  AND NOT EXISTS (SELECT 1 FROM conv_comments c WHERE c.project_id = r.project_id AND c.subject_kind = 'proposal' AND c.subject_key = (SELECT r.number::text)
          AND c.author_id = r.user_id AND c.role = 'comment' AND c.pending_by IS NULL AND c.deleted_at IS NULL AND c.created_at > r.created_at);
