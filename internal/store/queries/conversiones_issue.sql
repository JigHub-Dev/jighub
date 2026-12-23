-- Convertir un issue en discusión y cambiar la categoría de una discusión (docs/COMUNIDAD-WEB.md).

-- name: DiscussionFromIssue :one
SELECT * FROM discussions WHERE project_id = $1 AND from_issue = @issue::int;

-- name: DiscussionByConvertedIssue :one
SELECT * FROM discussions WHERE project_id = $1 AND converted_issue = @issue::int LIMIT 1;

-- Se llama en la transacción que crea la discusión. locked: la conversación del issue estaba bloqueada.
-- name: SetDiscussionFromIssue :exec
UPDATE discussions SET from_issue = @issue::int, locked = @locked::boolean WHERE id = $1;

-- No toca la actividad: cambiar de categoría no sube la discusión en la lista.
-- name: SetDiscussionCategory :exec
UPDATE discussions SET category_id = $2 WHERE id = $1;

-- El título que se copió del issue y después se elimina para siempre tampoco queda en la discusión.
-- name: ScrubDiscussionIssueTitle :exec
UPDATE discussions SET title = @placeholder::text WHERE project_id = $1 AND from_issue = @issue::int AND title = @title::text;

-- Deshacer la conversión: se llama con la fila del issue bloqueada. No borra from_issue ni toca la discusión.
-- name: UndoDiscussionFromIssue :exec
UPDATE discussions SET from_issue_undone = true WHERE id = $1;

-- Volver a convertir un issue cuya conversión se deshizo: es la misma discusión, con sus comentarios. Se llama con la fila del
-- issue bloqueada. now() es la hora de la transacción, la misma con la que se cierra el issue.
-- name: RedoDiscussionFromIssue :exec
UPDATE discussions SET from_issue_undone = false, from_issue_at = now(), category_id = $2, locked = locked OR @locked::boolean,
    state = 'abierta', closed_by = NULL, close_reason = NULL, duplicate_of = NULL, last_activity_at = now()
WHERE id = $1;
