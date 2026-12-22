-- Issues entre proyectos de la misma organización: transferencia (internal/issues/transfer.go). Ver docs/ISSUES.md.

-- name: InsertIssueTransferred :one
INSERT INTO issues (project_id, number, title, kind, state, close_reason, status, accepted, author_kind, author_id, author_name, milestone_id, created_at, updated_at, closed_at, closed_by,
                    closed_by_tx, closed_by_project_id, locked, lock_reason)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20) RETURNING *;

-- El issue importado de otra instalación sigue siéndolo donde llegue.
-- name: CopyIssueImportedAt :exec
UPDATE issues t SET imported_at = f.imported_at FROM issues f WHERE t.id = sqlc.arg(to_id) AND f.id = sqlc.arg(from_id);

-- Las reacciones de un comentario (o de la descripción) pasan a su copia en el destino.
-- name: CopyReactions :exec
INSERT INTO conv_reactions (comment_id, user_id, emoji, created_at)
SELECT sqlc.arg(to_comment)::uuid, r.user_id, r.emoji, r.created_at FROM conv_reactions r WHERE r.comment_id = sqlc.arg(from_comment)::uuid
ON CONFLICT DO NOTHING;

-- Suscripciones y silencios de un issue, para llevarlos con él.
-- name: ListIssueSubscriptions :many
SELECT user_id, state, reason FROM conv_subscriptions WHERE project_id = $1 AND subject_kind = 'issue' AND subject_key = $2 ORDER BY created_at, user_id;

-- name: CopyIssueSubscription :exec
INSERT INTO conv_subscriptions (project_id, subject_kind, subject_key, user_id, state, reason)
VALUES ($1, 'issue', $2, $3, $4, $5) ON CONFLICT DO NOTHING;

-- name: DeleteIssueSubscriptions :exec
DELETE FROM conv_subscriptions WHERE project_id = $1 AND subject_kind = 'issue' AND subject_key = $2;

-- name: SetTransferredDescription :exec
UPDATE conv_comments SET body = $2, author_kind = $3, author_id = $4, author_name = $5, created_at = $6
WHERE id = $1 AND role = 'description';

-- name: InsertTransferredComment :one
INSERT INTO conv_comments (project_id, subject_kind, subject_key, role, thread_id, author_kind, author_id, author_name, body, created_at, edited_at)
VALUES ($1, 'issue', $2, 'comment', $3, $4, $5, $6, $7, $8, $9) RETURNING id;

-- El título se fue con el issue: el original queda con uno neutro. Devuelve el que tenía, con la fila bloqueada, para detener el
-- traslado si cambió entretanto.
-- name: RetireIssueTitle :one
UPDATE issues i SET title = sqlc.arg(title), updated_at = now()
FROM (SELECT o.id, o.title FROM issues o WHERE o.project_id = sqlc.arg(project_id) AND o.number = sqlc.arg(number) FOR UPDATE) old
WHERE i.id = old.id
RETURNING old.title;

-- Los avisos viejos del original que no son de un comentario (asignado, cerrado, desbloqueado) llevaban el título como extracto.
-- name: ClearIssueNoticeExcerpts :exec
UPDATE conv_notices SET excerpt = '' WHERE project_id = $1 AND subject_kind = 'issue' AND subject_key = $2 AND comment_id IS NULL;

-- name: InsertIssueTransfer :exec
INSERT INTO issue_transfers (from_project_id, from_number, to_project_id, to_number, transferred_by) VALUES ($1, $2, $3, $4, $5);

-- Las tarjetas de tablero pasan al issue nuevo con su posición y sus valores (cuelgan del ítem). En la misma transacción en que
-- nace el nuevo, así que ningún tablero puede tenerlo ya. El estado visto no cambia: el nuevo nace con el del original.
-- name: MoveBoardItemsToIssue :exec
UPDATE board_items SET project_id = sqlc.arg(to_project)::uuid, issue_number = sqlc.arg(to_number)::integer
WHERE project_id = sqlc.arg(from_project)::uuid AND issue_number = sqlc.arg(from_number)::integer;

-- name: GetIssueTransferFrom :one
SELECT t.*, p.slug AS to_project_slug FROM issue_transfers t JOIN projects p ON p.id = t.to_project_id
WHERE t.from_project_id = $1 AND t.from_number = $2;

-- name: GetIssueTransferTo :one
SELECT t.*, p.slug AS from_project_slug FROM issue_transfers t JOIN projects p ON p.id = t.from_project_id
WHERE t.to_project_id = $1 AND t.to_number = $2;

-- name: IssueExistedAt :one
-- El issue ya existía cuando entró el land: un `fixes #5` escrito antes de que el #5 existiera no lo cierra. Uno importado de
-- otra instalación existe aquí desde que llegó (imported_at).
SELECT EXISTS (SELECT 1 FROM issues WHERE project_id = sqlc.arg(project_id) AND number = sqlc.arg(number)
    AND created_at <= sqlc.arg(created_at)::timestamptz AND (imported_at IS NULL OR imported_at <= sqlc.arg(created_at)::timestamptz));
