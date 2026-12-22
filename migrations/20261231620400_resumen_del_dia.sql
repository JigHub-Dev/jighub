-- Resumen del día (docs/diseno/RESUMEN-DEL-DIA.md): el correo diario de «Hoy» es algo que cada persona enciende. Apagado
-- por defecto. La página y la API no guardan nada.
-- jighub:compatible: columna nueva con valor por omisión; el binario anterior no la nombra.
-- +goose Up
ALTER TABLE notification_prefs ADD COLUMN daily_summary boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE notification_prefs DROP COLUMN daily_summary;
