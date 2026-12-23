-- Relaciones entre issues de proyectos distintos (migración 20261233000000_relaciones_entre_proyectos.sql). Quien lee estas
-- filas filtra por lo que puede leer quien mira: internal/issues/cross.go.

-- Las de un issue, por los dos lados. Solo con proyectos de la organización dada.
-- name: ListCrossLinks :many
SELECT x.kind, (x.from_id = sqlc.arg(issue_id))::boolean AS outgoing, x.created_by, o.id AS other_id, o.number, o.title, o.state, o.close_reason,
       p.id AS project_id, p.slug AS project_slug, p.issues_off
FROM issue_cross_links x
JOIN issues o ON o.id = CASE WHEN x.from_id = sqlc.arg(issue_id) THEN x.to_id ELSE x.from_id END
JOIN projects p ON p.id = o.project_id
WHERE (x.from_id = sqlc.arg(issue_id) OR x.to_id = sqlc.arg(issue_id)) AND p.org_id = sqlc.arg(org_id)
ORDER BY x.kind, p.slug, o.number;

-- name: AddCrossLink :execrows
INSERT INTO issue_cross_links (kind, from_id, to_id, created_by) VALUES ($1, $2, $3, $4) ON CONFLICT DO NOTHING;

-- name: RemoveCrossLink :execrows
DELETE FROM issue_cross_links WHERE kind = $1 AND from_id = $2 AND to_id = $3;

-- Si algún issue del proyecto bloquea a uno de otro: sin eso, ningún ciclo de dependencias puede salir de él.
-- name: HasCrossBlocksFrom :one
SELECT EXISTS (SELECT 1 FROM issue_cross_links x JOIN issues i ON i.id = x.from_id WHERE x.kind = 'blocks' AND i.project_id = $1);

-- A quién bloquean estos, dentro del proyecto y fuera, con el proyecto de cada uno: un paso de la búsqueda de ciclos, que solo
-- sigue por lo que quien pide puede leer.
-- name: BlockSuccessors :many
SELECT b.blocked_id AS next_id, i.project_id FROM issue_blocks b JOIN issues i ON i.id = b.blocked_id
WHERE b.blocker_id = ANY(sqlc.arg(ids)::uuid[])
UNION ALL
SELECT x.to_id AS next_id, i.project_id FROM issue_cross_links x JOIN issues i ON i.id = x.to_id
WHERE x.kind = 'blocks' AND x.from_id = ANY(sqlc.arg(ids)::uuid[]);

-- El padre de otro proyecto de un issue (hay a lo sumo uno): se quita al ponerle otro, y se devuelve para anotarlo.
-- name: RemoveCrossParent :many
DELETE FROM issue_cross_links WHERE kind = 'parent' AND to_id = $1 RETURNING from_id;

-- name: AddParentHistory :exec
INSERT INTO issue_parent_history (child_id, parent_id, actor_kind, actor_name, was_block, removed) VALUES ($1, $2, $3, $4, $5, $6);

-- Los padres y bloqueadores anteriores de un issue, con solo los de proyectos de la organización dada. Quien lee filtra por lo que puede leer.
-- name: ListParentHistory :many
SELECT h.id, h.actor_kind, h.actor_name, h.replaced_at, h.was_block, h.removed, o.number, o.title, o.state, o.close_reason,
       p.id AS project_id, p.slug AS project_slug, p.issues_off
FROM issue_parent_history h
JOIN issues o ON o.id = h.parent_id
JOIN projects p ON p.id = o.project_id
WHERE h.child_id = sqlc.arg(child_id) AND p.org_id = sqlc.arg(org_id)
ORDER BY h.id;

-- La historia va con el issue que se transfiere, sea el hijo o el padre anterior.
-- name: MoveParentHistory :exec
UPDATE issue_parent_history SET
    child_id = CASE WHEN child_id = sqlc.arg(old_id) THEN sqlc.arg(new_id) ELSE child_id END,
    parent_id = CASE WHEN parent_id = sqlc.arg(old_id) THEN sqlc.arg(new_id) ELSE parent_id END
WHERE child_id = sqlc.arg(old_id) OR parent_id = sqlc.arg(old_id);

-- name: CrossIssueByID :one
SELECT i.number, i.title, p.id AS project_id, p.slug AS project_slug FROM issues i JOIN projects p ON p.id = i.project_id WHERE i.id = $1;

-- name: HasCrossParent :one
SELECT EXISTS (SELECT 1 FROM issue_cross_links WHERE kind = 'parent' AND to_id = $1);

-- Si algún issue del proyecto tiene padre o sub-issues en otro: sin eso, su árbol no sale de él.
-- name: HasCrossTreeIn :one
SELECT EXISTS (SELECT 1 FROM issue_cross_links x JOIN issues i ON i.id = x.from_id OR i.id = x.to_id WHERE x.kind = 'parent' AND i.project_id = $1);

-- Los padres de estos, dentro del proyecto y fuera, con el proyecto de cada uno: un paso hacia arriba del árbol, que solo sigue
-- por lo que quien pide puede leer.
-- name: ParentSteps :many
SELECT ip.parent_id AS next_id, i.project_id FROM issue_parents ip JOIN issues i ON i.id = ip.parent_id
WHERE ip.child_id = ANY(sqlc.arg(ids)::uuid[])
UNION ALL
SELECT x.from_id AS next_id, i.project_id FROM issue_cross_links x JOIN issues i ON i.id = x.from_id
WHERE x.kind = 'parent' AND x.to_id = ANY(sqlc.arg(ids)::uuid[]);

-- Un paso hacia abajo, igual.
-- name: ChildSteps :many
SELECT ip.child_id AS next_id, i.project_id FROM issue_parents ip JOIN issues i ON i.id = ip.child_id
WHERE ip.parent_id = ANY(sqlc.arg(ids)::uuid[])
UNION ALL
SELECT x.to_id AS next_id, i.project_id FROM issue_cross_links x JOIN issues i ON i.id = x.to_id
WHERE x.kind = 'parent' AND x.from_id = ANY(sqlc.arg(ids)::uuid[]);

-- Cuántos sub-issues tiene en cada proyecto de fuera: quien cuenta suma solo los proyectos que puede leer.
-- name: CrossChildCounts :many
SELECT c.project_id, count(*)::integer AS total, (count(*) FILTER (WHERE c.state = 'closed'))::integer AS closed
FROM issue_cross_links x JOIN issues c ON c.id = x.to_id JOIN projects p ON p.id = c.project_id
WHERE x.kind = 'parent' AND x.from_id = $1 AND NOT p.issues_off
GROUP BY c.project_id;

-- En qué proyectos de fuera cuelgan sub-issues de estos: un paso del árbol pregunta por cada uno si quien mira lo lee.
-- name: CrossChildProjects :many
SELECT DISTINCT c.project_id
FROM issue_cross_links x JOIN issues c ON c.id = x.to_id JOIN projects p ON p.id = c.project_id
WHERE x.kind = 'parent' AND x.from_id = ANY(sqlc.arg(parent_ids)::uuid[]) AND p.org_id = sqlc.arg(org_id) AND NOT p.issues_off;

-- Los sub-issues directos de estos, dentro del proyecto y fuera, solo en los proyectos `readable`: lo demás no llega a salir de
-- la base, así que tampoco gasta el tope. Los del proyecto del padre van antes, en su orden.
-- name: TreeChildren :many
SELECT c.id, ip.parent_id, c.number, c.title, c.state, c.close_reason, c.project_id, pr.slug, ip.position AS sibling_position, 0::integer AS away
FROM issue_parents ip JOIN issues c ON c.id = ip.child_id JOIN projects pr ON pr.id = c.project_id
WHERE ip.parent_id = ANY(sqlc.arg(parent_ids)::uuid[]) AND c.project_id = ANY(sqlc.arg(readable)::uuid[])
UNION ALL
SELECT c.id, x.from_id AS parent_id, c.number, c.title, c.state, c.close_reason, c.project_id, pr.slug, 0::integer AS sibling_position, 1::integer AS away
FROM issue_cross_links x JOIN issues c ON c.id = x.to_id JOIN projects pr ON pr.id = c.project_id
WHERE x.kind = 'parent' AND x.from_id = ANY(sqlc.arg(parent_ids)::uuid[]) AND c.project_id = ANY(sqlc.arg(readable)::uuid[])
ORDER BY away, sibling_position, slug, number
LIMIT 501;

-- Las dependencias abiertas con un extremo en el proyecto y el otro fuera, solo entre proyectos `readable`, para el mapa. Una más
-- que el tope (2000).
-- name: CrossMapEdges :many
SELECT a.id AS blocker_id, a.project_id AS blocker_project, pa.slug AS blocker_slug, a.number AS blocker_number, a.title AS blocker_title,
       COALESCE(a.milestone_id = sqlc.narg(milestone_id), false)::boolean AS blocker_in,
       b.id AS blocked_id, b.project_id AS blocked_project, pb.slug AS blocked_slug, b.number AS blocked_number, b.title AS blocked_title,
       COALESCE(b.milestone_id = sqlc.narg(milestone_id), false)::boolean AS blocked_in
FROM issue_cross_links x
JOIN issues a ON a.id = x.from_id JOIN projects pa ON pa.id = a.project_id
JOIN issues b ON b.id = x.to_id JOIN projects pb ON pb.id = b.project_id
WHERE x.kind = 'blocks' AND a.state = 'open' AND b.state = 'open'
  AND (a.project_id = sqlc.arg(project_id) OR b.project_id = sqlc.arg(project_id))
  AND a.project_id = ANY(sqlc.arg(readable)::uuid[]) AND b.project_id = ANY(sqlc.arg(readable)::uuid[])
ORDER BY pb.slug, b.number, pa.slug, a.number LIMIT 2001;

-- En qué proyectos de fuera están los que bloquean a estos: el mapa pregunta por cada uno si quien mira lo lee.
-- name: BlockerProjects :many
SELECT DISTINCT a.project_id
FROM issue_cross_links x JOIN issues a ON a.id = x.from_id JOIN projects p ON p.id = a.project_id
WHERE x.kind = 'blocks' AND x.to_id = ANY(sqlc.arg(blocked_ids)::uuid[]) AND p.org_id = sqlc.arg(org_id) AND NOT p.issues_off;

-- Los abiertos que bloquean a estos, desde su proyecto y desde otros, solo en proyectos `readable`: un paso hacia atrás del mapa.
-- name: UpstreamBlockEdges :many
SELECT a.id AS blocker_id, a.project_id AS blocker_project, pa.slug AS blocker_slug, a.number AS blocker_number, a.title AS blocker_title,
       b.project_id AS blocked_project, pb.slug AS blocked_slug, b.number AS blocked_number, b.title AS blocked_title
FROM issue_blocks x
JOIN issues a ON a.id = x.blocker_id JOIN projects pa ON pa.id = a.project_id
JOIN issues b ON b.id = x.blocked_id JOIN projects pb ON pb.id = b.project_id
WHERE x.blocked_id = ANY(sqlc.arg(blocked_ids)::uuid[]) AND a.state = 'open' AND a.project_id = ANY(sqlc.arg(readable)::uuid[])
UNION ALL
SELECT a.id AS blocker_id, a.project_id AS blocker_project, pa.slug AS blocker_slug, a.number AS blocker_number, a.title AS blocker_title,
       b.project_id AS blocked_project, pb.slug AS blocked_slug, b.number AS blocked_number, b.title AS blocked_title
FROM issue_cross_links x
JOIN issues a ON a.id = x.from_id JOIN projects pa ON pa.id = a.project_id
JOIN issues b ON b.id = x.to_id JOIN projects pb ON pb.id = b.project_id
WHERE x.kind = 'blocks' AND x.to_id = ANY(sqlc.arg(blocked_ids)::uuid[]) AND a.state = 'open' AND a.project_id = ANY(sqlc.arg(readable)::uuid[])
ORDER BY blocked_slug, blocked_number, blocker_slug, blocker_number
LIMIT 2001;

-- Los proyectos del otro extremo de las dependencias y sub-issues de estos: quien lista o reparte se queda con los que puede leer.
-- Cada relación se mira desde sus dos extremos con UNION ALL: con `a.id = x.from_id OR a.id = x.to_id` no hay unión por hash y
-- se leían todos los issues de la instalación para sacar unos pocos proyectos.
-- name: CrossPeers :many
SELECT DISTINCT o.project_id
FROM (SELECT f.from_id AS mio, f.to_id AS otro FROM issue_cross_links f
      UNION ALL SELECT t.to_id, t.from_id FROM issue_cross_links t) l
JOIN issues a ON a.id = l.mio
JOIN issues o ON o.id = l.otro
JOIN projects p ON p.id = o.project_id
WHERE a.project_id = ANY(sqlc.arg(project_ids)::uuid[]) AND NOT p.issues_off;
