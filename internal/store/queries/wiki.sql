-- Wiki del proyecto (internal/wiki). El texto está en conv_comments / conv_revisions.

-- name: GetWikiSettings :one
SELECT * FROM wiki_settings WHERE project_id = $1;

-- name: SetWikiMaintainersOnly :exec
INSERT INTO wiki_settings (project_id, maintainers_only) VALUES (sqlc.arg(project_id), sqlc.arg(maintainers_only))
ON CONFLICT (project_id) DO UPDATE SET maintainers_only = EXCLUDED.maintainers_only;

-- name: NextWikiNumber :one
-- El número de la página nueva. Deja la fila del proyecto bloqueada hasta confirmar: las altas van de una en una.
INSERT INTO wiki_settings (project_id, last_number) VALUES ($1, 1)
ON CONFLICT (project_id) DO UPDATE SET last_number = wiki_settings.last_number + 1
RETURNING last_number;

-- name: ListWikiPages :many
-- Las fijadas primero, en el orden en que se fijaron.
SELECT p.number, p.slug, p.title, p.updated_at, p.pinned_at, r.author_name, r.author_kind, r.author_id,
       EXISTS (SELECT 1 FROM conv_moderation m WHERE m.comment_id = p.comment_id AND m.kind = 'hidden') AS hidden
FROM wiki_pages p
JOIN wiki_revisions r ON r.page_id = p.id AND r.rev = p.rev
WHERE p.project_id = $1 AND p.deleted_at IS NULL
ORDER BY p.pinned_at NULLS LAST, lower(p.title), p.number
LIMIT 600;

-- name: ListWikiSlugs :many
-- Las direcciones que llevan a alguna página, actuales y viejas: con ellas se sabe qué enlaces `[[…]]` faltan. Sin with_hidden,
-- las de una página oculta no salen: un enlace a ella se ve como uno a una página que no existe.
SELECT p.slug FROM wiki_pages p WHERE p.project_id = sqlc.arg(project_id)::uuid AND p.deleted_at IS NULL
  AND (sqlc.arg(with_hidden)::boolean OR NOT EXISTS (SELECT 1 FROM conv_moderation m WHERE m.comment_id = p.comment_id AND m.kind = 'hidden'))
UNION
SELECT a.slug FROM wiki_aliases a JOIN wiki_pages q ON q.id = a.page_id
WHERE a.project_id = sqlc.arg(project_id)::uuid AND q.deleted_at IS NULL
  AND (sqlc.arg(with_hidden)::boolean OR NOT EXISTS (SELECT 1 FROM conv_moderation m WHERE m.comment_id = q.comment_id AND m.kind = 'hidden'));

-- name: CountWikiPages :one
-- Con las borradas: su fila sigue hasta que se elimina su texto, y sin contarlas crear y borrar no tendría fin.
SELECT count(*) FROM wiki_pages WHERE project_id = $1;

-- name: GetWikiPage :one
SELECT * FROM wiki_pages WHERE project_id = sqlc.arg(project_id) AND slug = sqlc.arg(slug) AND deleted_at IS NULL;

-- name: GetWikiPageByNumber :one
SELECT * FROM wiki_pages WHERE project_id = sqlc.arg(project_id) AND number = sqlc.arg(number) AND deleted_at IS NULL;

-- name: GetWikiPageByID :one
SELECT * FROM wiki_pages WHERE project_id = sqlc.arg(project_id) AND id = sqlc.arg(id) AND deleted_at IS NULL;

-- name: LockWikiPage :one
SELECT * FROM wiki_pages WHERE id = $1 AND deleted_at IS NULL FOR UPDATE;

-- name: GetWikiAlias :one
SELECT p.slug FROM wiki_aliases a JOIN wiki_pages p ON p.id = a.page_id
WHERE a.project_id = sqlc.arg(project_id) AND a.slug = sqlc.arg(slug) AND p.deleted_at IS NULL;

-- name: ListWikiPageAliases :many
-- Las direcciones viejas de una página.
SELECT slug FROM wiki_aliases WHERE project_id = sqlc.arg(project_id) AND page_id = sqlc.arg(page_id) ORDER BY slug;

-- name: InsertWikiPage :one
INSERT INTO wiki_pages (project_id, number, slug, title, comment_id, rev, solo_author_id)
VALUES (sqlc.arg(project_id), sqlc.arg(number), sqlc.arg(slug), sqlc.arg(title), sqlc.arg(comment_id), sqlc.arg(rev), sqlc.narg(solo_author_id))
RETURNING *;

-- name: UpdateWikiPage :exec
UPDATE wiki_pages SET slug = sqlc.arg(slug), title = sqlc.arg(title), rev = sqlc.arg(rev), solo_author_id = sqlc.narg(solo_author_id),
    updated_at = now()
WHERE id = sqlc.arg(id);

-- name: DeleteWikiPage :exec
-- Al borrarla deja de estar fijada.
UPDATE wiki_pages SET deleted_at = now(), updated_at = now(), pinned_at = NULL WHERE id = $1;

-- name: LockWikiPins :exec
-- El tope de fijadas se cuenta dentro: dos a la vez en el mismo proyecto van una detrás de otra.
SELECT pg_advisory_xact_lock(hashtextextended('wiki-fijadas:' || sqlc.arg(project_id)::uuid::text, 0));

-- name: CountPinnedWikiPages :one
SELECT count(*) FROM wiki_pages WHERE project_id = $1 AND pinned_at IS NOT NULL AND deleted_at IS NULL;

-- name: SetWikiPagePinned :exec
-- Fijar una ya fijada no le cambia el sitio.
UPDATE wiki_pages SET pinned_at = CASE WHEN sqlc.arg(pinned)::boolean THEN coalesce(pinned_at, now()) END
WHERE id = sqlc.arg(id) AND deleted_at IS NULL;

-- name: InsertWikiRevision :exec
INSERT INTO wiki_revisions (page_id, project_id, rev, title, slug, note, author_id, author_kind, author_name)
VALUES (sqlc.arg(page_id), sqlc.arg(project_id), sqlc.arg(rev), sqlc.arg(title), sqlc.arg(slug), sqlc.arg(note), sqlc.narg(author_id), sqlc.arg(author_kind), sqlc.arg(author_name));

-- name: GetWikiRevision :one
SELECT * FROM wiki_revisions WHERE page_id = sqlc.arg(page_id) AND rev = sqlc.arg(rev);

-- name: ListWikiRevisions :many
-- kept: el texto de esa versión sigue guardado (la vigente no está en conv_revisions: la cuenta quien llama).
SELECT r.rev, r.title, r.note, r.author_name, r.author_kind, r.author_id, r.created_at,
       EXISTS (SELECT 1 FROM conv_revisions v WHERE v.comment_id = p.comment_id AND v.rev = r.rev AND v.purged_at IS NULL) AS kept
FROM wiki_revisions r
JOIN wiki_pages p ON p.id = r.page_id
WHERE r.page_id = sqlc.arg(page_id) AND r.rev < sqlc.arg(before)
ORDER BY r.rev DESC
LIMIT sqlc.arg(max_filas);

-- name: GetWikiRevisionText :one
SELECT body, purged_at FROM conv_revisions WHERE comment_id = sqlc.arg(comment_id) AND rev = sqlc.arg(rev) ORDER BY id DESC LIMIT 1;

-- name: PutWikiAlias :exec
INSERT INTO wiki_aliases (project_id, slug, page_id) VALUES (sqlc.arg(project_id), sqlc.arg(slug), sqlc.arg(page_id))
ON CONFLICT (project_id, slug) DO UPDATE SET page_id = EXCLUDED.page_id, created_at = now();

-- name: TrimWikiAliases :exec
-- Deja las `keep` direcciones viejas más recientes de una página.
DELETE FROM wiki_aliases a WHERE a.page_id = sqlc.arg(page_id)::uuid AND a.slug NOT IN (
    SELECT b.slug FROM wiki_aliases b WHERE b.page_id = sqlc.arg(page_id)::uuid ORDER BY b.created_at DESC, b.slug LIMIT sqlc.arg(keep));

-- name: DeleteWikiAlias :exec
DELETE FROM wiki_aliases WHERE project_id = sqlc.arg(project_id) AND slug = sqlc.arg(slug);

-- name: SearchWikiPages :many
-- Sin distinguir mayúsculas ni tildes. patterns son las palabras o frases como patrones de LIKE, ya plegadas (wiki.Terms): la
-- página las tiene todas, entre el título y el texto. snippet es el trozo alrededor de first (o el principio).
SELECT x.number, x.slug, x.title, x.updated_at,
       (x.folded_title LIKE ALL(sqlc.arg(patterns)::text[]))::boolean AS in_title,
       substr(x.body, greatest(strpos(x.folded_body, sqlc.arg(first)::text) - 60, 1), 200)::text AS snippet
FROM (
    SELECT p.number, p.slug, p.title, p.updated_at, c.body,
           translate(lower(p.title), 'áàäéèëíìïóòöúùüñ', 'aaaeeeiiiooouuun') AS folded_title,
           translate(lower(c.body), 'áàäéèëíìïóòöúùüñ', 'aaaeeeiiiooouuun') AS folded_body
    FROM wiki_pages p
    JOIN conv_comments c ON c.id = p.comment_id
    WHERE p.project_id = sqlc.arg(project_id) AND p.deleted_at IS NULL AND c.deleted_at IS NULL
      AND (sqlc.arg(with_hidden)::boolean OR NOT EXISTS (SELECT 1 FROM conv_moderation m WHERE m.comment_id = c.id AND m.kind = 'hidden'))
) x
WHERE (x.folded_title || chr(10) || x.folded_body) LIKE ALL(sqlc.arg(patterns)::text[])
ORDER BY in_title DESC, lower(x.title), x.number
LIMIT 50;

-- name: InsertWikiImage :one
-- Los topes del proyecto van en la propia alta: sin fila, no cabe. file_name: solo lo que no es imagen.
INSERT INTO wiki_images (project_id, name, mime, data, uploaded_by, uploaded_by_name, file_name)
SELECT sqlc.arg(project_id)::uuid, sqlc.arg(name)::text, sqlc.arg(mime)::text, sqlc.arg(data)::bytea, sqlc.narg(uploaded_by)::uuid, sqlc.arg(uploaded_by_name)::text,
    sqlc.narg(file_name)::text
WHERE (SELECT count(*) FROM wiki_images i WHERE i.project_id = sqlc.arg(project_id)::uuid) < sqlc.arg(max_count)::bigint
  AND (SELECT COALESCE(sum(octet_length(j.data)), 0) FROM wiki_images j WHERE j.project_id = sqlc.arg(project_id)::uuid)
      + octet_length(sqlc.arg(data)::bytea) <= sqlc.arg(max_total)::bigint
RETURNING id;

-- name: GetWikiImage :one
SELECT mime, data FROM wiki_images WHERE project_id = sqlc.arg(project_id) AND id = sqlc.arg(id) AND quarantined_at IS NULL AND hidden_at IS NULL;

-- name: GetHiddenWikiImage :one
-- Para quien modera: la que está oculta.
SELECT mime, data FROM wiki_images WHERE project_id = sqlc.arg(project_id) AND id = sqlc.arg(id) AND quarantined_at IS NULL AND hidden_at IS NOT NULL;

-- name: HideWikiImage :execrows
UPDATE wiki_images SET hidden_at = now(), hidden_by = sqlc.arg(by_id)::uuid
WHERE project_id = sqlc.arg(project_id) AND id = sqlc.arg(id) AND hidden_at IS NULL;

-- name: ShowWikiImage :execrows
-- Quien la subió no deshace lo que ocultó otra persona.
UPDATE wiki_images SET hidden_at = NULL, hidden_by = NULL
WHERE project_id = sqlc.arg(project_id) AND id = sqlc.arg(id) AND hidden_at IS NOT NULL
  AND (uploaded_by IS DISTINCT FROM sqlc.arg(by_id)::uuid OR hidden_by = sqlc.arg(by_id)::uuid);

-- name: ListHiddenWikiImages :many
SELECT id, name, uploaded_by_name FROM wiki_images
WHERE project_id = $1 AND hidden_at IS NOT NULL AND quarantined_at IS NULL
ORDER BY hidden_at DESC, id
LIMIT 100;

-- name: GetWikiImageUploader :one
SELECT name, uploaded_by, (hidden_at IS NOT NULL)::boolean AS hidden, file_name FROM wiki_images WHERE project_id = sqlc.arg(project_id) AND id = sqlc.arg(id);

-- name: ListWikiImages :many
SELECT id, name, mime, octet_length(data)::bigint AS bytes, uploaded_by, uploaded_by_name, uploaded_at
FROM wiki_images WHERE project_id = $1 AND quarantined_at IS NULL AND hidden_at IS NULL
ORDER BY uploaded_at DESC, id
LIMIT 500;

-- name: DeleteWikiImage :execrows
DELETE FROM wiki_images WHERE project_id = sqlc.arg(project_id) AND id = sqlc.arg(id);

-- name: PaletteWiki :many
-- Títulos de la wiki para la paleta, en una sola consulta: project_ids son los proyectos que quien mira puede leer. Lo oculto
-- por moderación no sale para nadie (quien modera lo ve en la propia wiki). Los bloqueos, como en SearchWikiAcross.
SELECT p.project_id, p.slug, p.title FROM wiki_pages p
JOIN conv_comments c ON c.id = p.comment_id
WHERE p.project_id = ANY(sqlc.arg(project_ids)::uuid[]) AND p.deleted_at IS NULL AND c.deleted_at IS NULL
  AND p.project_id NOT IN (SELECT x.id FROM projects x WHERE x.wiki_off)
  AND NOT EXISTS (SELECT 1 FROM conv_moderation m WHERE m.comment_id = c.id AND m.kind = 'hidden')
  AND NOT EXISTS (SELECT 1 FROM project_blocks pb WHERE pb.project_id = p.project_id
                  AND pb.user_id = ANY(sqlc.arg(viewer_ids)::uuid[]) AND (pb.expires_at IS NULL OR pb.expires_at > now()))
  AND NOT EXISTS (SELECT 1 FROM wiki_revisions r JOIN users a ON a.id = r.author_id
                  JOIN user_blocks ub ON ub.blocked_id = coalesce(a.responsible_user_id, a.id)
                  WHERE r.page_id = p.id AND r.rev = p.rev AND ub.blocker_id = sqlc.narg(viewer)::uuid)
  AND translate(lower(p.title), 'áàäéèëíìïóòöúùüñ', 'aaaeeeiiiooouuun') LIKE ALL(sqlc.arg(patterns)::text[])
ORDER BY p.updated_at DESC, p.id
LIMIT sqlc.arg(max_rows);

-- name: SearchWikiAcross :many
-- La búsqueda global en las wikis de project_ids (los que quien mira puede leer), en una sola consulta, leyendo lo buscado como
-- SearchWikiPages. Sin los proyectos que bloquearon a quien mira (viewer_ids: su cuenta y quien responde por ella) ni las
-- páginas cuya versión vigente escribió alguien a quien bloqueó (viewer). total cuenta todas las coincidencias antes del tope.
SELECT x.slug, x.title, x.updated_at, x.project_slug, x.org_slug,
       substr(x.body, greatest(strpos(x.folded_body, sqlc.arg(first)::text) - 60, 1), 200)::text AS snippet,
       count(*) OVER () AS total
FROM (
    SELECT p.id, p.slug, p.title, p.updated_at, pr.slug AS project_slug, o.slug AS org_slug, c.body,
           translate(lower(p.title), 'áàäéèëíìïóòöúùüñ', 'aaaeeeiiiooouuun') AS folded_title,
           translate(lower(c.body), 'áàäéèëíìïóòöúùüñ', 'aaaeeeiiiooouuun') AS folded_body
    FROM wiki_pages p
    JOIN conv_comments c ON c.id = p.comment_id
    JOIN projects pr ON pr.id = p.project_id
    JOIN organizations o ON o.id = pr.org_id
    WHERE p.project_id = ANY(sqlc.arg(project_ids)::uuid[]) AND p.deleted_at IS NULL AND c.deleted_at IS NULL
      AND NOT pr.wiki_off
      AND NOT EXISTS (SELECT 1 FROM conv_moderation m WHERE m.comment_id = c.id AND m.kind = 'hidden')
      AND NOT EXISTS (SELECT 1 FROM project_blocks pb WHERE pb.project_id = p.project_id
                      AND pb.user_id = ANY(sqlc.arg(viewer_ids)::uuid[]) AND (pb.expires_at IS NULL OR pb.expires_at > now()))
      AND NOT EXISTS (SELECT 1 FROM wiki_revisions r JOIN users a ON a.id = r.author_id
                      JOIN user_blocks ub ON ub.blocked_id = coalesce(a.responsible_user_id, a.id)
                      WHERE r.page_id = p.id AND r.rev = p.rev AND ub.blocker_id = sqlc.narg(viewer)::uuid)
) x
WHERE (x.folded_title || chr(10) || x.folded_body) LIKE ALL(sqlc.arg(patterns)::text[])
ORDER BY (x.folded_title LIKE ALL(sqlc.arg(patterns)::text[])) DESC, x.updated_at DESC, x.id
LIMIT sqlc.arg(max_rows);

-- name: ListDeletedWikiPages :many
-- Las borradas cuyo texto aún se conserva: las que se pueden restaurar. deleted_by_id es la cuenta que la borró (la de la
-- copia que guarda el borrado).
SELECT p.id, p.number, p.slug, p.title, p.deleted_at, c.deleted_by, v.by_id AS deleted_by_id,
       EXISTS (SELECT 1 FROM conv_moderation m WHERE m.comment_id = p.comment_id AND m.kind = 'hidden') AS hidden
FROM wiki_pages p
JOIN conv_comments c ON c.id = p.comment_id
LEFT JOIN conv_revisions v ON v.comment_id = p.comment_id AND v.rev = p.rev AND v.action = 'delete'
WHERE p.project_id = $1 AND p.deleted_at IS NOT NULL AND c.deleted_at IS NOT NULL AND c.purged_at IS NULL AND c.body <> ''
ORDER BY p.deleted_at DESC, p.id
LIMIT 500;

-- name: LockDeletedWikiPage :one
SELECT * FROM wiki_pages WHERE project_id = sqlc.arg(project_id) AND id = sqlc.arg(id) AND deleted_at IS NOT NULL FOR UPDATE;

-- name: UndeleteWikiPage :exec
UPDATE wiki_pages SET deleted_at = NULL, slug = sqlc.arg(slug), updated_at = now() WHERE id = sqlc.arg(id) AND deleted_at IS NOT NULL;

-- name: UndeleteDocComment :execrows
-- Saca de la papelera el texto de una página que no se ha eliminado.
UPDATE conv_comments SET deleted_at = NULL, deleted_by = NULL, deleted_by_author = NULL, held_bytes = NULL
WHERE id = $1 AND deleted_at IS NOT NULL AND purged_at IS NULL;

-- name: DeleteRemovalRevision :exec
-- La copia que guardó el borrado (no contó en la cuota): sobra al restaurar.
DELETE FROM conv_revisions WHERE comment_id = $1 AND action = 'delete';

-- name: ListWikiPageTexts :many
-- Los textos de las páginas, por título, hasta sumar max_bytes: lo que se revisa de una vez al buscar enlaces rotos. total
-- cuenta todas las que hay. Sin with_hidden, las ocultas no salen.
SELECT t.number, t.slug, t.title, t.body, t.total FROM (
    SELECT p.number, p.slug, p.title, c.body,
           (sum(octet_length(c.body)) OVER (ORDER BY lower(p.title), p.number))::bigint AS acc,
           count(*) OVER () AS total,
           row_number() OVER (ORDER BY lower(p.title), p.number) AS pos
    FROM wiki_pages p
    JOIN conv_comments c ON c.id = p.comment_id
    WHERE p.project_id = sqlc.arg(project_id) AND p.deleted_at IS NULL AND c.deleted_at IS NULL
      AND (sqlc.arg(with_hidden)::boolean OR NOT EXISTS (SELECT 1 FROM conv_moderation m WHERE m.comment_id = c.id AND m.kind = 'hidden'))
) t
WHERE t.acc <= sqlc.arg(max_bytes)::bigint
ORDER BY t.pos;

-- name: ListWikiChanges :many
-- Los últimos guardados de las páginas que hay, con la versión anterior de cada una (0: con él se creó). Sin with_hidden, los
-- de páginas ocultas no salen.
SELECT p.slug, p.title, r.rev, r.note, r.author_name, r.author_kind, r.author_id, r.created_at,
       COALESCE((SELECT max(o.rev) FROM wiki_revisions o WHERE o.page_id = r.page_id AND o.rev < r.rev), 0)::integer AS prev
FROM wiki_revisions r
JOIN wiki_pages p ON p.id = r.page_id AND p.deleted_at IS NULL
WHERE r.project_id = sqlc.arg(project_id)
  AND (sqlc.arg(with_hidden)::boolean OR NOT EXISTS (SELECT 1 FROM conv_moderation m WHERE m.comment_id = p.comment_id AND m.kind = 'hidden'))
ORDER BY r.created_at DESC, p.number, r.rev DESC
LIMIT sqlc.arg(max_filas);

-- name: MarkWikiRevisionImported :exec
-- De qué origen vino esa versión (wiki.Import).
UPDATE wiki_revisions SET imported_from = sqlc.arg(source) WHERE page_id = sqlc.arg(page_id) AND rev = sqlc.arg(rev);

-- name: ListImportedWikiPages :many
-- Las páginas que siguen tal como vinieron de source: su versión vigente es la importada.
SELECT p.title, c.id AS comment_id, c.body
FROM wiki_pages p
JOIN wiki_revisions r ON r.page_id = p.id AND r.rev = p.rev
JOIN conv_comments c ON c.id = p.comment_id
WHERE p.project_id = sqlc.arg(project_id) AND p.deleted_at IS NULL AND r.imported_from = sqlc.arg(source)::text
  AND c.deleted_at IS NULL AND c.purged_at IS NULL
ORDER BY p.number LIMIT 600;

-- name: SetImportedWikiText :execrows
-- Cambia, sin versión nueva, el texto de una página que nadie ha tocado desde que vino.
UPDATE conv_comments c SET body = sqlc.arg(body)
WHERE c.id = sqlc.arg(id) AND c.subject_kind = 'wiki' AND c.body = sqlc.arg(old_body) AND c.deleted_at IS NULL
  AND EXISTS (SELECT 1 FROM wiki_pages p JOIN wiki_revisions r ON r.page_id = p.id AND r.rev = p.rev
              WHERE p.comment_id = c.id AND p.deleted_at IS NULL AND r.imported_from <> '');

-- name: WikiImportRenamed :one
-- Si esa dirección es la vieja de una página que se trajo de source y luego se renombró: volver a traer no la repite.
SELECT EXISTS (SELECT 1 FROM wiki_aliases a JOIN wiki_pages p ON p.id = a.page_id
  JOIN wiki_revisions r ON r.page_id = p.id AND r.imported_from = sqlc.arg(source)::text
  WHERE a.project_id = sqlc.arg(project_id) AND a.slug = sqlc.arg(slug) AND p.deleted_at IS NULL)::boolean;
