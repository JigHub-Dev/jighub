-- Base de fallos conocidos de OSV (internal/deps/osv). Tablas globales: sin organización.

-- name: MatchOSVAffected :many
SELECT name, id, aliases, summary, severity, ranges, versions, modified
FROM osv_affected
WHERE ecosystem = @ecosystem AND name = ANY(@names::text[]);

-- name: LockOSVEcosystem :exec
-- Dos ingestas del mismo ecosistema a la vez se pisarían: la segunda espera a que la primera cierre su transacción.
SELECT pg_advisory_xact_lock(hashtextextended('jighub:osv:' || @ecosystem::text, 0));

-- name: DeleteOSVAffected :exec
DELETE FROM osv_affected WHERE ecosystem = @ecosystem;

-- name: InsertOSVAffected :exec
-- entries es un arreglo json de {name, id, aliases, summary, severity, ranges, versions, modified}.
INSERT INTO osv_affected (ecosystem, name, id, aliases, summary, severity, ranges, versions, modified)
SELECT @ecosystem::text, r.name, r.id, ARRAY(SELECT jsonb_array_elements_text(r.aliases)), r.summary, r.severity, r.ranges,
       ARRAY(SELECT jsonb_array_elements_text(r.versions)), r.modified
FROM jsonb_to_recordset(@entries::jsonb) AS r(name text, id text, aliases jsonb, summary text, severity text, ranges jsonb, versions jsonb, modified timestamptz)
ON CONFLICT (ecosystem, name, id) DO NOTHING;

-- name: SetOSVSync :exec
INSERT INTO osv_sync (ecosystem, synced_at, entries, bytes) VALUES (@ecosystem, now(), @entries, @bytes)
ON CONFLICT (ecosystem) DO UPDATE SET synced_at = EXCLUDED.synced_at, entries = EXCLUDED.entries, bytes = EXCLUDED.bytes;

-- name: ListOSVSync :many
SELECT ecosystem, synced_at, entries, bytes FROM osv_sync ORDER BY ecosystem;

-- name: OSVTableBytes :one
-- Lo que las tablas de OSV ocupan de verdad en la base, con índices y con lo que la transacción en curso lleva escrito.
SELECT (pg_total_relation_size('osv_affected') + pg_total_relation_size('osv_sync'))::bigint;
