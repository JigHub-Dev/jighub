-- +goose Up
-- El token con el que llegó la propuesta: por un agente de organización, las tareas de jighub solo pueden seguir con ese
-- (internal/proposals/firma.go). Sin él, o revocado o caducado, no siguen.
ALTER TABLE proposals ADD COLUMN origin_token_id uuid REFERENCES api_tokens (id) ON DELETE SET NULL;

-- +goose Down
ALTER TABLE proposals DROP COLUMN origin_token_id;
