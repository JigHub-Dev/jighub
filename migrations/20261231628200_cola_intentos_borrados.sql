-- Borrar lo que dejó escrito un intento de la cola de agentes (puede llevar algo sensible; docs/diseno/COLA-DE-AGENTES.md): la fila
-- queda, sigue contando como intento y dice que se borró.
-- jighub:compatible: columnas nuevas que pueden quedar vacías; el binario anterior no las nombra.
-- +goose Up
ALTER TABLE issue_queue_attempts
    ADD COLUMN erased_at timestamptz,
    ADD COLUMN erased_by uuid REFERENCES users (id) ON DELETE SET NULL;

-- +goose Down
ALTER TABLE issue_queue_attempts DROP COLUMN erased_by, DROP COLUMN erased_at;
