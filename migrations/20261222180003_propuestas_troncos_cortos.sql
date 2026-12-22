-- +goose Up
-- Propuestas: cada propuesta abierta vive en un tronco corto de jig (`propuesta/N`, o `propuesta/N-rK` si se reabrió, porque jig no
-- reabre un tronco cerrado). jig guarda el tronco (contenido, verde, incidente, injertos); aquí solo se recuerda lo que jig no sabe:
--   gen         la generación del tronco de esa propuesta (1 = `propuesta/N`, 2 = `propuesta/N-r2`...);
--   origin_tx   el @N de `principal` del que nació, para decir cuánto avanzó `principal` desde entonces;
--   rev, tip    la versión de la propuesta que ya se entró en el tronco y el @N del tronco en que quedó;
--   paths       las rutas que las versiones entradas tocaron, para devolver a su origen las que una versión nueva ya no toca;
--   seen        la última foto de jig (punta, verde, incidente) que se avisó a quien mira la propuesta.
CREATE TABLE proposal_trunks (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    proposal_id  uuid NOT NULL REFERENCES proposals (id) ON DELETE CASCADE,
    gen          integer NOT NULL CHECK (gen >= 1),
    name         text NOT NULL,
    origin_tx    bigint NOT NULL,
    rev          integer NOT NULL DEFAULT 0,
    tip          bigint NOT NULL DEFAULT 0,
    paths        text[] NOT NULL DEFAULT '{}',
    seen         text NOT NULL DEFAULT '',
    closed_at    timestamptz,
    close_reason text NOT NULL DEFAULT '',
    created_at   timestamptz NOT NULL DEFAULT now(),
    updated_at   timestamptz NOT NULL DEFAULT now(),
    UNIQUE (proposal_id, gen)
);
CREATE INDEX proposal_trunks_open_idx ON proposal_trunks (proposal_id) WHERE closed_at IS NULL;

-- +goose Down
DROP TABLE IF EXISTS proposal_trunks;
