-- Volver a eliminar tras un respaldo (internal/web/cuarentena_citas.go): quien citaba lo eliminado se queda con «cita eliminada»
-- y sin la copia que dejó en eventos. Van aquí para que la prueba de la segunda persona las vea.

-- name: UnquoteCommentBody :exec
UPDATE conv_comments SET body = sqlc.arg(body) WHERE id = sqlc.arg(id) AND body <> sqlc.arg(body);

-- name: UnquoteRevisionBody :exec
UPDATE conv_revisions SET body = sqlc.arg(body) WHERE id = sqlc.arg(id) AND body <> sqlc.arg(body);

-- name: UnquoteReviewEvents :exec
UPDATE conv_events SET data = data - 'body'
WHERE project_id = sqlc.arg(project_id) AND data ->> 'review' = sqlc.arg(review)::text AND jsonb_exists(data, 'body');
