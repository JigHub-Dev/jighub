-- +goose Up
-- El dueño y las notas también de los incidentes de un tronco de versión. Cada tronco numera los suyos, así que hace falta el
-- tronco junto al número. Vacío es principal: las filas que había lo son y la versión anterior sigue escribiendo sin la columna.
ALTER TABLE incident_owners ADD COLUMN trunk text NOT NULL DEFAULT '';
ALTER TABLE incident_notes ADD COLUMN trunk text NOT NULL DEFAULT '';
-- jighub:compatible: la versión anterior solo inserta aquí con ON CONFLICT DO NOTHING sin nombrar columnas
ALTER TABLE incident_owners DROP CONSTRAINT incident_owners_pkey;
-- jighub:compatible: con el tronco vacío es la misma unicidad que había, y la tabla tiene una fila por incidente tomado
ALTER TABLE incident_owners ADD CONSTRAINT incident_owners_pkey PRIMARY KEY (project_id, trunk, incident_id);

-- +goose Down
DELETE FROM incident_owners WHERE trunk <> '';
DELETE FROM incident_notes WHERE trunk <> '';
ALTER TABLE incident_owners DROP CONSTRAINT incident_owners_pkey;
ALTER TABLE incident_owners ADD CONSTRAINT incident_owners_pkey PRIMARY KEY (project_id, incident_id);
ALTER TABLE incident_notes DROP COLUMN trunk;
ALTER TABLE incident_owners DROP COLUMN trunk;
