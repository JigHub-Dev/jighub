-- «Llevar al unirse»: approval es la aprobación de jig que retiene una petición `held` (así se sabe si la rechazan); tries y
-- retry_at, cuántas veces se frenó una `waiting` con la puerta del destino cerrada (congelación, tope) y cuándo volver a probar.
-- jighub:compatible: columnas nuevas con valor por omisión; el binario anterior no las nombra.
-- +goose Up
ALTER TABLE proposal_backports
    ADD COLUMN approval text NOT NULL DEFAULT '',
    ADD COLUMN tries    int NOT NULL DEFAULT 0,
    ADD COLUMN retry_at timestamptz;

-- +goose Down
ALTER TABLE proposal_backports DROP COLUMN retry_at, DROP COLUMN tries, DROP COLUMN approval;
