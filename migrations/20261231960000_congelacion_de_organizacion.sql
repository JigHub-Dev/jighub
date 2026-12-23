-- Congelación de toda la organización (docs/diseno/VENTANAS-DE-CONGELACION.md): la misma ventana en cada proyecto, unidas por
-- org_freeze. org_freeze_org es la organización que la puso: un proyecto traspasado conserva su ventana como una suya.
-- +goose Up
-- jighub:compatible: dos columnas que pueden quedar vacías; la versión anterior no las usa y sigue frenando cada ventana por
-- su proyecto.
ALTER TABLE freeze_windows
    ADD COLUMN org_freeze uuid,
    ADD COLUMN org_freeze_org uuid;
-- jighub:compatible: índice parcial sobre una columna nueva: nada de lo que escribe la versión anterior entra en él.
CREATE UNIQUE INDEX freeze_windows_de_organizacion ON freeze_windows (org_freeze, project_id, starts_at) WHERE org_freeze IS NOT NULL;

-- +goose Down
DROP INDEX freeze_windows_de_organizacion;
ALTER TABLE freeze_windows
    DROP COLUMN org_freeze,
    DROP COLUMN org_freeze_org;
