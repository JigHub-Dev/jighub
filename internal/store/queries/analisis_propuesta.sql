-- Informes de análisis sobre una versión de propuesta (internal/analysis/proposal.go). El cerrojo es el de los del @N
-- (LockAnalysisProject).

-- name: DeleteProposalAnalysisOld :exec
-- Solo se guarda lo de la versión más nueva que tiene informes.
DELETE FROM analysis_proposal_report WHERE project_id = @project_id AND proposal_id = @proposal_id AND rev < @rev;

-- name: LatestProposalAnalysisRev :one
-- La versión anterior a @rev que tiene informes; 0 si ninguna.
SELECT coalesce(max(rev), 0)::integer FROM analysis_proposal_report
WHERE project_id = @project_id AND proposal_id = @proposal_id AND rev < @rev;

-- name: CountProposalAnalysisOthers :one
-- Cuántos informes tiene la versión sin contar el que se va a sustituir.
SELECT count(*) FROM analysis_proposal_report
WHERE project_id = @project_id AND proposal_id = @proposal_id AND rev = @rev
  AND NOT (kind = @kind AND tool = @tool AND category = @category);

-- name: UpsertProposalAnalysis :exec
INSERT INTO analysis_proposal_report (project_id, proposal_id, rev, kind, tool, category, uploaded_by, results, omitted,
    lines_total, lines_covered, bytes, data)
VALUES (@project_id, @proposal_id, @rev, @kind, @tool, @category, @uploaded_by, @results, @omitted, @lines_total,
    @lines_covered, @bytes, @data)
ON CONFLICT (proposal_id, rev, kind, tool, category) DO UPDATE SET uploaded_by = excluded.uploaded_by, created_at = now(),
    results = excluded.results, omitted = excluded.omitted, lines_total = excluded.lines_total,
    lines_covered = excluded.lines_covered, bytes = excluded.bytes, data = excluded.data;

-- name: PruneProposalAnalysis :exec
-- El tope por proyecto: se van los más viejos.
DELETE FROM analysis_proposal_report a
USING (SELECT v.proposal_id, v.rev, v.kind, v.tool, v.category,
              (sum(v.bytes) OVER (ORDER BY v.created_at DESC, v.proposal_id, v.rev, v.kind, v.tool, v.category))::bigint AS total
       FROM analysis_proposal_report v WHERE v.project_id = @project_id) x
WHERE a.project_id = @project_id AND a.proposal_id = x.proposal_id AND a.rev = x.rev AND a.kind = x.kind
  AND a.tool = x.tool AND a.category = x.category AND x.total > sqlc.arg(max_bytes)::bigint;

-- name: ListProposalAnalysis :many
SELECT r.kind, r.tool, r.category, r.created_at, r.results, r.omitted, r.lines_total, r.lines_covered, r.data,
       coalesce(u.handle, '')::text AS uploaded_handle
FROM analysis_proposal_report r
LEFT JOIN users u ON u.id = r.uploaded_by
WHERE r.project_id = @project_id AND r.proposal_id = @proposal_id AND r.rev = @rev
ORDER BY r.kind, r.tool, r.category;

-- name: ListProposalAnalysisDismissed :many
-- Los descartes del proyecto (hay tope): lo descartado en un @N tampoco se enseña en una propuesta.
SELECT tool, category, fingerprint FROM analysis_dismissal WHERE project_id = @project_id;
