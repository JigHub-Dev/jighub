-- El correo de «Hoy» puede salir cada día o cada semana. daily_summary sigue diciendo si está encendido.
-- jighub:compatible: columna nueva con valor por omisión; el binario anterior no la nombra.
-- +goose Up
ALTER TABLE notification_prefs ADD COLUMN summary_weekly boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE notification_prefs DROP COLUMN summary_weekly;
