-- +goose Up
-- Lo que un agente quita de un paquete va a la papelera en vez de borrarse (internal/packages): la versión conserva su fila y su
-- archivo, y quien la usa la sigue bajando. keep_by_agent: el número a conservar lo bajó un agente, y lo que sobre por él
-- también va a la papelera.
-- jighub:compatible: columnas nuevas con valor por omisión; el binario anterior no las lee y ve vigente lo de la papelera.
ALTER TABLE package_versions ADD COLUMN trashed_at timestamptz;
ALTER TABLE packages ADD COLUMN keep_by_agent boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE packages DROP COLUMN keep_by_agent;
ALTER TABLE package_versions DROP COLUMN trashed_at;
