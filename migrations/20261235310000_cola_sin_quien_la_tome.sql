-- El aviso de «ningún agente puede tomarlo» (queue.unmatched) sale una vez mientras siga así: aquí queda cuándo se contó.
-- jighub:compatible: columna nueva que admite NULL; el binario anterior no la lee ni la escribe.
-- +goose Up
ALTER TABLE issue_queue ADD COLUMN unmatched_told timestamptz;

-- +goose Down
ALTER TABLE issue_queue DROP COLUMN unmatched_told;
