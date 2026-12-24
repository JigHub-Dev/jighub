-- name: InsertReview :one
INSERT INTO land_reviews (project_id, tx, state, reviewer_kind, reviewer_id, reviewer_name, body, by_party)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8) RETURNING *;

-- name: GetReview :one
SELECT * FROM land_reviews WHERE id = $1;

-- name: ListReviews :many
SELECT * FROM land_reviews WHERE project_id = $1 AND tx = $2 ORDER BY created_at, id;

-- name: ResolveReview :one
UPDATE land_reviews SET resolved_at = now(), resolved_by = $2, resolution = $3 WHERE id = $1 AND state = 'concern' AND resolved_at IS NULL RETURNING *;

-- name: WithdrawOkReviews :many
-- Retira los vistos buenos vigentes de una cuenta en ese @N; la fila queda. only_agent: lo que actúa como agente no retira
-- los que se dieron como persona. Un reparo no se retira: se resuelve (ResolveReview).
UPDATE land_reviews SET withdrawn_at = now()
WHERE project_id = sqlc.arg(project_id)::uuid AND tx = sqlc.arg(tx)::bigint AND reviewer_id = sqlc.arg(reviewer_id)::uuid
  AND state = 'ok' AND withdrawn_at IS NULL AND (NOT sqlc.arg(only_agent)::boolean OR reviewer_kind = 'agent')
RETURNING *;

-- name: ReopenReviewRequests :exec
-- Las solicitudes que se dieron por hechas con un visto bueno ya retirado vuelven a esperar, salvo que ya haya otra pendiente
-- o que a quien se pidió le quede otra revisión vigente en ese cambio.
UPDATE review_requests q SET state = 'pending', closed_at = NULL, closed_by = NULL, review_id = NULL
WHERE q.project_id = sqlc.arg(project_id)::uuid AND q.state = 'done' AND q.review_id = ANY(sqlc.arg(review_ids)::uuid[])
  AND NOT EXISTS (SELECT 1 FROM review_requests o WHERE o.project_id = q.project_id AND o.tx = q.tx
      AND lower(o.requested_name) = lower(q.requested_name) AND o.state = 'pending')
  AND NOT EXISTS (SELECT 1 FROM land_reviews r WHERE r.project_id = q.project_id AND r.tx = q.tx
      AND lower(r.reviewer_name) = lower(q.requested_name) AND r.withdrawn_at IS NULL);

-- name: ReviewSummary :many
SELECT tx,
       count(*) FILTER (WHERE state = 'ok' AND reviewer_kind <> 'agent' AND withdrawn_at IS NULL)::bigint AS ok,
       count(*) FILTER (WHERE state = 'concern' AND resolved_at IS NULL)::bigint AS open_concerns,
       count(*) FILTER (WHERE state = 'concern' AND resolved_at IS NOT NULL AND NOT by_party AND reviewer_kind <> 'agent')::bigint AS resolved_concerns,
       count(*) FILTER (WHERE state = 'ok' AND reviewer_kind = 'agent' AND withdrawn_at IS NULL)::bigint AS agent_ok
FROM land_reviews WHERE project_id = $1 AND tx = ANY($2::bigint[]) GROUP BY tx;

-- name: ListOpenConcerns :many
SELECT * FROM land_reviews WHERE project_id = $1 AND state = 'concern' AND resolved_at IS NULL ORDER BY created_at DESC LIMIT $2;

-- name: MarkReviewSynced :exec
UPDATE land_reviews SET jig_note_id = $2, jig_synced_at = now() WHERE id = $1;

-- name: ForgetReviewNotes :exec
-- Al volver a enlazar con jig, los ids de nota pueden ser ya de otra nota: cerrar un reparo de antes no toca jig.
UPDATE land_reviews SET jig_note_id = NULL, jig_synced_at = NULL WHERE project_id = $1 AND jig_note_id IS NOT NULL;

-- ---- solicitudes de revisión ----

-- name: InsertReviewRequest :one
INSERT INTO review_requests (project_id, tx, requested_name, requested_kind, requested_user_id, requested_by_kind, requested_by_id, requested_by_name, note)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
ON CONFLICT (project_id, tx, lower(requested_name)) WHERE state = 'pending' DO NOTHING
RETURNING *;

-- name: PendingReviewRequest :one
SELECT * FROM review_requests WHERE project_id = $1 AND tx = $2 AND lower(requested_name) = lower($3) AND state = 'pending';

-- name: GetReviewRequest :one
SELECT * FROM review_requests WHERE id = $1;

-- name: ListReviewRequests :many
SELECT * FROM review_requests WHERE project_id = $1 AND tx = $2 ORDER BY created_at, id;

-- name: WithdrawReviewRequest :one
UPDATE review_requests SET state = 'withdrawn', closed_at = now(), closed_by = $2 WHERE id = $1 AND state = 'pending' RETURNING *;

-- name: CompleteReviewRequests :many
UPDATE review_requests SET state = 'done', closed_at = now(), closed_by = $4, review_id = $5
WHERE project_id = $1 AND tx = $2 AND lower(requested_name) = lower($3) AND state = 'pending' RETURNING *;

-- name: InsertReviewRequestNotice :exec
INSERT INTO conv_notices (recipient_user_id, recipient_agent, project_id, kind, subject_kind, subject_key, from_name, excerpt, request_id, mail_pending, stranger, mail_capped)
VALUES (sqlc.narg(recipient_user_id)::uuid, sqlc.narg(recipient_agent)::text, sqlc.arg(project_id)::uuid, 'review_request', 'land',
    sqlc.arg(subject_key)::text, sqlc.arg(from_name)::text, sqlc.arg(excerpt)::text, sqlc.narg(request_id)::uuid,
    NOT sqlc.arg(quiet)::boolean, sqlc.arg(stranger)::boolean, sqlc.arg(quiet)::boolean);

-- name: MarkReviewRequestNoticesRead :exec
UPDATE conv_notices SET read_at = now() WHERE request_id = $1 AND read_at IS NULL;

-- name: ReviewCandidates :many
SELECT u.id, u.handle, u.display_name, u.kind, u.responsible_user_id, COALESCE(r.handle, '')::text AS responsible_handle
FROM users u LEFT JOIN users r ON r.id = u.responsible_user_id
WHERE u.disabled_at IS NULL
  -- Se parte de los identificadores de la organización y del proyecto (índices) y no de todas las cuentas del sitio.
  AND u.id IN (
    SELECT m.user_id FROM projects p JOIN org_members m ON m.org_id = p.org_id WHERE p.id = sqlc.arg(project_id)::uuid
    UNION ALL SELECT a.id FROM projects p JOIN users a ON a.responsible_org_id = p.org_id AND a.kind = 'agent' WHERE p.id = sqlc.arg(project_id)::uuid
    UNION ALL SELECT a.id FROM projects p JOIN org_members m ON m.org_id = p.org_id JOIN users a ON a.responsible_user_id = m.user_id AND a.kind = 'agent' WHERE p.id = sqlc.arg(project_id)::uuid
    -- Quien tiene acceso directo al proyecto sin ser de la organización.
    UNION ALL SELECT g.user_id FROM project_roles_live g WHERE g.project_id = sqlc.arg(project_id)::uuid AND g.user_id IS NOT NULL)
ORDER BY u.kind, u.handle;

-- name: UpsertFileView :exec
INSERT INTO file_views (user_id, project_id, tx, path, diff_hash) VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (user_id, project_id, tx, path) DO UPDATE SET diff_hash = EXCLUDED.diff_hash, seen_at = now();

-- name: DeleteFileView :exec
DELETE FROM file_views WHERE user_id = $1 AND project_id = $2 AND tx = $3 AND path = $4;

-- name: ListFileViews :many
SELECT path, diff_hash FROM file_views WHERE user_id = $1 AND project_id = $2 AND tx = $3 ORDER BY path;

-- name: CountFileViews :one
SELECT count(*)::bigint FROM file_views WHERE user_id = $1 AND project_id = $2 AND tx = $3;

-- name: PageReviewIDs :many
-- Qué revisiones de un cambio enseña la pestaña, sin leer sus textos: las primeras (head), las últimas (tail), el tramo
-- (skip, skip+span], la de focus y los reparos abiertos más nuevos (opens).
SELECT x.id::uuid AS id, x.pos::bigint AS pos
FROM (
    SELECT r.id, (r.state = 'concern' AND r.resolved_at IS NULL) AS open,
        row_number() OVER (ORDER BY r.created_at, r.id) AS pos,
        count(*) OVER () AS total,
        count(*) FILTER (WHERE r.state = 'concern' AND r.resolved_at IS NULL) OVER (ORDER BY r.created_at DESC, r.id DESC) AS open_rank
    FROM land_reviews r
    WHERE r.project_id = sqlc.arg(project_id)::uuid AND r.tx = sqlc.arg(tx)::bigint
) x
WHERE x.pos <= sqlc.arg(head)::bigint OR x.pos > x.total - sqlc.arg(tail)::bigint
   OR (x.pos > sqlc.arg(skip)::bigint AND x.pos <= sqlc.arg(skip)::bigint + sqlc.arg(span)::bigint)
   OR x.id = sqlc.arg(focus)::uuid OR (x.open AND x.open_rank <= sqlc.arg(opens)::bigint)
ORDER BY x.pos;

-- name: ReviewsAfter :many
-- Las revisiones que siguen a after (de la más vieja a la más nueva), sin leer sus textos: la lista de la API.
SELECT r.id::uuid AS id, (octet_length(r.body) + octet_length(r.resolution))::bigint AS bytes
FROM land_reviews r
LEFT JOIN land_reviews a ON a.id = sqlc.narg(after)::uuid
WHERE r.project_id = sqlc.arg(project_id)::uuid AND r.tx = sqlc.arg(tx)::bigint
  AND (a.id IS NULL OR r.created_at > a.created_at OR (r.created_at = a.created_at AND r.id > a.id))
ORDER BY r.created_at, r.id
LIMIT sqlc.arg(n)::int;

-- name: ListReviewsByID :many
SELECT * FROM land_reviews
WHERE project_id = sqlc.arg(project_id)::uuid AND tx = sqlc.arg(tx)::bigint AND id = ANY(sqlc.arg(ids)::uuid[])
ORDER BY created_at, id;

-- name: ReviewerNames :many
SELECT DISTINCT lower(reviewer_name)::text AS name FROM land_reviews
WHERE project_id = sqlc.arg(project_id)::uuid AND tx = sqlc.arg(tx)::bigint AND withdrawn_at IS NULL;

-- name: ReviewCopies :many
-- Las revisiones que ya tienen copia en esas notas de jig, o que ids nombra, sin sus textos.
SELECT id, reviewer_name, state, resolved_at, jig_note_id FROM land_reviews
WHERE project_id = sqlc.arg(project_id)::uuid AND tx = sqlc.arg(tx)::bigint
  AND (jig_note_id = ANY(sqlc.arg(notes)::text[]) OR id = ANY(sqlc.arg(ids)::uuid[]));

-- name: TrunkTxsByReview :many
-- Los @N hasta upto en ese estado de revisión (review.Summary.State), los más nuevos primero.
SELECT t.tx FROM trunk_index t
LEFT JOIN LATERAL (
    SELECT count(*) FILTER (WHERE r.state = 'ok' AND r.reviewer_kind <> 'agent' AND r.withdrawn_at IS NULL) AS ok,
           count(*) FILTER (WHERE r.state = 'concern' AND r.resolved_at IS NULL) AS open,
           count(*) FILTER (WHERE r.state = 'concern' AND r.resolved_at IS NOT NULL AND NOT r.by_party AND r.reviewer_kind <> 'agent') AS resolved
    FROM land_reviews r WHERE r.project_id = t.project_id AND r.tx = t.tx
) s ON true
WHERE t.project_id = sqlc.arg(project_id)::uuid AND t.tx <= sqlc.arg(upto)::bigint
  AND sqlc.arg(want)::text = CASE
        WHEN s.open > 0 THEN 'con-reparos'
        WHEN s.ok > 0 THEN 'revisado'
        WHEN s.resolved > 0 THEN 'reparos-resueltos'
        ELSE 'sin-revisar'
      END
ORDER BY t.tx DESC
LIMIT sqlc.arg(n)::int;

-- name: ReviewLoad :many
-- Cuánto tiene cada cuenta por revisar (solicitudes de @N pendientes y propuestas abiertas sin comentar) y cuándo se le
-- pidió por última vez (review.ByLoad). away es su disponibilidad vigente del perfil: 2 fuera, 1 ocupada, 0 lo demás.
SELECT u.id::uuid AS user_id,
    COALESCE((SELECT CASE s.availability WHEN 'fuera' THEN 2 WHEN 'ocupada' THEN 1 ELSE 0 END FROM profile_status s
      WHERE s.user_id = u.id AND (s.expires_at IS NULL OR s.expires_at > now())), 0)::int AS away,
    ((SELECT count(*) FROM review_requests q WHERE q.requested_user_id = u.id AND q.state = 'pending')
   + (SELECT count(*) FROM proposal_review_requests r
      JOIN proposals p ON p.project_id = r.project_id AND p.number = r.number AND p.state = 'open'
      WHERE r.user_id = u.id AND NOT EXISTS (SELECT 1 FROM conv_comments c WHERE c.project_id = r.project_id AND c.subject_kind = 'proposal'
          AND c.subject_key = r.number::text AND c.author_id = r.user_id AND c.role = 'comment' AND c.pending_by IS NULL
          AND c.deleted_at IS NULL AND c.created_at > r.created_at)))::bigint AS pending,
    GREATEST((SELECT max(q.created_at) FROM review_requests q WHERE q.requested_user_id = u.id),
             (SELECT max(r.created_at) FROM proposal_review_requests r WHERE r.user_id = u.id))::timestamptz AS last_asked
FROM users u WHERE u.id = ANY(sqlc.arg(ids)::uuid[]);

-- name: CountOpenLandThreads :one
-- Hilos sobre líneas de un cambio que nadie dio por resueltos.
SELECT count(*)::bigint FROM conv_comments
WHERE project_id = sqlc.arg(project_id)::uuid AND subject_kind = 'land' AND subject_key = sqlc.arg(subject_key)::text
  AND thread_id IS NULL AND role = 'comment' AND anchor_path IS NOT NULL AND resolved_at IS NULL AND pending_by IS NULL AND deleted_at IS NULL;
