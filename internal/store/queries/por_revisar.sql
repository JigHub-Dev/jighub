-- La cola de «qué me toca revisar» (internal/porrevisar). Todas reciben ya los proyectos que quien llama puede leer: aquí no se
-- mira ningún permiso.

-- name: ListMyAskedProposals :many
-- Propuestas abiertas en las que le pidieron revisar y no ha comentado ni opinado desde entonces; la petición más antigua primero.
SELECT sqlc.embed(p), r.created_at AS asked_at, coalesce(u.handle, '')::text AS asked_by
FROM proposal_review_requests r
JOIN proposals p ON p.project_id = r.project_id AND p.number = r.number AND p.state = 'open'
LEFT JOIN users u ON u.id = r.requested_by
WHERE r.user_id = sqlc.arg(me)::uuid AND r.project_id = ANY(sqlc.arg(project_ids)::uuid[])
  AND NOT EXISTS (SELECT 1 FROM conv_comments c WHERE c.project_id = r.project_id AND c.subject_kind = 'proposal' AND c.subject_key = (SELECT r.number::text)
          AND c.author_id = r.user_id AND c.role = 'comment' AND c.pending_by IS NULL AND c.deleted_at IS NULL AND c.created_at > r.created_at)
  AND NOT EXISTS (SELECT 1 FROM proposal_verdicts v WHERE v.proposal_id = p.id AND v.reviewer_id = r.user_id AND v.created_at > r.created_at)
ORDER BY r.created_at, p.id
LIMIT sqlc.arg(max_rows);

-- name: ListMyReviewedOpen :many
-- Propuestas abiertas y listas, de otras personas, que esa cuenta ya revisó (un veredicto suyo o un comentario de línea):
-- seen_rev es la última versión que miró, decision su última opinión en firme que sigue en pie ('' si no hay) y moved_at
-- cuándo llegó la versión actual. Las que se movieron hace más, primero. No salen las que ella subió, con el nombre de ahora o
-- con uno de antes (user_handles).
SELECT sqlc.embed(p), s.seen_rev, s.decision, rv.created_at AS moved_at
FROM (
  SELECT q.id,
    GREATEST(
      coalesce((SELECT max(v.rev) FROM proposal_verdicts v WHERE v.proposal_id = q.id AND v.reviewer_id = sqlc.arg(me)::uuid
                 AND v.closed_by IS DISTINCT FROM sqlc.arg(me)::uuid), 0),
      coalesce((SELECT max(c.anchor_tx) FROM conv_comments c WHERE c.project_id = q.project_id AND c.subject_kind = 'proposal'
                 AND c.subject_key = (SELECT q.number::text) AND c.author_id = sqlc.arg(me)::uuid AND c.anchor_tx IS NOT NULL
                 AND c.pending_by IS NULL AND c.deleted_at IS NULL), 0))::integer AS seen_rev,
    coalesce((SELECT v.verdict FROM proposal_verdicts v WHERE v.proposal_id = q.id AND v.reviewer_id = sqlc.arg(me)::uuid
               AND v.verdict <> 'comment' AND v.closed_at IS NULL ORDER BY v.created_at DESC, v.id LIMIT 1), '')::text AS decision
  FROM proposals q
  WHERE q.project_id = ANY(sqlc.arg(project_ids)::uuid[]) AND q.state = 'open' AND NOT q.draft
    AND q.author_id IS DISTINCT FROM sqlc.arg(me)::uuid AND q.responsible_id IS DISTINCT FROM sqlc.arg(me)::uuid
) s
JOIN proposals p ON p.id = s.id
JOIN proposal_revisions rv ON rv.proposal_id = p.id AND rv.rev = p.rev
WHERE s.seen_rev > 0
  AND NOT EXISTS (SELECT 1 FROM user_handles h WHERE h.user_id = sqlc.arg(me)::uuid AND h.handle = rv.by_name)
ORDER BY rv.created_at, p.id
LIMIT sqlc.arg(max_rows);

-- name: ListMyChangeReviewRequests :many
-- Cambios @N en los que le pidieron revisar y todavía esperan; la petición más antigua primero.
SELECT * FROM review_requests
WHERE project_id = ANY(sqlc.arg(project_ids)::uuid[]) AND state = 'pending'
  AND (requested_user_id = sqlc.arg(me)::uuid OR (requested_user_id IS NULL AND lower(requested_name) = lower(sqlc.arg(handle)::text)))
ORDER BY created_at, id
LIMIT sqlc.arg(max_rows);

-- name: ListProjectsWithEventsOfKind :many
-- En cuáles de esos proyectos hubo algún suceso de ese tipo desde entonces: solo a esos hace falta preguntarle a jig.
SELECT p.id FROM projects p
WHERE p.id = ANY(sqlc.arg(project_ids)::uuid[])
  AND EXISTS (SELECT 1 FROM events e WHERE e.project_id = p.id AND e.kind = sqlc.arg(kind)::text AND e.created_at > sqlc.arg(since)::timestamptz)
ORDER BY p.id
LIMIT sqlc.arg(max_rows);

-- name: ListDeploymentsAwaitingMe :many
-- Los despliegues que esperan el visto bueno y esta persona puede dar: no los pidió, no responde del agente que los pidió, no
-- dio ya el suyo y, si el entorno elige quién aprueba, está entre ellos. El permiso de aprobar lo mira quien llama.
SELECT d.id, d.project_id, d.tx, d.requested_by, d.note, d.created_at, e.name AS environment, d.environment_id,
    -- Si hay que mirar que quien aprueba no escribió lo que entra (deployments.WroteIncoming).
    (e.authors_excluded OR (d.requested_by_id IS NULL AND cardinality(d.responsible_ids) = 0))::boolean AS authors_excluded,
    -- Aprobarlo retira algo: es anterior a lo puesto, contado como en EnvironmentFloor. Quien aprueba tiene que verlo antes.
    (d.tx < COALESCE(GREATEST(
        (SELECT u.tx FROM (
            SELECT x.tx, x.finished_at AS at FROM deployments x WHERE x.project_id = d.project_id AND x.environment_id = d.environment_id AND x.state = 'correcto'
            UNION ALL
            SELECT m.tx, m.at FROM task_marks m WHERE m.project_id = d.project_id AND m.kind = 'deploy:' || e.name
        ) u ORDER BY u.at DESC LIMIT 1),
        (SELECT max(y.tx) FROM deployments y WHERE y.project_id = d.project_id AND y.environment_id = d.environment_id AND y.state = 'en_curso'),
        (SELECT max(r.tx) FROM task_runs r WHERE r.project_id = d.project_id AND r.environment = e.name AND r.state = 'running')
    ), 0))::boolean AS retires
FROM deployments d JOIN environments e ON e.id = d.environment_id
WHERE d.project_id = ANY(sqlc.arg(project_ids)::uuid[]) AND d.state = 'pedido' AND e.removed_at IS NULL
  AND NOT (sqlc.arg(me)::uuid = ANY(d.responsible_ids)) AND NOT (sqlc.arg(me)::uuid = ANY(d.approved_by_ids))
  AND d.requested_by_id IS DISTINCT FROM sqlc.arg(me)::uuid
  AND NOT EXISTS (SELECT 1 FROM users r WHERE r.id = d.requested_by_id AND r.responsible_user_id = sqlc.arg(me)::uuid)
  AND (cardinality(e.approver_ids) + cardinality(e.approver_team_ids) = 0 OR sqlc.arg(me)::uuid = ANY(e.approver_ids)
       OR EXISTS (SELECT 1 FROM team_members m WHERE m.team_id = ANY(e.approver_team_ids) AND m.user_id = sqlc.arg(me)::uuid))
ORDER BY d.created_at, d.id
LIMIT sqlc.arg(max_rows);
