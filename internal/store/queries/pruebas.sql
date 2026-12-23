-- Resultados de pruebas (internal/testresults): los informes JUnit sobre un @N o una versión de propuesta. Un destino es
-- (tx, proposal_id, rev): en un @N, proposal_id nulo y rev 0; en una propuesta, tx 0. De varios envíos sobre el mismo destino
-- y categoría vale, por prueba, lo que dice el más reciente que la trae: así valen las partes y las repeticiones.

-- name: InsertTestReport :one
INSERT INTO test_report (project_id, tx, proposal_id, rev, category, uploaded_by, tests, failed, skipped, duration_ms, stored,
    omitted, bytes)
VALUES (@project_id, @tx, sqlc.narg(proposal_id)::uuid, @rev, @category, sqlc.narg(uploaded_by)::uuid, @tests, @failed, @skipped,
    @duration_ms, @stored, @omitted, @bytes)
RETURNING id;

-- name: InsertTestCases :exec
INSERT INTO test_case (report_id, project_id, n, key, suite, class, name, status, duration_ms, path, line, message, detail)
SELECT @report_id::uuid, @project_id::uuid, r.n, r.key, r.suite, r.class, r.name, r.status, r.duration_ms, r.path, r.line,
       r.message, r.detail
FROM jsonb_to_recordset(@rows::jsonb) AS r(n integer, key text, suite text, class text, name text, status smallint,
    duration_ms bigint, path text, line integer, message text, detail text);

-- name: PruneTestReports :exec
-- Retención: se van los más viejos al pasar de los topes del proyecto (envíos, pruebas y bytes) o de la edad. keep es el
-- recién guardado.
DELETE FROM test_report t
USING (SELECT v.id, row_number() OVER w AS pos, (sum(v.stored) OVER w)::bigint AS cases, (sum(v.bytes) OVER w)::bigint AS size
       FROM test_report v WHERE v.project_id = @project_id
       WINDOW w AS (ORDER BY v.created_at DESC, v.id)) x
WHERE t.project_id = @project_id AND t.id = x.id AND t.id <> @keep
  AND (x.pos > @max_reports::bigint OR x.cases > @max_cases::bigint OR x.size > @max_bytes::bigint
       OR t.created_at < now() - make_interval(days => @max_days::integer));

-- name: CountTestResults :one
WITH last AS (
    SELECT DISTINCT ON (r.category, c.key) c.status, c.duration_ms
    FROM test_case c JOIN test_report r ON r.id = c.report_id
    WHERE r.project_id = @project_id AND r.tx = @tx AND r.proposal_id IS NOT DISTINCT FROM sqlc.narg(proposal_id)::uuid
      AND r.rev = @rev
    ORDER BY r.category, c.key, r.created_at DESC, r.id, c.status, c.n)
SELECT count(*)::bigint AS tests,
       (count(*) FILTER (WHERE status <= 1))::bigint AS failed,
       (count(*) FILTER (WHERE status = 2))::bigint AS flaky,
       (count(*) FILTER (WHERE status = 3))::bigint AS skipped,
       coalesce(sum(duration_ms), 0)::bigint AS duration_ms
FROM last;

-- name: ListTestResults :many
-- Lo que falla, primero. max_status deja fuera lo mejor que él (2: solo lo que falló, dio error o fue inestable).
WITH last AS (
    SELECT DISTINCT ON (r.category, c.key) r.category, c.key, c.suite, c.class, c.name, c.status, c.duration_ms, c.path, c.line,
           c.message, c.detail
    FROM test_case c JOIN test_report r ON r.id = c.report_id
    WHERE r.project_id = @project_id AND r.tx = @tx AND r.proposal_id IS NOT DISTINCT FROM sqlc.narg(proposal_id)::uuid
      AND r.rev = @rev
    ORDER BY r.category, c.key, r.created_at DESC, r.id, c.status, c.n)
SELECT category, key, suite, class, name, status, duration_ms, path, line, message, detail
FROM last
WHERE status <= @max_status::smallint
ORDER BY (CASE WHEN @slowest::boolean THEN duration_ms ELSE 0 END) DESC, status, category, suite, class, name, key
LIMIT @lim::int OFFSET @skip::int;

-- name: ListTestReports :many
SELECT r.id, r.category, r.created_at, r.tests, r.failed, r.skipped, r.duration_ms, r.omitted,
       coalesce(u.handle, '')::text AS uploaded_handle
FROM test_report r
LEFT JOIN users u ON u.id = r.uploaded_by
WHERE r.project_id = @project_id AND r.tx = @tx AND r.proposal_id IS NOT DISTINCT FROM sqlc.narg(proposal_id)::uuid
  AND r.rev = @rev
ORDER BY r.created_at DESC, r.id
LIMIT 50;

-- name: LatestTestTx :one
SELECT coalesce(max(tx), 0)::bigint FROM test_report WHERE project_id = @project_id;

-- name: ListFlakyTests :many
-- Pasó y falló sobre el mismo contenido (el mismo @N o la misma versión de propuesta) y categoría, en envíos distintos o al
-- repetirla dentro de uno. contents es en cuántos contenidos distintos le pasó. Solo se miran las que alguna vez no pasaron
-- (test_case_fallos) y, si keys no va vacío, solo esas.
WITH bad AS (
    SELECT DISTINCT b.key FROM test_case b
    WHERE b.project_id = @project_id AND b.status <= 2 AND (cardinality(@keys::text[]) = 0 OR b.key = ANY(@keys::text[]))),
per AS (
    SELECT r.category, c.key, max(c.suite) AS suite, max(c.class) AS class, max(c.name) AS name, max(c.path) AS path,
           max(c.line) AS line, max(r.created_at) AS seen, max(r.tx) AS tx
    FROM bad JOIN test_case c ON c.project_id = @project_id AND c.key = bad.key
    JOIN test_report r ON r.id = c.report_id
    GROUP BY r.category, c.key, r.tx, r.proposal_id, r.rev
    HAVING bool_or(c.status = 2) OR (bool_or(c.status <= 1) AND bool_or(c.status = 4)))
SELECT category, key, max(suite)::text AS suite, max(class)::text AS class, max(name)::text AS name, max(path)::text AS path,
       max(line)::integer AS line, count(*)::bigint AS contents, max(seen)::timestamptz AS last_seen, max(tx)::bigint AS last_tx
FROM per
GROUP BY category, key
ORDER BY contents DESC, last_seen DESC, category, key
LIMIT @lim::int;

-- name: CountTestSignalChanges :many
-- Cuántas pruebas fallan en cada @N, con lo último que se envió de cada una. Quien llama se queda con las parejas que pidió.
SELECT project_id, tx, (count(*) FILTER (WHERE status <= 1))::integer AS failed
FROM (SELECT DISTINCT ON (r.project_id, r.tx, r.category, c.key) r.project_id, r.tx, c.status
      FROM test_report r JOIN test_case c ON c.report_id = r.id
      WHERE r.project_id = ANY(@project_ids::uuid[]) AND r.tx = ANY(@txs::bigint[])
      ORDER BY r.project_id, r.tx, r.category, c.key, r.created_at DESC, r.id, c.status) x
GROUP BY project_id, tx;

-- name: CountTestSignalProposals :many
-- Lo mismo sobre la versión actual de cada propuesta.
SELECT project_id, number, (count(*) FILTER (WHERE status <= 1))::integer AS failed
FROM (SELECT DISTINCT ON (p.project_id, p.number, r.category, c.key) p.project_id, p.number, c.status
      FROM proposals p
      JOIN test_report r ON r.proposal_id = p.id AND r.rev = p.rev
      JOIN test_case c ON c.report_id = r.id
      WHERE r.project_id = ANY(@project_ids::uuid[]) AND p.number = ANY(@numbers::integer[])
      ORDER BY p.project_id, p.number, r.category, c.key, r.created_at DESC, r.id, c.status) x
GROUP BY project_id, number;
