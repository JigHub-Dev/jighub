-- +goose Up
-- «Exigir conversaciones resueltas»: con ella, una propuesta con hilos por línea sin resolver no se une. Sin fila en
-- proposal_settings, apagada.
ALTER TABLE proposal_settings ADD COLUMN require_resolved boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE proposal_settings DROP COLUMN require_resolved;
