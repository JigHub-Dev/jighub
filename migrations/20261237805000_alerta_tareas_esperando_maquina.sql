-- +goose Up
-- Alerta de tareas en runners que llevan demasiado esperando máquina (internal/atasco). Aditiva.
ALTER TABLE stall_alert_settings ADD COLUMN runner_minutes integer NOT NULL DEFAULT 60 CHECK (runner_minutes BETWEEN 0 AND 1380);
ALTER TABLE stall_alerts DROP CONSTRAINT stall_alerts_kind_check;
-- jighub:compatible: solo admite una clase más; la versión anterior no la escribe y cierra la que encuentre.
ALTER TABLE stall_alerts ADD CONSTRAINT stall_alerts_kind_check CHECK (kind IN ('no_land', 'red', 'reverts', 'file', 'issue', 'runner_wait'));

-- +goose Down
DELETE FROM stall_alerts WHERE kind = 'runner_wait';
ALTER TABLE stall_alerts DROP CONSTRAINT stall_alerts_kind_check;
ALTER TABLE stall_alerts ADD CONSTRAINT stall_alerts_kind_check CHECK (kind IN ('no_land', 'red', 'reverts', 'file', 'issue'));
ALTER TABLE stall_alert_settings DROP COLUMN runner_minutes;
