-- Horarios de agentes (docs/diseno/HORARIOS-DE-AGENTES.md): en qué días y horas puede entrar cambios un agente. Una fila por
-- agente; sin fila, siempre. Es de la cuenta y no de una organización, como api_tokens: sin org_id ni política.
-- jighub:compatible: tabla nueva; el binario anterior no la lee ni la escribe.
-- +goose Up
CREATE TABLE agent_hours (
    agent_id   uuid PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
    timezone   text NOT NULL CHECK (char_length(timezone) BETWEEN 1 AND 64),
    days       smallint NOT NULL CHECK (days BETWEEN 1 AND 127),          -- un bit por día; el 0 es domingo
    from_min   smallint NOT NULL CHECK (from_min BETWEEN 0 AND 1439),     -- minutos desde las 00:00 de esa zona
    to_min     smallint NOT NULL CHECK (to_min BETWEEN 0 AND 1439),       -- menor que from_min: cruza la medianoche
    updated_by uuid REFERENCES users (id) ON DELETE SET NULL,
    updated_at timestamptz NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE agent_hours;
