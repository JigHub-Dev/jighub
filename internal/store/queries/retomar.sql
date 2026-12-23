-- «Retomar» (internal/api/retomar.go, docs/diseno/RETOMAR.md): lo que un agente tenía a medias, en todos sus proyectos. Quien
-- llama ya filtró `projects` por lo que puede ver y donde es miembro.

-- name: ResumeProjects :many
-- Dónde puede tener algo: donde alguna de esas cuentas tiene rol (propio o por equipo) o es de la organización. Primero lo
-- del rol (`direct`), que es donde trabaja.
SELECT p.id, (EXISTS (SELECT 1 FROM project_roles_live r WHERE r.project_id = p.id AND r.user_id = ANY(sqlc.arg(users)::uuid[]))
    OR EXISTS (SELECT 1 FROM project_roles_live r JOIN team_reach t ON t.team_id = r.team_id WHERE r.project_id = p.id AND t.user_id = ANY(sqlc.arg(users)::uuid[])))::boolean AS direct
FROM projects p
WHERE EXISTS (SELECT 1 FROM project_roles_live r WHERE r.project_id = p.id AND r.user_id = ANY(sqlc.arg(users)::uuid[]))
   OR EXISTS (SELECT 1 FROM project_roles_live r JOIN team_reach t ON t.team_id = r.team_id WHERE r.project_id = p.id AND t.user_id = ANY(sqlc.arg(users)::uuid[]))
   OR EXISTS (SELECT 1 FROM org_members m WHERE m.org_id = p.org_id AND m.user_id = ANY(sqlc.arg(users)::uuid[]))
ORDER BY direct DESC, p.id
LIMIT sqlc.arg(max_rows)::int;

-- name: ResumeQueue :many
SELECT q.project_id, i.number, i.title, q.priority::int AS priority, q.taken_at, q.expires_at, q.progress_done, q.progress_remaining, q.progress_where,
    EXISTS (SELECT 1 FROM issue_land_links l WHERE l.issue_project_id = i.project_id AND l.issue_number = i.number AND l.rel = 'fixes' AND l.state = 'pending')::boolean AS awaiting
FROM issue_queue q JOIN issues i ON i.id = q.issue_id
WHERE q.project_id = ANY(sqlc.arg(projects)::uuid[]) AND q.holder_owner = sqlc.arg(owner)::uuid AND lower(q.holder) = lower(sqlc.arg(agent)::text)
  AND i.state = 'open'
ORDER BY q.expires_at, i.number
LIMIT sqlc.arg(max_rows)::int;

-- name: ResumeLost :many
-- Lo que tenía y ya no: caducado, retirado por una persona o revertido. Solo para una cuenta de agente, cuyo nombre es suyo.
SELECT a.project_id, i.number, i.title, a.outcome, a.ended_at
FROM issue_queue_attempts a JOIN issues i ON i.id = a.issue_id
WHERE a.project_id = ANY(sqlc.arg(projects)::uuid[]) AND lower(a.agent) = lower(sqlc.arg(agent)::text)
  AND a.outcome <> 'soltado' AND a.ended_at > sqlc.arg(since)::timestamptz
ORDER BY a.ended_at DESC
LIMIT sqlc.arg(max_rows)::int;

-- name: ResumeQuestions :many
-- Lo que espera y lo contestado, caducado o corregido desde `since`; lo contestado y lo corregido primero.
SELECT q.id, q.project_id, q.question, q.path, q.state, q.answer, q.blocked, q.created_at, q.expires_at, q.closed_at, q.fallback,
    COALESCE(i.number, 0)::integer AS number, COALESCE(u.handle::text, '')::text AS answered_handle
FROM agent_questions q
LEFT JOIN issues i ON i.id = q.issue_id AND i.project_id = q.project_id
LEFT JOIN users u ON u.id = q.answered_by
WHERE q.project_id = ANY(sqlc.arg(projects)::uuid[]) AND q.owner = sqlc.arg(owner)::uuid AND lower(q.agent) = lower(sqlc.arg(agent)::text)
  AND (q.state = 'waiting' OR (q.state IN ('answered', 'expired') AND q.closed_at > sqlc.arg(since)::timestamptz)
       OR (q.state = 'expired' AND q.answer <> '' AND q.reviewed_at > sqlc.arg(since)::timestamptz))
ORDER BY (q.answer = ''), q.created_at DESC
LIMIT sqlc.arg(max_rows)::int;

-- name: ResumeReverts :many
-- Sus cambios revertidos desde `since`. «Suyos» es lo que change_authors atribuye a la cuenta `author`; con `lane`, además,
-- solo los entrados con ese nombre (el token de una persona lo usan varios agentes).
SELECT r.project_id, r.tx, o.tx AS of_tx, o.motive, r.motive AS revert_motive, r.landed_at AS reverted_at
FROM trunk_index r
JOIN trunk_index o ON o.project_id = r.project_id AND o.tx = r.of_tx
JOIN change_authors a ON a.project_id = o.project_id AND a.tx = o.tx
WHERE r.project_id = ANY(sqlc.arg(projects)::uuid[]) AND r.kind = 'revert' AND r.landed_at > sqlc.arg(since)::timestamptz
  AND a.author_id = sqlc.arg(author)::uuid
  AND (sqlc.arg(lane)::text = '' OR lower(split_part(o.agent, '/', 1)) = lower(sqlc.arg(lane)::text))
ORDER BY r.landed_at DESC
LIMIT sqlc.arg(max_rows)::int;

-- name: ResumeDeployments :many
-- Lo que pidió y sigue abierto, y lo que le rechazaron desde `since`.
SELECT d.id, d.project_id, e.name::text AS environment, d.tx, d.state, d.rollback, d.created_at
FROM deployments d JOIN environments e ON e.id = d.environment_id
WHERE d.project_id = ANY(sqlc.arg(projects)::uuid[]) AND d.requested_by_id = sqlc.arg(account)::uuid
  AND (d.state IN ('pedido', 'autorizado', 'en_curso') OR (d.state = 'rechazado' AND d.finished_at > sqlc.arg(since)::timestamptz))
ORDER BY d.created_at DESC
LIMIT sqlc.arg(max_rows)::int;

-- name: ResumeTaskAsks :many
-- Las tareas que pidió y esperan la aprobación de una persona (la marca se quita al decidir).
SELECT project_id, task, tx, at FROM task_marks
WHERE project_id = ANY(sqlc.arg(projects)::uuid[]) AND kind = 'pide:' || sqlc.arg(user_id)::uuid::text
ORDER BY at DESC
LIMIT sqlc.arg(max_rows)::int;

-- name: ResumeIncidents :many
SELECT project_id, incident_id, claimed_at, trunk FROM incident_owners
WHERE project_id = ANY(sqlc.arg(projects)::uuid[]) AND user_id = sqlc.arg(user_id)::uuid
ORDER BY claimed_at DESC
LIMIT sqlc.arg(max_rows)::int;

-- name: ResumeTouched :many
-- Las rutas que tocaron esos cambios, para elegir las notas que vienen al caso.
SELECT DISTINCT path FROM path_touch
WHERE project_id = sqlc.arg(project_id) AND tx = ANY(sqlc.arg(txs)::bigint[])
ORDER BY path
LIMIT 200;

-- name: ResumeConcerns :many
-- Los reparos abiertos sobre sus cambios. «Suyos», como en ResumeReverts. `answered`: esa cuenta ya escribió en la conversación
-- del cambio después del reparo; con `lane` (el token de una persona) no se puede saber si escribió el agente o ella.
SELECT r.id::uuid AS id, r.project_id, r.tx, t.motive, r.reviewer_name, r.body, r.created_at,
    (sqlc.arg(lane)::text = '' AND EXISTS (SELECT 1 FROM conv_comments c WHERE c.project_id = r.project_id AND c.subject_kind = 'land'
        AND c.subject_key = r.tx::text AND c.author_id = sqlc.arg(author)::uuid AND c.role = 'comment' AND c.pending_by IS NULL
        AND c.deleted_at IS NULL AND c.created_at > r.created_at))::boolean AS answered
FROM land_reviews r
JOIN trunk_index t ON t.project_id = r.project_id AND t.tx = r.tx
JOIN change_authors a ON a.project_id = r.project_id AND a.tx = r.tx
WHERE r.project_id = ANY(sqlc.arg(projects)::uuid[]) AND r.state = 'concern' AND r.resolved_at IS NULL
  AND a.author_id = sqlc.arg(author)::uuid
  AND (sqlc.arg(lane)::text = '' OR lower(split_part(t.agent, '/', 1)) = lower(sqlc.arg(lane)::text))
ORDER BY r.created_at DESC
LIMIT sqlc.arg(max_rows)::int;

-- name: ResumeThreads :many
-- Los hilos sin resolver de sus cambios con algo nuevo desde `since` y, para una cuenta de agente, sin contestar: ni el último
-- mensaje es suyo ni ha escrito después en la conversación de ese cambio.
SELECT c.id::uuid AS id, c.project_id, t.tx, t.motive, COALESCE(c.anchor_path, '')::text AS path, COALESCE(c.anchor_line, 0)::int AS line,
    u.author_name::text AS last_by, u.body::text AS body, u.created_at::timestamptz AS last_at
FROM conv_comments c
JOIN trunk_index t ON t.project_id = c.project_id AND t.tx::text = c.subject_key
JOIN change_authors a ON a.project_id = t.project_id AND a.tx = t.tx
JOIN LATERAL (SELECT m.author_name, m.author_id, m.body, m.created_at FROM conv_comments m
    WHERE (m.id = c.id OR m.thread_id = c.id) AND m.pending_by IS NULL AND m.deleted_at IS NULL
      AND NOT EXISTS (SELECT 1 FROM conv_moderation h WHERE h.comment_id = m.id AND h.kind = 'hidden')
    ORDER BY m.created_at DESC, m.id DESC LIMIT 1) u ON true
WHERE c.project_id = ANY(sqlc.arg(projects)::uuid[]) AND c.subject_kind = 'land' AND c.thread_id IS NULL AND c.role = 'comment'
  AND c.resolved_at IS NULL AND c.pending_by IS NULL
  AND a.author_id = sqlc.arg(author)::uuid
  AND (sqlc.arg(lane)::text = '' OR lower(split_part(t.agent, '/', 1)) = lower(sqlc.arg(lane)::text))
  AND u.created_at > sqlc.arg(since)::timestamptz
  AND (sqlc.arg(lane)::text <> '' OR NOT EXISTS (SELECT 1 FROM conv_comments mine WHERE mine.project_id = c.project_id
      AND mine.subject_kind = 'land' AND mine.subject_key = c.subject_key AND mine.author_id = sqlc.arg(author)::uuid
      AND mine.pending_by IS NULL AND mine.deleted_at IS NULL AND mine.created_at >= u.created_at))
ORDER BY u.created_at DESC
LIMIT sqlc.arg(max_rows)::int;
