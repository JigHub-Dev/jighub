-- +goose Up
-- Proyectos de jig que jighub ya cerró y jig todavía no ha confirmado cerrados: se reintentan en segundos y, mientras, no entran
-- en ningún token. No es de una organización: jig tiene un solo interruptor por proyecto.
CREATE TABLE jig_pending_closes (
    jigd_project text PRIMARY KEY,
    since        timestamptz NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE jig_pending_closes;
