-- name: ListProposalContributors :many
-- Quién puso algo en un cambio retenido: en la propuesta que espera esa aprobación de zona, en la del tronco corto en el que
-- está retenido, en las que nombra su motivo y en lo traído del original. Solo sirve para quitar el derecho a aprobarlo.
SELECT r.by_name, r.note, pr.contributors FROM proposal_revisions r JOIN proposals pr ON pr.id = r.proposal_id
WHERE pr.project_id = $1 AND (pr.pending_approval = sqlc.arg(approval)::text
   OR pr.number = ANY(sqlc.arg(numbers)::int[])
   OR pr.id IN (SELECT t.proposal_id FROM proposal_trunks t WHERE t.name = sqlc.arg(trunk)::text))
UNION ALL
SELECT ''::text, ''::text, u.contributors FROM upstream_pulls u
WHERE u.project_id = $1 AND (u.approval <> '' AND u.approval = sqlc.arg(approval)::text
   -- apuntado antes del land y aún sin saber en qué quedó: se reconoce por el motivo
   OR u.approval = '' AND u.tx IS NULL AND u.motive = sqlc.arg(motive)::text);

-- name: ListUpstreamContributorsByTx :many
-- Quién puso algo en lo que se trajo de otro proyecto y entró como ese @N. Lo que aún no tiene el @N anotado (lo retuvo una zona
-- y se aprobó fuera de la web, o no se supo qué contestó jig) se reconoce por el motivo. Lo rechazado o retirado se borra.
SELECT contributors FROM upstream_pulls
WHERE project_id = $1 AND (tx = sqlc.arg(tx)::bigint
   OR (tx IS NULL AND motive <> '' AND motive = sqlc.arg(motive)::text));

-- name: ListLiveBackersOfAgents :many
-- De cada agente de la lista, quién le dio una credencial que sigue viva, con el mismo margen que ListAgentLaunchers.
SELECT DISTINCT c.agent_id, u.id, u.handle FROM agent_backings c JOIN users u ON u.id = c.backer_id
WHERE c.agent_id = ANY(sqlc.arg(agents)::uuid[])
  AND c.started_at <= now() + interval '10 minutes'
  AND (c.ended_at IS NULL OR c.ended_at >= now() - interval '10 minutes');

-- name: AddProposalContributors :exec
UPDATE proposals SET contributors = ARRAY(SELECT DISTINCT unnest(contributors || sqlc.arg(names)::text[])) WHERE id = sqlc.arg(id);

-- name: ListMergedProposalContributors :many
-- Quién puso algo en las propuestas que entraron en el tronco en ese rango: lo que se trae a otro proyecto los sigue teniendo.
SELECT r.by_name, r.note, pr.contributors FROM proposal_revisions r JOIN proposals pr ON pr.id = r.proposal_id
WHERE pr.project_id = $1 AND pr.merged_tx > sqlc.arg(after)::bigint AND pr.merged_tx <= sqlc.arg(upto)::bigint;

-- name: ListDeletedUsersByHandle :many
-- Las cuentas borradas que se llamaron así alguna vez: user_handles guarda sus nombres y el borrado no los libera. Solo sirve
-- para quitar el derecho a aprobar.
SELECT u.* FROM users u
WHERE u.deleted_at IS NOT NULL
  AND u.id IN (SELECT h.user_id FROM user_handles h WHERE h.handle = lower(sqlc.arg(handle)::text));

-- name: ListDeletedUsersByHandles :many
-- ListDeletedUsersByHandle para muchos nombres a la vez (ya en minúsculas); written es el nombre pedido.
SELECT DISTINCT h.handle AS written, sqlc.embed(u) FROM user_handles h JOIN users u ON u.id = h.user_id
WHERE h.handle = ANY(sqlc.arg(handles)::text[]) AND u.deleted_at IS NOT NULL;

-- name: ListAgentLaunchers :many
-- Quién dio a un agente una credencial (token, `jig login` o política de CI) viva entre esos dos momentos; sin momentos, alguna
-- vez. Sale de agent_backings, que no se borra ni se reescribe. Diez minutos de margen: el token hacia jigd vale cinco.
SELECT DISTINCT c.backer_id FROM agent_backings c
WHERE c.agent_id = sqlc.arg(agent)::uuid
  AND (sqlc.narg(until)::timestamptz IS NULL OR c.started_at <= sqlc.narg(until)::timestamptz + interval '10 minutes')
  AND (sqlc.narg(since)::timestamptz IS NULL OR c.ended_at IS NULL OR c.ended_at >= sqlc.narg(since)::timestamptz - interval '10 minutes');
