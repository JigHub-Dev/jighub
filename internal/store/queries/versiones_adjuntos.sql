-- name: ListReleaseAttachments :many
SELECT a.*, COALESCE(d.count, 0)::bigint AS downloads
FROM release_attachments a
LEFT JOIN release_downloads d ON d.release_id = a.release_id AND d.name = a.name
WHERE a.release_id = $1
ORDER BY lower(a.name);

-- name: ListAttachmentsOfReleases :many
SELECT a.*, COALESCE(d.count, 0)::bigint AS downloads
FROM release_attachments a
LEFT JOIN release_downloads d ON d.release_id = a.release_id AND d.name = a.name
WHERE a.release_id = ANY(sqlc.arg(releases)::uuid[])
ORDER BY a.release_id, lower(a.name);

-- name: GetReleaseAttachmentByName :one
SELECT a.*, COALESCE(d.count, 0)::bigint AS downloads
FROM release_attachments a
LEFT JOIN release_downloads d ON d.release_id = a.release_id AND d.name = a.name
WHERE a.release_id = $1 AND lower(a.name) = lower($2);

-- name: ReleaseAttachmentsUsage :one
SELECT COALESCE(sum(size), 0)::bigint AS used, count(*)::bigint AS n FROM release_attachments WHERE release_id = $1;

-- name: InsertReleaseAttachment :one
INSERT INTO release_attachments (id, release_id, name, mime, size, sha256, storage_key, uploaded_by, uploaded_by_id)
SELECT sqlc.arg(id)::uuid, sqlc.arg(release_id)::uuid, sqlc.arg(name)::text, sqlc.arg(mime)::text, sqlc.arg(size)::bigint, sqlc.arg(sha256)::text,
       sqlc.arg(storage_key)::text, sqlc.arg(uploaded_by)::text, sqlc.narg(uploaded_by_id)::uuid
WHERE (SELECT COALESCE(sum(a.size), 0) FROM release_attachments a WHERE a.release_id = sqlc.arg(release_id)::uuid) + sqlc.arg(size)::bigint <= sqlc.arg(max_total)::bigint
RETURNING *;

-- name: ReplaceReleaseAttachment :one
-- Cambia de una vez el adjunto de ese nombre: si no cabe, no se borra el viejo ni entra el nuevo. Es DELETE e INSERT, y no
-- UPDATE, para que lo caducado por borrar (lo exportado del proyecto) también caduque al reemplazar.
WITH gone AS (
    DELETE FROM release_attachments o
    WHERE o.release_id = sqlc.arg(release_id)::uuid AND lower(o.name) = lower(sqlc.arg(name)::text)
      AND (SELECT COALESCE(sum(a.size), 0) FROM release_attachments a
           WHERE a.release_id = sqlc.arg(release_id)::uuid AND lower(a.name) <> lower(sqlc.arg(name)::text)) + sqlc.arg(size)::bigint <= sqlc.arg(max_total)::bigint
    RETURNING o.release_id
)
INSERT INTO release_attachments (id, release_id, name, mime, size, sha256, storage_key, uploaded_by, uploaded_by_id)
SELECT sqlc.arg(id)::uuid, gone.release_id, sqlc.arg(name)::text, sqlc.arg(mime)::text, sqlc.arg(size)::bigint, sqlc.arg(sha256)::text,
       sqlc.arg(storage_key)::text, sqlc.arg(uploaded_by)::text, sqlc.narg(uploaded_by_id)::uuid
FROM gone
RETURNING *;

-- name: DeleteReleaseAttachment :one
DELETE FROM release_attachments WHERE release_id = $1 AND id = $2 RETURNING *;

-- name: CountReleaseDownload :exec
INSERT INTO release_downloads (release_id, name, count) VALUES ($1, $2, 1)
ON CONFLICT (release_id, name) DO UPDATE SET count = release_downloads.count + 1, last_at = now();

-- name: ReleaseDownloadCounts :many
SELECT name, count FROM release_downloads WHERE release_id = $1;

-- name: DownloadCountsOfReleases :many
SELECT release_id, name, count FROM release_downloads WHERE release_id = ANY(sqlc.arg(releases)::uuid[]);

-- name: DeleteReleaseDownload :exec
DELETE FROM release_downloads WHERE release_id = $1 AND name = $2;
