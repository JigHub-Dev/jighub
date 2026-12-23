-- +goose Up
-- Un agente en pausa no puede nada y conserva sus credenciales: al quitar la pausa vuelven a valer.
-- jighub:compatible: columnas nuevas que admiten NULL o traen valor por defecto; la versión anterior no las lee ni escribe.
ALTER TABLE users ADD COLUMN paused_at timestamptz;
ALTER TABLE users ADD COLUMN paused_by uuid; -- sin clave ajena: es solo para decir quién fue
ALTER TABLE users ADD COLUMN pause_reason text NOT NULL DEFAULT '' CHECK (char_length(pause_reason) <= 300);

-- +goose Down
ALTER TABLE users DROP COLUMN pause_reason;
ALTER TABLE users DROP COLUMN paused_by;
ALTER TABLE users DROP COLUMN paused_at;
