-- El project_id de las tablas nacidas después de 20261231887300 también es de la organización de la fila. El número va detrás del
-- de las tablas que protege.
-- jighub:compatible: solo rechaza filas que mezclan organizaciones, que la versión anterior tampoco escribe.
-- +goose Up
SELECT jighub_proyecto_propio('shared_replies', 'project_id');
SELECT jighub_proyecto_propio('proposal_held_merges', 'project_id');

-- +goose Down
DROP TRIGGER IF EXISTS a_org_proyecto ON shared_replies;
DROP TRIGGER IF EXISTS a_org_proyecto ON proposal_held_merges;
