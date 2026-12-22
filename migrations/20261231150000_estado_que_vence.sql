-- +goose Up
-- Estado de cuenta que vence (docs/COMUNIDAD-WEB.md, «Perfil completo»): sin fecha no vence. Un estado vencido no se muestra: se filtra
-- al leer, sin tarea periódica.
ALTER TABLE profile_status ADD COLUMN expires_at timestamptz;

-- +goose Down
ALTER TABLE profile_status DROP COLUMN expires_at;
