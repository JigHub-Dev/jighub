-- Lo que al terminar una migración sigue apuntando al origen (internal/migrate/pendientes.go).

-- Textos importados y páginas de la wiki que nombran alguna de esas direcciones. Fuera lo borrado y lo aún sin publicar.
-- name: ListTextsPointingAtOrigin :many
SELECT c.subject_kind, c.subject_key, c.body, coalesce(w.slug, '')::text AS wiki_slug, coalesce(w.title, '')::text AS wiki_title
FROM conv_comments c
LEFT JOIN wiki_pages w ON c.subject_kind = 'wiki' AND w.comment_id = c.id AND w.deleted_at IS NULL
WHERE c.project_id = sqlc.arg(project_id) AND (c.author_kind = 'system' OR w.id IS NOT NULL)
  AND (c.subject_kind <> 'wiki' OR w.id IS NOT NULL)
  AND c.deleted_at IS NULL AND c.purged_at IS NULL AND c.pending_by IS NULL
  AND c.body ILIKE ANY(sqlc.arg(patterns)::text[])
ORDER BY c.subject_kind, length(c.subject_key), c.subject_key, c.created_at, c.id
LIMIT sqlc.arg(max_rows)::int;

-- name: ListReleaseNotesPointingAtOrigin :many
SELECT tag, notes_md FROM releases
WHERE project_id = sqlc.arg(project_id) AND notes_md ILIKE ANY(sqlc.arg(patterns)::text[])
ORDER BY created_at DESC LIMIT 500;

-- El porqué de cada archivo que no se copió, de la migración más reciente a la más vieja del mismo origen.
-- name: ListMigrationFileNotes :many
SELECT n.url, n.message FROM migration_notes n JOIN migrations m ON m.id = n.migration_id
WHERE m.project_id = sqlc.arg(project_id)::uuid AND m.source = sqlc.arg(source) AND n.url <> '' AND n.ref LIKE 'archivo · %'
ORDER BY n.created_at DESC LIMIT 5000;
