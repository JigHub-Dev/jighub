-- Trasladar una discusión a otro proyecto de la misma organización (internal/issues/traslado_discusion.go).

-- name: InsertDiscussionTransfer :exec
INSERT INTO discussion_transfers (from_project_id, from_number, to_project_id, to_number, transferred_by) VALUES ($1, $2, $3, $4, $5);

-- name: GetDiscussionTransferFrom :one
SELECT t.*, p.slug AS to_project_slug FROM discussion_transfers t JOIN projects p ON p.id = t.to_project_id
WHERE t.from_project_id = $1 AND t.from_number = $2;

-- name: GetDiscussionTransferTo :one
SELECT t.*, p.slug AS from_project_slug FROM discussion_transfers t JOIN projects p ON p.id = t.from_project_id
WHERE t.to_project_id = $1 AND t.to_number = $2;

-- La copia sale de la fila del original: título, autor, estado y fechas. Una cerrada por duplicada pierde el motivo, que
-- era un número del origen. No se copian lo fijado, ni sus enlaces con issues o versiones del origen.
-- name: InsertDiscussionTransferred :one
INSERT INTO discussions (project_id, number, category_id, title, author_id, author_name, state, locked, poll, poll_closed, poll_closes_at, poll_multiple,
    closed_by, close_reason, closed_at, created_at, last_activity_at)
SELECT sqlc.arg(to_project)::uuid, sqlc.arg(number)::integer, sqlc.arg(category_id)::uuid, d.title, d.author_id, d.author_name,
    d.state, d.locked, d.poll, d.poll_closed, d.poll_closes_at, d.poll_multiple, d.closed_by, CASE WHEN d.close_reason = 'duplicate' THEN NULL ELSE d.close_reason END,
    d.closed_at, d.created_at, d.last_activity_at
FROM discussions d WHERE d.id = sqlc.arg(from_id)::uuid
RETURNING *;

-- name: SetTransferredDiscussionAnswer :exec
UPDATE discussions SET answer_comment_id = sqlc.arg(answer)::uuid WHERE id = sqlc.arg(id)::uuid;

-- Lo que queda en el origen: cerrada y bloqueada, sin título, encuesta ni respuesta marcada (que ya cuentan en la nueva).
-- name: RetireTransferredDiscussion :exec
UPDATE discussions SET title = sqlc.arg(title)::text, state = 'cerrada', closed_by = sqlc.narg(closer)::uuid, close_reason = NULL,
    duplicate_of = NULL, locked = true, pinned = false, poll = false, poll_closed = false, poll_closes_at = NULL, poll_multiple = false, answer_comment_id = NULL
WHERE id = sqlc.arg(id)::uuid;

-- name: InsertTransferredDiscussionComment :one
INSERT INTO conv_comments (project_id, subject_kind, subject_key, role, thread_id, author_kind, author_id, author_name, body,
    created_at, edited_at, resolved_at, resolved_by)
VALUES ($1, 'discussion', $2, 'comment', $3, $4, $5, $6, $7, $8, $9, $10, $11) RETURNING id;

-- Los votos se mueven (no se copian), para que no cuenten dos veces.
-- name: MoveDiscussionVotes :exec
UPDATE discussion_votes SET discussion_id = sqlc.arg(to_discussion)::uuid, target_id = sqlc.arg(to_target)::uuid
WHERE discussion_id = sqlc.arg(from_discussion)::uuid AND target_id = sqlc.arg(from_target)::uuid;

-- name: MoveDiscussionPollOptions :exec
UPDATE discussion_poll_options SET discussion_id = sqlc.arg(to_discussion)::uuid WHERE discussion_id = sqlc.arg(from_discussion)::uuid;

-- name: MoveDiscussionPollVotes :exec
UPDATE discussion_poll_votes SET discussion_id = sqlc.arg(to_discussion)::uuid WHERE discussion_id = sqlc.arg(from_discussion)::uuid;

-- name: MoveDiscussionPollPicks :exec
UPDATE discussion_poll_picks SET discussion_id = sqlc.arg(to_discussion)::uuid WHERE discussion_id = sqlc.arg(from_discussion)::uuid;

-- name: ListDiscussionSubscriptions :many
SELECT user_id, state, reason FROM conv_subscriptions WHERE project_id = $1 AND subject_kind = 'discussion' AND subject_key = $2 ORDER BY created_at, user_id;

-- name: CopyDiscussionSubscription :exec
INSERT INTO conv_subscriptions (project_id, subject_kind, subject_key, user_id, state, reason)
VALUES ($1, 'discussion', $2, $3, $4, $5) ON CONFLICT DO NOTHING;

-- name: DeleteDiscussionSubscriptions :exec
DELETE FROM conv_subscriptions WHERE project_id = $1 AND subject_kind = 'discussion' AND subject_key = $2;

-- El comentario fijado arriba se va con la discusión, si era de los que pasan.
-- name: MoveDiscussionPin :exec
UPDATE conversation_pins SET project_id = sqlc.arg(to_project)::uuid, subject_key = sqlc.arg(to_key)::text, comment_id = sqlc.arg(to_comment)::uuid
WHERE project_id = sqlc.arg(from_project)::uuid AND subject_kind = 'discussion' AND comment_id = sqlc.arg(from_comment)::uuid;

-- Los avisos viejos del original que no son de un comentario podían llevar el título como extracto.
-- name: ClearDiscussionNoticeExcerpts :exec
UPDATE conv_notices SET excerpt = '' WHERE project_id = $1 AND subject_kind = 'discussion' AND subject_key = $2 AND comment_id IS NULL;

-- name: DiscussionHasOpenReport :one
SELECT EXISTS (SELECT 1 FROM reports r WHERE r.state = 'abierto' AND (
    (r.target_kind = 'discussion' AND r.target_id = sqlc.arg(target_id)::text)
    OR (r.target_kind = 'comment' AND r.target_id IN (SELECT c.id::text FROM conv_comments c
        WHERE c.project_id = sqlc.arg(project_id)::uuid AND c.subject_kind = 'discussion' AND c.subject_key = sqlc.arg(subject_key)::text))));

-- Al eliminar para siempre el título de un issue: la discusión que nació de él y se trasladó también lo suelta.
-- name: ScrubTransferredDiscussionIssueTitle :exec
UPDATE discussions n SET title = sqlc.arg(placeholder)::text
FROM discussions o, discussion_transfers t
WHERE o.project_id = sqlc.arg(project_id)::uuid AND o.from_issue = sqlc.arg(issue)::int
    AND t.from_project_id = o.project_id AND t.from_number = o.number
    AND n.project_id = t.to_project_id AND n.number = t.to_number AND n.title = sqlc.arg(title)::text;
