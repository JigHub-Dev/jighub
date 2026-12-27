-- El texto de búsqueda de los issues pasa a una fila por título y otra por comentario a la vista. Con una sola fila por issue,
-- cada comentario la reescribía entera (mil comentarios de 4 KB: 44 s y 2 GB de WAL) y había que bloquear el issue, lo que
-- se cruzaba con el cerrojo del comentario al editarlo mientras otro lo ocultaba o eliminaba.
-- Ahora nada se rehace y el issue no se bloquea. Lo único que ordena dos cambios del mismo comentario es su propia fila:
-- editarlo y eliminarlo ya la escriben, y ocultarlo o mostrarlo la bloquean antes de tocar su texto de búsqueda.
-- Sin claves foráneas, que bloquearían el issue: las filas las quitan los disparadores.

-- +goose Up
SELECT set_config('jighub.bypass', 'on', true);
-- jighub:compatible: se vuelve a crear abajo para las filas por comentario; la versión anterior no lo llama.
DROP TRIGGER issue_search_alta ON issues;
-- jighub:compatible: se vuelve a crear abajo para las filas por comentario; la versión anterior no lo llama.
DROP TRIGGER issue_search_cambio ON issues;
-- jighub:compatible: se vuelve a crear abajo para las filas por comentario; la versión anterior no lo llama.
DROP TRIGGER issue_search_alta ON conv_comments;
-- jighub:compatible: se vuelve a crear abajo para las filas por comentario; la versión anterior no lo llama.
DROP TRIGGER issue_search_cambio ON conv_comments;
-- jighub:compatible: se vuelve a crear abajo para las filas por comentario; la versión anterior no lo llama.
DROP TRIGGER issue_search_baja ON conv_comments;
-- jighub:compatible: se vuelve a crear abajo para las filas por comentario; la versión anterior no lo llama.
DROP TRIGGER issue_search_alta ON conv_moderation;
-- jighub:compatible: se vuelve a crear abajo para las filas por comentario; la versión anterior no lo llama.
DROP TRIGGER issue_search_cambio ON conv_moderation;
-- jighub:compatible: se vuelve a crear abajo para las filas por comentario; la versión anterior no lo llama.
DROP TRIGGER issue_search_baja ON conv_moderation;

-- jighub:compatible: se vuelve a llenar al final, en la misma transacción.
TRUNCATE issue_search;
-- jighub:compatible: la app solo lee project_id, issue_id y doc, que siguen.
ALTER TABLE issue_search DROP CONSTRAINT issue_search_pkey;
-- jighub:compatible: las filas las quita ahora un disparador de issues.
ALTER TABLE issue_search DROP CONSTRAINT issue_search_issue_id_fkey;
ALTER TABLE issue_search ADD COLUMN comment_id uuid; -- nulo: el título
-- jighub:compatible: la tabla está recién vaciada.
CREATE UNIQUE INDEX issue_search_comment_key ON issue_search (comment_id);
-- Un solo índice para buscar por proyecto y para quitar las filas de un issue: cada índice de más lo paga cada importación.
DROP INDEX issue_search_project_idx;
-- jighub:compatible: la tabla está recién vaciada.
CREATE INDEX issue_search_project_idx ON issue_search (project_id, issue_id);

-- jighub:compatible: solo la llamaban los disparadores que se quitan arriba.
DROP FUNCTION jighub_issue_search_de(uuid, text);

-- La misma política que el resto (jighub_rls_ok), con los ajustes leídos una vez por consulta y no por fila: buscar recorre
-- todas las filas del proyecto, y leerlos en cada una eran 11 de los 14 ms con 22.000. Las escrituras siguen con la función.
-- jighub:compatible: deja ver exactamente las mismas filas.
DROP POLICY aislada_por_org ON issue_search;
CREATE POLICY aislada_por_org ON issue_search USING (
    (SELECT coalesce(current_setting('jighub.rls', true), 'off') <> 'on' OR coalesce(current_setting('jighub.bypass', true), 'off') = 'on')
    OR org_id = (SELECT nullif(current_setting('jighub.org_id', true), '')::uuid)
    OR org_id::text = ANY ((SELECT string_to_array(coalesce(current_setting('jighub.org_ids', true), ''), ','))::text[])
) WITH CHECK (jighub_rls_ok(org_id));

-- +goose StatementBegin
-- Los issues de esas claves, en el mismo orden y con nulo donde la clave no sea de ninguno. El plan se hace cada vez: el que
-- plpgsql guardaba de cuando la tabla era pequeña y sin estadísticas recorría todos los issues del proyecto. Con RLS la clave
-- se convierte antes: solo así llega al índice (project_id, number).
CREATE FUNCTION jighub_issue_search_ids(proyectos uuid[], claves text[]) RETURNS uuid[] LANGUAGE plpgsql STABLE
    SET plan_cache_mode = force_custom_plan AS $$
DECLARE
    numeros int[];
    ids uuid[];
BEGIN
    SELECT array_agg(CASE WHEN c.clave ~ '^[1-9][0-9]{0,8}$' THEN c.clave::integer END ORDER BY c.n) INTO numeros
    FROM unnest(claves) WITH ORDINALITY c(clave, n);
    -- Una consulta suelta por elemento, y no un cruce: así va siempre por el índice (un cruce leía todos los issues).
    SELECT array_agg((SELECT i.id FROM issues i WHERE i.project_id = d.proyecto AND i.number = d.numero) ORDER BY d.n) INTO ids
    FROM unnest(proyectos, numeros) WITH ORDINALITY d(proyecto, numero, n);
    RETURN ids;
END $$;
-- +goose StatementEnd

-- +goose StatementBegin
-- Añade las filas de esos comentarios (las cuatro listas van parejas). Los que no son de un issue que exista se saltan.
CREATE FUNCTION jighub_issue_search_poner(proyectos uuid[], claves text[], comentarios uuid[], textos text[]) RETURNS void LANGUAGE plpgsql AS $$
BEGIN
    IF comentarios IS NULL THEN
        RETURN;
    END IF;
    INSERT INTO issue_search (project_id, issue_id, comment_id, doc)
    SELECT a.proyecto, a.issue, a.comentario, a.texto
    FROM unnest(proyectos, jighub_issue_search_ids(proyectos, claves), comentarios, textos) a(proyecto, issue, comentario, texto)
    WHERE a.issue IS NOT NULL;
END $$;
-- +goose StatementEnd

-- +goose StatementBegin
-- Comentarios nuevos (aún no pueden estar ocultos).
CREATE OR REPLACE FUNCTION jighub_issue_search_nuevos() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    proyectos uuid[];
    claves text[];
    comentarios uuid[];
    textos text[];
BEGIN
    IF current_setting('jighub.busqueda', true) = 'diferida' THEN
        RETURN NULL; -- lo pone jighub_issue_search_llenar al final
    END IF;
    SELECT array_agg(n.project_id), array_agg(n.subject_key), array_agg(n.id), array_agg(lower(n.body))
    INTO proyectos, claves, comentarios, textos FROM nuevos n
    WHERE n.subject_kind = 'issue' AND n.body <> '' AND n.deleted_at IS NULL AND n.pending_by IS NULL;
    PERFORM jighub_issue_search_poner(proyectos, claves, comentarios, textos);
    RETURN NULL;
END $$;
-- +goose StatementEnd

-- +goose StatementBegin
-- Editados, movidos, eliminados o publicados. Solo cuentan las filas en las que cambió el texto, si se ve o de qué issue es;
-- se emparejan con EXCEPT, que no depende de lo que se estime de las tablas de transición.
CREATE FUNCTION jighub_issue_search_cambiados() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    tocados uuid[];
    proyectos uuid[];
    claves text[];
    comentarios uuid[];
    textos text[];
BEGIN
    IF current_setting('jighub.busqueda', true) = 'diferida' THEN
        RETURN NULL;
    END IF;
    SELECT array_agg(DISTINCT x.id) INTO tocados FROM (
        (SELECT id, project_id, subject_kind, subject_key, body, deleted_at IS NULL AS vivo, pending_by FROM viejos
         EXCEPT
         SELECT id, project_id, subject_kind, subject_key, body, deleted_at IS NULL, pending_by FROM nuevos)
        UNION ALL
        (SELECT id, project_id, subject_kind, subject_key, body, deleted_at IS NULL, pending_by FROM nuevos
         EXCEPT
         SELECT id, project_id, subject_kind, subject_key, body, deleted_at IS NULL, pending_by FROM viejos)
    ) x WHERE x.subject_kind = 'issue';
    IF tocados IS NULL THEN
        RETURN NULL;
    END IF;
    DELETE FROM issue_search WHERE comment_id = ANY(tocados);
    -- Uno que se queda sin texto (apartado en cuarentena) y sigue a la vista conserva su fila, vacía.
    SELECT array_agg(c.project_id), array_agg(c.subject_key), array_agg(c.id), array_agg(lower(c.body))
    INTO proyectos, claves, comentarios, textos FROM nuevos c
    WHERE c.id = ANY(tocados) AND c.subject_kind = 'issue'
          AND c.deleted_at IS NULL AND c.pending_by IS NULL
          AND NOT EXISTS (SELECT 1 FROM conv_moderation h WHERE h.comment_id = c.id AND h.kind = 'hidden');
    PERFORM jighub_issue_search_poner(proyectos, claves, comentarios, textos);
    RETURN NULL;
END $$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION jighub_issue_search_borrados() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    DELETE FROM issue_search WHERE comment_id = ANY(ARRAY(SELECT v.id FROM viejos v WHERE v.subject_kind = 'issue'));
    RETURN NULL;
END $$;
-- +goose StatementEnd

-- +goose StatementBegin
-- Las filas de unos issues recién creados: el título y los comentarios que ya tengan. La usan el alta de issues y, al final de
-- su transacción, las importaciones que escriben con jighub.busqueda = 'diferida' (así no se mantiene fila a fila).
-- Con EXECUTE el plan se hace cada vez: uno guardado de cuando las tablas estaban vacías leería todo issue_search en cada
-- tanda. No vale fijar plan_cache_mode en la función: alcanzaría a los disparadores de cada fila insertada, que se
-- planificarían fila a fila.
CREATE FUNCTION jighub_issue_search_llenar(nuevos uuid[]) RETURNS void LANGUAGE plpgsql AS $$
BEGIN
    EXECUTE $q$
        DELETE FROM issue_search WHERE project_id = ANY(ARRAY(SELECT i.project_id FROM issues i WHERE i.id = ANY($1))) AND issue_id = ANY($1)
    $q$ USING nuevos;
    EXECUTE $q$
        INSERT INTO issue_search (project_id, issue_id, comment_id, doc)
        SELECT i.project_id, i.id, NULL::uuid, lower(i.title) FROM issues i WHERE i.id = ANY($1)
        UNION ALL
        -- La clave llega como parámetro de la subconsulta: solo así, con RLS, se busca por el índice.
        SELECT i.project_id, i.id, t.id, t.texto FROM issues i CROSS JOIN LATERAL (
            SELECT c.id, lower(c.body) AS texto FROM conv_comments c
            WHERE c.project_id = i.project_id AND c.subject_kind = 'issue' AND c.subject_key = (SELECT i.number::text)
              AND c.deleted_at IS NULL AND c.pending_by IS NULL AND c.body <> ''
              AND NOT EXISTS (SELECT 1 FROM conv_moderation h WHERE h.comment_id = c.id AND h.kind = 'hidden')
            OFFSET 0
        ) t WHERE i.id = ANY($1)
    $q$ USING nuevos;
END $$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION jighub_issue_search_issues() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF current_setting('jighub.busqueda', true) = 'diferida' THEN
        RETURN NULL;
    END IF;
    PERFORM jighub_issue_search_llenar((SELECT array_agg(n.id) FROM nuevos n));
    RETURN NULL;
END $$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE FUNCTION jighub_issue_search_issues_borrados() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    DELETE FROM issue_search WHERE project_id = ANY(ARRAY(SELECT v.project_id FROM viejos v)) AND issue_id = ANY(ARRAY(SELECT v.id FROM viejos v));
    RETURN NULL;
END $$;
-- +goose StatementEnd

-- +goose StatementBegin
-- Lo de una sola fila: el título o el sitio de un issue, y ocultar o mostrar un comentario.
CREATE OR REPLACE FUNCTION jighub_issue_search() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    tocados uuid[];
    fila record;
BEGIN
    IF TG_TABLE_NAME = 'issues' THEN
        IF (OLD.project_id, OLD.number) IS NOT DISTINCT FROM (NEW.project_id, NEW.number) THEN
            UPDATE issue_search SET doc = lower(NEW.title) WHERE project_id = NEW.project_id AND issue_id = NEW.id AND comment_id IS NULL;
            RETURN NULL;
        END IF;
        DELETE FROM issue_search WHERE project_id = OLD.project_id AND issue_id = OLD.id;
        INSERT INTO issue_search (project_id, issue_id, comment_id, doc)
        SELECT NEW.project_id, NEW.id, NULL, lower(NEW.title)
        UNION ALL
        SELECT NEW.project_id, NEW.id, c.id, lower(c.body) FROM conv_comments c
        WHERE c.project_id = NEW.project_id AND c.subject_kind = 'issue' AND c.subject_key = NEW.number::text
          AND c.deleted_at IS NULL AND c.pending_by IS NULL AND c.body <> ''
          AND NOT EXISTS (SELECT 1 FROM conv_moderation h WHERE h.comment_id = c.id AND h.kind = 'hidden');
        RETURN NULL;
    END IF;
    IF TG_OP <> 'INSERT' THEN
        tocados := tocados || OLD.comment_id;
    END IF;
    IF TG_OP <> 'DELETE' THEN
        tocados := tocados || NEW.comment_id;
    END IF;
    -- El cerrojo del comentario: quien lo esté editando o eliminando termina antes, o espera a que esto se vea.
    FOR fila IN SELECT c.id, c.project_id, c.subject_key, c.body, c.deleted_at, c.pending_by FROM conv_comments c
        WHERE c.id = ANY(tocados) AND c.subject_kind = 'issue' ORDER BY c.id FOR NO KEY UPDATE
    LOOP
        DELETE FROM issue_search WHERE comment_id = fila.id;
        IF fila.body <> '' AND fila.deleted_at IS NULL AND fila.pending_by IS NULL
           AND NOT EXISTS (SELECT 1 FROM conv_moderation h WHERE h.comment_id = fila.id AND h.kind = 'hidden') THEN
            PERFORM jighub_issue_search_poner(ARRAY[fila.project_id], ARRAY[fila.subject_key], ARRAY[fila.id], ARRAY[lower(fila.body)]);
        END IF;
    END LOOP;
    RETURN NULL;
END $$;
-- +goose StatementEnd

CREATE TRIGGER issue_search_alta AFTER INSERT ON issues REFERENCING NEW TABLE AS nuevos
    FOR EACH STATEMENT EXECUTE FUNCTION jighub_issue_search_issues();
CREATE TRIGGER issue_search_cambio AFTER UPDATE OF title, project_id, number ON issues FOR EACH ROW
    WHEN (OLD.title IS DISTINCT FROM NEW.title OR OLD.project_id IS DISTINCT FROM NEW.project_id OR OLD.number IS DISTINCT FROM NEW.number)
    EXECUTE FUNCTION jighub_issue_search();
CREATE TRIGGER issue_search_baja AFTER DELETE ON issues REFERENCING OLD TABLE AS viejos
    FOR EACH STATEMENT EXECUTE FUNCTION jighub_issue_search_issues_borrados();
CREATE TRIGGER issue_search_alta AFTER INSERT ON conv_comments REFERENCING NEW TABLE AS nuevos
    FOR EACH STATEMENT EXECUTE FUNCTION jighub_issue_search_nuevos();
CREATE TRIGGER issue_search_cambio AFTER UPDATE ON conv_comments REFERENCING OLD TABLE AS viejos NEW TABLE AS nuevos
    FOR EACH STATEMENT EXECUTE FUNCTION jighub_issue_search_cambiados();
CREATE TRIGGER issue_search_baja AFTER DELETE ON conv_comments REFERENCING OLD TABLE AS viejos
    FOR EACH STATEMENT EXECUTE FUNCTION jighub_issue_search_borrados();
CREATE TRIGGER issue_search_alta AFTER INSERT ON conv_moderation FOR EACH ROW WHEN (NEW.kind = 'hidden') EXECUTE FUNCTION jighub_issue_search();
CREATE TRIGGER issue_search_cambio AFTER UPDATE OF kind, comment_id ON conv_moderation FOR EACH ROW
    WHEN (OLD.kind = 'hidden' OR NEW.kind = 'hidden') EXECUTE FUNCTION jighub_issue_search();
CREATE TRIGGER issue_search_baja AFTER DELETE ON conv_moderation FOR EACH ROW WHEN (OLD.kind = 'hidden') EXECUTE FUNCTION jighub_issue_search();

-- Lo que ya hay.
INSERT INTO issue_search (project_id, issue_id, comment_id, doc)
SELECT i.project_id, i.id, NULL::uuid, lower(i.title) FROM issues i
UNION ALL
SELECT i.project_id, i.id, c.id, lower(c.body) FROM conv_comments c
JOIN issues i ON i.project_id = c.project_id AND i.number = CASE WHEN c.subject_key ~ '^[1-9][0-9]{0,8}$' THEN c.subject_key::integer END
WHERE c.subject_kind = 'issue' AND c.deleted_at IS NULL AND c.pending_by IS NULL AND c.body <> ''
          AND NOT EXISTS (SELECT 1 FROM conv_moderation h WHERE h.comment_id = c.id AND h.kind = 'hidden');

-- +goose Down
SELECT set_config('jighub.bypass', 'on', true);
DROP TRIGGER issue_search_alta ON issues;
DROP TRIGGER issue_search_cambio ON issues;
DROP TRIGGER issue_search_baja ON issues;
DROP TRIGGER issue_search_alta ON conv_comments;
DROP TRIGGER issue_search_cambio ON conv_comments;
DROP TRIGGER issue_search_baja ON conv_comments;
DROP TRIGGER issue_search_alta ON conv_moderation;
DROP TRIGGER issue_search_cambio ON conv_moderation;
DROP TRIGGER issue_search_baja ON conv_moderation;
DROP FUNCTION jighub_issue_search_issues_borrados();
DROP FUNCTION jighub_issue_search_issues();
DROP FUNCTION jighub_issue_search_llenar(uuid[]);
DROP FUNCTION jighub_issue_search_borrados();
DROP FUNCTION jighub_issue_search_cambiados();
DROP FUNCTION jighub_issue_search_poner(uuid[], text[], uuid[], text[]);
DROP FUNCTION jighub_issue_search_ids(uuid[], text[]);
DROP POLICY aislada_por_org ON issue_search;
CREATE POLICY aislada_por_org ON issue_search USING (jighub_rls_ok(org_id)) WITH CHECK (jighub_rls_ok(org_id));
TRUNCATE issue_search;
DROP INDEX issue_search_comment_key;
DROP INDEX issue_search_project_idx;
CREATE INDEX issue_search_project_idx ON issue_search (project_id);
ALTER TABLE issue_search DROP COLUMN comment_id;
ALTER TABLE issue_search ADD PRIMARY KEY (issue_id);
ALTER TABLE issue_search ADD FOREIGN KEY (issue_id) REFERENCES issues (id) ON DELETE CASCADE;
-- +goose StatementBegin
CREATE FUNCTION jighub_issue_search_de(proyecto uuid, clave text) RETURNS uuid LANGUAGE plpgsql STABLE AS $$
BEGIN
    IF clave !~ '^[1-9][0-9]{0,8}$' THEN
        RETURN NULL;
    END IF;
    RETURN (SELECT i.id FROM issues i WHERE i.project_id = proyecto AND i.number = clave::integer);
END $$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION jighub_issue_search() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    tocados uuid[];
    comentario uuid;
    tocado uuid;
    fila record;
BEGIN
    IF TG_TABLE_NAME = 'issues' THEN
        tocados := ARRAY[NEW.id];
    ELSIF TG_TABLE_NAME = 'conv_moderation' THEN -- ocultar un comentario, o volver a mostrarlo
        IF TG_OP = 'DELETE' THEN
            comentario := OLD.comment_id;
        ELSE
            comentario := NEW.comment_id;
        END IF;
        SELECT ARRAY[jighub_issue_search_de(c.project_id, c.subject_key)] INTO tocados
        FROM conv_comments c WHERE c.id = comentario AND c.subject_kind = 'issue';
    ELSE -- un comentario que se edita, se mueve o se elimina (los nuevos: jighub_issue_search_nuevos)
        IF OLD.subject_kind = 'issue' THEN
            tocados := ARRAY[jighub_issue_search_de(OLD.project_id, OLD.subject_key)];
        END IF;
        IF TG_OP = 'UPDATE' THEN
            IF NEW.subject_kind = 'issue' THEN
                tocado := jighub_issue_search_de(NEW.project_id, NEW.subject_key);
                IF tocados IS NULL OR tocados[1] IS DISTINCT FROM tocado THEN
                    tocados := tocados || tocado;
                END IF;
            END IF;
        END IF;
    END IF;
    FOREACH tocado IN ARRAY coalesce(tocados, '{}') LOOP
        SELECT i.project_id, i.number::text AS clave, i.title INTO fila
        FROM issues i JOIN projects p ON p.id = i.project_id WHERE i.id = tocado FOR NO KEY UPDATE OF i;
        CONTINUE WHEN NOT FOUND;
        INSERT INTO issue_search (issue_id, project_id, doc)
        SELECT tocado, fila.project_id, concat_ws(chr(1), lower(fila.title), string_agg(lower(c.body), chr(1) ORDER BY c.created_at, c.id))
        FROM conv_comments c
        WHERE c.project_id = fila.project_id AND c.subject_kind = 'issue' AND c.subject_key = fila.clave
          AND c.deleted_at IS NULL AND c.pending_by IS NULL
          AND NOT EXISTS (SELECT 1 FROM conv_moderation h WHERE h.comment_id = c.id AND h.kind = 'hidden')
        ON CONFLICT (issue_id) DO UPDATE SET project_id = EXCLUDED.project_id, doc = EXCLUDED.doc;
    END LOOP;
    RETURN NULL;
END $$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION jighub_issue_search_nuevos() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
    alta record;
BEGIN
    FOR alta IN
        SELECT jighub_issue_search_de(t.project_id, t.subject_key) AS issue, t.texto
        FROM (
            SELECT n.project_id, n.subject_key, string_agg(lower(n.body), chr(1)) AS texto
            FROM nuevos n
            WHERE n.subject_kind = 'issue' AND n.deleted_at IS NULL AND n.pending_by IS NULL
            GROUP BY n.project_id, n.subject_key
        ) t
        ORDER BY 1
    LOOP
        PERFORM 1 FROM issues i WHERE i.id = alta.issue FOR NO KEY UPDATE;
        UPDATE issue_search s SET doc = s.doc || chr(1) || alta.texto WHERE s.issue_id = alta.issue;
    END LOOP;
    RETURN NULL;
END $$;
-- +goose StatementEnd
CREATE TRIGGER issue_search_alta AFTER INSERT ON issues FOR EACH ROW EXECUTE FUNCTION jighub_issue_search();
CREATE TRIGGER issue_search_cambio AFTER UPDATE OF title, project_id, number ON issues FOR EACH ROW
    WHEN (OLD.title IS DISTINCT FROM NEW.title OR OLD.project_id IS DISTINCT FROM NEW.project_id OR OLD.number IS DISTINCT FROM NEW.number)
    EXECUTE FUNCTION jighub_issue_search();
CREATE TRIGGER issue_search_alta AFTER INSERT ON conv_comments REFERENCING NEW TABLE AS nuevos
    FOR EACH STATEMENT EXECUTE FUNCTION jighub_issue_search_nuevos();
CREATE TRIGGER issue_search_cambio AFTER UPDATE OF body, deleted_at, pending_by, project_id, subject_kind, subject_key ON conv_comments FOR EACH ROW
    WHEN ((OLD.subject_kind = 'issue' OR NEW.subject_kind = 'issue') AND (OLD.body IS DISTINCT FROM NEW.body
        OR (OLD.deleted_at IS NULL) <> (NEW.deleted_at IS NULL) OR OLD.pending_by IS DISTINCT FROM NEW.pending_by
        OR (OLD.project_id, OLD.subject_kind, OLD.subject_key) IS DISTINCT FROM (NEW.project_id, NEW.subject_kind, NEW.subject_key)))
    EXECUTE FUNCTION jighub_issue_search();
CREATE TRIGGER issue_search_baja AFTER DELETE ON conv_comments FOR EACH ROW
    WHEN (OLD.subject_kind = 'issue' AND OLD.deleted_at IS NULL AND OLD.pending_by IS NULL)
    EXECUTE FUNCTION jighub_issue_search();
CREATE TRIGGER issue_search_alta AFTER INSERT ON conv_moderation FOR EACH ROW
    WHEN (NEW.kind = 'hidden') EXECUTE FUNCTION jighub_issue_search();
CREATE TRIGGER issue_search_cambio AFTER UPDATE OF kind, comment_id ON conv_moderation FOR EACH ROW
    WHEN (OLD.kind = 'hidden' OR NEW.kind = 'hidden') EXECUTE FUNCTION jighub_issue_search();
CREATE TRIGGER issue_search_baja AFTER DELETE ON conv_moderation FOR EACH ROW
    WHEN (OLD.kind = 'hidden') EXECUTE FUNCTION jighub_issue_search();
INSERT INTO issue_search (issue_id, project_id, doc)
SELECT i.id, i.project_id, concat_ws(chr(1), lower(i.title), t.doc)
FROM issues i
LEFT JOIN (
    SELECT c.project_id, c.subject_key, string_agg(lower(c.body), chr(1) ORDER BY c.created_at, c.id) AS doc
    FROM conv_comments c
    WHERE c.subject_kind = 'issue' AND c.deleted_at IS NULL AND c.pending_by IS NULL
      AND NOT EXISTS (SELECT 1 FROM conv_moderation h WHERE h.comment_id = c.id AND h.kind = 'hidden')
    GROUP BY c.project_id, c.subject_key
) t ON t.project_id = i.project_id AND t.subject_key = i.number::text;
