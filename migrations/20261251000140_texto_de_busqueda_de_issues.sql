-- La búsqueda de issues por texto recorría los comentarios del proyecto issue por issue, dos veces (lista y cuenta). Con la
-- seguridad por filas un índice de trigramas no se puede usar (ILIKE no es «leakproof»), así que se guarda el texto a la vista de
-- cada issue en una sola fila: en minúsculas, el título y los comentarios que no están eliminados, pendientes ni ocultos,
-- separados por chr(1). Buscar es recorrer una fila por issue, con la misma política que el resto, y una sola vez por búsqueda.
-- Los disparadores la mantienen. Orden de cerrojos: la fila del issue y después la suya, como las escrituras que bloquean el
-- issue antes de escribir en su conversación.

-- +goose Up
SELECT set_config('jighub.bypass', 'on', true);

CREATE TABLE issue_search (
    issue_id   uuid PRIMARY KEY REFERENCES issues (id) ON DELETE CASCADE,
    project_id uuid NOT NULL,
    doc        text NOT NULL
);
CREATE INDEX issue_search_project_idx ON issue_search (project_id);
SELECT jighub_rls_aplicar('issue_search', 'project_id', 'projects', 'estricta');

-- El issue de una conversación, o nulo si la clave no es un número o no hay tal issue.
-- +goose StatementBegin
CREATE FUNCTION jighub_issue_search_de(proyecto uuid, clave text) RETURNS uuid LANGUAGE plpgsql STABLE AS $$
BEGIN
    IF clave !~ '^[1-9][0-9]{0,8}$' THEN
        RETURN NULL;
    END IF;
    RETURN (SELECT i.id FROM issues i WHERE i.project_id = proyecto AND i.number = clave::integer);
END $$;
-- +goose StatementEnd

-- Vuelve a escribir la fila de cada issue que toca el cambio. Primero bloquea el issue: la sentencia siguiente ve ya lo que
-- confirmó quien lo tenía. El cruce con projects evita escribir mientras se borra el proyecto entero.
-- +goose StatementBegin
CREATE FUNCTION jighub_issue_search() RETURNS trigger LANGUAGE plpgsql AS $$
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

-- Los comentarios nuevos solo se añaden al final (buscar no mira el orden): rehacer la fila en cada uno costaría más cuanto
-- más larga es la conversación, e importar mete miles. Una vez por sentencia y por issue. El issue se bloquea antes, como al
-- rehacer: quien rehace a la vez espera y ya ve el comentario, o termina antes y se le añade a lo que dejó.
-- +goose StatementBegin
CREATE FUNCTION jighub_issue_search_nuevos() RETURNS trigger LANGUAGE plpgsql AS $$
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

-- +goose Down
DROP TRIGGER issue_search_baja ON conv_moderation;
DROP TRIGGER issue_search_cambio ON conv_moderation;
DROP TRIGGER issue_search_alta ON conv_moderation;
DROP TRIGGER issue_search_baja ON conv_comments;
DROP TRIGGER issue_search_cambio ON conv_comments;
DROP TRIGGER issue_search_alta ON conv_comments;
DROP TRIGGER issue_search_cambio ON issues;
DROP TRIGGER issue_search_alta ON issues;
DROP FUNCTION jighub_issue_search_nuevos();
DROP FUNCTION jighub_issue_search();
DROP FUNCTION jighub_issue_search_de(uuid, text);
DROP TABLE issue_search;
