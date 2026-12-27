-- Filtrar issues por autor o por asignado, y propuestas por asignado, recorría la tabla entera: comparaban lower(columna), que
-- no es «leakproof» y con la seguridad por filas no llega a ningún índice. El nombre en minúsculas queda guardado y se compara
-- con «=», que sí llega. Lo escribe un disparador, así que también vale lo que escriba la versión anterior.
-- Aquí solo las columnas y sus disparadores, que no reescriben nada; lo que ya había lo rellena 000240.
-- +goose Up
-- jighub:compatible: columna que puede quedar vacía; la versión anterior no la nombra y el disparador la rellena.
ALTER TABLE issues ADD COLUMN author_key text;
-- jighub:compatible: como la anterior.
ALTER TABLE issue_assignees ADD COLUMN name_key text;
-- jighub:compatible: como la anterior.
ALTER TABLE proposal_assignees ADD COLUMN name_key text;

-- +goose StatementBegin
CREATE FUNCTION jighub_issue_author_key() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    NEW.author_key := lower(NEW.author_name);
    RETURN NEW;
END $$;
-- +goose StatementEnd
-- +goose StatementBegin
CREATE FUNCTION jighub_name_key() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    NEW.name_key := lower(NEW.name);
    RETURN NEW;
END $$;
-- +goose StatementEnd

-- jighub:compatible: solo rellena la columna nueva; no rechaza ni cambia nada de lo que escribe la versión anterior.
CREATE TRIGGER nombre_en_minusculas BEFORE INSERT OR UPDATE OF author_name ON issues
    FOR EACH ROW EXECUTE FUNCTION jighub_issue_author_key();
-- jighub:compatible: como el anterior.
CREATE TRIGGER nombre_en_minusculas BEFORE INSERT OR UPDATE OF name ON issue_assignees
    FOR EACH ROW EXECUTE FUNCTION jighub_name_key();
-- jighub:compatible: como el anterior.
CREATE TRIGGER nombre_en_minusculas BEFORE INSERT OR UPDATE OF name ON proposal_assignees
    FOR EACH ROW EXECUTE FUNCTION jighub_name_key();

-- +goose Down
DROP TRIGGER nombre_en_minusculas ON proposal_assignees;
DROP TRIGGER nombre_en_minusculas ON issue_assignees;
DROP TRIGGER nombre_en_minusculas ON issues;
DROP FUNCTION jighub_name_key();
DROP FUNCTION jighub_issue_author_key();
ALTER TABLE proposal_assignees DROP COLUMN name_key;
ALTER TABLE issue_assignees DROP COLUMN name_key;
ALTER TABLE issues DROP COLUMN author_key;
