-- Lo pospuesto de «lo que espera por mí», las fuentes que solo tiene esa lista y el cierre de los avisos de lo ya contestado.

-- name: ListWaitingSnoozes :many
SELECT thing, until, stopped FROM waiting_snoozes WHERE user_id = sqlc.arg(user_id) AND until > now();

-- name: PutWaitingSnooze :exec
INSERT INTO waiting_snoozes (user_id, thing, until, stopped) VALUES (sqlc.arg(user_id), sqlc.arg(thing), sqlc.arg(until), sqlc.arg(stopped))
ON CONFLICT (user_id, thing) DO UPDATE SET until = excluded.until, stopped = excluded.stopped, created_at = now();

-- name: DeleteWaitingSnooze :exec
DELETE FROM waiting_snoozes WHERE user_id = sqlc.arg(user_id) AND thing = sqlc.arg(thing);

-- name: PruneWaitingSnoozes :exec
DELETE FROM waiting_snoozes WHERE user_id = sqlc.arg(user_id) AND until <= now();

-- Las eliminaciones abiertas que alguien más pidió en proyectos donde a la persona ya se le pidió confirmar.
-- name: PurgesAskedOfMe :many
SELECT r.project_id, count(*)::int AS n, min(r.requested_at)::timestamptz AS since
FROM purge_requests r
WHERE r.project_id = ANY(sqlc.arg(projects)::uuid[]) AND r.done_at IS NULL AND r.cancelled_at IS NULL
  AND r.requested_by IS DISTINCT FROM sqlc.arg(me)::uuid
  AND EXISTS (SELECT 1 FROM conv_notices c WHERE c.project_id = r.project_id AND c.recipient_user_id = sqlc.arg(me)::uuid AND c.kind = 'purge_confirm')
GROUP BY r.project_id;

-- Cierra los avisos de algo que ya se contestó; sin user_id, los de todos (ya no espera a nadie).
-- name: DoneAskNotices :exec
UPDATE notifications SET state = 'hecha', done_at = now()
WHERE kind = sqlc.arg(kind) AND subject = sqlc.arg(subject) AND state <> 'hecha'
  AND project_id IS NOT DISTINCT FROM sqlc.narg(project_id)::uuid
  AND (sqlc.narg(user_id)::uuid IS NULL OR user_id = sqlc.narg(user_id)::uuid);

-- name: ReadAskNotices :exec
UPDATE conv_notices SET read_at = now()
WHERE project_id = sqlc.arg(project_id) AND recipient_user_id = sqlc.arg(user_id) AND kind IN ('review', 'follow_version')
  AND subject_kind = sqlc.arg(subject_kind) AND subject_key = sqlc.arg(subject_key) AND read_at IS NULL;

-- Solo ahí puede haber una propuesta de fuera sin contestar (community.OutsideProposals dice cuáles lo son): abierta, lista y
-- de alguien sin acceso suelto al proyecto ni cargo en la organización que cuente en él: en uno privado solo cuenta el dueño
-- (community.heldRelation). Descartar aquí a más gente que esa regla deja propuestas sin salir.
-- name: ProjectsWithOutsideProposals :many
SELECT pr.project_id
FROM proposals pr JOIN projects p ON p.id = pr.project_id
WHERE pr.project_id = ANY(sqlc.arg(projects)::uuid[]) AND pr.state = 'open' AND NOT pr.draft AND pr.author_id IS NOT NULL
  AND p.archived_at IS NULL
  AND NOT EXISTS (SELECT 1 FROM org_members m WHERE m.org_id = p.org_id AND m.user_id = pr.author_id
      AND (m.role = 'owner' OR (p.visibility <> 'private' AND p.jigd_doubt_ms IS NULL)))
  AND NOT EXISTS (SELECT 1 FROM project_roles_live r WHERE r.project_id = pr.project_id AND r.user_id = pr.author_id)
GROUP BY pr.project_id
ORDER BY min(pr.created_at), pr.project_id
LIMIT sqlc.arg(most)::int;

-- Las propuestas propias (o de un agente del que responde) que piden algo a quien las subió: un «pido cambios» sobre la versión
-- actual sin contestar con otra, o una comprobación de esa versión que falló («aplica»: chocó; «verde»: no pasó la
-- verificación). Si el «pido cambios» pesa lo dice después proposals.ReviewState, como en su página.
-- name: ListOwnProposalsAsking :many
SELECT * FROM (
    SELECT p.project_id, p.number, p.title, p.rev, p.updated_at,
        EXISTS (SELECT 1 FROM proposal_verdicts v WHERE v.proposal_id = p.id AND v.rev = p.rev AND v.verdict = 'request_changes' AND v.closed_at IS NULL) AS changes,
        EXISTS (SELECT 1 FROM proposal_checks k WHERE k.proposal_id = p.id AND k.rev = p.rev AND k.name = 'aplica' AND k.state = 'fail') AS clash,
        EXISTS (SELECT 1 FROM proposal_checks k WHERE k.proposal_id = p.id AND k.rev = p.rev AND k.name = 'verde' AND k.state = 'fail') AS failed
    FROM proposals p
    WHERE p.project_id = ANY(sqlc.arg(projects)::uuid[]) AND p.state = 'open' AND NOT p.draft
      AND (p.responsible_id = sqlc.arg(me)::uuid OR (p.responsible_id IS NULL AND p.author_id = sqlc.arg(me)::uuid))
) x
WHERE x.changes OR x.clash OR x.failed
ORDER BY x.updated_at
LIMIT sqlc.arg(most)::int;
