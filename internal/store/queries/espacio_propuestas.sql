-- Lo que alguien paga en propuestas y cómo lo libera (docs/CUENTAS-Y-PERMISOS.md, «Espacio por dueño»). Mismo reparto que
-- SumStoredFileBytes: el pagador anotado en la versión; las viejas, de quien propuso o responde por el agente.

-- name: ListChargedProposals :many
SELECT pr.id, pr.project_id, pr.number, pr.title, pr.state, pr.merged_at,
       -- Lo mismo que cuenta SumStoredFileBytes: cada archivo con su ruta anterior y, una vez por versión, su nota.
       (COALESCE(sum(octet_length(c.path) + COALESCE(octet_length(c.old_path), 0) + COALESCE(octet_length(c.new_content), 0) + octet_length(c.diff)) FILTER (WHERE NOT c.reused), 0)
        + COALESCE((SELECT sum(octet_length(n.note)) FROM proposal_revisions n WHERE n.proposal_id = pr.id AND (
              n.charged_user = sqlc.narg(person_id)::uuid OR n.charged_org = ANY (sqlc.arg(org_ids)::uuid[])
              OR (n.charged_user IS NULL AND n.charged_org IS NULL
                  AND (pr.author_id = sqlc.narg(person_id)::uuid AND pr.responsible_id IS NULL OR pr.responsible_id = sqlc.narg(person_id)::uuid)))), 0))::bigint AS bytes,
       COALESCE(sum(octet_length(c.new_content)) FILTER (WHERE pr.state = 'merged' AND v.rev = pr.rev), 0)::bigint AS entered,
       (pr.state = 'merged' AND bool_or(v.rev <> pr.rev))::boolean AS earlier, -- unida que aún guarda algo que no entró
       (pr.state = 'merged' AND bool_or(v.rev = pr.rev AND c.purged_bytes IS NULL AND (c.new_content IS NOT NULL OR c.diff <> '')))::boolean AS entered_kept,
       (pr.state = 'merged' AND bool_or(v.rev = pr.rev AND c.purged_bytes IS NOT NULL))::boolean AS entered_purged
FROM proposals pr
JOIN proposal_revisions v ON v.proposal_id = pr.id
JOIN proposal_changes c ON c.revision_id = v.id
WHERE v.charged_user = sqlc.narg(person_id)::uuid OR v.charged_org = ANY (sqlc.arg(org_ids)::uuid[])
   OR (v.charged_user IS NULL AND v.charged_org IS NULL
       AND (pr.author_id = sqlc.narg(person_id)::uuid AND pr.responsible_id IS NULL OR pr.responsible_id = sqlc.narg(person_id)::uuid))
GROUP BY pr.id
ORDER BY bytes DESC, pr.created_at;

-- name: ListChargedRevisions :many
SELECT v.id FROM proposal_revisions v JOIN proposals pr ON pr.id = v.proposal_id
WHERE v.proposal_id = sqlc.arg(proposal_id) AND (
      v.charged_user = sqlc.narg(person_id)::uuid OR v.charged_org = ANY (sqlc.arg(org_ids)::uuid[])
   OR (v.charged_user IS NULL AND v.charged_org IS NULL
       AND (pr.author_id = sqlc.narg(person_id)::uuid AND pr.responsible_id IS NULL OR pr.responsible_id = sqlc.narg(person_id)::uuid)));

-- name: ListChargedChanges :many
-- Lo que esa cuenta tiene guardado en la propuesta, cobrado o no (reused), con lo que ocupa: con eso se decide qué se le cobra
-- de una versión que jighub vuelve a guardar. Sin leer contenidos.
SELECT c.path, c.old_path, c.op, c.base_hash, c.new_hash, c.reused,
       (octet_length(c.path) + COALESCE(octet_length(c.old_path), 0) + COALESCE(octet_length(c.new_content), 0) + octet_length(c.diff))::bigint AS bytes
FROM proposal_changes c JOIN proposal_revisions v ON v.id = c.revision_id
WHERE v.proposal_id = sqlc.arg(proposal_id)
  AND v.charged_user IS NOT DISTINCT FROM sqlc.narg(person_id)::uuid AND v.charged_org IS NOT DISTINCT FROM sqlc.narg(org_id)::uuid;

-- name: ChargeEnteredChanges :exec
-- Antes de borrar las versiones anteriores de una unida: lo que entró y era copia sin cobrar de una de ellas pasa a ser la copia
-- cobrada, así su diff sigue contando (y su contenido, por estar en el tronco, sigue sin contar).
UPDATE proposal_changes SET reused = false WHERE revision_id = sqlc.arg(revision_id);

-- name: PurgeEnteredContent :execrows
-- La copia de lo que entró: se van el contenido y el diff, se quedan el archivo, sus huellas y sus cifras.
UPDATE proposal_changes SET purged_bytes = COALESCE(octet_length(new_content), 0) + octet_length(diff), new_content = NULL, diff = ''
WHERE revision_id = sqlc.arg(revision_id) AND purged_bytes IS NULL AND (new_content IS NOT NULL OR diff <> '');

-- name: SumRevisionContent :one
SELECT COALESCE(sum(octet_length(new_content)), 0)::bigint AS bytes FROM proposal_changes WHERE revision_id = sqlc.arg(revision_id);

-- name: GetProposalRow :one
SELECT * FROM proposals WHERE id = $1;

-- name: DeleteProposalContent :execrows
DELETE FROM proposal_changes WHERE revision_id = ANY (sqlc.arg(revision_ids)::uuid[]);

-- name: EmptyProposalRevisions :exec
UPDATE proposal_revisions SET files = 0, added = 0, removed = 0 WHERE id = ANY (sqlc.arg(revision_ids)::uuid[]);
