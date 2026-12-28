-- Autoría por identidad de cuenta (internal/autoria).

-- name: UpsertChangeAuthorship :exec
INSERT INTO change_authorship (project_id, trunk, tx, author_id, merger_id, source)
VALUES ($1, $2, $3, $4, $5, 'jighub')
ON CONFLICT (project_id, trunk, tx) DO UPDATE SET author_id = EXCLUDED.author_id, merger_id = EXCLUDED.merger_id, source = 'jighub';

-- Lo que dice un token nunca pisa lo que registró jighub.
-- name: InsertTokenAuthorship :exec
INSERT INTO change_authorship (project_id, trunk, tx, author_id, source)
VALUES ($1, '', $2, $3, 'token')
ON CONFLICT (project_id, trunk, tx) DO NOTHING;

-- name: GetChangeAuthorship :one
SELECT * FROM change_authorship WHERE project_id = $1 AND trunk = $2 AND tx = $3;

-- name: ListChangeAuthorIDs :many
SELECT tx, author_id, merger_id, source FROM change_authors WHERE project_id = $1 AND tx = ANY($2::bigint[]);

-- Quién ha tenido ese nombre de usuario hasta ese momento, lo tenga todavía o no.
-- name: HandleHolders :many
SELECT DISTINCT user_id FROM user_handles WHERE handle = sqlc.arg(handle) AND desde <= sqlc.arg(until);

-- name: IsImportedChange :one
SELECT EXISTS (SELECT 1 FROM source_commits WHERE project_id = $1 AND tx = $2)::boolean AS imported;

-- name: AddImportedAuthors :exec
INSERT INTO imported_authors (project_id, tx, email)
SELECT sqlc.arg(project_id)::uuid, unnest(sqlc.arg(txs)::bigint[]), lower(unnest(sqlc.arg(emails)::text[]))
ON CONFLICT (project_id, tx) DO UPDATE SET email = EXCLUDED.email;

-- Vínculo que vale para un land de esa organización: primero el del agente (su sesión), después el de la persona declarada.
-- name: LinkedAccountForName :one
SELECT user_id FROM jig_name_links
WHERE org_id = sqlc.arg(org_id) AND name IN (sqlc.arg(agent)::text, sqlc.arg(human)::text)
ORDER BY (name = sqlc.arg(agent)::text) DESC LIMIT 1;

-- Cada nombre que aparece en los land de principal de esas organizaciones y todavía no está vinculado en la suya, con lo mismo que
-- enlazaría change_authors: el agente (su sesión) y la persona declarada, sin lo traído de git.
-- name: ListUnlinkedNames :many
WITH lands AS ( -- agrupados ya aquí: ordenar un @N por fila era lo caro con un tronco grande
    SELECT p.org_id, p.slug, lower(split_part(t.agent, '/', 1)) AS agent, lower(coalesce(t.human, '')) AS human,
           count(*) AS changes, max(t.landed_at) AS last_at
    FROM projects p
    JOIN trunk_index t ON t.project_id = p.id
    WHERE p.org_id = ANY(sqlc.arg(orgs)::uuid[]) AND t.kind = 'land' AND t.agent NOT IN ('git', 'git-push')
      AND NOT EXISTS (SELECT 1 FROM source_commits sc WHERE sc.project_id = t.project_id AND sc.tx = t.tx)
    GROUP BY 1, 2, 3, 4
), names AS (
    SELECT org_id, slug, changes, last_at, agent AS name, true AS as_agent FROM lands
    UNION ALL
    SELECT org_id, slug, changes, last_at, human, false FROM lands WHERE human <> agent
), grouped AS (
    SELECT org_id, name, sum(changes) AS changes, array_agg(DISTINCT slug ORDER BY slug) AS projects, max(last_at) AS last_at,
           bool_or(as_agent) AS as_agent
    FROM names WHERE name <> '' GROUP BY org_id, name
)
SELECT g.org_id, g.name::text AS name, g.changes::bigint AS changes, g.projects::text[] AS projects, g.last_at::timestamptz AS last_at,
       g.as_agent::boolean AS as_agent
FROM grouped g
WHERE NOT EXISTS (SELECT 1 FROM jig_name_links l WHERE l.org_id = g.org_id AND l.name = g.name)
ORDER BY g.org_id, g.last_at DESC, g.name;

-- No pisa un vínculo que ya exista: quien llama compara las filas creadas con los nombres pedidos.
-- name: CreateNameLinks :execrows
INSERT INTO jig_name_links (org_id, name, user_id, created_by)
SELECT sqlc.arg(org_id)::uuid, unnest(sqlc.arg(names)::text[]), sqlc.arg(user_id)::uuid, sqlc.arg(created_by)::uuid
ON CONFLICT (org_id, name) DO NOTHING;

-- name: ListNameLinksByName :many
SELECT l.name, l.user_id, u.handle, u.responsible_user_id
FROM jig_name_links l JOIN users u ON u.id = l.user_id
WHERE l.org_id = sqlc.arg(org_id) AND l.name = ANY(sqlc.arg(names)::text[]);

-- name: DeleteNameLinks :execrows
DELETE FROM jig_name_links WHERE org_id = sqlc.arg(org_id) AND name = ANY(sqlc.arg(names)::text[]);

-- Los vínculos que una persona puede ver: los que apuntan a ella o a sus agentes, y todos los de las organizaciones que administra.
-- name: ListNameLinksFor :many
SELECT l.org_id, l.name, l.user_id, l.created_at, o.slug AS org_slug, o.name AS org_name,
       u.handle, u.display_name, u.kind,
       (u.id = sqlc.arg(viewer_id) OR u.responsible_user_id = sqlc.arg(viewer_id))::boolean AS mine
FROM jig_name_links l
JOIN organizations o ON o.id = l.org_id
JOIN users u ON u.id = l.user_id
WHERE u.id = sqlc.arg(viewer_id) OR u.responsible_user_id = sqlc.arg(viewer_id) OR l.org_id = ANY(sqlc.arg(owned_orgs)::uuid[])
ORDER BY o.slug, l.name;

-- Correos verificados de una cuenta, cuántos cambios importados trae cada uno y si la persona dijo que no son suyos.
-- name: ListVerifiedEmailAuthorship :many
SELECT e.email::text AS email,
       (SELECT count(*) FROM imported_authors ia WHERE ia.email = e.email)::bigint AS changes,
       EXISTS (SELECT 1 FROM email_authorship_optouts o WHERE o.user_id = $1 AND o.email = e.email)::boolean AS disowned
FROM (SELECT DISTINCT lower(i.email) AS email FROM identities i WHERE i.user_id = $1 AND i.email_verified AND i.email IS NOT NULL) e
ORDER BY e.email;

-- name: DisownEmailAuthorship :exec
INSERT INTO email_authorship_optouts (user_id, email) VALUES ($1, $2) ON CONFLICT DO NOTHING;

-- name: RestoreEmailAuthorship :execrows
DELETE FROM email_authorship_optouts WHERE user_id = $1 AND email = $2;

-- name: ConvCommentAuthor :one
SELECT author_id FROM conv_comments WHERE id = $1;

-- Cuándo entró el primer cambio de ese carril en el proyecto (sin fila de trunk_index, NULL). La condición del largo es la del
-- índice trunk_index_carril_corto: ningún nombre de cuenta llega a tanto.
-- name: FirstLaneLand :one
SELECT min(landed_at)::timestamptz AS first FROM trunk_index
WHERE project_id = sqlc.arg(project_id) AND lower(split_part(agent, '/', 1)) = sqlc.arg(name)::text
  AND octet_length(split_part(agent, '/', 1)) <= 1000;

-- Qué respalda que una cuenta trabaje en ese proyecto, además de llamarse como el carril (autoria.DelCarril): una propuesta suya
-- unida o un cambio suyo en el tronco con autoría probada (abrir una propuesta o subirle versiones no prueba nada) o, si home_counts, que ella (o quien responde por ella) sea de la organización o tenga rol en
-- el proyecto.
-- name: AccountBacksLaneName :one
SELECT (
    EXISTS (SELECT 1 FROM proposals p WHERE p.project_id = sqlc.arg(project_id)::uuid AND p.author_id = sqlc.arg(user_id)::uuid AND p.state = 'merged')
    OR EXISTS (SELECT 1 FROM change_authorship c WHERE c.project_id = sqlc.arg(project_id)::uuid AND c.author_id = sqlc.arg(user_id)::uuid AND c.trunk = '')
    OR sqlc.arg(home_counts)::boolean AND (
        EXISTS (SELECT 1 FROM org_members m WHERE m.org_id = sqlc.arg(org_id)::uuid
                AND (m.user_id = sqlc.arg(user_id)::uuid OR m.user_id = sqlc.narg(responsible_id)::uuid))
        OR EXISTS (SELECT 1 FROM project_roles_live r WHERE r.project_id = sqlc.arg(project_id)::uuid
                   AND (r.user_id = sqlc.arg(user_id)::uuid OR r.user_id = sqlc.narg(responsible_id)::uuid))
    )
)::boolean AS backed;

-- Las propuestas que entraron como esos @N de principal, con cada versión que tuvieron (autoria.Firmas). Lo subido con jig
-- (declared_at) es la historia del origen: no se vuelve a firmar.
-- name: ListMergedSignatures :many
SELECT p.merged_tx::bigint AS tx, p.number, p.author_name, COALESCE(p.merged_by_name, '')::text AS merged_by,
       COALESCE(r.by_name, '')::text AS by_name, COALESCE(r.note, '')::text AS note, p.contributors,
       -- quienes la aprobaron habiendo sugerido parte, porque no había nadie más
       ARRAY(SELECT u.handle FROM users u WHERE u.id = ANY(p.merged_by_suggester) OR u.id = p.zone_by_suggester ORDER BY u.handle)::text[] AS approved_by_suggester
FROM proposals p
LEFT JOIN proposal_revisions r ON r.proposal_id = p.id
WHERE p.project_id = sqlc.arg(project_id)::uuid AND p.state = 'merged' AND p.merged_tx = ANY(sqlc.arg(txs)::bigint[])
  AND NOT EXISTS (SELECT 1 FROM trunk_index t WHERE t.project_id = p.project_id AND t.tx = p.merged_tx AND t.declared_at IS NOT NULL)
ORDER BY p.merged_tx, r.rev;

-- Los @N que entraron al unir una propuesta de esa persona (autoria.Propuestos). Lo subido con jig conserva lo que declara su origen.
-- name: ListTxsProposedBy :many
SELECT pr.merged_tx::bigint AS tx FROM proposals pr
JOIN trunk_index t ON t.project_id = pr.project_id AND t.tx = pr.merged_tx AND t.declared_at IS NULL
WHERE pr.project_id = sqlc.arg(project_id)::uuid AND pr.state = 'merged' AND pr.merged_tx IS NOT NULL
  AND lower(pr.author_name) = lower(sqlc.arg(agent)::text);
