-- Tope por proyecto a lo guardado de los diffs de autoría (internal/histlineas/guardados.go): cuánto ocupa cada proyecto, sin
-- sumarlo en cada escritura, y cuándo se usó cada entrada.

-- +goose Up
-- jighub:compatible: columna con valor por omisión en una caché que la versión publicada no usa.
ALTER TABLE move_diff_cache ADD COLUMN used_at timestamptz NOT NULL DEFAULT now();

CREATE TABLE move_diff_size (
    project_id uuid PRIMARY KEY REFERENCES projects (id) ON DELETE CASCADE,
    bytes      bigint NOT NULL
);
SELECT jighub_rls_aplicar('move_diff_size', 'project_id', 'projects', 'estricta');
SELECT set_config('jighub.bypass', 'on', true);
INSERT INTO move_diff_size (project_id, bytes) SELECT project_id, sum(octet_length(data)) FROM move_diff_cache GROUP BY project_id;

-- Lo borrado se descuenta aquí, borre quien borre; lo guardado lo suma la consulta que lo guarda.
-- +goose StatementBegin
CREATE FUNCTION jighub_diffs_descuenta() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    UPDATE move_diff_size s SET bytes = s.bytes - g.n
        FROM (SELECT project_id, sum(octet_length(data)) AS n FROM gone GROUP BY project_id) g
        WHERE s.project_id = g.project_id;
    RETURN NULL;
END $$;
-- +goose StatementEnd

-- jighub:compatible: solo descuenta de la tabla nueva; la versión publicada no escribe en esta caché.
CREATE TRIGGER move_diff_descuenta AFTER DELETE ON move_diff_cache REFERENCING OLD TABLE AS gone
    FOR EACH STATEMENT EXECUTE FUNCTION jighub_diffs_descuenta();

-- +goose Down
DROP TRIGGER move_diff_descuenta ON move_diff_cache;
DROP FUNCTION jighub_diffs_descuenta();
SELECT jighub_rls_quitar('move_diff_size');
DROP TABLE move_diff_size;
ALTER TABLE move_diff_cache DROP COLUMN used_at;
