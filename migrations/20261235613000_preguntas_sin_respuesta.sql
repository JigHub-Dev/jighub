-- «Si nadie contesta antes de X, haré esto» (docs/diseno/PREGUNTAS-DE-AGENTES.md): lo que anunció el agente y, cuando la
-- pregunta venció así, si una persona ya lo miró (lo dio por visto o lo corrigió). Nada de esto es una aprobación.
-- jighub:compatible: columnas nuevas con valor por defecto o nulas; el binario anterior no las lee ni las escribe.
-- +goose Up
ALTER TABLE agent_questions
    ADD COLUMN fallback    text NOT NULL DEFAULT '' CHECK (char_length(fallback) <= 500),
    ADD COLUMN reviewed_by uuid REFERENCES users (id) ON DELETE SET NULL,
    ADD COLUMN reviewed_at timestamptz;

-- +goose Down
ALTER TABLE agent_questions
    DROP COLUMN reviewed_at,
    DROP COLUMN reviewed_by,
    DROP COLUMN fallback;
