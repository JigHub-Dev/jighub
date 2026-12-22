-- La discusión de anuncio de una versión (docs/COMUNIDAD-WEB.md). Una por versión: lo asegura discussions_release_key.

-- name: LinkDiscussionRelease :execrows
-- Solo una versión publicada del mismo proyecto: de un borrador no se abre discusión.
UPDATE discussions d SET release_id = sqlc.arg(release_id)::uuid
WHERE d.id = sqlc.arg(id)::uuid
  AND EXISTS (SELECT 1 FROM releases r WHERE r.id = sqlc.arg(release_id)::uuid AND r.project_id = d.project_id AND r.state = 'published');

-- name: GetReleaseDiscussion :one
SELECT number, hidden FROM discussions WHERE project_id = sqlc.arg(project_id)::uuid AND release_id = sqlc.arg(release_id)::uuid;

-- name: GetDiscussionRelease :one
SELECT r.tag, r.state FROM discussions d JOIN releases r ON r.id = d.release_id AND r.project_id = d.project_id
WHERE d.id = sqlc.arg(id)::uuid;
