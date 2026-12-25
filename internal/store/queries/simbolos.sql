-- Navegación de símbolos (internal/symbols). El índice es por versión de archivo (ruta, tx): para un @N se toma de cada ruta su
-- última versión ≤ @N, que es la que no tiene ningún toque posterior en path_touch hasta @N.

-- name: SymbolIndexFile :exec
-- Guarda de una vez la versión indexada y sus definiciones (defs es un arreglo json de {ord, name, kind, line, col, scope, sig});
-- si otro proceso ya la guardó no hace nada.
WITH f AS (
    INSERT INTO symbol_file (project_id, path, tx, lang, skip, n_symbols, words)
    VALUES (@project_id::uuid, @path::text, @tx::bigint, @lang::text, @skip::text, @n_symbols::int, @words::text[])
    ON CONFLICT DO NOTHING
    RETURNING 1
)
INSERT INTO symbol_def (project_id, path, tx, ord, name, name_lower, kind, lang, line, col, scope, sig)
SELECT @project_id::uuid, @path::text, @tx::bigint, s.ord, s.name, lower(s.name), s.kind, @lang::text, s.line, s.col, s.scope, s.sig
FROM jsonb_to_recordset(@defs::jsonb) AS s(ord int, name text, kind text, line int, col int, scope text, sig text)
WHERE EXISTS (SELECT 1 FROM f)
ON CONFLICT DO NOTHING;

-- name: SymbolMissingAt :many
-- Archivos de código de @tx cuya versión vigente todavía no está indexada, dentro del tope del proyecto: por orden de ruta,
-- hasta @max_files archivos o @max_bytes de texto (los de más de 1 MiB se saltan sin leerlos y no cuentan).
SELECT e.path, e.tx, e.size FROM (
    SELECT l.path, l.tx, l.size, row_number() OVER (ORDER BY l.path) AS n,
           sum(CASE WHEN l.size > 1048576 THEN 0 ELSE l.size END) OVER (ORDER BY l.path) AS bytes
    FROM (
        SELECT DISTINCT ON (p.path) p.path, p.tx, p.op, p.size FROM path_touch p
        WHERE p.project_id = @project_id AND p.tx <= @tx AND lower(substring(p.path from '\.[^./]+$')) = ANY(@exts::text[])
        ORDER BY p.path, p.tx DESC
    ) l
    WHERE l.op <> 'delete'
) e
WHERE e.n <= @max_files::bigint AND e.bytes <= @max_bytes::bigint
  AND NOT EXISTS (SELECT 1 FROM symbol_file f WHERE f.project_id = @project_id AND f.path = e.path AND f.tx = e.tx)
ORDER BY e.path
LIMIT @lim::int;

-- name: SymbolCoverage :one
-- Qué parte de los archivos de código de @tx está en el índice y qué se ha saltado, para decirlo: `over` son los que quedan
-- fuera por el tope del proyecto, `missing` los que faltan dentro de él, `skipped` los que no se indexan (grandes, generados,
-- minificados…), `cut` los indexados solo en parte y `bytes` lo que pesan para el tope.
SELECT count(*)::bigint AS files,
       (count(*) FILTER (WHERE f.path IS NULL AND (e.n > @max_files::bigint OR e.bytes > @max_bytes::bigint)))::bigint AS over,
       (count(*) FILTER (WHERE f.path IS NULL AND e.n <= @max_files::bigint AND e.bytes <= @max_bytes::bigint))::bigint AS missing,
       (count(*) FILTER (WHERE f.skip <> '' AND f.skip <> 'recortado'))::bigint AS skipped,
       (count(*) FILTER (WHERE f.skip = 'recortado'))::bigint AS cut,
       COALESCE(max(e.bytes), 0)::bigint AS bytes
FROM (
    SELECT l.path, l.tx, row_number() OVER (ORDER BY l.path) AS n,
           sum(CASE WHEN l.size > 1048576 THEN 0 ELSE l.size END) OVER (ORDER BY l.path) AS bytes
    FROM (
        SELECT DISTINCT ON (p.path) p.path, p.tx, p.op, p.size FROM path_touch p
        WHERE p.project_id = @project_id AND p.tx <= @tx AND lower(substring(p.path from '\.[^./]+$')) = ANY(@exts::text[])
        ORDER BY p.path, p.tx DESC
    ) l
    WHERE l.op <> 'delete'
) e
LEFT JOIN symbol_file f ON f.project_id = @project_id AND f.path = e.path AND f.tx = e.tx;

-- name: SymbolChangedSince :many
-- Las rutas de código tocadas después de @since y hasta @tx: su versión vigente en @tx (y si ya está indexada) y la que tenían
-- en @since, para ajustar las cuentas del tope sin recorrer el resto de la historia.
SELECT c.path, n.tx, n.op, n.size,
       COALESCE(o.op, 'delete')::text AS old_op, COALESCE(o.size, 0)::bigint AS old_size,
       EXISTS (SELECT 1 FROM symbol_file f WHERE f.project_id = @project_id AND f.path = c.path AND f.tx = n.tx) AS indexed
FROM (
    SELECT DISTINCT p.path FROM path_touch p
    WHERE p.project_id = @project_id AND p.tx > @since::bigint AND p.tx <= @tx::bigint
      AND lower(substring(p.path from '\.[^./]+$')) = ANY(@exts::text[])
) c
CROSS JOIN LATERAL (
    SELECT t.tx, t.op, t.size FROM path_touch t
    WHERE t.project_id = @project_id AND t.path = c.path AND t.tx <= @tx::bigint ORDER BY t.tx DESC LIMIT 1
) n
LEFT JOIN LATERAL (
    SELECT t.op, t.size FROM path_touch t
    WHERE t.project_id = @project_id AND t.path = c.path AND t.tx <= @since::bigint ORDER BY t.tx DESC LIMIT 1
) o ON true
ORDER BY c.path;

-- name: SetSymbolState :exec
-- El índice quedó completo hasta @tx. No se apunta si mientras tanto se invalidó (@epoch) o las rutas no llegan hasta @tx.
UPDATE trunk_index_state SET symbol_tx = @tx::bigint, symbol_files = @files::bigint, symbol_bytes = @bytes::bigint, symbol_rules = @rules::text
WHERE project_id = @project_id AND symbol_epoch = @epoch::bigint AND symbol_tx <= @tx::bigint AND touch_tip >= @tx::bigint;

-- name: ResetSymbolState :exec
-- Cambió lo que path_touch dice de la historia ya indexada: la próxima vez se mira entera.
UPDATE trunk_index_state SET symbol_tx = 0, symbol_epoch = symbol_epoch + 1 WHERE project_id = $1;

-- name: SymbolTotals :one
-- Definiciones y archivos con definiciones en @tx.
SELECT count(*)::bigint AS symbols, count(DISTINCT d.path)::bigint AS files
FROM symbol_def d
WHERE d.project_id = @project_id AND d.tx <= @tx
  AND NOT EXISTS (SELECT 1 FROM path_touch t WHERE t.project_id = d.project_id AND t.path = d.path AND t.tx > d.tx AND t.tx <= @tx);

-- name: SymbolFileGet :one
SELECT lang, skip, n_symbols, indexed_at FROM symbol_file WHERE project_id = $1 AND path = $2 AND tx = $3;

-- name: SymbolsInFile :many
SELECT name, kind, lang, line, col, scope, sig FROM symbol_def WHERE project_id = $1 AND path = $2 AND tx = $3 ORDER BY ord;

-- name: SymbolDefsByName :many
-- Dónde se define un nombre en @tx (la versión vigente de cada archivo).
SELECT d.name, d.kind, d.lang, d.path, d.tx, d.line, d.col, d.scope, d.sig
FROM symbol_def d
WHERE d.project_id = @project_id AND d.name_lower = lower(@name::text) AND d.name = @name::text AND d.tx <= @tx
  AND NOT EXISTS (SELECT 1 FROM path_touch t WHERE t.project_id = d.project_id AND t.path = d.path AND t.tx > d.tx AND t.tx <= @tx)
ORDER BY d.path, d.line
LIMIT @lim::int;

-- name: SymbolKnownNames :many
-- De una lista de nombres, los que tienen alguna definición en @tx. Para en la primera de cada nombre: uno común («new», «id»)
-- tiene cientos de miles en un proyecto grande, y la vista de archivo pregunta por todos los suyos. El nombre en minúsculas sale ya
-- calculado: con `lower()` en la condición, que no es «leakproof», la seguridad por filas no dejaría usar el índice.
SELECT n.name::text AS name
FROM (SELECT DISTINCT t.u AS name, lower(t.u) AS low FROM unnest(@names::text[]) AS t(u)) n
WHERE EXISTS (
    SELECT 1 FROM symbol_def d
    WHERE d.project_id = @project_id AND d.name_lower = n.low AND d.name = n.name AND d.tx <= @tx
      AND NOT EXISTS (SELECT 1 FROM path_touch t WHERE t.project_id = d.project_id AND t.path = d.path AND t.tx > d.tx AND t.tx <= @tx)
);

-- name: SymbolSearchPrefix :many
-- Nombres que empiezan por el texto (low: ya en minúsculas; high: low seguido de U+10FFFF). El rango `~>=~` / `~<~` es lo que deja
-- usar `symbol_def_by_name` con seguridad por filas: `LIKE` no es «leakproof» y recorría todas las definiciones del proyecto. Se miran
-- como mucho @candidates en el orden del índice (el exacto va el primero) y se ordenan esos, los nombres más cortos antes.
SELECT c.name, c.kind, c.lang, c.path, c.tx, c.line, c.col, c.scope, c.sig
FROM (
    SELECT d.name, d.name_lower, d.kind, d.lang, d.path, d.tx, d.line, d.col, d.scope, d.sig
    FROM symbol_def d
    WHERE d.project_id = @project_id AND d.name_lower ~>=~ @low::text AND d.name_lower ~<~ @high::text AND d.tx <= @tx
      AND (cardinality(@kinds::text[]) = 0 OR d.kind = ANY(@kinds::text[]))
      AND (cardinality(@langs::text[]) = 0 OR d.lang = ANY(@langs::text[]))
      AND NOT EXISTS (SELECT 1 FROM path_touch t WHERE t.project_id = d.project_id AND t.path = d.path AND t.tx > d.tx AND t.tx <= @tx)
    ORDER BY d.name_lower USING ~<~
    LIMIT @candidates::int
) c
ORDER BY (c.name_lower = @low::text) DESC, length(c.name), c.name, c.path, c.line
LIMIT @lim::int;

-- name: SymbolSearchContains :many
-- Nombres que contienen el texto sin empezar por él (pattern: con los comodines de LIKE escapados; low y high, como arriba). No hay
-- índice que sirva con seguridad por filas, así que se recorren las definiciones hasta juntar @candidates: solo se pide cuando los
-- que empiezan por el texto no llenan la respuesta.
SELECT c.name, c.kind, c.lang, c.path, c.tx, c.line, c.col, c.scope, c.sig
FROM (
    SELECT d.name, d.kind, d.lang, d.path, d.tx, d.line, d.col, d.scope, d.sig
    FROM symbol_def d
    WHERE d.project_id = @project_id AND d.tx <= @tx AND d.name_lower LIKE @pattern::text ESCAPE '\'
      AND NOT (d.name_lower ~>=~ @low::text AND d.name_lower ~<~ @high::text)
      AND (cardinality(@kinds::text[]) = 0 OR d.kind = ANY(@kinds::text[]))
      AND (cardinality(@langs::text[]) = 0 OR d.lang = ANY(@langs::text[]))
      AND NOT EXISTS (SELECT 1 FROM path_touch t WHERE t.project_id = d.project_id AND t.path = d.path AND t.tx > d.tx AND t.tx <= @tx)
    LIMIT @candidates::int
) c
ORDER BY length(c.name), c.name, c.path, c.line
LIMIT @lim::int;

-- name: SymbolRefFiles :many
-- Archivos de @tx (versión vigente) donde aparece la palabra completa, fuera de comentarios y cadenas.
SELECT f.path, f.tx, f.lang
FROM symbol_file f
WHERE f.project_id = @project_id AND f.tx <= @tx AND f.words @> ARRAY[@word::text]
  AND NOT EXISTS (SELECT 1 FROM path_touch t WHERE t.project_id = f.project_id AND t.path = f.path AND t.tx > f.tx AND t.tx <= @tx)
ORDER BY f.path
LIMIT @lim::int;

-- name: PruneSymbolVersions :execrows
-- Retira, hasta @lim, versiones que ya no son la vigente (su ruta tiene un toque posterior) indexadas hace más de una semana,
-- con sus definiciones: se rehacen desde jig al pedir ese @N.
WITH viejas AS (
    SELECT f.path, f.tx FROM symbol_file f
    WHERE f.project_id = @project_id AND f.indexed_at < now() - interval '7 days'
      AND EXISTS (SELECT 1 FROM path_touch t WHERE t.project_id = f.project_id AND t.path = f.path AND t.tx > f.tx)
    LIMIT @lim::int
), defs AS (
    DELETE FROM symbol_def d USING viejas o WHERE d.project_id = @project_id AND d.path = o.path AND d.tx = o.tx
    RETURNING 1
)
DELETE FROM symbol_file x USING viejas y WHERE x.project_id = @project_id AND x.path = y.path AND x.tx = y.tx;
