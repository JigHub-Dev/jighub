-- Métricas de revisión y de reglas saltadas (docs/diseno/ESTADISTICAS.md, «Revisión»; internal/estadisticas/revision_metricas.go).
-- Todo se lee de lo que ya se guarda. Las horas van en milisegundos y uuid.Nil es «no consta».

-- Cada @N entrado en principal desde `desde`, con lo que se saltó para entrar. Los choques de número tras volver atrás el
-- tronco se evitan mirando el motivo de «sin check» solo a una hora de la entrada.
-- name: MetricasRevisionLands :many
SELECT t.tx::bigint AS tx,
    (extract(epoch FROM t.landed_at) * 1000)::bigint AS entrado_ms,
    EXISTS (SELECT 1 FROM freeze_windows w WHERE w.project_id = t.project_id AND w.trunk IN ('', 'principal')
        AND t.landed_at >= w.starts_at AND t.landed_at < least(w.ends_at, coalesce(w.cancelled_at, w.ends_at)))::boolean AS congelado,
    EXISTS (SELECT 1 FROM land_check_skips s WHERE s.project_id = t.project_id AND s.tx = t.tx
        AND s.seen_ms BETWEEN (extract(epoch FROM t.landed_at) * 1000)::bigint - 3600000
            AND (extract(epoch FROM t.landed_at) * 1000)::bigint + 3600000)::boolean AS sin_check
FROM trunk_index t
WHERE t.project_id = sqlc.arg(project_id)::uuid AND t.kind = 'land' AND t.landed_at >= sqlc.arg(desde)::timestamptz
ORDER BY t.tx DESC LIMIT sqlc.arg(tope)::int;

-- La cuenta de cada @N y si es un agente.
-- name: MetricasRevisionAutores :many
SELECT a.tx::bigint AS tx, u.id::uuid AS autor_id, (u.kind = 'agent')::boolean AS agente
FROM change_authors a
JOIN users u ON u.id = a.author_id
WHERE a.project_id = sqlc.arg(project_id)::uuid AND a.tx = ANY(sqlc.arg(txs)::bigint[]);

-- Las revisiones tras entrar (ok o reparo) de esos @N.
-- name: MetricasRevisionNotas :many
SELECT r.tx::bigint AS tx,
    (extract(epoch FROM r.created_at) * 1000)::bigint AS ms,
    coalesce(r.reviewer_id, '00000000-0000-0000-0000-000000000000'::uuid)::uuid AS revisor_id,
    (r.reviewer_kind = 'agent' OR coalesce(u.kind, '') = 'agent')::boolean AS agente
FROM land_reviews r
LEFT JOIN users u ON u.id = r.reviewer_id
WHERE r.project_id = sqlc.arg(project_id)::uuid AND r.tx = ANY(sqlc.arg(txs)::bigint[]) AND r.withdrawn_at IS NULL;

-- Las propuestas abiertas desde `desde` y las que entraron como alguno de esos @N.
-- name: MetricasRevisionPropuestas :many
SELECT p.id::uuid AS id,
    coalesce(p.author_id, '00000000-0000-0000-0000-000000000000'::uuid)::uuid AS autor_id,
    (p.author_kind = 'agent' OR coalesce(u.kind, '') = 'agent')::boolean AS agente,
    (extract(epoch FROM p.created_at) * 1000)::bigint AS creada_ms,
    coalesce((extract(epoch FROM p.merged_at) * 1000)::bigint, 0)::bigint AS unida_ms,
    coalesce(p.merged_tx, 0)::bigint AS unida_tx,
    (p.trunk = 'principal')::boolean AS en_principal
FROM proposals p
LEFT JOIN users u ON u.id = p.author_id
WHERE p.project_id = sqlc.arg(project_id)::uuid
    AND (p.created_at >= sqlc.arg(desde)::timestamptz OR p.merged_tx = ANY(sqlc.arg(txs)::bigint[]))
ORDER BY p.created_at DESC LIMIT sqlc.arg(tope)::int;

-- Los veredictos de esas propuestas, también los retirados o descartados: alguien las miró.
-- name: MetricasRevisionVeredictos :many
SELECT v.proposal_id::uuid AS proposal_id,
    v.reviewer_id::uuid AS revisor_id,
    (u.kind = 'agent')::boolean AS agente,
    (v.verdict = 'approve')::boolean AS aprueba,
    (extract(epoch FROM v.created_at) * 1000)::bigint AS ms
FROM proposal_verdicts v
JOIN users u ON u.id = v.reviewer_id
WHERE v.project_id = sqlc.arg(project_id)::uuid AND v.proposal_id = ANY(sqlc.arg(ids)::uuid[]);

-- Pases de congelación concedidos y esperas de despliegue saltadas desde `desde`.
-- name: MetricasRevisionSaltos :one
SELECT
    (SELECT count(*) FROM freeze_passes f WHERE f.project_id = sqlc.arg(project_id)::uuid AND NOT f.pending
        AND f.created_at >= sqlc.arg(desde)::timestamptz)::bigint AS pases,
    (SELECT count(*) FROM deployments d WHERE d.project_id = sqlc.arg(project_id)::uuid
        AND d.skipped_at >= sqlc.arg(desde)::timestamptz)::bigint AS esperas;

-- Las propuestas abiertas y listas, las más antiguas primero, con cuándo llegó su versión actual (revision_esperas.go).
-- name: MetricasEsperaPropuestas :many
SELECT p.id::uuid AS id,
    p.number::int AS numero,
    p.title::text AS titulo,
    p.author_name::text AS autor,
    (p.author_kind = 'agent')::boolean AS agente,
    coalesce(p.author_id, '00000000-0000-0000-0000-000000000000'::uuid)::uuid AS autor_id,
    p.rev::int AS rev,
    (extract(epoch FROM p.created_at) * 1000)::bigint AS creada_ms,
    coalesce((extract(epoch FROM r.created_at) * 1000)::bigint, 0)::bigint AS version_ms,
    (p.pending_approval IS NOT NULL)::boolean AS retenida,
    coalesce((extract(epoch FROM p.pending_at) * 1000)::bigint, 0)::bigint AS retenida_ms
FROM proposals p
LEFT JOIN proposal_revisions r ON r.proposal_id = p.id AND r.rev = p.rev
WHERE p.project_id = sqlc.arg(project_id)::uuid AND p.state = 'open' AND NOT p.draft
ORDER BY p.created_at, p.number LIMIT sqlc.arg(tope)::int;

-- Las revisiones pedidas y sin contestar de esas propuestas: la misma regla que ListProposalReviewRequests.
-- name: MetricasEsperaPedidas :many
SELECT r.number::int AS numero,
    u.handle::text AS revisor,
    (u.kind = 'agent')::boolean AS agente,
    (extract(epoch FROM r.created_at) * 1000)::bigint AS ms
FROM proposal_review_requests r
JOIN users u ON u.id = r.user_id
WHERE r.project_id = sqlc.arg(project_id)::uuid AND r.number = ANY(sqlc.arg(numeros)::int[])
    AND NOT EXISTS (SELECT 1 FROM conv_comments c WHERE c.project_id = r.project_id AND c.subject_kind = 'proposal' AND c.subject_key = (SELECT r.number::text)
        AND c.author_id = r.user_id AND c.role = 'comment' AND c.pending_by IS NULL AND c.deleted_at IS NULL AND c.created_at > r.created_at)
    AND NOT EXISTS (SELECT 1 FROM proposal_verdicts v JOIN proposals p ON p.id = v.proposal_id
        WHERE p.project_id = r.project_id AND p.number = r.number AND v.reviewer_id = r.user_id AND v.created_at > r.created_at)
ORDER BY r.number, r.created_at, u.handle;
