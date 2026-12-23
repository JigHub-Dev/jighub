-- +goose Up
-- La organización de una cita se copiaba del proyecto que cita solo al insertar: con un UPDATE, una organización podía pasar una
-- cita suya al proyecto de otra, que salía como hecha desde él. Ahora se vuelve a mirar también al cambiar.
-- jighub:compatible: nadie cambia project_id de una cita, y el traspaso pone la organización que ya tiene el proyecto.
CREATE TRIGGER a_org_id_al_cambiar BEFORE UPDATE OF project_id, org_id ON conv_refs
    FOR EACH ROW EXECUTE FUNCTION jighub_org_de_conv_refs();

-- +goose Down
DROP TRIGGER IF EXISTS a_org_id_al_cambiar ON conv_refs;
