-- Imágenes de los issues (internal/conv/imagenes.go).

-- Sin fila: quien sube ya llegó a su tope de la última hora. Una persona y sus agentes comparten el tope.
-- name: InsertIssueImage :one
INSERT INTO issue_images (project_id, uploader_id, mime, data)
SELECT sqlc.arg(project_id)::uuid, sqlc.arg(uploader_id)::uuid, sqlc.arg(mime)::text, sqlc.arg(data)::bytea
WHERE (SELECT count(*) FROM issue_images i JOIN users w ON w.id = i.uploader_id
       WHERE COALESCE(w.responsible_user_id, w.id) = (SELECT COALESCE(x.responsible_user_id, x.id) FROM users x WHERE x.id = sqlc.arg(uploader_id)::uuid)
         AND i.created_at > now() - interval '1 hour') < sqlc.arg(max_hour)::int
RETURNING id;

-- Una fila con file_name es un archivo copiado del origen, no una imagen (internal/conv/archivos.go).
-- name: GetIssueImage :one
SELECT mime, data, comment_id, uploader_id, file_name FROM issue_images WHERE project_id = sqlc.arg(project_id) AND id = sqlc.arg(id) AND quarantined_at IS NULL;

-- Publicar: solo lo propio, del mismo proyecto y que no sea ya de otro comentario.
-- name: AttachIssueImages :exec
UPDATE issue_images SET comment_id = sqlc.arg(comment_id)::uuid
WHERE project_id = sqlc.arg(project_id)::uuid AND id = ANY (sqlc.arg(ids)::uuid[]) AND comment_id IS NULL
  AND uploader_id = sqlc.arg(uploader_id)::uuid;

-- Un issue transferido se lleva las imágenes de lo que copia.
-- name: MoveIssueImages :exec
UPDATE issue_images SET project_id = sqlc.arg(to_project)::uuid, comment_id = sqlc.arg(to_comment)::uuid
WHERE comment_id = sqlc.arg(from_comment)::uuid;

-- name: DeleteImagesOfComment :exec
DELETE FROM issue_images WHERE comment_id = sqlc.arg(comment_id)::uuid;

-- Las del comentario que ya no nombra ni el texto ni ninguna versión guardada (se eliminaron para siempre).
-- name: DeleteUnnamedImages :exec
DELETE FROM issue_images i
WHERE i.comment_id = sqlc.arg(comment_id)::uuid
  AND NOT EXISTS (SELECT 1 FROM conv_comments c WHERE c.id = i.comment_id AND position(i.id::text IN c.body) > 0)
  AND NOT EXISTS (SELECT 1 FROM conv_revisions r WHERE r.comment_id = i.comment_id AND position(i.id::text IN r.body) > 0);

-- Quien modera quita las de un comentario de su proyecto. Devuelve cuáles, para la lista de lo eliminado.
-- name: ModerateCommentImages :many
DELETE FROM issue_images WHERE project_id = sqlc.arg(project_id)::uuid AND comment_id = sqlc.arg(comment_id)::uuid RETURNING id;

-- Volver a quitarla al restaurar un respaldo anterior (web.reapplyPurge). Por su identificador: en esa base el issue puede
-- estar todavía en el proyecto del que se transfirió.
-- name: DeleteIssueImage :exec
DELETE FROM issue_images WHERE id = sqlc.arg(id)::uuid;

-- Las subidas que nadie publicó caducan en un día.
-- name: SweepIssueImages :execrows
DELETE FROM issue_images WHERE comment_id IS NULL AND created_at < now() - interval '24 hours' AND quarantined_at IS NULL;

-- Exportar: las de esos comentarios, sin los bytes (se leen de una en una).
-- name: ExportIssueImages :many
SELECT id, comment_id::uuid AS comment_id, octet_length(data)::bigint AS size FROM issue_images
WHERE project_id = sqlc.arg(project_id)::uuid AND comment_id = ANY (sqlc.arg(comment_ids)::uuid[]) AND quarantined_at IS NULL
ORDER BY created_at, id;

-- Importar: entra ya publicada y ya recodificada. La fecha la deja fuera del tope por hora, que es de las subidas.
-- name: InsertLoadedImage :exec
INSERT INTO issue_images (id, project_id, comment_id, uploader_id, mime, data, created_at)
VALUES (sqlc.arg(id), sqlc.arg(project_id), sqlc.arg(comment_id)::uuid, sqlc.arg(uploader_id), sqlc.arg(mime), sqlc.arg(data), now() - interval '2 hours');

-- Un adjunto que no es una imagen, copiado del origen: ya publicado en su texto y fuera del tope por hora.
-- name: InsertImportedFile :exec
INSERT INTO issue_images (id, project_id, comment_id, uploader_id, mime, data, file_name, created_at)
VALUES (sqlc.arg(id), sqlc.arg(project_id), sqlc.arg(comment_id)::uuid, sqlc.arg(uploader_id), 'application/octet-stream', sqlc.arg(data), sqlc.arg(file_name)::text, now() - interval '2 hours');
