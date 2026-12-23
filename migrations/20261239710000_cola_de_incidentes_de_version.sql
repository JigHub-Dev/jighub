-- +goose Up
-- El incidente de un tronco de versión también va a la cola. Cada tronco numera los suyos, así que hace falta el tronco junto al
-- número. Vacío es principal: las filas que había lo son y la versión anterior sigue escribiendo sin la columna.
ALTER TABLE incident_issues ADD COLUMN trunk text NOT NULL DEFAULT '';
-- jighub:compatible: la versión anterior solo inserta aquí con ON CONFLICT DO NOTHING sin nombrar columnas
ALTER TABLE incident_issues DROP CONSTRAINT incident_issues_pkey;
-- jighub:compatible: con el tronco vacío es la misma unicidad que había, y la tabla tiene una fila por incidente mandado
ALTER TABLE incident_issues ADD CONSTRAINT incident_issues_pkey PRIMARY KEY (project_id, trunk, incident_id);

-- +goose Down
DELETE FROM incident_issues WHERE trunk <> '';
ALTER TABLE incident_issues DROP CONSTRAINT incident_issues_pkey;
ALTER TABLE incident_issues ADD CONSTRAINT incident_issues_pkey PRIMARY KEY (project_id, incident_id);
ALTER TABLE incident_issues DROP COLUMN trunk;
