-- name: GetChangeCheck :one
-- Toda lectura de checks dice si quien lee ve los reservados (`restricted`): sin ello, lo que jighub escribe a partir de los
-- informes de análisis, menos la cobertura, no existe. Una consulta nueva de `change_checks` lleva la misma condición.
SELECT * FROM change_checks WHERE project_id = sqlc.arg(project_id) AND tx = sqlc.arg(tx) AND name = sqlc.arg(name)
    AND (sqlc.arg(restricted)::boolean OR source <> 'analysis' OR name = 'jighub/cobertura');

-- name: UpsertChangeCheck :one
-- `source` no cambia al actualizar: quien escribió el check primero sigue siendo su fuente (checks.Service).
INSERT INTO change_checks (project_id, tx, name, state, summary, url, reported_by_kind, reported_by_id, reported_by_name, source)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
ON CONFLICT (project_id, tx, name) DO UPDATE SET
    state = EXCLUDED.state, summary = EXCLUDED.summary, url = EXCLUDED.url, reported_by_kind = EXCLUDED.reported_by_kind,
    reported_by_id = EXCLUDED.reported_by_id, reported_by_name = EXCLUDED.reported_by_name, updated_at = now()
RETURNING *;

-- name: InsertChangeCheckHistory :exec
-- Con la hora de la escritura, no la del principio de la transacción: con el cerrojo puesto, el orden del historial es el orden
-- en que se guardó, y el último es siempre el vigente.
INSERT INTO change_check_history (check_id, state, summary, url, reported_by_name, reported_at) VALUES ($1, $2, $3, $4, $5, clock_timestamp());

-- name: LockChangeChecks :exec
-- Un reporte a la vez por cambio, hasta el fin de la transacción: dos nombres nuevos a la vez no se saltan el tope.
SELECT pg_advisory_xact_lock(hashtextextended('jighub:checks:' || current_schema() || ':' || sqlc.arg(project_id)::uuid::text || ':' || sqlc.arg(tx)::bigint::text, 0));

-- name: PruneChangeCheckHistory :execrows
-- Borra del historial de un check lo que pasa de los `keep` más recientes, como mucho `batch` filas de una vez.
DELETE FROM change_check_history WHERE id IN (
    SELECT h.id FROM change_check_history h WHERE h.check_id = sqlc.arg(check_id)
    ORDER BY h.reported_at DESC, h.id DESC LIMIT sqlc.arg(batch) OFFSET sqlc.arg(keep));

-- name: AccountChangeCheck :exec
-- Anota lo que ocupan el check y los `keep` últimos reportes de su historial: textos y 128 bytes por fila.
UPDATE change_checks c SET bytes = (
    128 + octet_length(c.name) + octet_length(c.summary) + octet_length(c.url) + octet_length(c.reported_by_name)
    + COALESCE((SELECT sum(128 + octet_length(k.summary) + octet_length(k.url) + octet_length(k.reported_by_name))
                FROM (SELECT h.summary, h.url, h.reported_by_name FROM change_check_history h WHERE h.check_id = sqlc.arg(id)
                      ORDER BY h.reported_at DESC, h.id DESC LIMIT sqlc.arg(keep)) k), 0))::integer
WHERE c.id = sqlc.arg(id);

-- name: CountCheckNotice :one
-- Suma un aviso a la hora en curso del check (o abre una nueva) y devuelve cuántos lleva.
UPDATE change_checks SET
    notices = CASE WHEN notices_since > now() - interval '1 hour' THEN notices + 1 ELSE 1 END,
    notices_since = CASE WHEN notices_since > now() - interval '1 hour' THEN notices_since ELSE now() END
WHERE id = $1 RETURNING notices;

-- name: ListUnaccountedChecks :many
-- Los checks sin contar (anteriores al tope), para recortarlos por lotes.
SELECT id FROM change_checks WHERE bytes = 0 LIMIT sqlc.arg(batch) FOR UPDATE SKIP LOCKED;

-- name: GetChangeCheckHistoryEntry :one
SELECT * FROM change_check_history WHERE check_id = $1 AND id = $2;

-- name: ListChangeCheckHistory :many
-- Una página del historial, del primero al último, dentro de los `keep` más recientes. Sin cursor: after_at = -infinity.
SELECT k.id, k.state, k.summary, k.url, k.reported_by_name, k.reported_at
FROM (SELECT h.id, h.state, h.summary, h.url, h.reported_by_name, h.reported_at FROM change_check_history h
      WHERE h.check_id = sqlc.arg(check_id) ORDER BY h.reported_at DESC, h.id DESC LIMIT sqlc.arg(keep)) k
WHERE (k.reported_at, k.id) > (sqlc.arg(after_at)::timestamptz, sqlc.arg(after_id)::uuid)
ORDER BY k.reported_at, k.id LIMIT sqlc.arg(page);

-- name: ListChangeChecks :many
SELECT * FROM change_checks WHERE project_id = sqlc.arg(project_id) AND tx = sqlc.arg(tx)
    AND (sqlc.arg(restricted)::boolean OR source <> 'analysis' OR name = 'jighub/cobertura')
ORDER BY name;

-- name: CountChangeChecks :one
-- Los de la API, para su tope: los de jighub no cuentan, o el tope delataría uno que quien reporta no ve.
SELECT count(*) FROM change_checks WHERE project_id = $1 AND tx = $2 AND source = 'api';

-- name: ChangeCheckSummaries :many
SELECT tx,
       count(*)::bigint AS total,
       count(*) FILTER (WHERE state = 'success')::bigint AS success,
       count(*) FILTER (WHERE state IN ('failure', 'error'))::bigint AS failure,
       count(*) FILTER (WHERE state = 'pending')::bigint AS pending
FROM change_checks WHERE project_id = sqlc.arg(project_id) AND tx = ANY(sqlc.arg(txs)::bigint[])
    AND (sqlc.arg(restricted)::boolean OR source <> 'analysis' OR name = 'jighub/cobertura')
GROUP BY tx;
