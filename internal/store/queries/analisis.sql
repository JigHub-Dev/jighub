-- Resultados de análisis (internal/analysis, docs/diseno/RESULTADOS-DE-ANALISIS.md): los informes SARIF y de cobertura que
-- jighub recibe sobre un @N.

-- name: LockAnalysisProject :exec
-- Un envío a la vez por proyecto: los topes y el «sustituye al anterior» se deciden con la lista quieta.
SELECT pg_advisory_xact_lock(hashtextextended('jighub-analysis:' || sqlc.arg(project_id)::uuid::text, 0));

-- name: LockAnalysisLinked :one
-- El proyecto sigue siendo el mismo de jig mientras se escribe: desligarlo o ponerlo en duda espera, y si ya pasó, no hay fila.
SELECT jigd_project FROM projects
WHERE id = @project_id AND jigd_doubt_ms IS NULL AND jigd_unlinked_name IS NULL FOR SHARE;

-- name: ListAnalysisReports :many
-- Todos los del proyecto (son pocos: hay tope), del envío más nuevo al más viejo.
SELECT r.id, r.tx, r.kind, r.tool, r.category, r.created_at, r.results, r.omitted, r.unplaced, r.lines_total, r.lines_covered,
       r.bytes, coalesce(u.handle, '')::text AS uploaded_handle
FROM analysis_report r
LEFT JOIN users u ON u.id = r.uploaded_by
WHERE r.project_id = @project_id
ORDER BY r.created_at DESC, r.id;

-- name: DeleteAnalysisSlot :execrows
DELETE FROM analysis_report
WHERE project_id = @project_id AND tx = @tx AND kind = @kind AND tool = @tool AND category = @category;

-- name: DeleteAnalysisReport :execrows
DELETE FROM analysis_report WHERE project_id = @project_id AND id = @id;

-- name: InsertAnalysisReport :one
INSERT INTO analysis_report (project_id, tx, kind, tool, category, uploaded_by, results, omitted, unplaced, lines_total,
    lines_covered, bytes)
VALUES (@project_id, @tx, @kind, @tool, @category, @uploaded_by, @results, @omitted, @unplaced, @lines_total,
    @lines_covered, @bytes)
RETURNING id;

-- name: InsertAnalysisFindings :exec
-- Los resultados de un informe, de una vez (rows es un arreglo json). No es COPY: la tabla tiene seguridad por filas.
INSERT INTO analysis_finding (report_id, project_id, rank, fingerprint, rule_id, rule_name, help, help_url, level, severity,
    security, path, line, end_line, message)
SELECT @report_id::uuid, @project_id::uuid, r.rank, r.fingerprint, r.rule_id, r.rule_name, r.help, r.help_url, r.level,
       r.severity, r.security, r.path, r.line, r.end_line, r.message
FROM jsonb_to_recordset(@rows::jsonb) AS r(rank smallint, fingerprint text, rule_id text, rule_name text, help text,
    help_url text, level text, severity text, security boolean, path text, line integer, end_line integer, message text);

-- name: InsertAnalysisCoverage :exec
INSERT INTO analysis_coverage (report_id, project_id, path, lines_total, lines_covered, hit, miss)
SELECT @report_id::uuid, @project_id::uuid, r.path, r.lines_total, r.lines_covered,
       ARRAY(SELECT jsonb_array_elements_text(r.hit)::integer), ARRAY(SELECT jsonb_array_elements_text(r.miss)::integer)
FROM jsonb_to_recordset(@rows::jsonb) AS r(path text, lines_total integer, lines_covered integer, hit jsonb, miss jsonb);

-- name: ListAnalysisFindings :many
-- Los resultados de esos informes, lo más grave primero. paths vacío: cualquier ruta; lstate: open, dismissed o all.
-- after_id: el último de la página anterior.
SELECT f.id, f.report_id, f.rule_id, f.rule_name, f.help, f.help_url, f.level, f.severity, f.security, f.path, f.line,
       f.end_line, f.message, r.tx, r.tool, r.category,
       coalesce(d.reason, '')::text AS dismiss_reason, d.dismissed_at, coalesce(u.handle, '')::text AS dismissed_handle,
       coalesce(c.cause, '')::text AS dismiss_cause
FROM analysis_finding f
JOIN analysis_report r ON r.id = f.report_id
LEFT JOIN analysis_dismissal d ON d.project_id = f.project_id AND d.tool = r.tool AND d.category = r.category
    AND d.fingerprint = f.fingerprint
LEFT JOIN users u ON u.id = d.dismissed_by
LEFT JOIN analysis_dismissal_cause c ON c.project_id = d.project_id AND c.tool = d.tool AND c.category = d.category
    AND c.fingerprint = d.fingerprint
WHERE f.project_id = @project_id AND f.report_id = ANY(@report_ids::uuid[])
  AND (@lstate::text = 'all' OR (@lstate::text = 'open' AND d.fingerprint IS NULL)
       OR (@lstate::text = 'dismissed' AND d.fingerprint IS NOT NULL))
  AND (cardinality(@paths::text[]) = 0 OR f.path = ANY(@paths::text[]))
  AND (@level::text = '' OR f.level = @level::text)
  AND (@severity::text = '' OR f.severity = @severity::text)
  AND (NOT @only_security::boolean OR f.security)
  AND (sqlc.narg(after_id)::uuid IS NULL OR (f.rank, f.path, f.line, f.id) >
       (SELECT a.rank, a.path, a.line, a.id FROM analysis_finding a
        WHERE a.project_id = @project_id AND a.id = sqlc.narg(after_id)::uuid))
ORDER BY f.rank, f.path, f.line, f.id
LIMIT @lim::int;

-- name: CountAnalysisFindings :one
SELECT count(*) FILTER (WHERE d.fingerprint IS NULL) AS open_count,
       count(*) FILTER (WHERE d.fingerprint IS NOT NULL) AS dismissed_count
FROM analysis_finding f
JOIN analysis_report r ON r.id = f.report_id
LEFT JOIN analysis_dismissal d ON d.project_id = f.project_id AND d.tool = r.tool AND d.category = r.category
    AND d.fingerprint = f.fingerprint
WHERE f.project_id = @project_id AND f.report_id = ANY(@report_ids::uuid[])
  AND (cardinality(@paths::text[]) = 0 OR f.path = ANY(@paths::text[]));

-- name: ListAnalysisFindingsWithFingerprint :many
-- Cuáles de esos resultados tienen esa huella.
SELECT id FROM analysis_finding
WHERE project_id = @project_id AND fingerprint = @fingerprint AND id = ANY(@ids::uuid[]);

-- name: GetAnalysisFinding :one
SELECT f.fingerprint, f.rule_id, f.path, r.tool, r.category, f.rank
FROM analysis_finding f
JOIN analysis_report r ON r.id = f.report_id
WHERE f.project_id = @project_id AND f.id = @id;

-- name: CountAnalysisDismissals :one
SELECT count(*) FROM analysis_dismissal WHERE project_id = @project_id;

-- name: DismissAnalysisFinding :execrows
INSERT INTO analysis_dismissal (project_id, tool, category, fingerprint, reason, dismissed_by)
VALUES (@project_id, @tool, @category, @fingerprint, @reason, @dismissed_by)
ON CONFLICT (project_id, tool, category, fingerprint) DO NOTHING;

-- name: ReopenAnalysisFinding :execrows
DELETE FROM analysis_dismissal
WHERE project_id = @project_id AND tool = @tool AND category = @category AND fingerprint = @fingerprint;

-- name: GetAnalysisSettings :one
SELECT gate_severity, gate_coverage, notify, gate_all FROM analysis_settings WHERE project_id = @project_id;

-- name: UpsertAnalysisSettings :exec
INSERT INTO analysis_settings (project_id, gate_severity, gate_coverage, notify, gate_all)
VALUES (@project_id, @gate_severity, @gate_coverage, @notify, @gate_all)
ON CONFLICT (project_id) DO UPDATE SET
    gate_severity = EXCLUDED.gate_severity, gate_coverage = EXCLUDED.gate_coverage, notify = EXCLUDED.notify,
    gate_all = EXCLUDED.gate_all, updated_at = now();

-- name: CountAnalysisAtRank :one
-- Los resultados abiertos de ese @N tan graves como max_rank o más (0 es lo más grave). Sin all_open, solo los que no traía el
-- informe de la misma herramienta y categoría de base_tx (0: ninguno, todos son nuevos).
SELECT count(*) FROM analysis_finding f
JOIN analysis_report r ON r.id = f.report_id
LEFT JOIN analysis_dismissal d ON d.project_id = f.project_id AND d.tool = r.tool AND d.category = r.category
    AND d.fingerprint = f.fingerprint
WHERE f.project_id = @project_id AND r.tx = @tx AND f.rank <= @max_rank::smallint AND d.fingerprint IS NULL
    AND (@tool::text = '' OR lower(r.tool) = lower(@tool::text))
    AND (@all_open::boolean OR NOT EXISTS (
        SELECT 1 FROM analysis_report br JOIN analysis_finding bf ON bf.report_id = br.id
        WHERE br.project_id = @project_id AND br.kind = 'sarif' AND br.tx = @base_tx::bigint AND br.tool = r.tool
            AND br.category = r.category AND bf.fingerprint = f.fingerprint));

-- name: LastGreenBefore :one
-- El @N más alto anterior a tx cuya última corrida vista del verificador salió bien; 0 si no hay.
SELECT COALESCE(max(g.tip), 0)::bigint FROM (
    SELECT DISTINCT ON (v.tip) v.tip, v.ok FROM verify_runs v
    WHERE v.project_id = @project_id AND v.tip < @tx::bigint ORDER BY v.tip, v.run_ms DESC) g
WHERE g.ok;

-- name: ListAnalysisLeftBehind :many
-- Las huellas abiertas del informe que este envío deja atrás: el de ese @N, herramienta y categoría o, si no lo hay y ninguno es
-- de un @N más alto, el anterior.
SELECT DISTINCT f.fingerprint FROM analysis_finding f
WHERE f.project_id = @project_id
    AND f.report_id = (
        SELECT o.id FROM analysis_report o
        WHERE o.project_id = @project_id AND o.kind = 'sarif' AND o.tool = @tool AND o.category = @category AND o.tx <= @tx
            AND (o.tx = @tx OR NOT EXISTS (SELECT 1 FROM analysis_report n WHERE n.project_id = @project_id AND n.kind = 'sarif'
                AND n.tool = @tool AND n.category = @category AND n.tx > @tx))
        ORDER BY o.tx DESC LIMIT 1)
    AND NOT EXISTS (SELECT 1 FROM analysis_dismissal d WHERE d.project_id = @project_id AND d.tool = @tool
        AND d.category = @category AND d.fingerprint = f.fingerprint);

-- name: CountAnalysisAlertBatches :one
-- Las tandas de aviso del último día: lo apuntado en una misma transacción lleva la misma hora.
SELECT count(DISTINCT created_at) FROM analysis_alerted
WHERE project_id = @project_id AND created_at > now() - interval '24 hours';

-- name: MarkAnalysisAlerts :many
-- Apunta los hallazgos de seguridad graves y abiertos de esos informes y devuelve solo los que no estaban.
INSERT INTO analysis_alerted (project_id, tool, fingerprint, rank)
SELECT DISTINCT ON (r.tool, f.fingerprint) f.project_id, r.tool, f.fingerprint, f.rank
FROM analysis_finding f
JOIN analysis_report r ON r.id = f.report_id
WHERE f.project_id = @project_id AND f.report_id = ANY(@report_ids::uuid[]) AND f.security AND f.rank <= 1
  AND NOT EXISTS (SELECT 1 FROM analysis_dismissal d WHERE d.project_id = f.project_id AND d.tool = r.tool
      AND d.category = r.category AND d.fingerprint = f.fingerprint)
ORDER BY r.tool, f.fingerprint, f.rank
ON CONFLICT (project_id, tool, fingerprint) DO NOTHING
RETURNING tool, rank;

-- name: PruneAnalysisAlerts :exec
-- Deja los `keep` apuntados más recientes del proyecto.
DELETE FROM analysis_alerted a
WHERE a.project_id = @project_id AND (a.tool, a.fingerprint) IN (
    SELECT o.tool, o.fingerprint FROM analysis_alerted o WHERE o.project_id = @project_id
    ORDER BY o.created_at DESC, o.tool, o.fingerprint OFFSET @keep::int);

-- name: ListAnalysisCoverage :many
-- La cobertura por archivo de esos informes. worst: primero lo que más líneas deja sin cubrir; si no, por ruta.
SELECT c.report_id, c.path, c.lines_total, c.lines_covered, c.hit, c.miss, r.tx, r.tool, r.category
FROM analysis_coverage c
JOIN analysis_report r ON r.id = c.report_id
WHERE c.project_id = @project_id AND c.report_id = ANY(@report_ids::uuid[])
  AND (cardinality(@paths::text[]) = 0 OR c.path = ANY(@paths::text[]))
ORDER BY (CASE WHEN @worst::boolean THEN c.lines_total - c.lines_covered ELSE 0 END) DESC, c.path, c.report_id
LIMIT @lim::int OFFSET @skip::int;

-- name: SetAnalysisDismissalCause :exec
INSERT INTO analysis_dismissal_cause (project_id, tool, category, fingerprint, cause)
VALUES (@project_id, @tool, @category, @fingerprint, @cause)
ON CONFLICT (project_id, tool, category, fingerprint) DO UPDATE SET cause = excluded.cause;

-- name: DeleteAnalysisDismissalCause :exec
DELETE FROM analysis_dismissal_cause
WHERE project_id = @project_id AND tool = @tool AND category = @category AND fingerprint = @fingerprint;
