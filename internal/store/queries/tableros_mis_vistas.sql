-- Vistas de tablero por persona. Todas las consultas filtran por user_id: una vista solo la ve y la cambia su dueña.

-- name: ListMyBoardViews :many
SELECT * FROM board_user_views WHERE board_id = $1 AND user_id = $2 ORDER BY created_at, id;

-- name: InsertMyBoardView :one
-- Sin filas: ya tiene el máximo en este tablero o en los tableros de la organización.
INSERT INTO board_user_views (board_id, user_id, name, layout, config)
SELECT sqlc.arg(board_id)::uuid, sqlc.arg(user_id)::uuid, sqlc.arg(name)::text, sqlc.arg(layout)::text, sqlc.arg(config)::jsonb
WHERE (SELECT count(*) FROM board_user_views v
       WHERE v.board_id = sqlc.arg(board_id)::uuid AND v.user_id = sqlc.arg(user_id)::uuid) < sqlc.arg(max_board)::int
  AND (SELECT count(*) FROM board_user_views w JOIN boards b ON b.id = w.board_id
       WHERE w.user_id = sqlc.arg(user_id)::uuid
         AND b.org_id = (SELECT o.org_id FROM boards o WHERE o.id = sqlc.arg(board_id)::uuid)) < sqlc.arg(max_org)::int
RETURNING *;

-- name: UpdateMyBoardView :one
UPDATE board_user_views SET name = $4, layout = $5, config = $6 WHERE board_id = $1 AND user_id = $2 AND id = $3 RETURNING *;

-- name: DeleteMyBoardView :execrows
DELETE FROM board_user_views WHERE board_id = $1 AND user_id = $2 AND id = $3;

-- name: GetMyBoardDefault :one
SELECT view_id FROM board_view_defaults WHERE board_id = $1 AND user_id = $2;

-- name: SetMyBoardDefault :exec
INSERT INTO board_view_defaults (board_id, user_id, view_id) VALUES ($1, $2, $3)
ON CONFLICT (board_id, user_id) DO UPDATE SET view_id = EXCLUDED.view_id;

-- name: ClearMyBoardDefault :exec
DELETE FROM board_view_defaults WHERE board_id = $1 AND user_id = $2;
