-- +goose Up
-- El turno para escribir en jig la visibilidad de un proyecto (internal/accounts/visibilidad.go): uno a la vez entre todos los
-- procesos, sin transacción abierta mientras jig contesta. La fila se borra al soltarlo; `expires_at` libera el de un proceso
-- que murió. No es de una organización: jig tiene un solo interruptor por proyecto.
CREATE TABLE jig_visibility_turns (
    jigd_project text PRIMARY KEY,
    holder       uuid NOT NULL,
    expires_at   timestamptz NOT NULL
);

-- +goose Down
DROP TABLE jig_visibility_turns;
