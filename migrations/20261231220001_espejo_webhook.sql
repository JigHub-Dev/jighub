-- +goose Up
-- Webhook entrante del espejo (docs/ESPEJO-ENTRANTE.md). `hook_sealed` es el secreto que firma los avisos, cifrado con la misma caja
-- que el token. `hook_at` guarda el último aviso: si llega mientras hay una corrida, esa corrida deja la siguiente para ya y no para
-- dentro de un intervalo (la cola no admite dos trabajos vivos del mismo espejo).
ALTER TABLE project_mirrors ADD COLUMN hook_sealed bytea, ADD COLUMN hook_at timestamptz;

-- +goose Down
ALTER TABLE project_mirrors DROP COLUMN hook_sealed, DROP COLUMN hook_at;
