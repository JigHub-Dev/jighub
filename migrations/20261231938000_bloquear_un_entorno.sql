-- +goose Up
-- Bloquear un entorno (docs/diseno/despliegues.md): mientras esté bloqueado no empieza ningún despliegue, salvo la vuelta
-- atrás. Todo se añade.
ALTER TABLE environments
    ADD COLUMN locked_at    timestamptz,
    ADD COLUMN locked_by_id uuid REFERENCES users (id) ON DELETE SET NULL,
    ADD COLUMN lock_reason  text NOT NULL DEFAULT '' CHECK (char_length(lock_reason) <= 500);

-- +goose Down
ALTER TABLE environments DROP COLUMN lock_reason, DROP COLUMN locked_by_id, DROP COLUMN locked_at;
