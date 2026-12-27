-- Base de fallos conocidos de OSV (internal/deps/osv). Tablas globales: sin organización.

-- name: MatchOSVAffected :many
SELECT name, id, aliases, summary, severity, ranges, versions, modified
FROM osv_affected
WHERE ecosystem = @ecosystem AND name = ANY(@names::text[]);

-- name: LockOSVEcosystem :exec
-- Dos ingestas del mismo ecosistema a la vez se pisarían: la segunda espera a que la primera cierre su transacción.
SELECT pg_advisory_xact_lock(hashtextextended('jighub:osv:' || @ecosystem::text, 0));

-- name: UpsertOSVAffected :exec
-- entries es un arreglo json de {name, id, aliases, summary, severity, ranges, versions, modified}, sin repetir (name, id).
-- Solo escribe las filas nuevas o distintas: la que ya estaba igual ni se toca ni se bloquea.
INSERT INTO osv_affected (ecosystem, name, id, aliases, summary, severity, ranges, versions, modified)
SELECT @ecosystem::text, r.name, r.id, x.aliases, r.summary, r.severity, r.ranges, x.versions, r.modified
FROM jsonb_to_recordset(@entries::jsonb) AS r(name text, id text, aliases jsonb, summary text, severity text, ranges jsonb, versions jsonb, modified timestamptz)
CROSS JOIN LATERAL (
    SELECT ARRAY(SELECT jsonb_array_elements_text(r.aliases)) AS aliases, ARRAY(SELECT jsonb_array_elements_text(r.versions)) AS versions
) x
-- Una mirada por índice a cada fila: con un anticruce normal cada tanda recorría el ecosistema entero.
LEFT JOIN LATERAL (
    SELECT o.aliases, o.summary, o.severity, o.ranges, o.versions, o.modified FROM osv_affected o
    WHERE o.ecosystem = @ecosystem::text AND o.name = r.name AND o.id = r.id
    LIMIT 1
) y ON true
WHERE (y.aliases, y.summary, y.severity, y.ranges, y.versions, y.modified)
      IS DISTINCT FROM (x.aliases, r.summary, r.severity, r.ranges, x.versions, r.modified)
ON CONFLICT (ecosystem, name, id) DO UPDATE SET aliases = EXCLUDED.aliases, summary = EXCLUDED.summary, severity = EXCLUDED.severity,
    ranges = EXCLUDED.ranges, versions = EXCLUDED.versions, modified = EXCLUDED.modified;

-- name: ListOSVKeys :many
-- Las claves guardadas de un ecosistema, por páginas y en el orden de su índice: tras (after_name, after_id).
SELECT name, id FROM osv_affected
WHERE ecosystem = @ecosystem AND (name, id) > (@after_name::text, @after_id::text)
ORDER BY name, id
LIMIT @page;

-- name: DeleteOSVKeys :exec
-- names e ids van a la par.
DELETE FROM osv_affected o
USING (SELECT unnest(@names::text[]) AS name, unnest(@ids::text[]) AS id) k
WHERE o.ecosystem = @ecosystem::text AND o.name = k.name AND o.id = k.id;

-- name: SetOSVFailure :exec
-- El último intento fallido de un ecosistema, para la administración. Se borra cuando se pone al día o ya no lo usa nadie.
INSERT INTO instance_settings (key, value) VALUES ('osv_fallo:' || @ecosystem::text, @error::text)
ON CONFLICT (key) DO UPDATE SET value = excluded.value, updated_at = now();

-- name: DeleteOSVFailure :exec
DELETE FROM instance_settings WHERE key = 'osv_fallo:' || @ecosystem::text;

-- name: ListOSVFailures :many
SELECT substr(key, length('osv_fallo:') + 1)::text AS ecosystem, value AS error, updated_at
FROM instance_settings WHERE starts_with(key, 'osv_fallo:') ORDER BY key;

-- name: SetOSVSync :exec
INSERT INTO osv_sync (ecosystem, synced_at, entries, bytes) VALUES (@ecosystem, now(), @entries, @bytes)
ON CONFLICT (ecosystem) DO UPDATE SET synced_at = EXCLUDED.synced_at, entries = EXCLUDED.entries, bytes = EXCLUDED.bytes;

-- name: ListOSVUsed :many
-- Los ecosistemas que usa algún proyecto, según sus archivos de bloqueo. Cruza organizaciones: contexto de mantenimiento.
SELECT DISTINCT ecosystem FROM deps_file WHERE packages > 0 AND ecosystem <> '';

-- name: DeleteOSVEcosystem :exec
DELETE FROM osv_affected WHERE ecosystem = @ecosystem;

-- name: DeleteOSVSync :exec
DELETE FROM osv_sync WHERE ecosystem = @ecosystem;

-- name: ListOSVSync :many
SELECT ecosystem, synced_at, entries, bytes FROM osv_sync ORDER BY ecosystem;

-- name: OSVTableBytes :one
-- Lo que las tablas de OSV ocupan de verdad en la base, con índices y con lo que la transacción en curso lleva escrito.
SELECT (pg_total_relation_size('osv_affected') + pg_total_relation_size('osv_sync'))::bigint;
