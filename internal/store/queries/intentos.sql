-- «Qué se intentó y no funcionó» (internal/intentos): lo revertido, lo retenido, lo que se rechazó y lo que se soltó sin
-- terminar, con lo que se hizo después.
-- Solo leen. `paths` vacío es todo el proyecto.

-- name: AttemptReverts :many
SELECT o.project_id, o.tx, o.motive, o.task, o.agent, r.tx AS back_tx, r.motive AS back_motive, r.agent AS back_agent, r.landed_at AS back_at
FROM trunk_index r
JOIN trunk_index o ON o.project_id = r.project_id AND o.tx = r.of_tx
WHERE r.project_id = sqlc.arg(project_id)::uuid AND r.kind = 'revert'
  -- Deshacer una reversión es recuperar el cambio: la reversión deshecha no es un intento.
  AND o.kind <> 'revert'
  AND (cardinality(sqlc.arg(paths)::text[]) = 0 OR EXISTS (SELECT 1 FROM path_touch t
        WHERE t.project_id = r.project_id AND t.path = ANY(sqlc.arg(paths)::text[]) AND t.tx = o.tx))
  -- Revertida la vuelta, el cambio está dentro otra vez: ya no es algo que no funcionó.
  AND NOT EXISTS (SELECT 1 FROM trunk_index u WHERE u.project_id = r.project_id AND u.kind = 'revert' AND u.of_tx = r.tx)
  -- El tema acota en toda la historia; quien decide es Go, sobre lo ya tapado, así que buscar una clave no dice si está. Las
  -- palabras llegan sin tildes (intentos.fold) y cuentan también las rutas que tocó.
  AND NOT EXISTS (SELECT 1 FROM unnest(sqlc.arg(words)::text[]) w
        WHERE position(w IN translate(lower(o.motive || ' ' || o.task || ' ' || r.motive), 'áàäâéèëêíìïîóòöôúùüûñ', 'aaaaeeeeiiiioooouuuun')) = 0
          AND NOT EXISTS (SELECT 1 FROM path_touch t WHERE t.project_id = r.project_id AND t.tx = o.tx AND position(w IN translate(lower(t.path), 'áàäâéèëêíìïîóòöôúùüûñ', 'aaaaeeeeiiiioooouuuun')) > 0))
ORDER BY r.tx DESC
LIMIT sqlc.arg(max_rows);

-- name: AttemptNext :many
-- Lo primero que entró después de cada reversión en los mismos archivos.
SELECT asked.of_tx::bigint AS of_tx, n.project_id, n.tx, n.motive, n.agent
FROM (SELECT unnest(sqlc.arg(of_txs)::bigint[]) AS of_tx, unnest(sqlc.arg(after_txs)::bigint[]) AS after_tx) asked
CROSS JOIN LATERAL (
    SELECT i.project_id, i.tx, i.motive, i.agent FROM trunk_index i
    WHERE i.project_id = sqlc.arg(project_id)::uuid AND i.kind = 'land' AND i.tx IN (
        SELECT later.tx FROM path_touch old
        JOIN path_touch later ON later.project_id = old.project_id AND later.path = old.path AND later.tx > asked.after_tx
        WHERE old.project_id = sqlc.arg(project_id)::uuid AND old.tx = asked.of_tx)
    ORDER BY i.tx
    LIMIT 2
) n
ORDER BY asked.of_tx, n.tx;

-- name: AttemptPaths :many
-- Hasta diez archivos de cada @N, primero los preguntados.
SELECT x.tx, x.path FROM (
    SELECT t.tx, t.path, row_number() OVER (PARTITION BY t.tx ORDER BY (t.path = ANY(sqlc.arg(paths)::text[])) DESC, t.path) AS n
    FROM path_touch t
    WHERE t.project_id = sqlc.arg(project_id)::uuid AND t.tx = ANY(sqlc.arg(txs)::bigint[])
) x
WHERE x.n <= 10
ORDER BY x.tx, x.n;

-- name: AttemptRejected :many
-- Propuestas cerradas sin unir. Sus archivos son los de la última versión, primero los preguntados.
SELECT p.project_id, p.id, p.number, p.title, p.author_name, p.close_reason, p.closed_at, p.base_tx,
    ARRAY(SELECT c.path FROM proposal_revisions v JOIN proposal_changes c ON c.revision_id = v.id
          WHERE v.proposal_id = p.id AND v.rev = p.rev
          ORDER BY (c.path = ANY(sqlc.arg(paths)::text[])) DESC, c.position LIMIT 10)::text[] AS paths
FROM proposals p
WHERE p.project_id = sqlc.arg(project_id)::uuid AND p.state = 'closed' AND p.merged_tx IS NULL AND p.closed_at IS NOT NULL
  -- El spam no es un intento.
  AND p.close_reason IS DISTINCT FROM 'spam'
  AND (cardinality(sqlc.arg(paths)::text[]) = 0 OR EXISTS (SELECT 1 FROM proposal_revisions v JOIN proposal_changes c ON c.revision_id = v.id
        WHERE v.proposal_id = p.id AND (c.path = ANY(sqlc.arg(paths)::text[]) OR c.old_path = ANY(sqlc.arg(paths)::text[]))))
  -- Cada palabra, en el título, en una ruta o en algo de su conversación que se pueda leer. Esto solo acota: quien decide es
  -- Go, con lo que de verdad cuenta (AttemptObjections y AttemptWords).
  AND NOT EXISTS (SELECT 1 FROM unnest(sqlc.arg(words)::text[]) w
        WHERE position(w IN translate(lower(p.title), 'áàäâéèëêíìïîóòöôúùüûñ', 'aaaaeeeeiiiioooouuuun')) = 0
          AND NOT EXISTS (SELECT 1 FROM proposal_revisions v JOIN proposal_changes pc ON pc.revision_id = v.id
                WHERE v.proposal_id = p.id AND position(w IN translate(lower(pc.path), 'áàäâéèëêíìïîóòöôúùüûñ', 'aaaaeeeeiiiioooouuuun')) > 0)
          AND NOT EXISTS (SELECT 1 FROM conv_comments c
                WHERE c.project_id = p.project_id AND c.subject_kind = 'proposal' AND c.subject_key = p.number::text
                  AND c.deleted_at IS NULL AND c.pending_by IS NULL AND position(w IN translate(lower(c.body), 'áàäâéèëêíìïîóòöôúùüûñ', 'aaaaeeeeiiiioooouuuun')) > 0))
ORDER BY p.closed_at DESC
LIMIT sqlc.arg(max_rows);

-- name: AttemptObjections :many
-- Lo que escribió quien pidió cambios, si su comentario se sigue pudiendo leer y su veredicto no se descartó.
SELECT v.project_id, v.proposal_id, u.handle, c.body
FROM proposal_verdicts v
JOIN users u ON u.id = v.reviewer_id
JOIN conv_comments c ON c.id = v.comment_id
WHERE v.project_id = sqlc.arg(project_id)::uuid AND v.proposal_id = ANY(sqlc.arg(proposals)::uuid[])
  AND v.verdict = 'request_changes' AND v.closed_at IS NULL AND c.deleted_at IS NULL AND c.pending_by IS NULL
  AND NOT EXISTS (SELECT 1 FROM conv_moderation h WHERE h.comment_id = c.id AND h.kind = 'hidden')
ORDER BY v.created_at DESC;

-- name: AttemptWords :many
-- De cada propuesta cerrada, su descripción y lo último que escribió quien la cerró al cerrarla (de diez minutos antes a dos
-- después): suele ser el motivo. Solo lo que se sigue pudiendo leer, y sin repetir lo que ya sale como objeción.
SELECT x.project_id, x.proposal_id, x.role, x.closed_by, x.body FROM (
    SELECT p.project_id, p.id AS proposal_id, c.role, COALESCE(p.closed_by, '')::text AS closed_by, c.body,
        row_number() OVER (PARTITION BY p.id, c.role ORDER BY c.created_at DESC) AS n
    FROM proposals p
    JOIN conv_comments c ON c.project_id = p.project_id AND c.subject_kind = 'proposal' AND c.subject_key = p.number::text
    WHERE p.project_id = sqlc.arg(project_id)::uuid AND p.id = ANY(sqlc.arg(proposals)::uuid[])
      AND c.deleted_at IS NULL AND c.pending_by IS NULL
      AND NOT EXISTS (SELECT 1 FROM conv_moderation h WHERE h.comment_id = c.id AND h.kind = 'hidden')
      AND (c.role = 'description' OR (c.anchor_path IS NULL AND c.author_name = p.closed_by
            AND c.created_at BETWEEN p.closed_at - interval '10 minutes' AND p.closed_at + interval '2 minutes'
            AND NOT EXISTS (SELECT 1 FROM proposal_verdicts o WHERE o.comment_id = c.id)))
) x
WHERE x.n = 1;

-- name: AttemptReleased :many
-- Issues de la cola que alguien tuvo y devolvió sin terminar, con lo que dejó escrito. Un relevo (`relay`) no es un fallo, y
-- lo revertido ya sale por su cambio. Solo para miembros (intentos.released).
SELECT a.project_id, a.id, i.number, i.title, a.agent, a.outcome, a.tried, a.why, a.ended_at
FROM issue_queue_attempts a JOIN issues i ON i.id = a.issue_id
WHERE a.project_id = sqlc.arg(project_id)::uuid AND a.outcome <> 'revertido' AND NOT a.relay AND a.tried <> ''
  AND NOT EXISTS (SELECT 1 FROM unnest(sqlc.arg(words)::text[]) w
        WHERE position(w IN translate(lower(i.title || ' ' || a.tried || ' ' || a.why), 'áàäâéèëêíìïîóòöôúùüûñ', 'aaaaeeeeiiiioooouuuun')) = 0)
ORDER BY a.ended_at DESC, a.id DESC
LIMIT sqlc.arg(max_rows);

-- name: AttemptLandsSince :many
-- Lo primero que entró, después de cerrar cada propuesta, en los archivos que proponía.
SELECT asked.proposal_id::uuid AS proposal_id, n.project_id, n.tx, n.motive, n.agent
FROM (SELECT unnest(sqlc.arg(proposals)::uuid[]) AS proposal_id, unnest(sqlc.arg(closed)::timestamptz[]) AS closed_at,
             unnest(sqlc.arg(bases)::bigint[]) AS base_tx) asked
CROSS JOIN LATERAL (
    SELECT i.project_id, i.tx, i.motive, i.agent FROM trunk_index i
    WHERE i.project_id = sqlc.arg(project_id)::uuid AND i.kind = 'land' AND i.landed_at > asked.closed_at AND i.tx IN (
        SELECT t.tx FROM proposal_revisions v
        JOIN proposal_changes c ON c.revision_id = v.id
        JOIN path_touch t ON t.project_id = sqlc.arg(project_id)::uuid AND t.path = c.path AND t.tx > asked.base_tx
        WHERE v.proposal_id = asked.proposal_id)
    ORDER BY i.tx
    LIMIT 2
) n
ORDER BY asked.proposal_id, n.tx;
