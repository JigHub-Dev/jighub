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
