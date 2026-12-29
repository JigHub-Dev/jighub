-- Se quitan las dos tablas del índice de texto anterior: el código lo busca el motor, y nada las lee ni las escribe. Solo
-- guardaban copias de lo que hay en jig. La extensión pg_trgm se queda (la usan otras búsquedas).

-- +goose Up
-- jighub:compatible: la versión anterior desliga y enlaza igual; solo deja de borrar dos cachés que se quitan aquí.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION jighub_enlace_decidido() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    DELETE FROM trunk_index WHERE project_id = NEW.id;
    DELETE FROM trunk_index_state WHERE project_id = NEW.id;
    DELETE FROM path_touch WHERE project_id = NEW.id;
    DELETE FROM path_current WHERE project_id = NEW.id;
    DELETE FROM blame_cache WHERE project_id = NEW.id;
    DELETE FROM symbol_file WHERE project_id = NEW.id;
    DELETE FROM symbol_def WHERE project_id = NEW.id;
    DELETE FROM project_gallery WHERE project_id = NEW.id;
    DELETE FROM project_facets WHERE project_id = NEW.id;
    DELETE FROM project_figures WHERE project_id = NEW.id;
    RETURN NULL;
END $$;
-- +goose StatementEnd
-- jighub:corte: la versión anterior todavía la limpia al borrar o reemplazar un proyecto.
DROP TABLE IF EXISTS code_index_state;
-- jighub:corte: la versión anterior todavía la limpia al borrar o reemplazar un proyecto.
DROP TABLE IF EXISTS code_file;
-- jighub:corte: solo las llamaban los disparadores de esas tablas.
DROP FUNCTION IF EXISTS jighub_org_de_code_file(), jighub_org_de_code_index_state();

-- +goose Down
-- Las tablas vuelven vacías: lo que guardaban no se recupera de aquí.
CREATE TABLE code_file (
    project_id   uuid NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    hash         text NOT NULL,
    content      text,
    size         bigint NOT NULL,
    skipped      text CHECK (skipped IN ('binario', 'minificado', 'grande')),
    indexed_at   timestamptz NOT NULL DEFAULT now(),
    last_seen_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (project_id, hash),
    CHECK ((content IS NULL) = (skipped IS NOT NULL))
);
CREATE TABLE code_index_state (
    project_id uuid PRIMARY KEY REFERENCES projects (id) ON DELETE CASCADE,
    tx         bigint NOT NULL,
    files      integer NOT NULL DEFAULT 0,
    omitted    integer NOT NULL DEFAULT 0,
    updated_at timestamptz NOT NULL DEFAULT now()
);
SELECT jighub_rls_aplicar('code_file', 'project_id', 'projects', 'estricta');
SELECT jighub_rls_aplicar('code_index_state', 'project_id', 'projects', 'estricta');
ALTER TABLE code_file ADD COLUMN off_tip_at timestamptz;
ALTER TABLE code_index_state
    ADD COLUMN swept_tx bigint NOT NULL DEFAULT 0,
    ADD COLUMN swept_at timestamptz NOT NULL DEFAULT '-infinity',
    ADD COLUMN text_bytes bigint NOT NULL DEFAULT 0;
-- El índice de trigramas, donde se usaba: con seguridad por filas no se puede (20261251000008).
-- +goose StatementBegin
DO $$ BEGIN
    IF EXISTS (SELECT FROM pg_roles WHERE rolname = current_user AND (rolsuper OR rolbypassrls)) THEN
        CREATE INDEX code_file_trgm ON code_file USING gin (content public.gin_trgm_ops);
    END IF;
END $$;
-- +goose StatementEnd
CREATE TRIGGER b_solo_enlazada BEFORE INSERT ON code_file FOR EACH ROW EXECUTE FUNCTION jighub_solo_enlazada();
CREATE TRIGGER b_solo_enlazada BEFORE INSERT ON code_index_state FOR EACH ROW EXECUTE FUNCTION jighub_solo_enlazada();
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION jighub_enlace_decidido() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    DELETE FROM trunk_index WHERE project_id = NEW.id;
    DELETE FROM trunk_index_state WHERE project_id = NEW.id;
    DELETE FROM path_touch WHERE project_id = NEW.id;
    DELETE FROM path_current WHERE project_id = NEW.id;
    DELETE FROM blame_cache WHERE project_id = NEW.id;
    DELETE FROM symbol_file WHERE project_id = NEW.id;
    DELETE FROM symbol_def WHERE project_id = NEW.id;
    DELETE FROM code_file WHERE project_id = NEW.id;
    DELETE FROM code_index_state WHERE project_id = NEW.id;
    DELETE FROM project_gallery WHERE project_id = NEW.id;
    DELETE FROM project_facets WHERE project_id = NEW.id;
    DELETE FROM project_figures WHERE project_id = NEW.id;
    RETURN NULL;
END $$;
-- +goose StatementEnd
