-- name: ListOrgLabels :many
SELECT * FROM labels WHERE org_id = $1 AND project_id IS NULL ORDER BY lower(name);

-- name: ListProjectLabels :many
SELECT * FROM labels WHERE project_id = $1 ORDER BY lower(name);

-- name: GetLabel :one
SELECT * FROM labels WHERE id = $1;

-- name: CreateLabel :one
INSERT INTO labels (org_id, project_id, name, color, description) VALUES ($1, $2, $3, $4, $5) RETURNING *;

-- name: UpdateLabel :one
UPDATE labels SET name = $2, color = $3, description = $4 WHERE id = $1 RETURNING *;

-- name: DeleteLabel :exec
DELETE FROM labels WHERE id = $1;

-- name: ApplyLabel :execrows
INSERT INTO label_applications (label_id, project_id, subject_kind, subject_key, applied_by) VALUES ($1, $2, $3, $4, $5) ON CONFLICT DO NOTHING;

-- name: RemoveLabel :execrows
DELETE FROM label_applications WHERE label_id = $1 AND project_id = $2 AND subject_kind = $3 AND subject_key = $4;

-- name: LabelsForSubjects :many
SELECT a.subject_key, l.id, l.org_id, l.project_id, l.name, l.color, l.description, l.created_at
FROM label_applications a JOIN labels l ON l.id = a.label_id
WHERE a.project_id = $1 AND a.subject_kind = $2 AND a.subject_key = ANY($3::text[])
ORDER BY lower(l.name), l.id;

-- name: LabelsForSubjectsAcross :many
-- LabelsForSubjects para una lista que junta varios proyectos, de una vez. `pairs` son «proyecto/clave»: la clave sola
-- se repite entre proyectos.
SELECT a.project_id AS applied_in, a.subject_key, l.id, l.org_id, l.project_id, l.name, l.color, l.description, l.created_at
FROM label_applications a JOIN labels l ON l.id = a.label_id
WHERE a.project_id = ANY(sqlc.arg(project_ids)::uuid[]) AND a.subject_kind = sqlc.arg(subject_kind)
  AND a.subject_key = ANY(sqlc.arg(subject_keys)::text[]) AND a.project_id::text || '/' || a.subject_key = ANY(sqlc.arg(pairs)::text[])
ORDER BY lower(l.name), l.id;

-- name: PageLabels :many
-- Todo lo de etiquetas de la página de un asunto en una ida: las puestas (applied) y las que valen en el proyecto. `own`:
-- nació con el juego de su organización. `needs_seed`: a la organización le falta sembrar el juego, o se quedó a medias
-- (lo mismo que completa SeedOrgLabels).
WITH puestas AS MATERIALIZED (
  SELECT a.label_id FROM label_applications a
  WHERE a.project_id = sqlc.arg(project_id)::uuid AND a.subject_kind = sqlc.arg(subject_kind) AND a.subject_key = sqlc.arg(subject_key)
)
SELECT l.id, l.org_id, l.project_id, l.name, l.color, l.description,
  EXISTS (SELECT 1 FROM puestas p WHERE p.label_id = l.id)::bool AS applied,
  EXISTS (SELECT 1 FROM project_own_labels o WHERE o.project_id = sqlc.arg(project_id)::uuid)::bool AS own,
  COALESCE((SELECT (SELECT count(*) > 0 AND count(*) < cardinality(sqlc.arg(names)::text[])
          AND max(array_position(sqlc.arg(names)::text[], d.name)) = count(*)
          AND bool_and(d.created_at > s.seeded_at AND d.created_at < s.seeded_at + interval '1 minute')
        FROM labels d WHERE d.org_id = s.org_id AND d.project_id IS NULL AND d.name = ANY(sqlc.arg(names)::text[]))
      FROM labels_seeded s WHERE s.org_id = sqlc.arg(org_id)::uuid), true)::bool AS needs_seed
FROM labels l
WHERE l.id IN (
  SELECT label_id FROM puestas
  UNION SELECT o.id FROM labels o WHERE o.org_id = sqlc.arg(org_id)::uuid AND o.project_id IS NULL
  UNION SELECT m.id FROM labels m WHERE m.project_id = sqlc.arg(project_id)::uuid)
ORDER BY lower(l.name), l.id;

-- name: SubjectKeysWithLabels :many
SELECT subject_key FROM label_applications
WHERE project_id = $1 AND subject_kind = $2 AND label_id = ANY($3::uuid[])
GROUP BY subject_key HAVING count(DISTINCT label_id) >= $4::int;

-- name: LabelUsage :many
-- Las discusiones ocultas no cuentan: el número lo ve quien no puede verlas.
-- MATERIALIZED: si no, PostgreSQL baja jighub_asunto_abierto a cada fila contada.
WITH por_tipo AS MATERIALIZED (
  SELECT a.label_id, a.subject_kind, count(*) AS n FROM label_applications a WHERE a.project_id = sqlc.arg(project_id)
    AND NOT (a.subject_kind = 'discussion' AND EXISTS (SELECT 1 FROM discussions d WHERE d.project_id = a.project_id AND d.number::text = a.subject_key AND d.hidden))
  GROUP BY a.label_id, a.subject_kind
)
SELECT label_id, sum(n)::bigint AS n FROM por_tipo
WHERE jighub_asunto_abierto(sqlc.arg(project_id), subject_kind) -- ni lo de una sección apagada
GROUP BY label_id;

-- name: OrgLabelsSeeded :one
SELECT EXISTS(SELECT 1 FROM labels_seeded WHERE org_id = sqlc.arg(org_id));

-- La marca y el juego entran en la misma sentencia: o quedan los dos o ninguno. Una marca con solo las primeras del juego,
-- escritas justo después de ella y no con ella, es una siembra que se cortó: se completa, y seeded_at se mueve para que sea
-- una sola vez.
-- name: SeedOrgLabels :exec
WITH marked AS (
    INSERT INTO labels_seeded (org_id) VALUES (sqlc.arg(org_id)) ON CONFLICT DO NOTHING RETURNING org_id
), present AS (
    SELECT l.created_at, array_position(sqlc.arg(names)::text[], l.name) AS pos
    FROM labels l WHERE l.org_id = sqlc.arg(org_id) AND l.project_id IS NULL AND l.name = ANY(sqlc.arg(names)::text[])
), half AS (
    UPDATE labels_seeded s SET seeded_at = now()
    WHERE s.org_id = sqlc.arg(org_id) AND (
        SELECT count(*) > 0 AND count(*) < cardinality(sqlc.arg(names)::text[]) AND max(present.pos) = count(*)
            AND bool_and(present.created_at > s.seeded_at AND present.created_at < s.seeded_at + interval '1 minute')
        FROM present)
    RETURNING s.org_id
)
INSERT INTO labels (org_id, name, color, description)
SELECT sqlc.arg(org_id), unnest(sqlc.arg(names)::text[]), unnest(sqlc.arg(colors)::text[]), unnest(sqlc.arg(descriptions)::text[])
WHERE EXISTS (SELECT 1 FROM marked) OR EXISTS (SELECT 1 FROM half)
ON CONFLICT DO NOTHING;
