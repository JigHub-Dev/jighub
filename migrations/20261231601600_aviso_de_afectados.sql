-- Aviso a quien mantiene un proyecto cuando una propuesta de otro cambia algo que usa (docs/diseno/SIMBOLOS.md): cada persona
-- lo puede apagar; encendido de partida porque solo va a Para mirar y a los resúmenes.
-- jighub:compatible: columna con valor por omisión; la versión anterior no la nombra.
-- +goose Up
ALTER TABLE notification_prefs ADD COLUMN affects_outside boolean NOT NULL DEFAULT true;

-- +goose Down
ALTER TABLE notification_prefs DROP COLUMN affects_outside;
