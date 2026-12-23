-- La señal de análisis de la cola de revisión (internal/porrevisar/analisis.go): cuántos resultados de SARIF hay en lo que se
-- pide revisar. Solo cuentas, nunca textos del informe. grave es crítico o alto (rank <= 1). Lo descartado no cuenta.

-- name: CountAnalysisSignalChanges :many
-- Los resultados nuevos de cada @N: los que no traía el informe anterior de la misma herramienta y categoría.
SELECT r.project_id, r.tx, count(*)::integer AS open_count,
       (count(*) FILTER (WHERE f.rank <= 1))::integer AS grave_count
FROM analysis_report r
JOIN analysis_finding f ON f.report_id = r.id
WHERE r.project_id = ANY(@project_ids::uuid[]) AND r.tx = ANY(@txs::bigint[]) AND r.kind = 'sarif'
  AND NOT EXISTS (SELECT 1 FROM analysis_dismissal d WHERE d.project_id = r.project_id AND d.tool = r.tool
      AND d.category = r.category AND d.fingerprint = f.fingerprint)
  AND NOT EXISTS (SELECT 1 FROM analysis_finding bf WHERE bf.fingerprint = f.fingerprint AND bf.report_id = (
      SELECT br.id FROM analysis_report br WHERE br.project_id = r.project_id AND br.kind = 'sarif' AND br.tool = r.tool
          AND br.category = r.category AND br.tx < r.tx
      ORDER BY br.tx DESC LIMIT 1))
GROUP BY r.project_id, r.tx;

-- name: CountAnalysisSignalProposals :many
-- Los resultados en los archivos de la versión actual de cada propuesta. project_ids y numbers se cruzan: quien llama se queda
-- con las parejas que pidió.
SELECT p.project_id, p.number, count(*)::integer AS open_count,
       (count(*) FILTER (WHERE f.rank <= 1))::integer AS grave_count
FROM proposals p
JOIN analysis_proposal_report r ON r.proposal_id = p.id AND r.rev = p.rev AND r.kind = 'sarif'
CROSS JOIN LATERAL jsonb_to_recordset(r.data -> 'results') AS f(fingerprint text, rank smallint)
WHERE r.project_id = ANY(@project_ids::uuid[]) AND p.number = ANY(@numbers::integer[])
  AND NOT EXISTS (SELECT 1 FROM analysis_dismissal d WHERE d.project_id = r.project_id AND d.tool = r.tool
      AND d.category = r.category AND d.fingerprint = f.fingerprint)
GROUP BY p.project_id, p.number;
