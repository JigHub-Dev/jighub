-- +goose Up
-- Vincular muchos nombres de una vez (docs/CUENTAS-Y-PERMISOS.md, «Autoría de los cambios»). jig admite nombres con letras de cualquier
-- idioma («pequeñas»): la base solo impide lo que no puede ser un nombre; la forma exacta la comprueba internal/autoria.
ALTER TABLE jig_name_links DROP CONSTRAINT jig_name_links_name;
ALTER TABLE jig_name_links ADD CONSTRAINT jig_name_links_name CHECK (char_length(name) BETWEEN 1 AND 64 AND name !~ '[[:space:][:cntrl:]/]');
-- Saber si un @N viene de git se pregunta por (proyecto, @N) en change_authors y al listar los nombres sin vincular.
CREATE INDEX source_commits_tx_idx ON source_commits (project_id, tx);

-- +goose Down
DROP INDEX source_commits_tx_idx;
ALTER TABLE jig_name_links DROP CONSTRAINT jig_name_links_name;
ALTER TABLE jig_name_links ADD CONSTRAINT jig_name_links_name CHECK (name ~ '^[a-z0-9][a-z0-9._-]{0,63}$');
