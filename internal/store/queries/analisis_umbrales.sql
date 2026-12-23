-- Umbrales de análisis en las propuestas (internal/analysis/umbrales.go, docs/diseno/RESULTADOS-DE-ANALISIS.md).

-- name: ListAnalysisThresholds :many
SELECT kind, tool, level, min_coverage, blocks, trunk FROM analysis_threshold
WHERE project_id = @project_id ORDER BY kind DESC, tool;

-- name: UpsertAnalysisThreshold :exec
INSERT INTO analysis_threshold (project_id, kind, tool, level, min_coverage, blocks, trunk)
VALUES (@project_id, @kind, @tool, @level, @min_coverage, @blocks, @trunk)
ON CONFLICT (project_id, kind, tool) DO UPDATE SET
    level = EXCLUDED.level, min_coverage = EXCLUDED.min_coverage, blocks = EXCLUDED.blocks, trunk = EXCLUDED.trunk, updated_at = now();

-- name: DeleteAnalysisThreshold :execrows
DELETE FROM analysis_threshold WHERE project_id = @project_id AND kind = @kind AND tool = @tool;

-- name: ListAnalysisBaselineFingerprints :many
-- Las huellas del informe vigente del tronco principal de esa herramienta y categoría: lo que una propuesta no trae de nuevo.
SELECT DISTINCT f.fingerprint FROM analysis_finding f
WHERE f.project_id = @project_id AND f.report_id = (
    SELECT r.id FROM analysis_report r
    WHERE r.project_id = @project_id AND r.kind = 'sarif' AND r.tool = @tool AND r.category = @category
    ORDER BY r.tx DESC, r.created_at DESC LIMIT 1);

-- name: ListAnalysisThresholdProposals :many
-- De las parejas de project_ids y numbers (se cruzan: quien llama se queda con las que pidió), las propuestas abiertas de
-- proyectos que piden algún umbral.
SELECT p.id, p.project_id, p.number, p.rev FROM proposals p
WHERE p.project_id = ANY(@project_ids::uuid[]) AND p.number = ANY(@numbers::integer[]) AND p.state = 'open'
  AND EXISTS (SELECT 1 FROM analysis_threshold t WHERE t.project_id = p.project_id);
