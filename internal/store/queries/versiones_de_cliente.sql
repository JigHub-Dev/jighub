-- name: RecordClientVersions :exec
-- La tanda de versiones de cliente vistas (rows es un arreglo json, sin filas repetidas). Lo de una cuenta borrada se
-- descarta; una tanda atrasada no pisa lo más reciente, y quien no dice versión no borra la que ya se sabía.
INSERT INTO client_versions (user_id, client, version, seen_at)
SELECT r.user_id, r.client, r.version, r.seen_at
FROM jsonb_to_recordset(@rows::jsonb) AS r(user_id uuid, client text, version text, seen_at timestamptz)
JOIN users u ON u.id = r.user_id AND u.deleted_at IS NULL
ON CONFLICT (user_id, client) DO UPDATE SET
    version = CASE WHEN EXCLUDED.version = '' THEN client_versions.version ELSE EXCLUDED.version END,
    seen_at = EXCLUDED.seen_at
WHERE EXCLUDED.seen_at >= client_versions.seen_at;

-- name: ListClientVersions :many
SELECT u.handle, c.client, c.version, c.seen_at
FROM client_versions c
JOIN users u ON u.id = c.user_id
WHERE u.handle = ANY(@handles::text[])
ORDER BY u.handle, c.client;
