-- Editar el título de una discusión por la API (internal/api/discusiones_editar.go). El anterior se pisa: no queda historial.
-- name: SetDiscussionTitle :exec
UPDATE discussions SET title = $3 WHERE project_id = $1 AND number = $2;
