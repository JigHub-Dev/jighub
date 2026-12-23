-- Informes de estado de un tablero (docs/diseno/INFORMES-DE-TABLERO.md). El autor se lee de su cuenta: borrada, sale sin nombre.

-- name: InsertBoardStatusUpdate :one
INSERT INTO board_status_updates (board_id, status, body, starts_on, target_on, author_id)
VALUES ($1, $2, $3, $4, $5, $6)
RETURNING id, created_at;

-- name: ListBoardStatusUpdates :many
SELECT s.id, s.status, s.body, s.starts_on, s.target_on, s.created_at, u.handle, u.kind
FROM board_status_updates s JOIN users u ON u.id = s.author_id
WHERE s.board_id = sqlc.arg(board_id)
  -- Para seguir: los que van detrás del último de la página anterior.
  AND (sqlc.narg(before_at)::timestamptz IS NULL
       OR s.created_at < sqlc.narg(before_at)::timestamptz
       OR (s.created_at = sqlc.narg(before_at)::timestamptz AND s.id < sqlc.narg(before_id)::uuid))
ORDER BY s.created_at DESC, s.id DESC
LIMIT sqlc.arg(max_rows)::int;

-- name: DeleteBoardStatusUpdate :execrows
DELETE FROM board_status_updates WHERE board_id = $1 AND id = $2;
