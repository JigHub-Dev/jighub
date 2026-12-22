-- +goose Up
-- El historial de los checks de CI pasa a tener tope (internal/checks: el vigente y los 20 anteriores de cada check) y lo que
-- ocupa cuenta en el espacio del dueño. `bytes` es lo que suman el check y su historial; 0 es «sin contar todavía»: las filas
-- anteriores a esta migración las recorta y las cuenta por lotes el mantenimiento (checks.Sweep), no esta migración.
ALTER TABLE change_checks ADD COLUMN bytes integer NOT NULL DEFAULT 0;
-- Los avisos `check.reported` que lleva cada check en la hora en curso (checks.MaxNoticesPerHour).
ALTER TABLE change_checks ADD COLUMN notices integer NOT NULL DEFAULT 0;
ALTER TABLE change_checks ADD COLUMN notices_since timestamptz;
-- jighub:compatible: el índice se crea sobre una tabla aún pequeña (una fila por check) y solo lo usa el barrido
CREATE INDEX change_checks_sin_contar ON change_checks (id) WHERE bytes = 0;

-- Borrar la cuenta no quitaba su nombre del historial de checks. Lo de las cuentas ya borradas se corrige aquí: el nombre que
-- tenían cuando reportaron (user_handles; nadie más puede haberlo tomado) pasa a ser el de la cuenta borrada. Repetirlo no
-- cambia nada, y solo escribe las filas de esas cuentas.
SELECT set_config('jighub.bypass', 'on', true);
UPDATE change_check_history k SET reported_by_name = u.handle
FROM user_handles n JOIN users u ON u.id = n.user_id
WHERE u.deleted_at IS NOT NULL AND k.reported_by_name = n.handle AND n.handle <> u.handle
  AND k.reported_at >= n.desde AND (n.hasta IS NULL OR k.reported_at < n.hasta);

-- +goose Down
DROP INDEX change_checks_sin_contar;
ALTER TABLE change_checks DROP COLUMN notices_since;
ALTER TABLE change_checks DROP COLUMN notices;
ALTER TABLE change_checks DROP COLUMN bytes;
