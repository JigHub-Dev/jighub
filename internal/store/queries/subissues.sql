-- Sub-issues y dependencias (migración 20261222150000_sub_issues.sql).

-- name: LockIssueRelations :exec
SELECT pg_advisory_xact_lock(hashtextextended(sqlc.arg(key)::text, 0));

-- El que entra va al final de sus hermanos.
-- name: SetIssueParent :exec
INSERT INTO issue_parents (child_id, parent_id, created_by, position)
VALUES ($1, $2, $3, (SELECT COALESCE(max(s.position), 0) + 1 FROM issue_parents s WHERE s.parent_id = $2))
ON CONFLICT (child_id) DO UPDATE SET parent_id = EXCLUDED.parent_id, created_by = EXCLUDED.created_by, created_at = now(), position = EXCLUDED.position;

-- name: SetIssueChildPosition :exec
UPDATE issue_parents SET position = sqlc.arg(position)::integer WHERE parent_id = sqlc.arg(parent_id) AND child_id = sqlc.arg(child_id);

-- name: ClearIssueParent :execrows
DELETE FROM issue_parents WHERE child_id = $1;

-- name: IssueParentRef :one
SELECT p.id, p.number, p.title, p.state, p.close_reason FROM issue_parents ip JOIN issues p ON p.id = ip.parent_id WHERE ip.child_id = $1;

-- name: IssueAncestors :many
WITH RECURSIVE up AS (
    SELECT i.id, 1 AS depth FROM issues i WHERE i.id = $1
    UNION ALL
    SELECT ip.parent_id, up.depth + 1 FROM up JOIN issue_parents ip ON ip.child_id = up.id WHERE up.depth < 32
) SELECT up.id, up.depth::integer AS depth FROM up ORDER BY up.depth;

-- name: IssueSubtreeHeight :one
WITH RECURSIVE down AS (
    SELECT $1::uuid AS id, 1 AS depth
    UNION ALL
    SELECT ip.child_id, down.depth + 1 FROM down JOIN issue_parents ip ON ip.parent_id = down.id WHERE down.depth < 32
) SELECT COALESCE(max(down.depth), 1)::integer AS height FROM down;

-- Los cerrados como duplicado de este issue. Uno que se transfirió ya no vive aquí. Uno más que el tope, para saber que hay más.
-- name: ListDuplicatesOf :many
SELECT d.number, d.title, d.state, d.close_reason FROM issues d
WHERE d.project_id = sqlc.arg(project_id) AND d.duplicate_of = sqlc.arg(number)::integer
  AND NOT EXISTS (SELECT 1 FROM issue_transfers t WHERE t.from_project_id = d.project_id AND t.from_number = d.number)
ORDER BY d.number LIMIT 101;

-- name: ListIssueChildren :many
SELECT c.id, c.number, c.title, c.state, c.close_reason FROM issue_parents ip JOIN issues c ON c.id = ip.child_id
WHERE ip.parent_id = $1 ORDER BY ip.position, c.number;

-- Los hijos con lo que pide la ficha de un plan, sin una consulta por cada uno. blocked_by: los números que aún lo bloquean.
-- name: ListPlanChildren :many
SELECT c.number, c.title, c.state, c.close_reason, c.status, c.closed_by_tx, c.closed_by_project_id,
    ARRAY(SELECT b.number FROM issue_blocks x JOIN issues b ON b.id = x.blocker_id
        WHERE x.blocked_id = c.id AND b.state = 'open' ORDER BY b.number)::integer[] AS blocked_by
FROM issue_parents ip JOIN issues c ON c.id = ip.child_id
WHERE ip.parent_id = sqlc.arg(parent_id) ORDER BY ip.position, c.number LIMIT sqlc.arg(max_rows);

-- name: ListBlockersOf :many
SELECT b.id, b.number, b.title, b.state, b.close_reason FROM issue_blocks x JOIN issues b ON b.id = x.blocker_id
WHERE x.blocked_id = $1 ORDER BY b.number;

-- name: ListBlockedBy :many
SELECT b.id, b.number, b.title, b.state, b.close_reason FROM issue_blocks x JOIN issues b ON b.id = x.blocked_id
WHERE x.blocker_id = $1 ORDER BY b.number;

-- name: AddIssueBlock :execrows
INSERT INTO issue_blocks (blocker_id, blocked_id, created_by) VALUES ($1, $2, $3) ON CONFLICT DO NOTHING;

-- name: RemoveIssueBlock :execrows
DELETE FROM issue_blocks WHERE blocker_id = $1 AND blocked_id = $2;

-- name: IssueBlockReaches :one
WITH RECURSIVE r AS (
    SELECT $1::uuid AS id
    UNION
    SELECT b.blocked_id FROM r JOIN issue_blocks b ON b.blocker_id = r.id
) SELECT EXISTS (SELECT 1 FROM r WHERE r.id = $2::uuid);

-- name: IssueRelationCounts :one
SELECT
    COALESCE((SELECT p.number FROM issue_parents ip JOIN issues p ON p.id = ip.parent_id WHERE ip.child_id = i.id), 0)::integer AS parent_number,
    (SELECT count(*) FROM issue_parents ip WHERE ip.parent_id = i.id)::integer AS sub_total,
    (SELECT count(*) FROM issue_parents ip JOIN issues c ON c.id = ip.child_id WHERE ip.parent_id = i.id AND c.state = 'closed')::integer AS sub_closed,
    (SELECT count(*) FROM issue_blocks x JOIN issues b ON b.id = x.blocker_id WHERE x.blocked_id = i.id AND b.state = 'open')::integer AS open_blockers
FROM issues i WHERE i.id = $1;

-- Los issues abiertos que dejan de estar bloqueados al cerrarse $1 (ya no les queda ningún bloqueador abierto).
-- name: IssuesUnblockedBy :many
SELECT i.* FROM issue_blocks x JOIN issues i ON i.id = x.blocked_id
WHERE x.blocker_id = $1 AND i.state = 'open'
  AND NOT EXISTS (SELECT 1 FROM issue_blocks y JOIN issues o ON o.id = y.blocker_id WHERE y.blocked_id = i.id AND o.state = 'open')
ORDER BY i.number;

-- Las dependencias entre issues abiertos de un proyecto, con la marca de si cada lado es del hito pedido (sin hito, ninguno).
-- Una más que el tope (2000), para saber que hay más.
-- name: ListOpenBlockEdges :many
SELECT a.number AS blocker_number, a.title AS blocker_title, COALESCE(a.milestone_id = sqlc.narg(milestone_id), false)::boolean AS blocker_in,
       b.number AS blocked_number, b.title AS blocked_title, COALESCE(b.milestone_id = sqlc.narg(milestone_id), false)::boolean AS blocked_in
FROM issue_blocks x JOIN issues a ON a.id = x.blocker_id JOIN issues b ON b.id = x.blocked_id
WHERE a.project_id = sqlc.arg(project_id) AND a.state = 'open' AND b.state = 'open'
ORDER BY b.number, a.number LIMIT 2001;
