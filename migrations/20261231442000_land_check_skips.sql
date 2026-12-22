-- +goose Up
-- Por qué entró un @N de principal sin correr el `check` (`check_skipped` del evento `land_entered`, jig @234), para decirlo en
-- la página del cambio. Lo escribe internal/live. seen_ms es la hora del evento: si el tronco vuelve atrás y el número se
-- repite, la fila vieja no casa con la hora del cambio nuevo.
-- jighub:compatible: tabla nueva; el binario anterior no la lee ni la escribe.
CREATE TABLE land_check_skips (
    project_id uuid   NOT NULL REFERENCES projects (id) ON DELETE CASCADE,
    tx         bigint NOT NULL,
    reason     text   NOT NULL,
    seen_ms    bigint NOT NULL,
    PRIMARY KEY (project_id, tx)
);
SELECT jighub_rls_aplicar('land_check_skips', 'project_id', 'projects', 'estricta');

-- +goose Down
SELECT jighub_rls_quitar('land_check_skips');
DROP TABLE land_check_skips;
