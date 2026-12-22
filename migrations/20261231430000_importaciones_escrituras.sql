-- +goose Up
-- Lo que una importación pidió escribir en jig y todavía no está registrado en jighub. La fila se apunta ANTES de pedírselo y se
-- va en la misma transacción que registra el proyecto, o cuando se comprueba que en jig no queda nada suyo. Mientras esté, su plaza
-- cuenta en la cuota del dueño. Sin claves foráneas a propósito: borrar la importación o la organización no puede borrar la memoria
-- de que hay algo escrito en jig.
CREATE TABLE project_import_writes (
    import_id    uuid PRIMARY KEY,
    org_id       uuid NOT NULL,
    jigd_project text NOT NULL,
    requested_at timestamptz NOT NULL DEFAULT now(),
    -- Cuál es el proyecto que jig creó y hasta qué @N llegaba al terminar de escribirlo (vacío o 0: todavía no se sabe).
    made_id      text NOT NULL DEFAULT '',
    made_ms      bigint NOT NULL DEFAULT 0,
    made_tip     bigint NOT NULL DEFAULT 0,
    -- Mientras es futuro, alguien lo está deshaciendo. Pasado, dice cuándo se miró por última vez.
    undo_until   timestamptz,
    -- Por qué no se borró la última vez que se miró, para quien administra.
    kept         text NOT NULL DEFAULT ''
);
SELECT jighub_rls_aplicar('project_import_writes', NULL, NULL, 'estricta');

-- +goose Down
DROP TABLE project_import_writes;
