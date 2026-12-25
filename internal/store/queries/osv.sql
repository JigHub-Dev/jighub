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

-- name: DeleteOSVStale :exec
-- Quita del ecosistema lo que la descarga ya no trae: names e ids, a la par, son todo lo que trae.
DELETE FROM osv_affected o
WHERE o.ecosystem = @ecosystem::text
  AND NOT EXISTS (
    SELECT 1 FROM (SELECT unnest(@names::text[]) AS name, unnest(@ids::text[]) AS id) k WHERE k.name = o.name AND k.id = o.id
  );

-- name: SetOSVSync :exec
INSERT INTO osv_sync (ecosystem, synced_at, entries, bytes) VALUES (@ecosystem, now(), @entries, @bytes)
ON CONFLICT (ecosystem) DO UPDATE SET synced_at = EXCLUDED.synced_at, entries = EXCLUDED.entries, bytes = EXCLUDED.bytes;

-- name: ListOSVSync :many
SELECT ecosystem, synced_at, entries, bytes FROM osv_sync ORDER BY ecosystem;

-- name: OSVTableBytes :one
-- Lo que las tablas de OSV ocupan de verdad en la base, con índices y con lo que la transacción en curso lleva escrito.
SELECT (pg_total_relation_size('osv_affected') + pg_total_relation_size('osv_sync'))::bigint;
