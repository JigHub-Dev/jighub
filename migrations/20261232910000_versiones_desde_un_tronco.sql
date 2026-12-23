-- +goose Up
-- Versiones cortadas en el tronco de una versión (v1.0.1 desde v1): de qué @N de principal nace su línea, en qué tronco está la
-- anterior, y la marca puesta a mano de «la última». Las ya publicadas son de principal, que es lo que dicen los valores por
-- omisión.
-- jighub:compatible: columnas nuevas que admiten NULL o traen valor por defecto; la versión anterior no las lee ni escribe.
ALTER TABLE releases ADD COLUMN base_tx bigint NOT NULL DEFAULT 0 CHECK (base_tx >= 0);
ALTER TABLE releases ADD COLUMN prev_trunk text NOT NULL DEFAULT 'principal';
ALTER TABLE releases ADD COLUMN latest_marked_at timestamptz;

-- +goose Down
ALTER TABLE releases DROP COLUMN latest_marked_at;
ALTER TABLE releases DROP COLUMN prev_trunk;
ALTER TABLE releases DROP COLUMN base_tx;
