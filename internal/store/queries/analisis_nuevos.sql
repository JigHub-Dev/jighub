-- name: ListAnalysisNewFindings :many
-- De los resultados pedidos, los que el informe anterior de su herramienta y categoría (el del @N más alto por debajo del suyo)
-- no traía. Sin informe anterior no sale ninguno: no hay con qué comparar.
SELECT f.id FROM analysis_finding f
JOIN analysis_report r ON r.id = f.report_id
JOIN LATERAL (
    SELECT o.id FROM analysis_report o
    WHERE o.project_id = @project_id AND o.kind = 'sarif' AND o.tool = r.tool AND o.category = r.category AND o.tx < r.tx
    ORDER BY o.tx DESC LIMIT 1) p ON true
WHERE f.project_id = @project_id AND f.id = ANY(@ids::uuid[])
    AND NOT EXISTS (SELECT 1 FROM analysis_finding x
        WHERE x.project_id = @project_id AND x.report_id = p.id AND x.fingerprint = f.fingerprint);
