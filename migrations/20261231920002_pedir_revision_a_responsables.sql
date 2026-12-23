-- Pedir sola la revisión a los responsables de CODEOWNERS al abrir una propuesta (docs/diseno/REVISAR-PROPUESTAS.md).
-- jighub:compatible: solo una columna con valor por omisión; la versión anterior la pasa por alto y no pide nada.
-- +goose Up
ALTER TABLE proposal_settings ADD COLUMN review_ask_owners boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE proposal_settings DROP COLUMN review_ask_owners;
