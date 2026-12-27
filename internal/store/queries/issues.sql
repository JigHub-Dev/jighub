-- Sin filas mientras el proyecto tiene un archivo confirmado por entrar (internal/issueload): quien lo mete tiene cerrada la fila
-- de la numeración hasta el final y aquí no se la espera.
-- name: NextProjectNumber :one
INSERT INTO project_numbers (project_id, last_number)
SELECT sqlc.arg(project_id)::uuid, 1
WHERE NOT EXISTS (SELECT 1 FROM issue_file_imports f WHERE f.project_id = sqlc.arg(project_id)::uuid AND f.state = 'confirmed')
ON CONFLICT (project_id) DO UPDATE SET last_number = project_numbers.last_number + 1
RETURNING last_number;

-- name: InsertIssue :one
INSERT INTO issues (project_id, number, title, kind, author_kind, author_id, author_name, milestone_id)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8) RETURNING *;

-- name: GetIssue :one
SELECT * FROM issues WHERE project_id = $1 AND number = $2;

-- name: GetIssueForUpdate :one
SELECT * FROM issues WHERE project_id = $1 AND number = $2 FOR UPDATE;

-- name: IssueExists :one
SELECT EXISTS (SELECT 1 FROM issues WHERE project_id = $1 AND number = $2);

-- name: IssueTitle :one
SELECT title FROM issues WHERE project_id = $1 AND number = $2;

-- name: SetIssueTitle :one
UPDATE issues SET title = $3, updated_at = now() WHERE project_id = $1 AND number = $2 RETURNING *;

-- name: SetIssueKind :exec
UPDATE issues SET kind = $3, updated_at = now() WHERE project_id = $1 AND number = $2;

-- La fila queda bloqueada hasta que acabe la transacción: la regla de D36 se comprueba y se escribe sin que cambie en medio.
-- name: LockIssue :one
SELECT * FROM issues WHERE project_id = $1 AND number = $2 FOR UPDATE;

-- name: CloseIssue :one
UPDATE issues SET state = 'closed', close_reason = $3, duplicate_of = $4, closed_at = now(), closed_by = $5, closed_by_tx = $6, closed_by_project_id = $7, pinned_at = NULL, updated_at = now()
WHERE project_id = $1 AND number = $2 AND state = 'open' RETURNING *;

-- name: ReopenIssue :one
UPDATE issues SET state = 'open', close_reason = NULL, duplicate_of = NULL, closed_at = NULL, closed_by = NULL, closed_by_tx = NULL, closed_by_project_id = NULL, status = 'todo', updated_at = now()
WHERE project_id = $1 AND number = $2 AND state = 'closed' RETURNING *;

-- name: SetIssueStatus :exec
UPDATE issues SET status = $3, updated_at = now() WHERE project_id = $1 AND number = $2 AND state = 'open';

-- name: SetIssueAccepted :exec
UPDATE issues SET accepted = $3, updated_at = now() WHERE project_id = $1 AND number = $2;

-- name: SetIssueMilestone :exec
UPDATE issues SET milestone_id = $3, milestone_rank = NULL, updated_at = now() WHERE project_id = $1 AND number = $2;

-- name: SetIssueLock :exec
UPDATE issues SET locked = $3, lock_reason = $4, updated_at = now() WHERE project_id = $1 AND number = $2;

-- name: TouchIssue :exec
UPDATE issues SET updated_at = now() WHERE project_id = $1 AND number = $2;

-- Los issues cuyo título o algún comentario a la vista contiene el texto, o que tienen ese número: una sola vez por búsqueda,
-- para la lista y la cuenta. `text` llega escapado para LIKE. issue_search (migración 20261251000150) tiene en minúsculas, en
-- una fila cada uno, el título y los comentarios que no están eliminados, pendientes ni ocultos.
-- name: IssuesMatchingText :many
SELECT s.issue_id FROM issue_search s
WHERE s.project_id = ANY(sqlc.arg(project_ids)::uuid[]) AND s.doc LIKE '%' || lower(sqlc.arg(text)::text) || '%'
UNION
SELECT i.id FROM issues i
WHERE i.project_id = ANY(sqlc.arg(project_ids)::uuid[])
  AND i.number = CASE WHEN ltrim(sqlc.arg(text)::text, '#') ~ '^[1-9][0-9]{0,9}$' THEN ltrim(sqlc.arg(text)::text, '#')::bigint END;

-- Dónde está asignado `name` (vacío: nadie) o alguno de `names` (en minúsculas), hasta max_rows: si son pocos, la lista y la
-- cuenta parten de ellos (llegan en `text_matches`) en vez de recorrer los issues de los proyectos.
-- name: IssuesAssignedTo :many
SELECT a.issue_id FROM issue_assignees a
WHERE a.org_id = ANY(ARRAY(SELECT p.org_id FROM projects p WHERE p.id = ANY(sqlc.arg(project_ids)::uuid[])))
  AND a.name_key = ANY(sqlc.arg(names)::text[] || lower(sqlc.arg(name)::text))
LIMIT sqlc.arg(max_rows);

-- `subject_key = (SELECT i.number::text)` y no `= i.number::text`: la conversión de entero a texto no es «leakproof», y en una tabla
-- con RLS eso impide usar la clave del índice (project_id, subject_kind, subject_key): se recorrían todos los comentarios del
-- proyecto por cada fila. Envuelta en una subconsulta llega como parámetro y el índice la usa.
-- Primero se filtra, se ordena y se corta (la subconsulta); las cifras de cada fila se calculan solo para la página. Cuántos hay
-- en total lo dice CountIssuesFiltered: contar aquí obligaba a leer y ordenar todos. Sin `sort`, el orden por defecto sale de
-- issues_recent_idx e issues_default_idx cuando hay un solo proyecto. El ORDER BY de fuera repite el de dentro.
-- `etiqueta:`, `comenta:` y los comentarios de `participa:` miran issue por issue a propósito: así la lista para a las 30 filas.
-- Con un IN sin correlación lee el conjunto entero antes de la primera y, con un filtro muy común, tarda hasta 40 veces más.
-- name: ListIssues :many
SELECT i.*, m.title AS milestone_title,
       (SELECT count(*) FROM conv_comments c WHERE c.project_id = i.project_id AND c.subject_kind = 'issue' AND c.subject_key = (SELECT i.number::text)
          AND c.role = 'comment' AND c.thread_id IS NULL AND c.deleted_at IS NULL)::bigint AS comment_count,
       COALESCE((SELECT pp.number FROM issue_parents ip JOIN issues pp ON pp.id = ip.parent_id WHERE ip.child_id = i.id), 0)::integer AS parent_number,
       -- `cross_readable` son los otros proyectos que quien lista puede leer: de los demás no se cuenta nada.
       ((SELECT count(*) FROM issue_parents ip WHERE ip.parent_id = i.id)
        + (SELECT count(*) FROM issue_cross_links kx JOIN issues kc ON kc.id = kx.to_id WHERE kx.kind = 'parent' AND kx.from_id = i.id AND kc.project_id = ANY(sqlc.arg(cross_readable)::uuid[])))::integer AS sub_total,
       ((SELECT count(*) FROM issue_parents ip JOIN issues cc ON cc.id = ip.child_id WHERE ip.parent_id = i.id AND cc.state = 'closed')
        + (SELECT count(*) FROM issue_cross_links kx JOIN issues kc ON kc.id = kx.to_id WHERE kx.kind = 'parent' AND kx.from_id = i.id AND kc.state = 'closed' AND kc.project_id = ANY(sqlc.arg(cross_readable)::uuid[])))::integer AS sub_closed,
       ((SELECT count(*) FROM issue_blocks x JOIN issues bb ON bb.id = x.blocker_id WHERE x.blocked_id = i.id AND bb.state = 'open')
        + (SELECT count(*) FROM issue_cross_links cx JOIN issues cb ON cb.id = cx.from_id WHERE cx.kind = 'blocks' AND cx.to_id = i.id AND cb.state = 'open' AND cb.project_id = ANY(sqlc.arg(cross_readable)::uuid[])))::integer AS open_blockers
FROM (
  SELECT i.*
  FROM issues i
  WHERE i.project_id = ANY(sqlc.arg(project_ids)::uuid[])
    AND (cardinality(sqlc.arg(project_ids)::uuid[]) <> 1 OR i.project_id = (sqlc.arg(project_ids)::uuid[])[1])
    AND i.project_id NOT IN (SELECT x.id FROM projects x WHERE x.issues_off) -- sección apagada: no sale en ninguna lista
    AND (sqlc.arg(state)::text = '' OR i.state = sqlc.arg(state))
    AND (sqlc.arg(reason)::text = '' OR i.close_reason = sqlc.arg(reason))
    AND (sqlc.arg(kind)::text = '' OR i.kind = sqlc.arg(kind))
    -- El tipo se busca por su nombre en la organización del proyecto de cada issue; `ninguno`, sin tipo.
    AND (sqlc.arg(type_name)::text = '' OR (sqlc.arg(type_name) = 'ninguno') <> EXISTS (
          SELECT 1 FROM issue_types ty JOIN projects tp ON tp.org_id = ty.org_id
          WHERE ty.id = i.type_id AND tp.id = i.project_id AND (sqlc.arg(type_name) = 'ninguno' OR lower(ty.name) = lower(sqlc.arg(type_name)))))
    AND (sqlc.arg(status)::text = '' OR i.status = sqlc.arg(status))
    AND (sqlc.arg(author)::text = '' OR i.author_key = lower(sqlc.arg(author)))
    AND (sqlc.arg(author_kind)::text = '' OR i.author_kind = sqlc.arg(author_kind))
    AND (sqlc.arg(milestone)::text = '' OR (sqlc.arg(milestone) = '*' AND i.milestone_id IS NOT NULL) OR (sqlc.arg(milestone) = 'ninguno' AND i.milestone_id IS NULL) OR EXISTS (SELECT 1 FROM milestones mf WHERE mf.id = i.milestone_id AND lower(mf.title) = lower(sqlc.arg(milestone))))
    AND (sqlc.arg(assignee)::text = '' OR (sqlc.arg(assignee) = 'ninguno' AND NOT EXISTS (SELECT 1 FROM issue_assignees a WHERE a.issue_id = i.id))
         OR (sqlc.arg(assignee) = '*' AND EXISTS (SELECT 1 FROM issue_assignees a WHERE a.issue_id = i.id))
         OR EXISTS (SELECT 1 FROM issue_assignees a WHERE a.issue_id = i.id AND a.name_key = lower(sqlc.arg(assignee))))
    AND (sqlc.arg(assignee_kind)::text = '' OR EXISTS (SELECT 1 FROM issue_assignees a WHERE a.issue_id = i.id AND a.kind = sqlc.arg(assignee_kind)))
    AND (sqlc.arg(no_label)::boolean = false OR NOT EXISTS (SELECT 1 FROM label_applications la WHERE la.project_id = i.project_id AND la.subject_kind = 'issue' AND la.subject_key = (SELECT i.number::text)))
    AND (cardinality(sqlc.arg(label_names)::text[]) = 0 OR NOT EXISTS (
          SELECT 1 FROM unnest(sqlc.arg(label_names)::text[]) AS want(name)
          WHERE NOT EXISTS (SELECT 1 FROM label_applications la JOIN labels l ON l.id = la.label_id
                            WHERE la.project_id = i.project_id AND la.subject_kind = 'issue' AND la.subject_key = (SELECT i.number::text) AND lower(l.name) = lower(want.name))))
    -- `-etiqueta:`: ninguna de estas puesta (llegan en minúsculas).
    AND (cardinality(sqlc.arg(not_labels)::text[]) = 0 OR NOT EXISTS (
          SELECT 1 FROM label_applications la JOIN labels l ON l.id = la.label_id
          WHERE la.project_id = i.project_id AND la.subject_kind = 'issue' AND la.subject_key = (SELECT i.number::text) AND lower(l.name) = ANY(sqlc.arg(not_labels)::text[])))
    -- `comenta:`: tiene un comentario suyo a la vista.
    AND (sqlc.arg(commenter)::text = '' OR EXISTS (
          SELECT 1 FROM conv_comments c WHERE c.project_id = i.project_id AND c.subject_kind = 'issue' AND c.subject_key = (SELECT i.number::text)
            AND c.role = 'comment' AND lower(c.author_name) = lower(sqlc.arg(commenter)) AND c.deleted_at IS NULL AND c.pending_by IS NULL AND NOT EXISTS (SELECT 1 FROM conv_moderation h WHERE h.comment_id = c.id AND h.kind = 'hidden')))
    -- `participa:`: lo abrió, lo tiene asignado, comentó o la mencionaron.
    AND (sqlc.arg(involves)::text = '' OR lower(i.author_name) = lower(sqlc.arg(involves))
         OR EXISTS (SELECT 1 FROM issue_assignees a WHERE a.issue_id = i.id AND lower(a.name) = lower(sqlc.arg(involves)))
         OR EXISTS (SELECT 1 FROM conv_comments c WHERE c.project_id = i.project_id AND c.subject_kind = 'issue' AND c.subject_key = (SELECT i.number::text)
                      AND c.role = 'comment' AND lower(c.author_name) = lower(sqlc.arg(involves)) AND c.deleted_at IS NULL AND c.pending_by IS NULL AND NOT EXISTS (SELECT 1 FROM conv_moderation h WHERE h.comment_id = c.id AND h.kind = 'hidden'))
         OR (i.project_id, i.number::text) IN (
              SELECT n.project_id, n.subject_key FROM conv_notices n WHERE n.kind = 'mention' AND n.subject_kind = 'issue'
                AND (n.recipient_user_id = sqlc.arg(involves_user)::uuid OR lower(n.recipient_agent) = lower(sqlc.arg(involves)))))
    -- Los avisos de mención se leen una vez (el IN sin correlación se resuelve con una tabla hash), no una vez por issue.
    AND (sqlc.arg(mentioned_user)::uuid = '00000000-0000-0000-0000-000000000000'::uuid OR (i.project_id, i.number::text) IN (
          SELECT n.project_id, n.subject_key FROM conv_notices n WHERE n.recipient_user_id = sqlc.arg(mentioned_user)::uuid
            AND n.kind = 'mention' AND n.subject_kind = 'issue'))
    -- La búsqueda por texto llega resuelta (IssuesMatchingText), y sin texto, el asignado de quien tiene pocos
    -- (IssuesAssignedTo): nulo, ni lo uno ni lo otro. Con pocas coincidencias `= ANY` va por el
    -- índice; con muchas, el IN las pone en una tabla hash también en un plan genérico, donde `= ANY` las recorrería por fila.
    AND (sqlc.arg(text_matches)::uuid[] IS NULL OR CASE WHEN cardinality(sqlc.arg(text_matches)::uuid[]) <= 1000
         THEN i.id = ANY(sqlc.arg(text_matches)::uuid[]) ELSE i.id IN (SELECT unnest(sqlc.arg(text_matches)::uuid[])) END)
    AND (sqlc.arg(parent)::integer = 0 OR EXISTS (SELECT 1 FROM issue_parents ip JOIN issues pp ON pp.id = ip.parent_id WHERE ip.child_id = i.id AND pp.number = sqlc.arg(parent)))
    AND (sqlc.arg(children)::text = '' OR (sqlc.arg(children) <> 'hechos' AND (sqlc.arg(children) = '*') = (EXISTS (SELECT 1 FROM issue_parents ip WHERE ip.parent_id = i.id)
            OR EXISTS (SELECT 1 FROM issue_cross_links kx JOIN issues kc ON kc.id = kx.to_id WHERE kx.kind = 'parent' AND kx.from_id = i.id AND kc.project_id = ANY(sqlc.arg(cross_readable)::uuid[]))))
        OR (sqlc.arg(children) = 'hechos' AND (EXISTS (SELECT 1 FROM issue_parents ip WHERE ip.parent_id = i.id)
                OR EXISTS (SELECT 1 FROM issue_cross_links kx JOIN issues kc ON kc.id = kx.to_id WHERE kx.kind = 'parent' AND kx.from_id = i.id AND kc.project_id = ANY(sqlc.arg(cross_readable)::uuid[])))
            AND NOT EXISTS (SELECT 1 FROM issue_parents ip JOIN issues cc ON cc.id = ip.child_id WHERE ip.parent_id = i.id AND cc.state = 'open')
            AND NOT EXISTS (SELECT 1 FROM issue_cross_links kx JOIN issues kc ON kc.id = kx.to_id WHERE kx.kind = 'parent' AND kx.from_id = i.id AND kc.project_id = ANY(sqlc.arg(cross_readable)::uuid[]) AND kc.state = 'open')))
    AND (sqlc.arg(no_parent)::boolean = false OR NOT (EXISTS (SELECT 1 FROM issue_parents ip WHERE ip.child_id = i.id)
        OR EXISTS (SELECT 1 FROM issue_cross_links kx JOIN issues kp ON kp.id = kx.from_id WHERE kx.kind = 'parent' AND kx.to_id = i.id AND kp.project_id = ANY(sqlc.arg(cross_readable)::uuid[]))))
    AND (sqlc.arg(blocked)::text = '' OR ((sqlc.arg(blocked) = 'si') = (i.state = 'open' AND (EXISTS (SELECT 1 FROM issue_blocks x JOIN issues bb ON bb.id = x.blocker_id WHERE x.blocked_id = i.id AND bb.state = 'open') OR EXISTS (SELECT 1 FROM issue_cross_links cx JOIN issues cb ON cb.id = cx.from_id WHERE cx.kind = 'blocks' AND cx.to_id = i.id AND cb.state = 'open' AND cb.project_id = ANY(sqlc.arg(cross_readable)::uuid[]))))))
    -- `cola:`: solo en los proyectos de `queue_projects` (aquellos de los que quien busca es miembro).
    AND (sqlc.arg(queued)::text = '' OR (i.project_id = ANY(sqlc.arg(queue_projects)::uuid[])
         AND (sqlc.arg(queued)::text = 'si') = (i.state = 'open' AND EXISTS (SELECT 1 FROM issue_queue iq WHERE iq.issue_id = i.id))))
    AND (sqlc.arg(blocks)::text = '' OR ((sqlc.arg(blocks) = 'si') = (i.state = 'open' AND (EXISTS (SELECT 1 FROM issue_blocks z JOIN issues zz ON zz.id = z.blocked_id WHERE z.blocker_id = i.id AND zz.state = 'open') OR EXISTS (SELECT 1 FROM issue_cross_links cz JOIN issues cd ON cd.id = cz.to_id WHERE cz.kind = 'blocks' AND cz.from_id = i.id AND cd.state = 'open' AND cd.project_id = ANY(sqlc.arg(cross_readable)::uuid[]))))))
    -- Varios valores, negaciones y fechas (docs/diseno/CALIFICADORES-DE-BUSQUEDA.md). Las listas llegan vacías, no nulas, y en
    -- minúsculas salvo any_labels (cada elemento, nombres separados por coma: basta una de ellas).
    AND (cardinality(sqlc.arg(any_labels)::text[]) = 0 OR NOT EXISTS (
          SELECT 1 FROM unnest(sqlc.arg(any_labels)::text[]) AS grp(names)
          WHERE NOT EXISTS (SELECT 1 FROM label_applications la JOIN labels l ON l.id = la.label_id
                            WHERE la.project_id = i.project_id AND la.subject_kind = 'issue' AND la.subject_key = (SELECT i.number::text)
                              AND lower(l.name) = ANY(string_to_array(lower(grp.names), ',')))))
    AND (cardinality(sqlc.arg(any_authors)::text[]) = 0 OR i.author_key = ANY(sqlc.arg(any_authors)::text[]))
    AND (cardinality(sqlc.arg(not_authors)::text[]) = 0 OR lower(i.author_name) <> ALL(sqlc.arg(not_authors)::text[]))
    AND (cardinality(sqlc.arg(any_assignees)::text[]) = 0 OR EXISTS (SELECT 1 FROM issue_assignees a WHERE a.issue_id = i.id AND a.name_key = ANY(sqlc.arg(any_assignees)::text[])))
    AND (cardinality(sqlc.arg(not_assignees)::text[]) = 0 OR NOT EXISTS (SELECT 1 FROM issue_assignees a WHERE a.issue_id = i.id AND lower(a.name) = ANY(sqlc.arg(not_assignees)::text[])))
    AND (cardinality(sqlc.arg(not_milestones)::text[]) = 0 OR NOT EXISTS (SELECT 1 FROM milestones mf WHERE mf.id = i.milestone_id AND lower(mf.title) = ANY(sqlc.arg(not_milestones)::text[])))
    AND (sqlc.narg(created_from)::timestamptz IS NULL OR i.created_at >= sqlc.narg(created_from)::timestamptz)
    AND (sqlc.narg(created_to)::timestamptz IS NULL OR i.created_at < sqlc.narg(created_to)::timestamptz)
    AND (sqlc.narg(updated_from)::timestamptz IS NULL OR i.updated_at >= sqlc.narg(updated_from)::timestamptz)
    AND (sqlc.narg(updated_to)::timestamptz IS NULL OR i.updated_at < sqlc.narg(updated_to)::timestamptz)
    AND (sqlc.narg(closed_from)::timestamptz IS NULL OR i.closed_at >= sqlc.narg(closed_from)::timestamptz)
    AND (sqlc.narg(closed_to)::timestamptz IS NULL OR i.closed_at < sqlc.narg(closed_to)::timestamptz)
    -- Triaje: `sin:respuesta` es que nadie más que quien lo abrió ha comentado; `respuesta:del-autor`, que otro contestó y quien
    -- lo abrió volvió a escribir. Cuentan los comentarios a la vista.
    AND (sqlc.arg(response)::text <> 'ninguna' OR NOT EXISTS (
          SELECT 1 FROM conv_comments c WHERE c.project_id = i.project_id AND c.subject_kind = 'issue' AND c.subject_key = (SELECT i.number::text)
          AND c.role = 'comment' AND c.author_kind <> 'system' AND c.deleted_at IS NULL AND c.pending_by IS NULL
          AND NOT EXISTS (SELECT 1 FROM conv_moderation h WHERE h.comment_id = c.id AND h.kind = 'hidden')
            AND (c.author_kind <> i.author_kind OR lower(c.author_name) <> lower(i.author_name))))
    AND (sqlc.arg(response)::text <> 'del-autor' OR COALESCE((
          SELECT max(c.created_at) FILTER (WHERE c.author_kind = i.author_kind AND lower(c.author_name) = lower(i.author_name))
               > max(c.created_at) FILTER (WHERE c.author_kind <> i.author_kind OR lower(c.author_name) <> lower(i.author_name))
          FROM conv_comments c WHERE c.project_id = i.project_id AND c.subject_kind = 'issue' AND c.subject_key = (SELECT i.number::text)
          AND c.role = 'comment' AND c.author_kind <> 'system' AND c.deleted_at IS NULL AND c.pending_by IS NULL
          AND NOT EXISTS (SELECT 1 FROM conv_moderation h WHERE h.comment_id = c.id AND h.kind = 'hidden')), false))
    AND (sqlc.arg(only_numbers)::integer[] IS NULL OR i.number = ANY(sqlc.arg(only_numbers)::integer[]))
    AND (sqlc.arg(pinned_only)::boolean = false OR i.pinned_at IS NOT NULL)
    AND (sqlc.arg(accepted_only)::boolean = false OR i.accepted) -- `is:aceptado`
    -- Estimaciones (estimaciones.go): solo cuentan en los proyectos que las tienen encendidas.
    AND (sqlc.narg(estimate_min)::integer IS NULL OR (i.estimate >= sqlc.narg(estimate_min)::integer AND EXISTS (SELECT 1 FROM project_estimates pe WHERE pe.project_id = i.project_id)))
    AND (sqlc.narg(estimate_max)::integer IS NULL OR (i.estimate <= sqlc.narg(estimate_max)::integer AND EXISTS (SELECT 1 FROM project_estimates pe WHERE pe.project_id = i.project_id)))
    AND (sqlc.arg(estimated)::text = '' OR (sqlc.arg(estimated) = '*') = (i.estimate IS NOT NULL AND EXISTS (SELECT 1 FROM project_estimates pe WHERE pe.project_id = i.project_id)))
    -- Fecha límite (fecha_limite.go): `due_to` queda fuera del intervalo; vencido es abierto y pasado el día (UTC).
    AND (sqlc.arg(dated)::text = '' OR (sqlc.arg(dated) = '*') = (i.due_on IS NOT NULL))
    AND (sqlc.narg(due_from)::date IS NULL OR i.due_on >= sqlc.narg(due_from)::date)
    AND (sqlc.narg(due_to)::date IS NULL OR i.due_on < sqlc.narg(due_to)::date)
    AND (sqlc.arg(overdue)::boolean = false OR (i.state = 'open' AND i.due_on IS NOT NULL AND i.due_on < (now() AT TIME ZONE 'UTC')::date))
  ORDER BY
    (NOT sqlc.arg(pinned_first)::boolean OR i.pinned_at IS NULL),
    CASE WHEN sqlc.arg(pinned_first)::boolean THEN i.pinned_at END DESC,
    CASE WHEN sqlc.arg(sort)::text = 'antiguos' THEN i.created_at END ASC,
    CASE WHEN sqlc.arg(sort)::text = 'actualizados' THEN i.updated_at END DESC,
    CASE WHEN sqlc.arg(sort)::text = 'comentados' THEN (SELECT count(*) FROM conv_comments c WHERE c.project_id = i.project_id AND c.subject_kind = 'issue' AND c.subject_key = (SELECT i.number::text) AND c.deleted_at IS NULL) END DESC,
    CASE WHEN sqlc.arg(sort)::text = 'estimacion' AND EXISTS (SELECT 1 FROM project_estimates pe WHERE pe.project_id = i.project_id) THEN i.estimate END DESC NULLS LAST,
    CASE WHEN sqlc.arg(sort)::text = 'vence' THEN i.due_on END ASC NULLS LAST,
    i.created_at DESC, i.id -- el último desempata: sin él, dos páginas pueden repetir o saltarse issues
  LIMIT sqlc.arg(max_rows) OFFSET sqlc.arg(skip_rows)
) i
LEFT JOIN milestones m ON m.id = i.milestone_id
ORDER BY
  (NOT sqlc.arg(pinned_first)::boolean OR i.pinned_at IS NULL),
  CASE WHEN sqlc.arg(pinned_first)::boolean THEN i.pinned_at END DESC,
  CASE WHEN sqlc.arg(sort)::text = 'antiguos' THEN i.created_at END ASC,
  CASE WHEN sqlc.arg(sort)::text = 'actualizados' THEN i.updated_at END DESC,
  CASE WHEN sqlc.arg(sort)::text = 'comentados' THEN (SELECT count(*) FROM conv_comments c WHERE c.project_id = i.project_id AND c.subject_kind = 'issue' AND c.subject_key = (SELECT i.number::text) AND c.deleted_at IS NULL) END DESC,
  CASE WHEN sqlc.arg(sort)::text = 'estimacion' AND EXISTS (SELECT 1 FROM project_estimates pe WHERE pe.project_id = i.project_id) THEN i.estimate END DESC NULLS LAST,
  CASE WHEN sqlc.arg(sort)::text = 'vence' THEN i.due_on END ASC NULLS LAST,
  i.created_at DESC, i.id;

-- Cuántos cumplen la búsqueda de ListIssues, por estado. Los filtros son los mismos, sin el de estado, el orden ni la página:
-- lo que se cambie allí se cambia aquí.
-- name: CountIssuesFiltered :many
SELECT i.state, count(*)::bigint AS n
FROM issues i
WHERE i.project_id = ANY(sqlc.arg(project_ids)::uuid[])
  AND i.project_id NOT IN (SELECT x.id FROM projects x WHERE x.issues_off)
  AND (sqlc.arg(reason)::text = '' OR i.close_reason = sqlc.arg(reason))
  AND (sqlc.arg(kind)::text = '' OR i.kind = sqlc.arg(kind))
  AND (sqlc.arg(type_name)::text = '' OR (sqlc.arg(type_name) = 'ninguno') <> EXISTS (
        SELECT 1 FROM issue_types ty JOIN projects tp ON tp.org_id = ty.org_id
        WHERE ty.id = i.type_id AND tp.id = i.project_id AND (sqlc.arg(type_name) = 'ninguno' OR lower(ty.name) = lower(sqlc.arg(type_name)))))
  AND (sqlc.arg(status)::text = '' OR i.status = sqlc.arg(status))
  AND (sqlc.arg(author)::text = '' OR i.author_key = lower(sqlc.arg(author)))
  AND (sqlc.arg(author_kind)::text = '' OR i.author_kind = sqlc.arg(author_kind))
  AND (sqlc.arg(milestone)::text = '' OR (sqlc.arg(milestone) = '*' AND i.milestone_id IS NOT NULL) OR (sqlc.arg(milestone) = 'ninguno' AND i.milestone_id IS NULL) OR EXISTS (SELECT 1 FROM milestones mf WHERE mf.id = i.milestone_id AND lower(mf.title) = lower(sqlc.arg(milestone))))
  AND (sqlc.arg(assignee)::text = '' OR (sqlc.arg(assignee) = 'ninguno' AND NOT EXISTS (SELECT 1 FROM issue_assignees a WHERE a.issue_id = i.id))
       OR (sqlc.arg(assignee) = '*' AND EXISTS (SELECT 1 FROM issue_assignees a WHERE a.issue_id = i.id))
       OR EXISTS (SELECT 1 FROM issue_assignees a WHERE a.issue_id = i.id AND a.name_key = lower(sqlc.arg(assignee))))
  AND (sqlc.arg(assignee_kind)::text = '' OR EXISTS (SELECT 1 FROM issue_assignees a WHERE a.issue_id = i.id AND a.kind = sqlc.arg(assignee_kind)))
  AND (sqlc.arg(no_label)::boolean = false OR NOT EXISTS (SELECT 1 FROM label_applications la WHERE la.project_id = i.project_id AND la.subject_kind = 'issue' AND la.subject_key = (SELECT i.number::text)))
  AND (cardinality(sqlc.arg(label_names)::text[]) = 0 OR NOT EXISTS (
        SELECT 1 FROM unnest(sqlc.arg(label_names)::text[]) AS want(name)
        WHERE NOT EXISTS (SELECT 1 FROM label_applications la JOIN labels l ON l.id = la.label_id
                          WHERE la.project_id = i.project_id AND la.subject_kind = 'issue' AND la.subject_key = (SELECT i.number::text) AND lower(l.name) = lower(want.name))))
  -- `-etiqueta:`: ninguna de estas puesta (llegan en minúsculas).
  AND (cardinality(sqlc.arg(not_labels)::text[]) = 0 OR NOT EXISTS (
        SELECT 1 FROM label_applications la JOIN labels l ON l.id = la.label_id
        WHERE la.project_id = i.project_id AND la.subject_kind = 'issue' AND la.subject_key = (SELECT i.number::text) AND lower(l.name) = ANY(sqlc.arg(not_labels)::text[])))
  -- `comenta:`: tiene un comentario suyo a la vista.
  AND (sqlc.arg(commenter)::text = '' OR EXISTS (
        SELECT 1 FROM conv_comments c WHERE c.project_id = i.project_id AND c.subject_kind = 'issue' AND c.subject_key = (SELECT i.number::text)
          AND c.role = 'comment' AND lower(c.author_name) = lower(sqlc.arg(commenter)) AND c.deleted_at IS NULL AND c.pending_by IS NULL AND NOT EXISTS (SELECT 1 FROM conv_moderation h WHERE h.comment_id = c.id AND h.kind = 'hidden')))
  -- `participa:`: lo abrió, lo tiene asignado, comentó o la mencionaron.
  AND (sqlc.arg(involves)::text = '' OR lower(i.author_name) = lower(sqlc.arg(involves))
       OR EXISTS (SELECT 1 FROM issue_assignees a WHERE a.issue_id = i.id AND lower(a.name) = lower(sqlc.arg(involves)))
       OR EXISTS (SELECT 1 FROM conv_comments c WHERE c.project_id = i.project_id AND c.subject_kind = 'issue' AND c.subject_key = (SELECT i.number::text)
                    AND c.role = 'comment' AND lower(c.author_name) = lower(sqlc.arg(involves)) AND c.deleted_at IS NULL AND c.pending_by IS NULL AND NOT EXISTS (SELECT 1 FROM conv_moderation h WHERE h.comment_id = c.id AND h.kind = 'hidden'))
       OR (i.project_id, i.number::text) IN (
            SELECT n.project_id, n.subject_key FROM conv_notices n WHERE n.kind = 'mention' AND n.subject_kind = 'issue'
              AND (n.recipient_user_id = sqlc.arg(involves_user)::uuid OR lower(n.recipient_agent) = lower(sqlc.arg(involves)))))
  -- Los avisos de mención se leen una vez (el IN sin correlación se resuelve con una tabla hash), no una vez por issue.
  AND (sqlc.arg(mentioned_user)::uuid = '00000000-0000-0000-0000-000000000000'::uuid OR (i.project_id, i.number::text) IN (
        SELECT n.project_id, n.subject_key FROM conv_notices n WHERE n.recipient_user_id = sqlc.arg(mentioned_user)::uuid
          AND n.kind = 'mention' AND n.subject_kind = 'issue'))
  AND (sqlc.arg(text_matches)::uuid[] IS NULL OR CASE WHEN cardinality(sqlc.arg(text_matches)::uuid[]) <= 1000
       THEN i.id = ANY(sqlc.arg(text_matches)::uuid[]) ELSE i.id IN (SELECT unnest(sqlc.arg(text_matches)::uuid[])) END)
  AND (sqlc.arg(parent)::integer = 0 OR EXISTS (SELECT 1 FROM issue_parents ip JOIN issues pp ON pp.id = ip.parent_id WHERE ip.child_id = i.id AND pp.number = sqlc.arg(parent)))
  AND (sqlc.arg(children)::text = '' OR (sqlc.arg(children) <> 'hechos' AND (sqlc.arg(children) = '*') = (EXISTS (SELECT 1 FROM issue_parents ip WHERE ip.parent_id = i.id)
          OR EXISTS (SELECT 1 FROM issue_cross_links kx JOIN issues kc ON kc.id = kx.to_id WHERE kx.kind = 'parent' AND kx.from_id = i.id AND kc.project_id = ANY(sqlc.arg(cross_readable)::uuid[]))))
      OR (sqlc.arg(children) = 'hechos' AND (EXISTS (SELECT 1 FROM issue_parents ip WHERE ip.parent_id = i.id)
              OR EXISTS (SELECT 1 FROM issue_cross_links kx JOIN issues kc ON kc.id = kx.to_id WHERE kx.kind = 'parent' AND kx.from_id = i.id AND kc.project_id = ANY(sqlc.arg(cross_readable)::uuid[])))
          AND NOT EXISTS (SELECT 1 FROM issue_parents ip JOIN issues cc ON cc.id = ip.child_id WHERE ip.parent_id = i.id AND cc.state = 'open')
          AND NOT EXISTS (SELECT 1 FROM issue_cross_links kx JOIN issues kc ON kc.id = kx.to_id WHERE kx.kind = 'parent' AND kx.from_id = i.id AND kc.project_id = ANY(sqlc.arg(cross_readable)::uuid[]) AND kc.state = 'open')))
  AND (sqlc.arg(no_parent)::boolean = false OR NOT (EXISTS (SELECT 1 FROM issue_parents ip WHERE ip.child_id = i.id)
      OR EXISTS (SELECT 1 FROM issue_cross_links kx JOIN issues kp ON kp.id = kx.from_id WHERE kx.kind = 'parent' AND kx.to_id = i.id AND kp.project_id = ANY(sqlc.arg(cross_readable)::uuid[]))))
  AND (sqlc.arg(blocked)::text = '' OR ((sqlc.arg(blocked) = 'si') = (i.state = 'open' AND (EXISTS (SELECT 1 FROM issue_blocks x JOIN issues bb ON bb.id = x.blocker_id WHERE x.blocked_id = i.id AND bb.state = 'open') OR EXISTS (SELECT 1 FROM issue_cross_links cx JOIN issues cb ON cb.id = cx.from_id WHERE cx.kind = 'blocks' AND cx.to_id = i.id AND cb.state = 'open' AND cb.project_id = ANY(sqlc.arg(cross_readable)::uuid[]))))))
  AND (sqlc.arg(queued)::text = '' OR (i.project_id = ANY(sqlc.arg(queue_projects)::uuid[])
       AND (sqlc.arg(queued)::text = 'si') = (i.state = 'open' AND EXISTS (SELECT 1 FROM issue_queue iq WHERE iq.issue_id = i.id))))
  AND (sqlc.arg(blocks)::text = '' OR ((sqlc.arg(blocks) = 'si') = (i.state = 'open' AND (EXISTS (SELECT 1 FROM issue_blocks z JOIN issues zz ON zz.id = z.blocked_id WHERE z.blocker_id = i.id AND zz.state = 'open') OR EXISTS (SELECT 1 FROM issue_cross_links cz JOIN issues cd ON cd.id = cz.to_id WHERE cz.kind = 'blocks' AND cz.from_id = i.id AND cd.state = 'open' AND cd.project_id = ANY(sqlc.arg(cross_readable)::uuid[]))))))
  -- Varios valores, negaciones y fechas (docs/diseno/CALIFICADORES-DE-BUSQUEDA.md). Las listas llegan vacías, no nulas, y en
  -- minúsculas salvo any_labels (cada elemento, nombres separados por coma: basta una de ellas).
  AND (cardinality(sqlc.arg(any_labels)::text[]) = 0 OR NOT EXISTS (
        SELECT 1 FROM unnest(sqlc.arg(any_labels)::text[]) AS grp(names)
        WHERE NOT EXISTS (SELECT 1 FROM label_applications la JOIN labels l ON l.id = la.label_id
                          WHERE la.project_id = i.project_id AND la.subject_kind = 'issue' AND la.subject_key = (SELECT i.number::text)
                            AND lower(l.name) = ANY(string_to_array(lower(grp.names), ',')))))
  AND (cardinality(sqlc.arg(any_authors)::text[]) = 0 OR i.author_key = ANY(sqlc.arg(any_authors)::text[]))
  AND (cardinality(sqlc.arg(not_authors)::text[]) = 0 OR lower(i.author_name) <> ALL(sqlc.arg(not_authors)::text[]))
  AND (cardinality(sqlc.arg(any_assignees)::text[]) = 0 OR EXISTS (SELECT 1 FROM issue_assignees a WHERE a.issue_id = i.id AND a.name_key = ANY(sqlc.arg(any_assignees)::text[])))
  AND (cardinality(sqlc.arg(not_assignees)::text[]) = 0 OR NOT EXISTS (SELECT 1 FROM issue_assignees a WHERE a.issue_id = i.id AND lower(a.name) = ANY(sqlc.arg(not_assignees)::text[])))
  AND (cardinality(sqlc.arg(not_milestones)::text[]) = 0 OR NOT EXISTS (SELECT 1 FROM milestones mf WHERE mf.id = i.milestone_id AND lower(mf.title) = ANY(sqlc.arg(not_milestones)::text[])))
  AND (sqlc.narg(created_from)::timestamptz IS NULL OR i.created_at >= sqlc.narg(created_from)::timestamptz)
  AND (sqlc.narg(created_to)::timestamptz IS NULL OR i.created_at < sqlc.narg(created_to)::timestamptz)
  AND (sqlc.narg(updated_from)::timestamptz IS NULL OR i.updated_at >= sqlc.narg(updated_from)::timestamptz)
  AND (sqlc.narg(updated_to)::timestamptz IS NULL OR i.updated_at < sqlc.narg(updated_to)::timestamptz)
  AND (sqlc.narg(closed_from)::timestamptz IS NULL OR i.closed_at >= sqlc.narg(closed_from)::timestamptz)
  AND (sqlc.narg(closed_to)::timestamptz IS NULL OR i.closed_at < sqlc.narg(closed_to)::timestamptz)
  -- Triaje: `sin:respuesta` es que nadie más que quien lo abrió ha comentado; `respuesta:del-autor`, que otro contestó y quien
  -- lo abrió volvió a escribir. Cuentan los comentarios a la vista.
  AND (sqlc.arg(response)::text <> 'ninguna' OR NOT EXISTS (
        SELECT 1 FROM conv_comments c WHERE c.project_id = i.project_id AND c.subject_kind = 'issue' AND c.subject_key = (SELECT i.number::text)
        AND c.role = 'comment' AND c.author_kind <> 'system' AND c.deleted_at IS NULL AND c.pending_by IS NULL
        AND NOT EXISTS (SELECT 1 FROM conv_moderation h WHERE h.comment_id = c.id AND h.kind = 'hidden')
          AND (c.author_kind <> i.author_kind OR lower(c.author_name) <> lower(i.author_name))))
  AND (sqlc.arg(response)::text <> 'del-autor' OR COALESCE((
        SELECT max(c.created_at) FILTER (WHERE c.author_kind = i.author_kind AND lower(c.author_name) = lower(i.author_name))
             > max(c.created_at) FILTER (WHERE c.author_kind <> i.author_kind OR lower(c.author_name) <> lower(i.author_name))
        FROM conv_comments c WHERE c.project_id = i.project_id AND c.subject_kind = 'issue' AND c.subject_key = (SELECT i.number::text)
        AND c.role = 'comment' AND c.author_kind <> 'system' AND c.deleted_at IS NULL AND c.pending_by IS NULL
        AND NOT EXISTS (SELECT 1 FROM conv_moderation h WHERE h.comment_id = c.id AND h.kind = 'hidden')), false))
  AND (sqlc.arg(only_numbers)::integer[] IS NULL OR i.number = ANY(sqlc.arg(only_numbers)::integer[]))
  AND (sqlc.arg(pinned_only)::boolean = false OR i.pinned_at IS NOT NULL)
  AND (sqlc.arg(accepted_only)::boolean = false OR i.accepted)
  -- Estimación (internal/issues/estimaciones.go): como en ListIssues, solo en los proyectos que estiman.
  AND (sqlc.narg(estimate_min)::integer IS NULL OR (i.estimate >= sqlc.narg(estimate_min)::integer AND EXISTS (SELECT 1 FROM project_estimates pe WHERE pe.project_id = i.project_id)))
  AND (sqlc.narg(estimate_max)::integer IS NULL OR (i.estimate <= sqlc.narg(estimate_max)::integer AND EXISTS (SELECT 1 FROM project_estimates pe WHERE pe.project_id = i.project_id)))
  AND (sqlc.arg(estimated)::text = '' OR (sqlc.arg(estimated) = '*') = (i.estimate IS NOT NULL AND EXISTS (SELECT 1 FROM project_estimates pe WHERE pe.project_id = i.project_id)))
  -- Fecha límite, como en ListIssues.
  AND (sqlc.arg(dated)::text = '' OR (sqlc.arg(dated) = '*') = (i.due_on IS NOT NULL))
  AND (sqlc.narg(due_from)::date IS NULL OR i.due_on >= sqlc.narg(due_from)::date)
  AND (sqlc.narg(due_to)::date IS NULL OR i.due_on < sqlc.narg(due_to)::date)
  AND (sqlc.arg(overdue)::boolean = false OR (i.state = 'open' AND i.due_on IS NOT NULL AND i.due_on < (now() AT TIME ZONE 'UTC')::date))
GROUP BY i.state;

-- name: CountIssues :many
SELECT state, count(*)::bigint AS n FROM issues WHERE project_id = $1 GROUP BY state;

-- ---- asignados ----

-- name: AssignIssue :execrows
INSERT INTO issue_assignees (issue_id, name, kind, user_id, assigned_by) VALUES ($1, $2, $3, $4, $5) ON CONFLICT DO NOTHING;

-- name: UnassignIssue :execrows
DELETE FROM issue_assignees WHERE issue_id = $1 AND lower(name) = lower($2);

-- name: ListAssignees :many
SELECT * FROM issue_assignees WHERE issue_id = $1 ORDER BY assigned_at;

-- name: ListAssigneesForIssues :many
SELECT * FROM issue_assignees WHERE issue_id = ANY($1::uuid[]) ORDER BY assigned_at;

-- name: AssigneeUser :one
SELECT u.* FROM users u WHERE lower(u.handle) = lower($1) AND u.disabled_at IS NULL;

-- ---- hitos ----

-- name: InsertMilestone :one
INSERT INTO milestones (project_id, title, description, due_on, created_by) VALUES ($1, $2, $3, $4, $5) RETURNING *;

-- name: UpdateMilestone :one
UPDATE milestones SET title = $3, description = $4, due_on = $5 WHERE project_id = $1 AND id = $2 RETURNING *;

-- name: SetMilestoneState :exec
UPDATE milestones SET state = $3, closed_at = CASE WHEN $3 = 'closed' THEN now() ELSE NULL END WHERE project_id = $1 AND id = $2;

-- name: DeleteMilestone :execrows
DELETE FROM milestones WHERE project_id = $1 AND id = $2;

-- name: GetMilestone :one
SELECT * FROM milestones WHERE project_id = $1 AND id = $2;

-- name: GetMilestoneByTitle :one
SELECT * FROM milestones WHERE project_id = $1 AND lower(title) = lower($2);

-- name: ListMilestones :many
SELECT m.*,
  (SELECT count(*) FROM issues i WHERE i.milestone_id = m.id AND i.state = 'open')::bigint AS open_count,
  (SELECT count(*) FROM issues i WHERE i.milestone_id = m.id AND i.state = 'closed')::bigint AS closed_count,
  (SELECT COALESCE(sum(i.estimate), 0) FROM issues i WHERE i.milestone_id = m.id)::bigint AS estimate_total,
  (SELECT COALESCE(sum(i.estimate), 0) FROM issues i WHERE i.milestone_id = m.id AND i.state = 'closed')::bigint AS estimate_done,
  (SELECT count(*) FROM issues i WHERE i.milestone_id = m.id AND i.state = 'open' AND i.estimate IS NULL)::bigint AS unestimated_open
FROM milestones m WHERE m.project_id = $1 ORDER BY (m.state = 'closed'), m.due_on NULLS LAST, m.created_at;

-- Los hitos para un desplegable: sin contar sus issues.
-- name: ListMilestoneNames :many
SELECT id, title, state FROM milestones WHERE project_id = $1 ORDER BY (state = 'closed'), due_on NULLS LAST, created_at;

-- ---- enlace con los lands de jig ----

-- name: GetIssueScanState :one
SELECT scanned_tx FROM issue_scan_state WHERE project_id = $1;

-- name: SetIssueScanState :exec
INSERT INTO issue_scan_state (project_id, scanned_tx) VALUES ($1, $2)
ON CONFLICT (project_id) DO UPDATE SET scanned_tx = EXCLUDED.scanned_tx;

-- Los @N apartados porque no se dejaron leer, el que lleva más sin mirarse primero.
-- name: ListUnreadIssueScan :one
SELECT unread FROM issue_scan_state WHERE project_id = $1;

-- Aparta el @N, o lo manda al final si ya estaba.
-- name: DeferIssueScan :exec
UPDATE issue_scan_state SET unread = array_append(array_remove(unread, sqlc.arg(tx)::bigint), sqlc.arg(tx)::bigint)
WHERE project_id = sqlc.arg(project_id);

-- name: DoneIssueScan :exec
UPDATE issue_scan_state SET unread = array_remove(unread, sqlc.arg(tx)::bigint) WHERE project_id = sqlc.arg(project_id);

-- `project_id` es el proyecto del land; `issue_project_id`, el del issue (el mismo, salvo en `fixes otro#12`).

-- name: InsertIssueLandLink :exec
INSERT INTO issue_land_links (project_id, issue_project_id, issue_number, tx, rel, close_when, not_closed) VALUES ($1, $2, $3, $4, $5, $6, $7) ON CONFLICT DO NOTHING;

-- Los que ya toca cerrar: los de `entrar` y, hasta el @verde (`$2`), los que lo esperan. Los `sin_decidir` no salen.
-- name: PendingFixLinks :many
SELECT * FROM issue_land_links WHERE project_id = $1 AND rel = 'fixes' AND state = 'pending'
    AND (close_when = 'entrar' OR (close_when IN ('previo', 'verde') AND tx <= $2))
    AND issue_project_id NOT IN (SELECT x.id FROM projects x WHERE x.issues_off) -- apagados: queda pendiente hasta encenderlos
ORDER BY tx, issue_number;

-- name: DecideFixLinks :exec
UPDATE issue_land_links SET close_when = $2 WHERE project_id = $1 AND rel = 'fixes' AND state = 'pending' AND close_when = 'sin_decidir';

-- Cierre «sin esperar las pruebas»: queda atado a ese cambio mientras el cierre sea el mismo (`applied_at` = `closed_at`).
-- name: MarkFixClosedByHand :exec
UPDATE issue_land_links SET state = 'closed', close_when = 'a_mano', applied_at = $6
WHERE project_id = $1 AND issue_project_id = $2 AND issue_number = $3 AND tx = $4 AND rel = $5;

-- name: AppliedFixLinks :many
SELECT * FROM issue_land_links WHERE project_id = $1 AND rel = 'fixes' AND state = 'closed'
    AND issue_project_id NOT IN (SELECT x.id FROM projects x WHERE x.issues_off)
ORDER BY tx, issue_number;

-- Los revertidos cuya reversión tiene a su vez una: pueden haber vuelto a quedar puestos (issues/repuesto.go). Los cerrados a mano
-- no: los cierra quien los cerró.
-- name: RevertedFixLinks :many
SELECT l.* FROM issue_land_links l WHERE l.project_id = $1 AND l.rel = 'fixes' AND l.state = 'reverted' AND l.close_when <> 'a_mano'
    AND l.issue_project_id NOT IN (SELECT x.id FROM projects x WHERE x.issues_off)
    AND EXISTS (SELECT 1 FROM trunk_index r JOIN trunk_index rr ON rr.project_id = r.project_id AND rr.kind = 'revert' AND rr.of_tx = r.tx
        WHERE r.project_id = l.project_id AND r.kind = 'revert' AND r.of_tx = l.tx)
ORDER BY l.tx, l.issue_number;

-- Otros `fixes` del issue que entraron después de `after_tx` y ya les tocó, por donde está hoy y por donde estaba.
-- name: LaterFixLinks :many
SELECT * FROM issue_land_links WHERE project_id = sqlc.arg(project_id) AND rel = 'fixes' AND state IN ('closed', 'skipped')
    AND tx > sqlc.arg(after_tx)::bigint
    AND ((issue_project_id = sqlc.arg(issue_project_id) AND issue_number = sqlc.arg(issue_number))
        OR (issue_project_id = sqlc.arg(moved_project_id) AND issue_number = sqlc.arg(moved_number)))
ORDER BY tx;

-- El cierre pasa a ser del cambio que repuso el arreglo. Sigue cerrado, así que la cola no olvida lo que tenía.
-- name: MoveIssueClosedBy :exec
UPDATE issues SET closed_by_tx = sqlc.arg(tx)::bigint, closed_by_project_id = sqlc.narg(land_project_id), updated_at = now()
WHERE project_id = sqlc.arg(project_id) AND number = sqlc.arg(number) AND state = 'closed';

-- Un `fixes` de quien no puede cerrar ese issue se queda como mención.
-- name: DemoteFixLink :exec
UPDATE issue_land_links SET rel = 'refs', not_closed = $5 WHERE project_id = $1 AND issue_project_id = $2 AND issue_number = $3 AND tx = $4 AND rel = 'fixes';

-- Alguien con permiso cierra el issue por un `fixes` que se quedó en mención: desde aquí es un cierre de ese cambio hecho a mano.
-- name: CloseNotClosedFix :exec
UPDATE issue_land_links SET rel = 'fixes', state = 'closed', close_when = 'a_mano', applied_at = $5
WHERE project_id = $1 AND issue_project_id = $2 AND issue_number = $3 AND tx = $4 AND rel = 'refs' AND not_closed <> '';

-- name: SetIssueLandLinkState :exec
UPDATE issue_land_links SET state = $6, applied_at = now()
WHERE project_id = $1 AND issue_project_id = $2 AND issue_number = $3 AND tx = $4 AND rel = $5;

-- name: ListIssueLandLinks :many
SELECT l.*, lp.slug AS land_project_slug, t.agent, t.motive, t.task, t.kind AS land_kind, t.landed_at,
       COALESCE(LEAST((SELECT min(r.tx) FROM trunk_index r WHERE r.project_id = l.project_id AND r.kind = 'revert' AND r.of_tx = l.tx),
                      (SELECT min(u.tx) FROM proposal_undos u WHERE u.project_id = l.project_id AND u.of_tx = l.tx)), 0)::bigint AS reverted_by
FROM issue_land_links l
JOIN projects lp ON lp.id = l.project_id
LEFT JOIN trunk_index t ON t.project_id = l.project_id AND t.tx = l.tx
WHERE l.issue_project_id = $1 AND l.issue_number = $2 ORDER BY t.landed_at DESC NULLS LAST, l.tx DESC;

-- name: RevertsOf :many
-- Las reversiones de jig y las propuestas «Deshacer #N» unidas, que para los issues valen lo mismo.
SELECT t.tx, t.of_tx FROM trunk_index t WHERE t.project_id = $1 AND t.kind = 'revert' AND t.of_tx = ANY($2::bigint[])
UNION ALL
SELECT u.tx, u.of_tx FROM proposal_undos u WHERE u.project_id = $1 AND u.of_tx = ANY($2::bigint[]);

-- name: RevertsOfProjects :many
-- RevertsOf de varios proyectos a la vez. Puede traer el of_tx que se preguntó de otro proyecto: quien llama lo aparta.
SELECT t.project_id, t.tx, t.of_tx FROM trunk_index t
WHERE t.project_id = ANY(sqlc.arg(project_ids)::uuid[]) AND t.kind = 'revert' AND t.of_tx = ANY(sqlc.arg(txs)::bigint[])
UNION ALL
SELECT u.project_id, u.tx, u.of_tx FROM proposal_undos u
WHERE u.project_id = ANY(sqlc.arg(project_ids)::uuid[]) AND u.of_tx = ANY(sqlc.arg(txs)::bigint[]);

-- name: TrunkRange :many
SELECT * FROM trunk_index WHERE project_id = $1 AND tx > $2 AND tx <= $3 ORDER BY tx LIMIT $4;

-- name: TrunkTip :one
SELECT COALESCE(max(tx), 0)::bigint FROM trunk_index WHERE project_id = $1;

-- name: IssuesOfLand :many
SELECT l.issue_project_id, ip.slug AS issue_project_slug, l.issue_number, l.rel, l.state, l.close_when, l.not_closed, i.title, i.state AS issue_state, i.close_reason
FROM issue_land_links l
JOIN issues i ON i.project_id = l.issue_project_id AND i.number = l.issue_number
JOIN projects ip ON ip.id = l.issue_project_id
WHERE l.project_id = $1 AND l.tx = $2 AND NOT ip.issues_off ORDER BY l.rel, (l.issue_project_id <> l.project_id), ip.slug, l.issue_number;

-- name: IssueNoticeRecipients :many
SELECT user_id FROM conv_subscriptions
WHERE project_id = $1 AND subject_kind = 'issue' AND subject_key = $2 AND state = 'subscribed'
ORDER BY created_at, user_id;

-- name: AssignableUsers :many
SELECT u.id, u.handle, u.display_name, u.kind FROM users u
WHERE u.disabled_at IS NULL
  -- Se parte de los identificadores de la organización (índices) y no de todas las cuentas del sitio.
  AND u.id IN (
    SELECT m.user_id FROM org_members m WHERE m.org_id = $1
    UNION ALL SELECT a.id FROM users a WHERE a.responsible_org_id = $1 AND a.kind = 'agent'
    UNION ALL SELECT a.id FROM org_members m JOIN users a ON a.responsible_user_id = m.user_id AND a.kind = 'agent' WHERE m.org_id = $1)
ORDER BY u.kind, u.handle;

-- name: KnownAgentNames :many
SELECT name AS agent FROM trunk_counts WHERE project_id = $1 AND kind = 'agent' AND name <> '' ORDER BY name;

-- name: MarkClosedNoticesRead :exec
UPDATE conv_notices SET read_at = now() WHERE project_id = $1 AND subject_kind = 'issue' AND subject_key = $2 AND kind = 'closed' AND read_at IS NULL;

-- name: InsertChangeMark :exec
INSERT INTO change_marks (project_id, token, proposal, merger_id, closes, expect) VALUES ($1, $2, $3, $4, $5, $6);

-- name: SetChangeMarkApproval :exec
UPDATE change_marks SET approval = $3 WHERE project_id = $1 AND token = $2;

-- La unión que se rechazó ya no cierra nada, aunque alguien copie su motivo en un cambio directo.
-- name: VoidChangeMarks :exec
UPDATE change_marks SET closes = '[]' WHERE project_id = $1 AND proposal = $2 AND tx IS NULL;

-- La marca vale para un solo @N: el primero que la trae.
-- name: ClaimChangeMark :one
UPDATE change_marks SET tx = sqlc.arg(tx)::bigint
WHERE project_id = sqlc.arg(project_id) AND token = sqlc.arg(token) AND (tx IS NULL OR tx = sqlc.arg(tx)::bigint) RETURNING *;

-- name: GetChangeMark :one
SELECT * FROM change_marks WHERE project_id = $1 AND token = $2;

-- name: ChangeMarkByTx :one
SELECT * FROM change_marks WHERE project_id = $1 AND tx = sqlc.arg(tx)::bigint LIMIT 1;
