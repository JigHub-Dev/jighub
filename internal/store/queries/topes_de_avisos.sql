-- name: PruneNoticeSends :exec
DELETE FROM notice_sends WHERE account = sqlc.arg(account) AND created_at < sqlc.arg(before);

-- name: CountNoticeSends :one
SELECT count(*)::bigint AS total,
       count(*) FILTER (WHERE stranger)::bigint AS strangers,
       count(*) FILTER (WHERE mailed AND recipient = sqlc.arg(recipient))::bigint AS mailed_to,
       count(*) FILTER (WHERE mailed AND stranger)::bigint AS strangers_mailed
FROM notice_sends WHERE account = sqlc.arg(account) AND created_at > sqlc.arg(since);

-- name: AddNoticeSend :exec
INSERT INTO notice_sends (account, recipient, stranger, mailed, created_at)
VALUES (sqlc.arg(account), sqlc.arg(recipient), sqlc.arg(stranger), sqlc.arg(mailed), sqlc.arg(created_at));

-- Quién ya fue avisado de un comentario: editarlo no le vuelve a avisar.
-- name: CommentNoticeRecipients :many
SELECT recipient_user_id, recipient_agent FROM conv_notices WHERE comment_id = sqlc.arg(comment_id)::uuid;

-- name: HasUnreadNotice :one
SELECT EXISTS (
    SELECT 1 FROM conv_notices
    WHERE project_id = sqlc.arg(project_id) AND subject_kind = sqlc.arg(subject_kind) AND subject_key = sqlc.arg(subject_key)
      AND kind = sqlc.arg(kind) AND from_name = sqlc.arg(from_name) AND read_at IS NULL
      AND recipient_user_id IS NOT DISTINCT FROM sqlc.narg(recipient_user_id)::uuid
      AND recipient_agent IS NOT DISTINCT FROM sqlc.narg(recipient_agent)::text);

-- Participa en el proyecto quien escribió algo que sigue en él (comentarios y descripciones).
-- name: HasWrittenInProject :one
SELECT EXISTS (
    SELECT 1 FROM conv_comments
    WHERE project_id = sqlc.arg(project_id) AND author_id = sqlc.arg(user_id)::uuid AND deleted_at IS NULL AND pending_by IS NULL);
