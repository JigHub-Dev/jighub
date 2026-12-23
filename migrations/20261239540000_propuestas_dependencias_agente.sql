-- Qué agente puso cada dependencia (proposals/depende.go): un agente solo quita las que puso él. depends_agent_by es
-- {"<número>": "<cuenta de agente>"}; lo que no está aquí lo quita solo una persona.
-- +goose Up
-- jighub:compatible: columna nueva con valor por omisión; el binario anterior no la escribe.
ALTER TABLE proposals ADD COLUMN depends_agent_by jsonb NOT NULL DEFAULT '{}';

-- +goose Down
ALTER TABLE proposals DROP COLUMN IF EXISTS depends_agent_by;
